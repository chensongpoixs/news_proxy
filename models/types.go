package models

import "time"

// SummarizeRequest 客户端请求体
type SummarizeRequest struct {
	Type        string `json:"type"`
	System      string `json:"system"`
	Instruction string `json:"instruction"`
	Input       string `json:"input"`
}

// ChatMessage OpenAI 兼容的消息格式
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatCompletionRequest llama.cpp /v1/chat/completions 请求体
type ChatCompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens"`
}

// ChatCompletionChoice 返回选项
type ChatCompletionChoice struct {
	Index   int         `json:"index"`
	Message ChatMessage `json:"message"`
}

// ChatCompletionResponse llama.cpp /v1/chat/completions 响应体
type ChatCompletionResponse struct {
	ID      string                  `json:"id"`
	Object  string                  `json:"object"`
	Created int64                   `json:"created"`
	Model   string                  `json:"model"`
	Choices []ChatCompletionChoice  `json:"choices"`
	Usage   *UsageInfo              `json:"usage,omitempty"`
}

// UsageInfo token 用量信息
type UsageInfo struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// SummarizeRecord 完整记录，用于存储和返回
type SummarizeRecord struct {
	ID        int       `json:"id"`
	Type      string    `json:"type"`
	System    string    `json:"system"`
	Instruction string  `json:"instruction"`
	Input     string    `json:"input"`
	Thinking  string    `json:"thinking"`
	Output    string    `json:"output"`
	CreatedAt time.Time `json:"created_at"`
}

// APIResponse 统一 API 响应格式
type APIResponse struct {
	Code    int              `json:"code"`
	Message string           `json:"message"`
	Data    *SummarizeRecord `json:"data,omitempty"`
}

// RecordsResponse 查询记录列表响应
type RecordsResponse struct {
	Code    int                `json:"code"`
	Message string             `json:"message"`
	Data    []SummarizeRecord  `json:"data"`
}

// HealthResponse 健康检查响应
type HealthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}
