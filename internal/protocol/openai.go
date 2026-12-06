// Package protocol 负责对外 OpenAI 兼容协议的数据结构、错误与 SSE 编码。
// 该包不依赖任何具体 Provider。
package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// ErrorResponse 是 OpenAI 兼容错误信封。
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody 描述一次错误。
type ErrorBody struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param,omitempty"`
	Code    *string `json:"code,omitempty"`
}

// WriteError 写出统一错误响应。
func WriteError(w http.ResponseWriter, status int, typ, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrorResponse{Error: ErrorBody{
		Message: message,
		Type:    typ,
	}})
}

// ChatMessage 是对外聊天消息。Content 既可以是字符串，也可以是多模态数组。
type ChatMessage struct {
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content"`
	Name             string          `json:"name,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	ReasoningContent string          `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall      `json:"tool_calls,omitempty"`
}

// ToolCall 是 OpenAI 兼容的工具调用及其流式分片。
type ToolCall struct {
	Index    *int             `json:"index,omitempty"`
	ID       string           `json:"id,omitempty"`
	Type     string           `json:"type,omitempty"`
	Function ToolCallFunction `json:"function"`
}

// ToolCallFunction 描述工具调用的函数名和 JSON 参数。
type ToolCallFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// ChatRequest 是 OpenAI Chat Completions 请求的最小兼容结构。
type ChatRequest struct {
	Model             string          `json:"model"`
	Messages          []ChatMessage   `json:"messages"`
	Stream            bool            `json:"stream"`
	Temperature       *float64        `json:"temperature,omitempty"`
	MaxTokens         *int            `json:"max_tokens,omitempty"`
	Tools             json.RawMessage `json:"tools,omitempty"`
	ToolChoice        json.RawMessage `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls,omitempty"`
}

// TextContent 返回消息的文本内容；多模态数组会拼接其中的 text 部分。
func (m ChatMessage) TextContent() string {
	if len(m.Content) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(m.Content, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(m.Content, &parts); err == nil {
		var b strings.Builder
		for _, p := range parts {
			if p.Type == "text" || p.Text != "" {
				b.WriteString(p.Text)
			}
		}
		return b.String()
	}
	return ""
}

// ChatResponse 是非流式 Chat Completions 响应。
type ChatResponse struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Created int64        `json:"created"`
	Model   string       `json:"model"`
	Choices []ChatChoice `json:"choices"`
	Usage   *Usage       `json:"usage,omitempty"`
}

// ChatChoice 是一个非流式选择项。
type ChatChoice struct {
	Index        int         `json:"index"`
	Message      ChatMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

// StreamChunk 是流式 Chat Completions 响应块。
type StreamChunk struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Created int64          `json:"created"`
	Model   string         `json:"model"`
	Choices []StreamChoice `json:"choices"`
	// Usage 携带流末尾的 token 用量（上游 include_usage 帧）；非流末帧为 nil。
	Usage *Usage `json:"usage,omitempty"`
}

// StreamChoice 是一个流式选择项。
type StreamChoice struct {
	Index        int         `json:"index"`
	Delta        ChatMessage `json:"delta"`
	FinishReason *string     `json:"finish_reason"`
}

// Usage 描述 token 用量。
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ModelList 是 /v1/models 响应。
type ModelList struct {
	Object string       `json:"object"`
	Data   []ModelEntry `json:"data"`
}

// ModelEntry 是一个模型描述。
type ModelEntry struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

// WriteChatResponse 写出非流式响应。
func WriteChatResponse(w http.ResponseWriter, resp *ChatResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(resp)
}

// WriteStreamChunk 写出一个 SSE data 块。
func WriteStreamChunk(w http.ResponseWriter, flusher http.Flusher, chunk *StreamChunk) error {
	b, err := json.Marshal(chunk)
	if err != nil {
		return fmt.Errorf("序列化流式块失败: %w", err)
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
		return fmt.Errorf("写流式块失败: %w", err)
	}
	if flusher != nil {
		flusher.Flush()
	}
	return nil
}

// WriteStreamDone 写出 SSE 结束标记。
func WriteStreamDone(w http.ResponseWriter, flusher http.Flusher) {
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

// NewSSEScanner 创建一个按行读取 SSE 的扫描器。
func NewSSEScanner(r interface{ Read([]byte) (int, error) }) *bufio.Scanner {
	return bufio.NewScanner(r)
}
