package logger

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"news_proxy/models"
)

// Writer 每日 JSONL 文件写入器，线程安全。
//
// JSONL (JSON Lines) 每行一个完整 JSON 对象，以 \n 结尾。
//
// 文件示例 (data/2026-06-05.jsonl)：
//
//	{"id":"1","problem":"...","thinking":"...","solution":"...","difficulty":"medium","category":"文章摘要","timestamp":"2026-06-05T11:00:00.000Z","hash":"a1b2c3..."}
//	{"id":"2","problem":"...","thinking":"...","solution":"...","difficulty":"easy","category":"兴趣过滤","timestamp":"2026-06-05T11:05:00.000Z","hash":"d4e5f6..."}
type Writer struct {
	mu         sync.Mutex
	dataDir    string
	filePrefix string
	counter    map[string]int // key: "2006-01-02", value: 当日当前最大数字 ID
}

// NewWriter 创建写入器
func NewWriter(dataDir, filePrefix string) *Writer {
	return &Writer{
		dataDir:    dataDir,
		filePrefix: filePrefix,
		counter:    make(map[string]int),
	}
}

// Save 以 JSONL 格式追加一条记录到当日文件。
// 自动分配 ID（当日自增数字，存储为字符串），自动填充 Timestamp 和 Hash。
func (w *Writer) Save(record *models.SummarizeRecord) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := time.Now()
	dateStr := now.Format("2006-01-02")

	if err := os.MkdirAll(w.dataDir, 0755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	// 首次写入当天时，从已有文件回读最大数字 ID
	if w.counter[dateStr] == 0 {
		w.counter[dateStr] = w.scanMaxNumericID(dateStr)
	}

	// 分配 ID（自增整数）
	w.counter[dateStr]++
	record.ID = w.counter[dateStr]
	record.Timestamp = now.UTC()

	// 计算问题内容的 SHA256 哈希
	if record.Hash == "" && record.Problem != "" {
		h := sha256.Sum256([]byte(record.Problem))
		record.Hash = fmt.Sprintf("%x", h)
	}

	// 序列化为单行 JSON + \n
	line, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("marshal record: %w", err)
	}
	line = append(line, '\n')

	// 追加写入
	f, err := os.OpenFile(w.dayFilePath(dateStr), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("open file: %w", err)
	}
	defer f.Close()

	if _, err := f.Write(line); err != nil {
		return fmt.Errorf("write line: %w", err)
	}

	return nil
}

// scanMaxNumericID 逐行扫描 JSONL 文件，返回最大数字 ID（无文件返回 0）
func (w *Writer) scanMaxNumericID(dateStr string) int {
	f, err := os.Open(w.dayFilePath(dateStr))
	if err != nil {
		return 0
	}
	defer f.Close()

	maxID := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var r models.SummarizeRecord
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			continue
		}
		if r.ID > maxID {
			maxID = r.ID
		}
	}
	return maxID
}

// readDayFile 逐行读取 JSONL 文件，返回全部记录
func (w *Writer) readDayFile(dateStr string) ([]models.SummarizeRecord, error) {
	f, err := os.Open(w.dayFilePath(dateStr))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var records []models.SummarizeRecord
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var r models.SummarizeRecord
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			continue
		}
		records = append(records, r)
	}
	if err := scanner.Err(); err != nil {
		return records, fmt.Errorf("scan file: %w", err)
	}
	return records, nil
}

// dayFilePath 生成当日 JSONL 文件路径
func (w *Writer) dayFilePath(dateStr string) string {
	filename := w.filePrefix + dateStr + ".jsonl"
	return filepath.Join(w.dataDir, filename)
}

// GetRecords 获取指定日期的全部记录（线程安全）
func (w *Writer) GetRecords(dateStr string) ([]models.SummarizeRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.readDayFile(dateStr)
}
