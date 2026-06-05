package logger

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"news_proxy/models"
)

func TestWriter_SaveAndRead(t *testing.T) {
	// 使用临时目录
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "test_")

	record := &models.SummarizeRecord{
		Type:        "文章摘要",
		System:      "你是测试助手",
		Instruction: "请分析以下内容",
		Input:       "测试输入文本",
		Thinking:    "这是思考过程",
		Output:      "这是输出结果",
	}

	// 保存记录
	if err := w.Save(record); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// 验证 ID 已分配
	if record.ID != 1 {
		t.Errorf("expected ID=1, got %d", record.ID)
	}

	// 验证文件已创建
	files, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatalf("read tmp dir failed: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(files))
	}
	t.Logf("created file: %s", files[0].Name())

	// 读取验证
	records, err := w.GetRecords(record.CreatedAt.Format("2006-01-02"))
	if err != nil {
		t.Fatalf("GetRecords failed: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}

	r := records[0]
	if r.ID != 1 {
		t.Errorf("expected ID=1, got %d", r.ID)
	}
	if r.Type != "文章摘要" {
		t.Errorf("expected type=文章摘要, got %s", r.Type)
	}
	if r.Output != "这是输出结果" {
		t.Errorf("expected output=这是输出结果, got %s", r.Output)
	}
}

func TestWriter_MultipleRecords(t *testing.T) {
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "")

	for i := 0; i < 5; i++ {
		record := &models.SummarizeRecord{
			Type:   "测试",
			Input:  "输入",
			Output: "输出",
		}
		if err := w.Save(record); err != nil {
			t.Fatalf("Save %d failed: %v", i, err)
		}
		if record.ID != i+1 {
			t.Errorf("expected ID=%d, got %d", i+1, record.ID)
		}
	}

	// 验证文件内容
	files, _ := os.ReadDir(tmpDir)
	if len(files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(files))
	}

	filePath := filepath.Join(tmpDir, files[0].Name())
	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read file failed: %v", err)
	}

	var records []models.SummarizeRecord
	if err := json.Unmarshal(data, &records); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if len(records) != 5 {
		t.Errorf("expected 5 records in file, got %d", len(records))
	}
}

func TestWriter_ConcurrentSave(t *testing.T) {
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "")

	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(idx int) {
			record := &models.SummarizeRecord{
				Type:   "并发测试",
				Input:  "输入",
				Output: "输出",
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

	// 验证文件
	files, _ := os.ReadDir(tmpDir)
	if len(files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(files))
	}

	filePath := filepath.Join(tmpDir, files[0].Name())
	data, _ := os.ReadFile(filePath)
	var records []models.SummarizeRecord
	json.Unmarshal(data, &records)

	if len(records) != 10 {
		t.Errorf("expected 10 records, got %d", len(records))
	}

	// 验证 ID 唯一性
	ids := make(map[int]bool)
	for _, r := range records {
		if ids[r.ID] {
			t.Errorf("duplicate ID: %d", r.ID)
		}
		ids[r.ID] = true
	}
}

func TestWriter_GetRecordsNonExistent(t *testing.T) {
	tmpDir := t.TempDir()
	w := NewWriter(tmpDir, "")

	records, err := w.GetRecords("2099-01-01")
	if err != nil {
		t.Fatalf("GetRecords should not error for non-existent date: %v", err)
	}
	if len(records) != 0 {
		t.Errorf("expected 0 records for non-existent date, got %d", len(records))
	}
}
