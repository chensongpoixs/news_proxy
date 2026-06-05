package uploader

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestStateTracker_NewEmpty(t *testing.T) {
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "uploaded_files.json")

	tracker, err := NewStateTracker(statePath)
	if err != nil {
		t.Fatalf("NewStateTracker failed: %v", err)
	}

	if tracker.IsUploaded("news_2026-06-01.jsonl") {
		t.Error("new tracker should not have any files")
	}

	unuploaded := tracker.GetUnuploaded([]string{"news_2026-06-01.jsonl"})
	if len(unuploaded) != 1 {
		t.Errorf("expected 1 unuploaded, got %d", len(unuploaded))
	}
}

func TestStateTracker_MarkAndCheck(t *testing.T) {
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "uploaded_files.json")

	tracker, _ := NewStateTracker(statePath)

	filename := "news_2026-06-01.jsonl"
	if tracker.IsUploaded(filename) {
		t.Error("should not be uploaded yet")
	}

	if err := tracker.MarkUploaded(filename); err != nil {
		t.Fatalf("MarkUploaded failed: %v", err)
	}

	if !tracker.IsUploaded(filename) {
		t.Error("should be marked as uploaded")
	}
}

func TestStateTracker_Persistence(t *testing.T) {
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "uploaded_files.json")

	tracker1, _ := NewStateTracker(statePath)
	tracker1.MarkUploaded("news_2026-06-01.jsonl")
	tracker1.MarkUploaded("news_2026-06-02.jsonl")

	// 重新加载，验证持久化
	tracker2, err := NewStateTracker(statePath)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}

	if !tracker2.IsUploaded("news_2026-06-01.jsonl") {
		t.Error("file 1 should persist")
	}
	if !tracker2.IsUploaded("news_2026-06-02.jsonl") {
		t.Error("file 2 should persist")
	}
	if tracker2.IsUploaded("news_2026-06-03.jsonl") {
		t.Error("file 3 should NOT be uploaded")
	}
}

func TestStateTracker_GetUnuploaded(t *testing.T) {
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "uploaded_files.json")

	tracker, _ := NewStateTracker(statePath)
	tracker.MarkUploaded("news_2026-06-01.jsonl")
	tracker.MarkUploaded("news_2026-06-03.jsonl")

	allFiles := []string{
		"news_2026-06-01.jsonl",
		"news_2026-06-02.jsonl",
		"news_2026-06-03.jsonl",
		"news_2026-06-04.jsonl",
	}

	unuploaded := tracker.GetUnuploaded(allFiles)
	if len(unuploaded) != 2 {
		t.Fatalf("expected 2 unuploaded, got %d", len(unuploaded))
	}

	sort.Strings(unuploaded)
	if unuploaded[0] != "news_2026-06-02.jsonl" {
		t.Errorf("expected news_2026-06-02, got %s", unuploaded[0])
	}
	if unuploaded[1] != "news_2026-06-04.jsonl" {
		t.Errorf("expected news_2026-06-04, got %s", unuploaded[1])
	}
}

func TestStateTracker_ConcurrentMark(t *testing.T) {
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "uploaded_files.json")

	tracker, _ := NewStateTracker(statePath)

	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(idx int) {
			filename := "news_2026-06-0" + string(rune('0'+idx%10)) + ".jsonl"
			tracker.MarkUploaded(filename)
			done <- true
		}(i)
	}

	for i := 0; i < 10; i++ {
		<-done
	}

	// 重新加载验证
	tracker2, _ := NewStateTracker(statePath)
	count := 0
	for _, v := range tracker2.state.Files {
		if !v.IsZero() {
			count++
		}
	}
	if count == 0 {
		t.Error("should have uploaded files after concurrent marks")
	}
}

func TestStateTracker_CorruptedFile(t *testing.T) {
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "uploaded_files.json")

	// 写入损坏的 JSON
	os.WriteFile(statePath, []byte("this is not valid json{{{"), 0644)

	tracker, err := NewStateTracker(statePath)
	if err != nil {
		t.Fatalf("should not error on corrupted file, got: %v", err)
	}

	if tracker.IsUploaded("anything.jsonl") {
		t.Error("corrupted file should result in empty state")
	}
}

func TestStateTracker_AllUploaded(t *testing.T) {
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "uploaded_files.json")

	tracker, _ := NewStateTracker(statePath)

	allFiles := []string{"news_2026-06-01.jsonl", "news_2026-06-02.jsonl"}
	for _, f := range allFiles {
		tracker.MarkUploaded(f)
	}

	unuploaded := tracker.GetUnuploaded(allFiles)
	if len(unuploaded) != 0 {
		t.Errorf("expected 0 unuploaded, got %d", len(unuploaded))
	}
}
