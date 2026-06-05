package logger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"news_proxy/models"
)

// Writer 每日 JSON 文件写入器，线程安全
type Writer struct {
	mu         sync.Mutex
	dataDir    string
	filePrefix string
	counter    map[string]int // key: date string "2006-01-02", value: current max ID
}

// NewWriter 创建新的写入器
func NewWriter(dataDir, filePrefix string) *Writer {
	return &Writer{
		dataDir:    dataDir,
		filePrefix: filePrefix,
		counter:    make(map[string]int),
	}
}

// Save 保存一条记录到当日的 JSON 文件，返回分配后的记录（含 ID）
func (w *Writer) Save(record *models.SummarizeRecord) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := time.Now()
	dateStr := now.Format("2006-01-02")

	// 确保数据目录存在
	if err := os.MkdirAll(w.dataDir, 0755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	// 读取已有记录
	records, err := w.readDayFile(dateStr)
	if err != nil {
		return fmt.Errorf("read day file: %w", err)
	}

	// 分配 ID（当日自增）
	maxID := w.counter[dateStr]
	for _, r := range records {
		if r.ID > maxID {
			maxID = r.ID
		}
	}
	record.ID = maxID + 1
	record.CreatedAt = now
	w.counter[dateStr] = record.ID

	// 追加记录
	records = append(records, *record)

	// 写回文件
	return w.writeDayFile(dateStr, records)
}

// readDayFile 读取某日的 JSON 文件，返回记录数组
func (w *Writer) readDayFile(dateStr string) ([]models.SummarizeRecord, error) {
	filePath := w.dayFilePath(dateStr)

	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return []models.SummarizeRecord{}, nil
		}
		return nil, err
	}

	// 空文件处理
	if len(data) == 0 {
		return []models.SummarizeRecord{}, nil
	}

	var records []models.SummarizeRecord
	if err := json.Unmarshal(data, &records); err != nil {
		// 如果解析失败，返回空数组（避免数据丢失，旧文件保留）
		return nil, fmt.Errorf("unmarshal records from %s: %w", filePath, err)
	}

	return records, nil
}

// writeDayFile 将记录数组写回文件
func (w *Writer) writeDayFile(dateStr string, records []models.SummarizeRecord) error {
	filePath := w.dayFilePath(dateStr)

	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal records: %w", err)
	}

	if err := os.WriteFile(filePath, data, 0644); err != nil {
		return fmt.Errorf("write file %s: %w", filePath, err)
	}

	return nil
}

// dayFilePath 生成当日的文件路径
func (w *Writer) dayFilePath(dateStr string) string {
	filename := w.filePrefix + dateStr + ".json"
	return filepath.Join(w.dataDir, filename)
}

// GetRecords 获取指定日期的所有记录
func (w *Writer) GetRecords(dateStr string) ([]models.SummarizeRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.readDayFile(dateStr)
}
