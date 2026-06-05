package uploader

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"news_proxy/config"
)

// setupLocalGitRemote 创建本地 bare 仓库作为模拟远端
func setupLocalGitRemote(t *testing.T) (remotePath string) {
	t.Helper()

	remotePath = filepath.Join(t.TempDir(), "remote.git")
	if err := os.MkdirAll(remotePath, 0755); err != nil {
		t.Fatalf("create remote dir: %v", err)
	}

	cmd := exec.Command("git", "init", "--bare", remotePath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, string(out))
	}
	return remotePath
}

// createTestJSONL 在指定目录创建一个测试 JSONL 文件
func createTestJSONL(t *testing.T, dataDir, filename string) {
	t.Helper()

	if err := os.MkdirAll(dataDir, 0755); err != nil {
		t.Fatalf("create data dir: %v", err)
	}

	content := `{"id":1,"problem":"测试问题","system":"系统提示","thinking":"思考","solution":"答案","difficulty":"easy","category":"测试","timestamp":"2026-06-05T00:00:00Z","hash":"abc123"}
`
	if err := os.WriteFile(filepath.Join(dataDir, filename), []byte(content), 0644); err != nil {
		t.Fatalf("write test jsonl: %v", err)
	}
}

func TestUploader_NewWithInvalidConfig(t *testing.T) {
	cfg := config.ModelScopeConfig{Enabled: false}
	_, err := NewUploader(cfg, "./data", "")
	if err == nil {
		t.Error("should fail when disabled")
	}

	cfg.Enabled = true
	cfg.AccessToken = ""
	_, err = NewUploader(cfg, "./data", "")
	if err == nil || !strings.Contains(err.Error(), "access_token") {
		t.Errorf("should fail without token, got: %v", err)
	}

	cfg.AccessToken = "test-token"
	cfg.DatasetID = ""
	_, err = NewUploader(cfg, "./data", "")
	if err == nil || !strings.Contains(err.Error(), "dataset_id") {
		t.Errorf("should fail without dataset_id, got: %v", err)
	}

	cfg.DatasetID = "badformat"
	_, err = NewUploader(cfg, "./data", "")
	if err == nil || !strings.Contains(err.Error(), "dataset_id format") {
		t.Errorf("should fail with bad dataset_id, got: %v", err)
	}
}

func TestUploader_NoFiles(t *testing.T) {
	tmpDir := t.TempDir()
	emptyData := filepath.Join(tmpDir, "empty_data")
	os.MkdirAll(emptyData, 0755)
	workDir := filepath.Join(tmpDir, "work")

	cfg := config.ModelScopeConfig{
		Enabled:     true,
		DatasetID:   "testuser/test-dataset",
		AccessToken: "fake-token",
		GitEmail:    "test@test.local",
		GitUser:     "test-bot",
		WorkDir:     workDir,
	}

	up, err := NewUploader(cfg, emptyData, "")
	if err != nil {
		t.Fatalf("NewUploader: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	files, err := up.Upload(ctx)
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if len(files) != 0 {
		t.Errorf("expected 0 files, got %d", len(files))
	}
}

func TestUploader_SkipAlreadyUploaded(t *testing.T) {
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	workDir := filepath.Join(tmpDir, "work")

	createTestJSONL(t, dataDir, "news_2026-06-05.jsonl")

	cfg := config.ModelScopeConfig{
		Enabled:     true,
		DatasetID:   "testuser/test-dataset",
		AccessToken: "fake-token",
		GitEmail:    "test@test.local",
		GitUser:     "test-bot",
		WorkDir:     workDir,
	}

	up, _ := NewUploader(cfg, dataDir, "news_")

	// 手动标记文件为已上传
	up.stateTracker.MarkUploaded("news_2026-06-05.jsonl")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	files, err := up.Upload(ctx)
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if len(files) != 0 {
		t.Errorf("expected 0 uploaded, got %d", len(files))
	}
}

func TestUploader_FullGitFlow(t *testing.T) {
	// 此测试需要系统安装了 git
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found in PATH, skipping git integration test")
	}

	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	workDir := filepath.Join(tmpDir, "work")
	remotePath := setupLocalGitRemote(t)

	// 创建测试 JSONL 文件
	createTestJSONL(t, dataDir, "news_2026-06-05.jsonl")

	cfg := config.ModelScopeConfig{
		Enabled:     true,
		DatasetID:   "testuser/test-dataset",
		AccessToken: "fake-token",
		GitEmail:    "test@test.local",
		GitUser:     "test-bot",
		WorkDir:     workDir,
	}

	up, err := NewUploader(cfg, dataDir, "news_")
	if err != nil {
		t.Fatalf("NewUploader: %v", err)
	}

	// 覆盖 remoteURL 为本地 bare 仓库（绕过真实 ModelScope）
	up.remoteURL = remotePath

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	files, err := up.Upload(ctx)
	if err != nil {
		t.Fatalf("Upload failed: %v", err)
	}

	if len(files) != 1 {
		t.Fatalf("expected 1 uploaded file, got %d", len(files))
	}
	if files[0] != "news_2026-06-05.jsonl" {
		t.Errorf("expected news_2026-06-05.jsonl, got %s", files[0])
	}

	// 验证文件已在 remote
	cmd := exec.Command("git", "-C", remotePath, "log", "--oneline")
	out, _ := cmd.CombinedOutput()
	t.Logf("remote git log: %s", string(out))
	if len(out) == 0 {
		t.Error("remote should have commits")
	}

	// 验证已标记为上传
	if !up.stateTracker.IsUploaded("news_2026-06-05.jsonl") {
		t.Error("file should be marked as uploaded")
	}

	// 再次上传应跳过
	files2, _ := up.Upload(ctx)
	if len(files2) != 0 {
		t.Errorf("second upload should return 0 files, got %d", len(files2))
	}
}

func TestUploader_CloneFailure(t *testing.T) {
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	workDir := filepath.Join(tmpDir, "work")

	createTestJSONL(t, dataDir, "news_2026-06-05.jsonl")

	cfg := config.ModelScopeConfig{
		Enabled:     true,
		DatasetID:   "testuser/test-dataset",
		AccessToken: "fake-token",
		GitEmail:    "test@test.local",
		GitUser:     "test-bot",
		WorkDir:     workDir,
	}

	up, _ := NewUploader(cfg, dataDir, "news_")

	// 设置无效的 remote URL
	up.remoteURL = "https://oauth2:bad-token@invalid-host-that-does-not-exist.example.com/datasets/test.git"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := up.Upload(ctx)
	if err == nil {
		t.Error("should fail with invalid remote URL")
	}
	t.Logf("expected error: %v", err)
}

func TestUploader_ContextCancellation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found in PATH")
	}

	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	workDir := filepath.Join(tmpDir, "work")

	createTestJSONL(t, dataDir, "news_2026-06-05.jsonl")

	cfg := config.ModelScopeConfig{
		Enabled:     true,
		DatasetID:   "testuser/test-dataset",
		AccessToken: "fake-token",
		GitEmail:    "test@test.local",
		GitUser:     "test-bot",
		WorkDir:     workDir,
	}

	up, _ := NewUploader(cfg, dataDir, "news_")

	// 使用已取消的 context
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	files, err := up.Upload(ctx)
	if err == nil {
		t.Logf("upload with cancelled context: files=%v", files)
	}
	// 已取消的 context 应该导致某些 git 操作失败
}
