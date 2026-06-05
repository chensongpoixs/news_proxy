package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"news_proxy/config"
	"news_proxy/logger"
	"news_proxy/models"
)

// Handler HTTP 代理处理器
type Handler struct {
	cfg    *config.Config
	writer *logger.Writer
	client *http.Client
}

// NewHandler 创建代理处理器
func NewHandler(cfg *config.Config, writer *logger.Writer) *Handler {
	return &Handler{
		cfg:    cfg,
		writer: writer,
		client: &http.Client{
			Timeout: time.Duration(cfg.LlamaCPP.Timeout) * time.Second,
		},
	}
}

// HandleSummarize 处理 /api/v1/summarize 请求
func (h *Handler) HandleSummarize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, models.APIResponse{
			Code:    -1,
			Message: "only POST method is allowed",
		})
		return
	}

	// 解析客户端请求
	var req models.SummarizeRequest
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, models.APIResponse{
			Code:    -1,
			Message: "read request body failed: " + err.Error(),
		})
		return
	}
	defer r.Body.Close()

	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, models.APIResponse{
			Code:    -1,
			Message: "parse request body failed: " + err.Error(),
		})
		return
	}

	// 参数校验
	if strings.TrimSpace(req.Input) == "" {
		writeJSON(w, http.StatusBadRequest, models.APIResponse{
			Code:    -1,
			Message: "input field is required",
		})
		return
	}

	// 构建 llama.cpp 请求
	llamaReq := h.buildLlamaRequest(&req)

	// 转发至 llama.cpp
	llamaResp, err := h.forwardToLlama(llamaReq)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, models.APIResponse{
			Code:    -1,
			Message: "forward to llama.cpp failed: " + err.Error(),
		})
		return
	}

	// 解析响应，提取 thinking 和 output
	thinking, output := parseResponse(llamaResp)

	// 组装完整记录
	record := &models.SummarizeRecord{
		Type:        req.Type,
		System:      req.System,
		Instruction: req.Instruction,
		Input:       req.Input,
		Thinking:    thinking,
		Output:      output,
	}

	// 保存到每日文件
	if err := h.writer.Save(record); err != nil {
		// 记录日志但不阻塞响应
		log.Printf("[ERROR] save record failed: %v", err)
	}

	// 返回成功响应
	writeJSON(w, http.StatusOK, models.APIResponse{
		Code:    0,
		Message: "ok",
		Data:    record,
	})
}

// buildLlamaRequest 构建发送到 llama.cpp 的请求
func (h *Handler) buildLlamaRequest(req *models.SummarizeRequest) *models.ChatCompletionRequest {
	// 组装用户消息：instruction + "\n\n" + input
	userContent := req.Instruction
	if req.Input != "" {
		if userContent != "" {
			userContent += "\n\n"
		}
		userContent += req.Input
	}

	messages := []models.ChatMessage{}
	if req.System != "" {
		messages = append(messages, models.ChatMessage{
			Role:    "system",
			Content: req.System,
		})
	}
	messages = append(messages, models.ChatMessage{
		Role:    "user",
		Content: userContent,
	})

	return &models.ChatCompletionRequest{
		Model:       h.cfg.LlamaCPP.Model,
		Messages:    messages,
		Temperature: h.cfg.LlamaCPP.Temperature,
		MaxTokens:   h.cfg.LlamaCPP.MaxTokens,
	}
}

// forwardToLlama 转发请求至 llama.cpp 并返回响应
func (h *Handler) forwardToLlama(req *models.ChatCompletionRequest) (*models.ChatCompletionResponse, error) {
	reqBody, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	url := h.cfg.LlamaCPP.BaseURL + h.cfg.LlamaCPP.ChatEndpoint

	httpReq, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("create http request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := h.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("send request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("llama.cpp returned status %d: %s", resp.StatusCode, string(respBody))
	}

	var chatResp models.ChatCompletionResponse
	if err := json.Unmarshal(respBody, &chatResp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	return &chatResp, nil
}

// parseResponse 从 llama.cpp 响应中提取 thinking 和 output
// 尝试识别常见的思考/输出分隔模式：
//   1. "### 思考" / "### 输出" 型标题
//   2. "### 思考过程" / "### 分析" 等变体
//   3. 若无法识别，整个响应作为 output，thinking 留空
func parseResponse(resp *models.ChatCompletionResponse) (thinking, output string) {
	if len(resp.Choices) == 0 {
		return "", ""
	}

	fullText := resp.Choices[0].Message.Content

	// 尝试按常见标题分隔
	thinkingMarkers := []string{
		"### 思考过程",
		"### 思考",
		"### 分析过程",
		"### 推理",
		"### 分析",
		"【思考过程】",
		"【思考】",
		"<thinking>",
		"[THINKING]",
	}

	outputMarkers := []string{
		"### 输出",
		"### 正文",
		"### 结果",
		"### 回答",
		"【输出】",
		"【正文】",
		"<output>",
		"[OUTPUT]",
	}

	// 寻找最佳匹配的分隔点
	thinkingEnd := -1
	outputStart := -1
	outputMarkerLen := 0

	for _, m := range thinkingMarkers {
		idx := strings.Index(fullText, m)
		if idx != -1 {
			thinkingEnd = idx + len(m)
			break
		}
	}

	for _, m := range outputMarkers {
		idx := strings.Index(fullText, m)
		if idx != -1 {
			outputStart = idx
			outputMarkerLen = len(m)
			break
		}
	}

	if thinkingEnd >= 0 && outputStart > thinkingEnd {
		// 有明确的思考和输出分隔
		thinking = strings.TrimSpace(fullText[thinkingEnd:outputStart])
		output = strings.TrimSpace(fullText[outputStart+outputMarkerLen:])
	} else if thinkingEnd >= 0 {
		// 只有思考标记，全部内容视为思考
		thinking = strings.TrimSpace(fullText[thinkingEnd:])
		output = thinking
	} else if outputStart >= 0 {
		// 只有输出标记
		output = strings.TrimSpace(fullText[outputStart+outputMarkerLen:])
		thinking = ""
	} else {
		// 无法识别，全部作为输出
		output = strings.TrimSpace(fullText)
		thinking = ""
	}

	thinking = cleanXMLTags(thinking)
	output = cleanXMLTags(output)
	return thinking, output
}

// cleanXMLTags 去除 thinking/output 中残留的 XML 闭合/开启标签
func cleanXMLTags(s string) string {
	s = strings.TrimSpace(s)
	// 去除末尾的闭合标签 </thinking>, </output> 等
	for _, tag := range []string{"</thinking>", "</output>", "[/THINKING]", "[/OUTPUT]"} {
		s = strings.TrimSuffix(s, tag)
		s = strings.TrimSpace(s)
	}
	// 去除开头的开启标签（output 中可能出现）
	for _, tag := range []string{"<output>", "[OUTPUT]"} {
		s = strings.TrimPrefix(s, tag)
		s = strings.TrimSpace(s)
	}
	return s
}

// HandleHealth 健康检查
func (h *Handler) HandleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, models.HealthResponse{
		Status:  "ok",
		Version: "1.0.0",
	})
}

// datePattern 校验日期格式 YYYY-MM-DD
var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// HandleGetRecords 查询某天的历史记录 GET /api/v1/records?date=2026-06-05
func (h *Handler) HandleGetRecords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, models.APIResponse{
			Code:    -1,
			Message: "only GET method is allowed",
		})
		return
	}

	dateStr := r.URL.Query().Get("date")
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	} else if !datePattern.MatchString(dateStr) {
		writeJSON(w, http.StatusBadRequest, models.APIResponse{
			Code:    -1,
			Message: "invalid date format, expected YYYY-MM-DD",
		})
		return
	}

	records, err := h.writer.GetRecords(dateStr)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, models.APIResponse{
			Code:    -1,
			Message: "get records failed: " + err.Error(),
		})
		return
	}

	if records == nil {
		records = []models.SummarizeRecord{}
	}

	writeJSON(w, http.StatusOK, models.RecordsResponse{
		Code:    0,
		Message: "ok",
		Data:    records,
	})
}

// writeJSON 写入 JSON 响应
func writeJSON(w http.ResponseWriter, statusCode int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(data)
}
