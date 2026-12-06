package workbuddy

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

func TestStableIDMatchesWorkBuddyAccountFingerprint(t *testing.T) {
	const uid = "test-user-id"
	cases := map[string]string{
		"machine": "a0421677a33fb36a938312b00fee8ac6e36c",
		"session": "4def071ed527054f72f71fcde6d94298ab31",
	}
	for purpose, want := range cases {
		if got := stableID(uid, purpose); got != want {
			t.Errorf("stableID(%q, %q) = %q, want %q", uid, purpose, got, want)
		}
	}
}

func TestApplyHeaders(t *testing.T) {
	p := &Provider{cfg: DefaultConfig()}
	c := &Credential{AccessToken: "SECRET_TOKEN", RefreshToken: "REFRESH", UID: "u123456", Realm: "cn", Domain: "www.codebuddy.cn"}
	req := httptest.NewRequest("POST", "http://example.com/v2/chat/completions", nil)
	if err := p.applyHeaders(req, c, "conv1"); err != nil {
		t.Fatal(err)
	}
	h := req.Header
	if h.Get("Authorization") != "Bearer SECRET_TOKEN" {
		t.Fatalf("auth=%s", h.Get("Authorization"))
	}
	if h.Get("X-Refresh-Token") != "" {
		t.Fatal("X-Refresh-Token must never be sent in chat")
	}
	if h.Get("X-User-Id") != "u123456" || h.Get("X-CodeBuddy-Request") != "1" {
		t.Fatalf("headers=%v", h)
	}
	if h.Get("X-Conversation-ID") != "conv1" || h.Get("X-Conversation-Request-ID") == "" {
		t.Fatalf("conversation headers missing: %v", h)
	}
	if !strings.Contains(h.Get("User-Agent"), "WorkBuddy/5.5.4") {
		t.Fatalf("ua=%s", h.Get("User-Agent"))
	}
}

func TestApplyHeadersGlobal(t *testing.T) {
	p := &Provider{cfg: DefaultConfig()}
	c := &Credential{AccessToken: "at", UID: "g1", Realm: "global"}
	req := httptest.NewRequest("POST", "http://example.com", nil)
	if err := p.applyHeaders(req, c, ""); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("X-No-Enterprise-Id") != "1" || req.Header.Get("X-Domain") != "www.workbuddy.ai" {
		t.Fatalf("headers=%v", req.Header)
	}
	if !strings.Contains(req.Header.Get("User-Agent"), "WorkBuddy AI") {
		t.Fatalf("ua=%s", req.Header.Get("User-Agent"))
	}
}

func TestPrepareBody(t *testing.T) {
	temp := 0.7
	max := 1234
	req := &protocol.ChatRequest{
		Model: "deepseek", Temperature: &temp, MaxTokens: &max,
		Messages: []protocol.ChatMessage{{Role: "user", Content: []byte(`"hi"`)}},
	}
	b, err := prepareBody(req)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["stream"] != true {
		t.Fatal("stream must be true")
	}
	so, ok := obj["stream_options"].(map[string]any)
	if !ok || so["include_usage"] != true {
		t.Fatalf("stream_options=%v", obj["stream_options"])
	}
	if obj["max_tokens"] != float64(1234) {
		t.Fatalf("max_tokens=%v", obj["max_tokens"])
	}
}
