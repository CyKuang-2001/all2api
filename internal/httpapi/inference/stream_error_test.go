package inference

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/protocol"
	"github.com/CyKuang-2001/all2api/internal/provider"
)

// failingProvider 的 ChatStream 返回含引号/JSON 片段的错误文本（模拟上游 429 原文）。
type failingProvider struct{}

func (f *failingProvider) Name() string     { return "fail" }
func (f *failingProvider) Models() []string { return []string{"m1"} }
func (f *failingProvider) Chat(ctx context.Context, model string, req *protocol.ChatRequest) (*protocol.ChatResponse, error) {
	return nil, fmt.Errorf("not implemented")
}
func (f *failingProvider) ChatStream(ctx context.Context, model string, req *protocol.ChatRequest, emit func(*protocol.StreamChunk) error) error {
	return fmt.Errorf(`workbuddy upstream error: kind=soft_rate status=429 message={"code":6004,"msg":"您的使用量已超出频率限制"}`)
}

// 回归：SSE 错误事件 payload 必须是合法 JSON（此前字符串拼接导致引号未转义 → 客户端报 malformed SSE）。
func TestStreamErrorPayloadIsValidJSON(t *testing.T) {
	// 简化：直接验证 handler 的 stream 错误路径——构造 registry 注册 failingProvider。
	reg := provider.NewRegistry()
	if err := reg.Register(&failingProvider{}); err != nil {
		t.Fatal(err)
	}
	h := New(domain.NewState(), nil, reg)
	// state 里注入模型 m1 → fail
	h.state.Models = append(h.state.Models, domain.ModelEntry{Name: "m1", Provider: "fail", Actual: "m1", Enable: true})

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"m1","messages":[{"role":"user","content":"hi"}],"stream":true}`))
	rec := httptest.NewRecorder()
	// 直接调用 stream 需要 flusher——httptest.ResponseRecorder 支持 Flush。
	h.stream(rec, req, &failingProvider{}, "m1", &protocol.ChatRequest{
		Model: "m1", Messages: []protocol.ChatMessage{{Role: "user", Content: json.RawMessage(`"hi"`)}}, Stream: true,
	}, time.Now(), "", "", "")

	body := rec.Body.String()
	// 提取 data: 行并断言 JSON 合法。
	var found bool
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: ") {
			payload := strings.TrimPrefix(line, "data: ")
			var parsed map[string]any
			if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
				t.Fatalf("SSE 错误 payload 非法 JSON: %v\nraw: %s", err, payload)
			}
			if _, ok := parsed["error"]; !ok {
				t.Fatalf("payload 缺 error 字段: %s", payload)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("未找到 data: 行，body=%q", body)
	}
	// 错误文本中的引号必须被转义（payload 中能完整还原原文）。
	if !strings.Contains(body, `6004`) {
		t.Fatalf("错误文本丢失: %s", body)
	}
}
