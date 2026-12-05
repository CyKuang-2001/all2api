package workbuddy

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

const fakeSSE = `data: {"id":"wb-1","model":"deepseek","created":1700000000,"choices":[{"index":0,"delta":{"role":"assistant","content":"你好"}}]}

data: {"id":"wb-1","model":"deepseek","created":1700000000,"choices":[{"index":0,"delta":{"content":"，世界"},"finish_reason":"stop"}]}

data: [DONE]

`

// newTestProvider 用假上游构造 Provider，记录最近一次请求头。
func newTestProvider(t *testing.T, handler http.HandlerFunc) (*Provider, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	credPath := filepath.Join(dir, "a.json")
	body := `{"accessToken":"AT","refreshToken":"RT","uid":"u-123456","domain":"www.codebuddy.cn","realm":"cn"}`
	if err := os.WriteFile(credPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	cfg := DefaultConfig()
	cfg.AuthDir = dir
	cfg.ChatBaseCN = srv.URL
	cfg.Timeout = 5 * time.Second
	p, err := New(cfg)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	return p, srv
}

func chatReq(stream bool) *protocol.ChatRequest {
	return &protocol.ChatRequest{
		Model: "deepseek", Stream: stream,
		Messages: []protocol.ChatMessage{{Role: "user", Content: []byte(`"hi"`)}},
	}
}

func TestProviderChatNonStream(t *testing.T) {
	var authHeader, refreshHeader string
	p, srv := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		refreshHeader = r.Header.Get("X-Refresh-Token")
		if r.URL.Path != chatPath {
			t.Errorf("path=%s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, fakeSSE)
	})
	defer srv.Close()

	resp, err := p.Chat(context.Background(), "wb-deepseek", chatReq(false))
	if err != nil {
		t.Fatal(err)
	}
	if authHeader != "Bearer AT" || refreshHeader != "" {
		t.Fatalf("auth=%q refresh=%q", authHeader, refreshHeader)
	}
	if len(resp.Choices) != 1 || resp.Choices[0].Message.TextContent() != "你好，世界" {
		t.Fatalf("resp=%+v", resp)
	}
	if resp.Choices[0].FinishReason != "stop" {
		t.Fatalf("finish=%s", resp.Choices[0].FinishReason)
	}
}

func TestProviderChatStream(t *testing.T) {
	var chunks atomic.Int32
	p, srv := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, fakeSSE)
	})
	defer srv.Close()

	err := p.ChatStream(context.Background(), "wb-deepseek", chatReq(true), func(chunk *protocol.StreamChunk) error {
		chunks.Add(1)
		if chunk.Model != "wb-deepseek" {
			t.Errorf("chunk model=%s", chunk.Model)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if chunks.Load() != 2 {
		t.Fatalf("chunks=%d want 2", chunks.Load())
	}
}

func TestProviderUpstreamError(t *testing.T) {
	p, srv := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"code":14018,"message":"credits exhausted"}`)
	})
	defer srv.Close()

	_, err := p.Chat(context.Background(), "wb-deepseek", chatReq(false))
	if err == nil {
		t.Fatal("expected error")
	}
	ue, ok := err.(*UpstreamError)
	if !ok {
		t.Fatalf("err type=%T", err)
	}
	if ue.Kind != "hard_credit" || ue.Status != 429 {
		t.Fatalf("ue=%+v", ue)
	}
}

func TestProviderEmptyStream(t *testing.T) {
	p, srv := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	defer srv.Close()

	_, err := p.Chat(context.Background(), "wb-deepseek", chatReq(false))
	if err == nil || !strings.Contains(err.Error(), "空流") {
		t.Fatalf("err=%v", err)
	}
}

func TestClassify(t *testing.T) {
	tests := []struct {
		status int
		body   string
		want   string
	}{
		{402, "", "hard_credit"},
		{429, `{"code":14018}`, "hard_credit"},
		{429, `{}`, "soft_rate"},
		{403, `{"code":11140}`, "account_fault"},
		{400, `{"code":11115}`, "prompt_too_long"},
		{401, `{"code":12153}`, "session_dead"},
		{500, "", "server"},
		{404, "", "not_found"},
		{400, "", "bad_params"},
	}
	for _, tt := range tests {
		if got := classify(tt.status, tt.body); got != tt.want {
			t.Errorf("classify(%d,%s)=%s want %s", tt.status, tt.body, got, tt.want)
		}
	}
}
