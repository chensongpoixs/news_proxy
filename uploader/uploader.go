package uploader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"news_proxy/config"
)

// Uploader ModelScope 数据集上传器，线程安全。
//
// 使用原生 git 命令操作 ModelScope 数据集仓库（ModelScope 基于 Git LFS 管理数据集）。
type Uploader struct {
	mu           sync.Mutex
	cfg          config.ModelScopeConfig
	stateTracker *StateTracker
	dataDir      string // JSONL 源文件目录
	filePrefix   string // JSONL 文件名前缀（如 "news_"），用于筛选和拷贝
	repoDir      string // git 仓库本地路径
	datasetName  string // 仓库短名称（datasetID 中 "/" 后的部分）
	remoteURL    string // 远端仓库 URL（带 token）
}

// NewUploader 创建上传器实例。
// 验证必填配置，确保 workDir 存在，初始化 StateTracker。
func NewUploader(cfg config.ModelScopeConfig, dataDir, filePrefix string) (*Uploader, error) {
	if !cfg.Enabled {
		return nil, fmt.Errorf("modelscope uploader is disabled")
	}
	if cfg.AccessToken == "" {
		return nil, fmt.Errorf("modelscope access_token is required")
	}
	if cfg.DatasetID == "" {
		return nil, fmt.Errorf("modelscope dataset_id is required")
	}

	// 从 datasetID 中提取仓库短名称（如 "TechInfoAI-Multitask"）
	parts := strings.SplitN(cfg.DatasetID, "/", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid dataset_id format, expected 'user/dataset_name'")
	}
	datasetName := parts[1]

	if err := os.MkdirAll(cfg.WorkDir, 0755); err != nil {
		return nil, fmt.Errorf("create work_dir: %w", err)
	}

	repoDir := filepath.Join(cfg.WorkDir, datasetName)
	statePath := filepath.Join(cfg.WorkDir, "uploaded_files.json")

	tracker, err := NewStateTracker(statePath)
	if err != nil {
		return nil, fmt.Errorf("init state tracker: %w", err)
	}

	// 构造远端仓库 URL（token 内嵌于 URL 用于认证）
	remoteURL := fmt.Sprintf("https://oauth2:%s@www.modelscope.cn/datasets/%s.git",
		cfg.AccessToken, cfg.DatasetID)

	return &Uploader{
		cfg:          cfg,
		stateTracker: tracker,
		dataDir:      dataDir,
		filePrefix:   filePrefix,
		repoDir:      repoDir,
		datasetName:  datasetName,
		remoteURL:    remoteURL,
	}, nil
}

// Upload 执行一次上传：扫描本地 JSONL 文件，将未上传的复制到 git 仓库，
// commit 并 push 到 ModelScope。返回成功上传的文件名列表。
func (u *Uploader) Upload(ctx context.Context) (uploaded []string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	// ── 1. 扫描本地 JSONL 文件 ──
	pattern := filepath.Join(u.dataDir, u.filePrefix+"*.jsonl")
	matches, _ := filepath.Glob(pattern)

	var allFiles []string
	for _, m := range matches {
		allFiles = append(allFiles, filepath.Base(m))
	}

	if len(allFiles) == 0 {
		log.Printf("[UPLOAD] 无 JSONL 文件需要上传")
		return nil, nil
	}

	// ── 2. 筛选未上传文件 ──
	pending := u.stateTracker.GetUnuploaded(allFiles)
	if len(pending) == 0 {
		log.Printf("[UPLOAD] 全部 %d 个文件均已上传，无需操作", len(allFiles))
		return nil, nil
	}

	log.Printf("[UPLOAD] 发现 %d 个文件，其中 %d 个待上传: %v", len(allFiles), len(pending), pending)

	// ── 3. 确保 git 仓库已就绪 ──
	if err := u.ensureRepo(ctx); err != nil {
		return nil, fmt.Errorf("ensure repo: %w", err)
	}

	// ── 4. 复制未上传文件到仓库目录 ──
	var copied []string
	for _, f := range pending {
		src := filepath.Join(u.dataDir, f)
		dst := filepath.Join(u.repoDir, f)

		if err := copyFile(src, dst); err != nil {
			log.Printf("[UPLOAD] 复制文件 %s 失败: %v", f, err)
			continue
		}
		log.Printf("[UPLOAD] 已复制: %s → %s", f, dst)
		copied = append(copied, f)
	}

	if len(copied) == 0 {
		return nil, fmt.Errorf("所有文件复制失败")
	}

	// ── 5. git add, commit, push ──
	commitMsg := fmt.Sprintf("auto: upload daily records - %s", time.Now().Format("2006-01-02"))

	// 只 add 本次复制的文件
	addArgs := append([]string{"add"}, copied...)
	if _, err := u.runGit(ctx, addArgs...); err != nil {
		return nil, fmt.Errorf("git add: %w", err)
	}

	// 检查是否有暂存的更改（git diff --cached --quiet: exit 0=无差异, exit 1=有差异）
	hasChanges := true
	_, err = u.runGit(ctx, "diff", "--cached", "--quiet")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			// exit code 1 = 有差异（正常情况），继续 commit
			hasChanges = true
		} else {
			return nil, fmt.Errorf("git diff --cached: %w", err)
		}
	} else {
		// exit code 0 = 无差异
		hasChanges = false
	}

	if !hasChanges {
		log.Printf("[UPLOAD] git 无新更改，跳过 commit/push")
		// 仍然标记为已上传，避免重复处理
		for _, f := range copied {
			u.stateTracker.MarkUploaded(f)
		}
		return copied, nil
	}

	if _, err := u.runGit(ctx, "commit", "-m", commitMsg); err != nil {
		return nil, fmt.Errorf("git commit: %w", err)
	}

	if _, err := u.runGit(ctx, "push", "origin", "HEAD"); err != nil {
		return nil, fmt.Errorf("git push: %w", err)
	}

	// ── 6. 更新上传状态 ──
	for _, f := range copied {
		if err := u.stateTracker.MarkUploaded(f); err != nil {
			log.Printf("[UPLOAD] 标记 %s 为已上传失败: %v", f, err)
		}
	}

	log.Printf("[UPLOAD] ✅ 成功上传 %d 个文件到 ModelScope", len(copied))
	return copied, nil
}

// ensureRepo 确保本地仓库存在且与远端同步。
// 首次使用 clone，后续使用 pull 同步。
func (u *Uploader) ensureRepo(ctx context.Context) error {
	gitDir := filepath.Join(u.repoDir, ".git")

	if _, err := os.Stat(gitDir); os.IsNotExist(err) {
		log.Printf("[UPLOAD] 首次运行，克隆数据集仓库到 %s ...", u.repoDir)

		// clone 到父目录，repoDir 作为目标目录
		parent := filepath.Dir(u.repoDir)
		if _, err := u.runGitInDir(ctx, parent, "clone", "--depth", "1", u.remoteURL, u.datasetName); err != nil {
			// clone 失败，清理可能的残留目录
			os.RemoveAll(u.repoDir)
			return fmt.Errorf("git clone: %w", err)
		}
		log.Printf("[UPLOAD] 仓库克隆完成")
		return nil
	}

	// 仓库已存在，尝试 pull 同步
	log.Printf("[UPLOAD] 仓库已存在，拉取最新变更...")
	if _, err := u.runGit(ctx, "pull", "--rebase"); err != nil {
		// pull 失败不中断流程，使用本地状态继续
		log.Printf("[UPLOAD] ⚠ git pull 失败（使用本地仓库状态继续）: %v", err)
	}
	return nil
}

// runGit 在仓库目录下执行 git 命令，带超时和认证环境变量。
// args 只包含 git 子命令和参数，不含 "git" 本身。
func (u *Uploader) runGit(ctx context.Context, args ...string) ([]byte, error) {
	return u.runGitInDir(ctx, u.repoDir, args...)
}

// runGitInDir 在指定目录下执行 git 命令
func (u *Uploader) runGitInDir(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME="+u.cfg.GitUser,
		"GIT_AUTHOR_EMAIL="+u.cfg.GitEmail,
		"GIT_COMMITTER_NAME="+u.cfg.GitUser,
		"GIT_COMMITTER_EMAIL="+u.cfg.GitEmail,
		"GIT_LFS_SKIP_SMUDGE=1",
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()

	// 构建安全的日志输出（不打印 token）
	safeArgs := make([]string, len(args))
	for i, a := range args {
		if strings.Contains(a, "oauth2:") {
			safeArgs[i] = "https://oauth2:***@www.modelscope.cn/..." // 隐藏 token
		} else {
			safeArgs[i] = a
		}
	}
	log.Printf("[GIT] git %v | dir=%s | 耗时=%v", safeArgs, filepath.Base(dir), time.Since(start))

	if err != nil {
		stderrStr := strings.TrimSpace(stderr.String())
		if len(stderrStr) > 500 {
			stderrStr = stderrStr[:500] + "..."
		}
		return stdout.Bytes(), fmt.Errorf("git %v failed: %w\nstderr: %s", safeArgs, err, stderrStr)
	}

	return stdout.Bytes(), nil
}

// copyFile 从 src 复制文件到 dst
func copyFile(src, dst string) error {
	srcF, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open src: %w", err)
	}
	defer srcF.Close()

	dstF, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("create dst: %w", err)
	}
	defer dstF.Close()

	if _, err := io.Copy(dstF, srcF); err != nil {
		return fmt.Errorf("copy: %w", err)
	}

	return dstF.Sync()
}
