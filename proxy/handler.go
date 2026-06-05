package proxy

import (
	"bytes"
	"context"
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
	"news_proxy/uploader"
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

// ============================================================================
// 日志中间件
// ============================================================================

// LoggingMiddleware 记录所有进入的 HTTP 请求
func LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		log.Printf(strings.Repeat("━", 80))
		log.Printf("📥 [请求] %s %s | 客户端: %s", r.Method, r.URL.String(), r.RemoteAddr)
		log.Printf("   User-Agent: %s", r.Header.Get("User-Agent"))

		// 拷贝请求体用于日志（不消耗原始 Body）
		var bodyBytes []byte
		if r.Body != nil {
			bodyBytes, _ = io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
		}

		if len(bodyBytes) > 0 {
			bodyPreview := string(bodyBytes)
			if len(bodyPreview) > 2000 {
				bodyPreview = bodyPreview[:2000] + "...(截断)"
			}
			log.Printf("   Body: %s", bodyPreview)
		}

		// 包装 ResponseWriter 以捕获状态码
		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(wrapped, r)

		elapsed := time.Since(start)
		log.Printf("📤 [响应] %s %s → HTTP %d | 耗时: %v", r.Method, r.URL.String(), wrapped.statusCode, elapsed)
		log.Printf(strings.Repeat("━", 80))
	})
}

// responseWriter 包装 http.ResponseWriter 以捕获状态码
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// ============================================================================
// 业务处理
// ============================================================================

// HandleSummarize 处理 /api/v1/summarize 请求
func (h *Handler) HandleSummarize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, models.APIResponse{
			Code:    -1,
			Message: "only POST method is allowed",
		})
		return
	}

	// ── 1. 读取客户端请求体 ──
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, models.APIResponse{
			Code:    -1,
			Message: "read request body failed: " + err.Error(),
		})
		return
	}
	defer r.Body.Close()

	var req models.SummarizeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, models.APIResponse{
			Code:    -1,
			Message: "parse request body failed: " + err.Error(),
		})
		return
	}

	log.Println("┌─────────────────────────────────────────────────────────────────────────────┐")
	log.Println("│ 📨 [客户端请求]                                                              │")
	log.Println("├─────────────────────────────────────────────────────────────────────────────┤")
	log.Printf("│ type:        %s\n", req.Type)
	log.Printf("│ system:      %s\n", truncate(req.System, 120))
	log.Printf("│ instruction: %s\n", truncate(req.Instruction, 120))
	log.Printf("│ input:       %s\n", truncate(req.Input, 200))
	log.Println("└─────────────────────────────────────────────────────────────────────────────┘")

	// 参数校验
	if strings.TrimSpace(req.Input) == "" {
		writeJSON(w, http.StatusBadRequest, models.APIResponse{
			Code:    -1,
			Message: "input field is required",
		})
		return
	}

	// ── 2. 构建 llama.cpp 请求 ──
	llamaReq := h.buildLlamaRequest(&req)

	llamaReqJSON, _ := json.MarshalIndent(llamaReq, "", "  ")
	llamaReqPreview := string(llamaReqJSON)
	log.Println("┌─────────────────────────────────────────────────────────────────────────────┐")
	log.Println("│ 🚀 [转发 → llama.cpp]                                                        │")
	log.Println("├─────────────────────────────────────────────────────────────────────────────┤")
	log.Printf("│ 目标: %s%s\n", h.cfg.LlamaCPP.BaseURL, h.cfg.LlamaCPP.ChatEndpoint)
	log.Printf("│ 请求体:\n%s\n", indentLines(llamaReqPreview, "│   "))
	log.Println("└─────────────────────────────────────────────────────────────────────────────┘")

	// ── 3. 转发至 llama.cpp ──
	llamaResp, rawBody, err := h.forwardToLlama(llamaReq)
	if err != nil {
		log.Printf("❌ [llama.cpp 错误] %v\n", err)
		writeJSON(w, http.StatusInternalServerError, models.APIResponse{
			Code:    -1,
			Message: "forward to llama.cpp failed: " + err.Error(),
		})
		return
	}

	log.Println("┌─────────────────────────────────────────────────────────────────────────────┐")
	log.Println("│ 📩 [llama.cpp 响应]                                                          │")
	log.Println("├─────────────────────────────────────────────────────────────────────────────┤")
	log.Printf("│ 原始响应:\n%s\n", indentLines(rawBody, "│   "))
	if llamaResp.Usage != nil {
		log.Printf("│ Token 用量: prompt=%d completion=%d total=%d\n",
			llamaResp.Usage.PromptTokens,
			llamaResp.Usage.CompletionTokens,
			llamaResp.Usage.TotalTokens)
	}
	log.Println("└─────────────────────────────────────────────────────────────────────────────┘")

	// ── 4. 解析响应 ──
	thinking, output := parseResponse(llamaResp)

	log.Println("┌─────────────────────────────────────────────────────────────────────────────┐")
	log.Println("│ 🔍 [解析结果]                                                                │")
	log.Println("├─────────────────────────────────────────────────────────────────────────────┤")
	log.Printf("│ thinking (%d chars):\n%s\n", len(thinking), indentLines(truncate(thinking, 500), "│   "))
	log.Printf("│ output   (%d chars):\n%s\n", len(output), indentLines(truncate(output, 500), "│   "))
	log.Println("└─────────────────────────────────────────────────────────────────────────────┘")

	// ── 5. 组装完整记录 ──
	problem := req.Input
	record := &models.SummarizeRecord{
		Category:   req.Type,
		Problem:    problem,
		System:     req.System,
		Thinking:   thinking,
		Solution:   output,
		Difficulty: detectDifficulty(problem),
	}

	// ── 6. 保存到每日文件 ──
	if err := h.writer.Save(record); err != nil {
		log.Printf("[ERROR] save record failed: %v", err)
	}
	log.Printf("💾 [已保存] ID=%d category=%s → %s/%s.jsonl\n", record.ID, record.Category, h.cfg.Storage.DataDir, record.Timestamp.Format("2006-01-02"))

	// ── 7. 返回响应 ──
	respData, _ := json.MarshalIndent(models.APIResponse{
		Code:    0,
		Message: "ok",
		Data:    record,
	}, "", "  ")
	log.Println("┌─────────────────────────────────────────────────────────────────────────────┐")
	log.Println("│ 📮 [返回客户端]                                                              │")
	log.Println("├─────────────────────────────────────────────────────────────────────────────┤")
	log.Printf("%s\n", indentLines(string(respData), "│   "))
	log.Println("└─────────────────────────────────────────────────────────────────────────────┘")

	writeJSON(w, http.StatusOK, models.APIResponse{
		Code:    0,
		Message: "ok",
		Data:    record,
	})
}

// HandleChatCompletions 透明代理：POST /v1/chat/completions
// 透传 ChatCompletionRequest → llama.cpp → ChatCompletionResponse，
// 同时从 raw messages 中提取信息存入每日 JSON 文件。
func (h *Handler) HandleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"only POST method allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, `{"error":"read body failed"}`, http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	// 从 raw body 中提取 system / user 消息用于存储
	sysPrompt, userPrompt := extractMessages(body)
	recordType := detectRecordType(userPrompt)

	log.Println("┌─────────────────────────────────────────────────────────────────────────────┐")
	log.Println("│ 🔄 [透明代理] POST /v1/chat/completions                                      │")
	log.Println("├─────────────────────────────────────────────────────────────────────────────┤")
	log.Printf("│ type: %s\n", recordType)
	log.Printf("│ system: %s\n", truncate(sysPrompt, 120))
	log.Printf("│ user:   %s\n", truncate(userPrompt, 200))
	log.Printf("│ 请求体:\n%s\n", indentLines(truncate(string(body), 2000), "│   "))
	log.Println("└─────────────────────────────────────────────────────────────────────────────┘")

	url := h.cfg.LlamaCPP.BaseURL + h.cfg.LlamaCPP.ChatEndpoint
	start := time.Now()

	httpReq, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		log.Printf("❌ [透明代理] 创建请求失败: %v\n", err)
		http.Error(w, `{"error":"create proxy request failed"}`, http.StatusInternalServerError)
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := h.client.Do(httpReq)
	if err != nil {
		log.Printf("❌ [透明代理] 转发失败: %v\n", err)
		http.Error(w, `{"error":"llama.cpp unreachable"}`, http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("❌ [透明代理] 读取响应失败: %v\n", err)
		http.Error(w, `{"error":"read llama.cpp response failed"}`, http.StatusBadGateway)
		return
	}

	elapsed := time.Since(start)
	log.Printf("⏱  [透明代理] llama.cpp HTTP %d | %d bytes | 耗时: %v\n", resp.StatusCode, len(respBody), elapsed)

	// 解析响应，提取 thinking 和 output
	var thinking, output string
	if resp.StatusCode == http.StatusOK {
		var chatResp models.ChatCompletionResponse
		if err := json.Unmarshal(respBody, &chatResp); err == nil {
			thinking, output = parseResponse(&chatResp)
		}
	}

	log.Println("┌─────────────────────────────────────────────────────────────────────────────┐")
	log.Println("│ 📩 [llama.cpp → 客户端]                                                      │")
	log.Println("├─────────────────────────────────────────────────────────────────────────────┤")
	log.Printf("│ HTTP %d | %d bytes\n", resp.StatusCode, len(respBody))
	log.Printf("│ thinking (%d chars): %s\n", len(thinking), truncate(thinking, 200))
	log.Printf("│ output   (%d chars): %s\n", len(output), truncate(output, 300))
	log.Printf("│ 原始响应:\n%s\n", indentLines(truncate(string(respBody), 2000), "│   "))
	log.Println("└─────────────────────────────────────────────────────────────────────────────┘")

	// 保存记录
	if recordType != "" || sysPrompt != "" || userPrompt != "" {
		record := &models.SummarizeRecord{
			Category:   recordType,
			Problem:    userPrompt,
				System:     sysPrompt,
				Thinking:   thinking,
			Solution:   output,
			Difficulty: detectDifficulty(userPrompt),
		}
		if err := h.writer.Save(record); err != nil {
			log.Printf("[ERROR] 透明代理保存失败: %v", err)
		} else {
			log.Printf("💾 [已保存] ID=%d category=%s → %s/%s.jsonl\n", record.ID, record.Category, h.cfg.Storage.DataDir, record.Timestamp.Format("2006-01-02"))
		}
	}

	// 透传响应头与响应体
	for key, values := range resp.Header {
		for _, v := range values {
			w.Header().Add(key, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	w.Write(respBody)
}

// extractMessages 从原始 ChatCompletionRequest JSON 中提取 system 和 user 消息
func extractMessages(rawJSON []byte) (system, user string) {
	var req models.ChatCompletionRequest
	if err := json.Unmarshal(rawJSON, &req); err != nil {
		return "", ""
	}
	var userParts []string
	for _, msg := range req.Messages {
		switch msg.Role {
		case "system":
			system = msg.Content
		case "user":
			userParts = append(userParts, msg.Content)
		}
	}
	user = strings.Join(userParts, "\n---\n")
	return system, user
}

// detectRecordType 从 user prompt 内容推断记录类型标签
func detectRecordType(userPrompt string) string {
	lower := strings.ToLower(userPrompt)
	switch {
	case strings.Contains(lower, "兴趣") || strings.Contains(lower, "筛选") || strings.Contains(lower, "打分"):
		return "兴趣过滤"
	case strings.Contains(lower, "摘要") || strings.Contains(lower, "总结") || strings.Contains(lower, "概述"):
		return "文章摘要"
	case strings.Contains(lower, "翻译") || strings.Contains(lower, "translate"):
		return "翻译"
	case strings.Contains(lower, "分析") || strings.Contains(lower, "情报"):
		return "分析研判"
	default:
		return "对话"
	}
}

// detectDifficulty 根据问题文本长度和复杂度推断难度
func detectDifficulty(problem string) string {
	chars := len([]rune(problem))
	switch {
	case chars > 2000:
		return "hard"
	case chars > 500:
		return "medium"
	default:
		return "easy"
	}
}

// ============================================================================
// 内部方法
// ============================================================================

// buildLlamaRequest 构建发送到 llama.cpp 的请求
func (h *Handler) buildLlamaRequest(req *models.SummarizeRequest) *models.ChatCompletionRequest {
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

// forwardToLlama 转发请求至 llama.cpp，返回解析后的响应 + 原始响应体字符串
func (h *Handler) forwardToLlama(req *models.ChatCompletionRequest) (*models.ChatCompletionResponse, string, error) {
	reqBody, err := json.Marshal(req)
	if err != nil {
		return nil, "", fmt.Errorf("marshal request: %w", err)
	}

	url := h.cfg.LlamaCPP.BaseURL + h.cfg.LlamaCPP.ChatEndpoint

	httpReq, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, "", fmt.Errorf("create http request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	start := time.Now()
	resp, err := h.client.Do(httpReq)
	if err != nil {
		return nil, "", fmt.Errorf("send request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read response: %w", err)
	}

	log.Printf("⏱ llama.cpp 响应耗时: %v, HTTP %d, body 大小: %d bytes\n", time.Since(start), resp.StatusCode, len(respBody))

	if resp.StatusCode != http.StatusOK {
		return nil, string(respBody), fmt.Errorf("llama.cpp returned status %d: %s", resp.StatusCode, string(respBody))
	}

	var chatResp models.ChatCompletionResponse
	if err := json.Unmarshal(respBody, &chatResp); err != nil {
		return nil, string(respBody), fmt.Errorf("unmarshal response: %w", err)
	}

	return &chatResp, string(respBody), nil
}

// parseResponse 从 llama.cpp 响应中提取 thinking 和 output。
// 优先级：1) reasoning_content（llama.cpp/Gemma 原生思考链）
//
//	2) content 中的文本标记（### 思考/### 输出 等）
//	3) 全部作为 output
func parseResponse(resp *models.ChatCompletionResponse) (thinking, output string) {
	if len(resp.Choices) == 0 {
		return "", ""
	}

	msg := resp.Choices[0].Message

	// ── 优先级 1: reasoning_content 即思考链 ──
	if strings.TrimSpace(msg.ReasoningContent) != "" {
		thinking = strings.TrimSpace(msg.ReasoningContent)
		output = strings.TrimSpace(msg.Content)
		return thinking, output
	}

	// ── 优先级 2: content 中的文本标记 ──
	fullText := msg.Content

	thinkingMarkers := []string{
		"### 思考过程", "### 思考", "### 分析过程", "### 推理", "### 分析",
		"【思考过程】", "【思考】", "<thinking>", "[THINKING]",
	}

	outputMarkers := []string{
		"### 输出", "### 正文", "### 结果", "### 回答",
		"【输出】", "【正文】", "<output>", "[OUTPUT]",
	}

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
		thinking = strings.TrimSpace(fullText[thinkingEnd:outputStart])
		output = strings.TrimSpace(fullText[outputStart+outputMarkerLen:])
	} else if thinkingEnd >= 0 {
		thinking = strings.TrimSpace(fullText[thinkingEnd:])
		output = thinking
	} else if outputStart >= 0 {
		output = strings.TrimSpace(fullText[outputStart+outputMarkerLen:])
		thinking = ""
	} else {
		// ── 优先级 3: 全部作为 output ──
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
	for _, tag := range []string{"</thinking>", "</output>", "[/THINKING]", "[/OUTPUT]"} {
		s = strings.TrimSuffix(s, tag)
		s = strings.TrimSpace(s)
	}
	for _, tag := range []string{"<output>", "[OUTPUT]"} {
		s = strings.TrimPrefix(s, tag)
		s = strings.TrimSpace(s)
	}
	return s
}

// HandleHealth 健康检查
func (h *Handler) HandleHealth(w http.ResponseWriter, r *http.Request) {
	resp := models.HealthResponse{Status: "ok", Version: "1.0.0"}
	respJSON, _ := json.Marshal(resp)
	log.Printf("💚 [健康检查] %s\n", string(respJSON))
	writeJSON(w, http.StatusOK, resp)
}

// HandleGetRecords 查询某天的历史记录
var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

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

	log.Printf("📋 [查询记录] date=%s → %d 条记录\n", dateStr, len(records))

	writeJSON(w, http.StatusOK, models.RecordsResponse{
		Code:    0,
		Message: "ok",
		Data:    records,
	})
}

// HandleUpload 手动触发上传到 ModelScope
func MakeHandleUpload(up *uploader.Uploader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, models.APIResponse{
				Code:    -1,
				Message: "only POST method is allowed",
			})
			return
		}

		log.Println("┌─────────────────────────────────────────────────────────────────────────────┐")
		log.Println("│ 📤 [手动上传] 触发 ModelScope 数据集上传                                       │")
		log.Println("└─────────────────────────────────────────────────────────────────────────────┘")

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()

		files, err := up.Upload(ctx)
		if err != nil {
			log.Printf("[ERROR] 手动上传失败: %v", err)
			writeJSON(w, http.StatusInternalServerError, models.APIResponse{
				Code:    -1,
				Message: "upload failed: " + err.Error(),
			})
			return
		}

		log.Printf("[INFO] 手动上传完成，%d 个文件: %v", len(files), files)
		writeJSON(w, http.StatusOK, models.APIResponse{
			Code:    0,
			Message: fmt.Sprintf("upload completed, %d files uploaded", len(files)),
		})
	}
}

// ============================================================================
// 工具函数
// ============================================================================

// writeJSON 写入 JSON 响应
func writeJSON(w http.ResponseWriter, statusCode int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(data)
}

// truncate 截断字符串到指定长度
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// indentLines 给多行文本的每行添加缩进前缀
func indentLines(s string, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}
