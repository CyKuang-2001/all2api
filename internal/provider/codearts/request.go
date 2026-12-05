package codearts

import (
	"encoding/json"
	"fmt"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// buildUpstreamBody 把对外 ChatRequest 序列化为上游请求体。
// 只序列化 protocol.ChatRequest 已有字段；model 为剥前缀后的实际模型。
func buildUpstreamBody(req *protocol.ChatRequest, actualModel string) ([]byte, error) {
	if req == nil {
		return nil, fmt.Errorf("请求不能为空")
	}
	obj := map[string]any{
		"model":    actualModel,
		"messages": req.Messages,
	}
	if req.Temperature != nil {
		obj["temperature"] = *req.Temperature
	}
	if req.MaxTokens != nil {
		obj["max_tokens"] = *req.MaxTokens
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("序列化上游请求体失败: %w", err)
	}
	return b, nil
}
