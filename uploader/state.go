package uploader

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// UploadState 上传状态记录
type UploadState struct {
	Files map[string]time.Time `json:"files"` // key: JSONL 文件名, value: 上传时间
}

// StateTracker 线程安全的上传状态追踪器
type StateTracker struct {
	mu       sync.Mutex
	filePath string
	state    UploadState
}

// NewStateTracker 从 JSON 文件加载上传状态。
// 若文件不存在，初始化为空状态；若文件损坏，记录警告并初始化为空状态。
func NewStateTracker(filePath string) (*StateTracker, error) {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}

	t := &StateTracker{
		filePath: filePath,
		state: UploadState{
			Files: make(map[string]time.Time),
		},
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return t, nil // 首次使用，空状态
		}
		return nil, fmt.Errorf("read state file: %w", err)
	}

	if err := json.Unmarshal(data, &t.state); err != nil {
		// 文件损坏，使用空状态重新开始
		t.state.Files = make(map[string]time.Time)
		return t, nil
	}

	if t.state.Files == nil {
		t.state.Files = make(map[string]time.Time)
	}

	return t, nil
}

// IsUploaded 检查指定文件名是否已上传
func (t *StateTracker) IsUploaded(filename string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	_, ok := t.state.Files[filename]
	return ok
}

// MarkUploaded 标记文件为已上传，并持久化到磁盘。
// 使用先写临时文件再重命名的原子写策略。
func (t *StateTracker) MarkUploaded(filename string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.state.Files[filename] = time.Now().UTC()

	return t.saveLocked()
}

// GetUnuploaded 从文件列表中筛选出未上传的文件
func (t *StateTracker) GetUnuploaded(allFiles []string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	var unuploaded []string
	for _, f := range allFiles {
		if _, ok := t.state.Files[f]; !ok {
			unuploaded = append(unuploaded, f)
		}
	}
	return unuploaded
}

// saveLocked 持久化状态到磁盘（调用方必须持有 mu 锁）
func (t *StateTracker) saveLocked() error {
	data, err := json.MarshalIndent(t.state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}

	tmpPath := t.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0644); err != nil {
		return fmt.Errorf("write temp state: %w", err)
	}

	if err := os.Rename(tmpPath, t.filePath); err != nil {
		return fmt.Errorf("rename state: %w", err)
	}

	return nil
}
