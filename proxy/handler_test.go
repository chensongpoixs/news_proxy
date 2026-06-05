package proxy

import (
	"strings"
	"testing"

	"news_proxy/models"
)

func TestParseResponse_WithThinkingAndOutput(t *testing.T) {
	resp := &models.ChatCompletionResponse{
		Choices: []models.ChatCompletionChoice{
			{
				Index: 0,
				Message: models.ChatMessage{
					Role:    "assistant",
					Content: "### 思考过程\n从标题和正文中提取三个层次的信息：\n1. 事实层：GPT-5 发布\n2. 竞争层：闭源能力跃升\n### 输出\n1）核心事实与产业背景\nGPT-5 正式发布...",
				},
			},
		},
	}

	thinking, output := parseResponse(resp)

	if thinking == "" {
		t.Error("thinking should not be empty when marker is present")
	}
	if output == "" {
		t.Error("output should not be empty")
	}
	if len(output) > 0 && output[0] != '1' {
		t.Errorf("output should start with 1）, got: %s", output[:20])
	}

	t.Logf("thinking: %s", thinking[:min(50, len(thinking))])
	t.Logf("output: %s", output[:min(100, len(output))])
}

func TestParseResponse_NoMarkers(t *testing.T) {
	resp := &models.ChatCompletionResponse{
		Choices: []models.ChatCompletionChoice{
			{
				Index: 0,
				Message: models.ChatMessage{
					Role:    "assistant",
					Content: "这是直接的输出内容，没有任何标记分隔。",
				},
			},
		},
	}

	thinking, output := parseResponse(resp)

	if thinking != "" {
		t.Errorf("thinking should be empty when no marker, got: %s", thinking)
	}
	if output == "" {
		t.Error("output should not be empty")
	}
	t.Logf("output (no markers): %s", output)
}

func TestParseResponse_EmptyChoices(t *testing.T) {
	resp := &models.ChatCompletionResponse{
		Choices: []models.ChatCompletionChoice{},
	}

	thinking, output := parseResponse(resp)

	if thinking != "" || output != "" {
		t.Error("both thinking and output should be empty for empty choices")
	}
}

func TestParseResponse_OnlyThinkingMarker(t *testing.T) {
	resp := &models.ChatCompletionResponse{
		Choices: []models.ChatCompletionChoice{
			{
				Index: 0,
				Message: models.ChatMessage{
					Role: "assistant",
					Content: `### 分析
这是分析内容，但没有明确的输出标记。
最终结果在这里。`,
				},
			},
		},
	}

	thinking, output := parseResponse(resp)
	// "### 分析" 在 thinkingMarkers 列表中，但没有匹配的 outputMarker
	// 根据当前逻辑，只有 thinking marker 时，全部作为 output
	t.Logf("thinking: %q", thinking)
	t.Logf("output: %q", output)
}

func TestParseResponse_ChineseBracketMarkers(t *testing.T) {
	resp := &models.ChatCompletionResponse{
		Choices: []models.ChatCompletionChoice{
			{
				Index: 0,
				Message: models.ChatMessage{
					Role: "assistant",
					Content: `【思考】
需要分析三个维度的问题。
【输出】
分析结果如下：...`,
				},
			},
		},
	}

	thinking, output := parseResponse(resp)

	if thinking == "" {
		t.Error("thinking should not be empty for 【思考】 marker")
	}
	if output == "" {
		t.Error("output should not be empty for 【输出】 marker")
	}
	t.Logf("thinking: %q", thinking)
	t.Logf("output: %q", output)
}

func TestParseResponse_OutputMarkerAtPositionZero(t *testing.T) {
	resp := &models.ChatCompletionResponse{
		Choices: []models.ChatCompletionChoice{
			{
				Index: 0,
				Message: models.ChatMessage{
					Role:    "assistant",
					Content: "### 输出\n直接输出内容，没有思考过程。",
				},
			},
		},
	}

	thinking, output := parseResponse(resp)

	if thinking != "" {
		t.Errorf("thinking should be empty when only output marker, got: %q", thinking)
	}
	// 输出标记 "### 输出" 应被剥离
	if output == "" {
		t.Error("output should not be empty")
	}
	if strings.Contains(output, "### 输出") {
		t.Errorf("output should not contain the marker, got: %q", output)
	}
	t.Logf("output: %q", output)
}

func TestParseResponse_XMLMarkers(t *testing.T) {
	resp := &models.ChatCompletionResponse{
		Choices: []models.ChatCompletionChoice{
			{
				Index: 0,
				Message: models.ChatMessage{
					Role: "assistant",
					Content: `<thinking>
需要从多个角度分析。
</thinking>
<output>
这是最终结果。`,
				},
			},
		},
	}

	thinking, output := parseResponse(resp)

	if thinking == "" {
		t.Error("thinking should not be empty for <thinking> marker")
	}
	if output == "" {
		t.Error("output should not be empty for <output> marker")
	}
	t.Logf("thinking: %q", thinking)
	t.Logf("output: %q", output)
}

func TestParseResponse_ReasoningContent(t *testing.T) {
	// 模拟 llama.cpp/Gemma 返回 reasoning_content 字段
	resp := &models.ChatCompletionResponse{
		Choices: []models.ChatCompletionChoice{
			{
				Index: 0,
				Message: models.ChatMessage{
					Role:             "assistant",
					Content:          "这是给用户的最终输出内容。",
					ReasoningContent: "首先分析用户意图，然后从三个维度展开思考：1）语义分析 2）功能分析 3）影响评估。",
				},
			},
		},
	}

	thinking, output := parseResponse(resp)

	if thinking == "" {
		t.Error("thinking should use reasoning_content when available")
	}
	if output == "" {
		t.Error("output should use content when reasoning_content present")
	}
	if thinking == output {
		t.Error("thinking and output should be different when reasoning_content exists")
	}

	t.Logf("thinking: %q", thinking)
	t.Logf("output: %q", output)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
