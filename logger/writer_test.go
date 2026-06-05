package logger

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"news_proxy/models"
)

func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	n := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) != "" {
			n++
		}
	}
	return n, scanner.Err()
}

func TestWriter_SaveAndRead(t *testing.T) {
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "test_")

	record := &models.SummarizeRecord{
		Category:   "文章摘要",
		Problem:    "这是测试问题文本",
		Thinking:   "这是思考过程",
		Solution:   "这是输出结果",
		Difficulty: "medium",
	}

	if err := w.Save(record); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// 验证 ID 已分配（字符串格式）
	if record.ID != 1 {
		t.Errorf("expected ID=1, got %d", record.ID)
	}
	if record.Hash == "" {
		t.Error("Hash should be auto-populated")
	}

	// 验证 .jsonl 扩展名
	files, _ := os.ReadDir(tmpDir)
	if !strings.HasSuffix(files[0].Name(), ".jsonl") {
		t.Errorf("expected .jsonl, got %s", files[0].Name())
	}

	// 验证读取
	records, err := w.GetRecords(record.Timestamp.Format("2006-01-02"))
	if err != nil {
		t.Fatalf("GetRecords failed: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	if records[0].ID != 1 {
		t.Errorf("expected ID=1, got %d", records[0].ID)
	}
	if records[0].Problem != "这是测试问题文本" {
		t.Errorf("problem mismatch: %s", records[0].Problem)
	}
}

func TestWriter_MultipleRecords(t *testing.T) {
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "")

	for i := 0; i < 5; i++ {
		record := &models.SummarizeRecord{
			Category: "测试",
			Problem:  "问题文本",
			Solution: "输出",
		}
		if err := w.Save(record); err != nil {
			t.Fatalf("Save %d failed: %v", i, err)
		}
		if record.ID == 0 {
			t.Errorf("zero ID at index %d", i)
		}
	}

	// 验证 5 行 JSONL
	files, _ := os.ReadDir(tmpDir)
	filePath := filepath.Join(tmpDir, files[0].Name())
	lines, _ := countLines(filePath)
	if lines != 5 {
		t.Errorf("expected 5 lines, got %d", lines)
	}
}

func TestWriter_ConcurrentSave(t *testing.T) {
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "")

	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(idx int) {
			record := &models.SummarizeRecord{
				Category: "并发测试",
				Problem:  "问题",
				Solution: "输出",
			}
			if err := w.Save(record); err != nil {
				t.Errorf("concurrent save %d failed: %v", idx, err)
			}
			done <- true
		}(i)
	}

	for i := 0; i < 10; i++ {
		<-done
	}

	files, _ := os.ReadDir(tmpDir)
	filePath := filepath.Join(tmpDir, files[0].Name())

	// 验证行数
	lines, _ := countLines(filePath)
	if lines != 10 {
		t.Errorf("expected 10 lines, got %d", lines)
	}

	// 验证 ID 唯一
	f, _ := os.Open(filePath)
	defer f.Close()
	ids := make(map[int]bool)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var r models.SummarizeRecord
		json.Unmarshal(scanner.Bytes(), &r)
		if ids[r.ID] {
			t.Errorf("duplicate ID: %d", r.ID)
		}
		ids[r.ID] = true
	}
	if len(ids) != 10 {
		t.Errorf("expected 10 unique IDs, got %d", len(ids))
	}
}

func TestWriter_GetRecordsNonExistent(t *testing.T) {
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "")

	records, err := w.GetRecords("2099-01-01")
	if err != nil {
		t.Fatalf("should not error: %v", err)
	}
	if len(records) != 0 {
		t.Errorf("expected 0 records, got %d", len(records))
	}
}

func TestWriter_JSONLFormat(t *testing.T) {
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "")

	for i := 0; i < 3; i++ {
		w.Save(&models.SummarizeRecord{Category: "测试", Problem: "问题", Solution: "内容"})
	}

	files, _ := os.ReadDir(tmpDir)
	filePath := filepath.Join(tmpDir, files[0].Name())
	raw, _ := os.ReadFile(filePath)
	content := strings.TrimSpace(string(raw))

	// 不应以 [ 开头
	if strings.HasPrefix(content, "[") {
		t.Error("JSONL file should not start with '['")
	}
	// 不应以 ] 结尾
	if strings.HasSuffix(content, "]") {
		t.Error("JSONL file should not end with ']'")
	}
	// 每行合法 JSON
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !json.Valid([]byte(line)) {
			t.Errorf("line %d invalid JSON: %s", i+1, line[:min(50, len(line))])
		}
	}
}
