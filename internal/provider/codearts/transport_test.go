package codearts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

const sseBody = "data: {\"id\":\"up-1\",\"model\":\"glm-5.3\",\"created\":1700000000,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"你好\"}}]}\n\ndata: [DONE]\n\n"

func newTransportProvider(t *testing.T, handler http.HandlerFunc) (*Provider, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	cfg := DefaultConfig()
	cfg.Endpoint = srv.URL
	cfg.Timeout = 5 * time.Second
	p, err := New(cfg)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	p.creds = []*Session{akskSession()}
	return p, srv
}

func chatReq() *protocol.ChatRequest {
	temp := 0.5
	max := 999
	content, _ := json.Marshal("hi")
	return &protocol.ChatRequest{
		Model: "glm-5.3", Temperature: &temp, MaxTokens: &max,
		Messages: []protocol.ChatMessage{{Role: "user", Content: content}},
	}
}

func akskSession() *Session {
	return &Session{AccessKey: "AK", SecretKey: "SK", CredentialKind: CredentialKindAKSK, DomainID: "d", AccountLabel: "a"}
}

func TestChatHeadersComplete(t *testing.T) {
	var got http.Header
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		fmt.Fprint(w, sseBody)
	})
	defer srv.Close()

	_, err := p.Chat(context.Background(), "ca-glm-5.3", chatReq())
	if err != nil {
		t.Fatal(err)
	}
	h := got
	for _, k := range []string{"Plugin-Name", "Plugin-Version", "Ide-Name", "Ide-Version", "App-Id", "X-Language", "X-Ot-Client-Type", "X-Ot-Function", "X-Ot-Session-Id", "User-Msg-Id", "Created-Time", "Model-Id", "Model-Name", "Authorization"} {
		if h.Get(k) == "" {
			t.Errorf("missing header %s", k)
		}
	}
	if h.Get("Maas-Type") != "" {
		t.Error("maas_type must not be sent")
	}
	if h.Get("X-Security-Token") != "" {
		t.Error("aksk session must not send security token")
	}
	if h.Get("Model-Id") != "glm-5.3" || h.Get("Model-Name") != "glm-5.3" {
		t.Fatalf("model headers=%s/%s", h.Get("Model-Id"), h.Get("Model-Name"))
	}
	if !strings.HasPrefix(h.Get("Authorization"), "SDK-HMAC-SHA256 Access=AK,") {
		t.Fatalf("auth=%s", h.Get("Authorization"))
	}
}

func TestChatHeadersSTSIncludesSecurityToken(t *testing.T) {
	var got http.Header
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		fmt.Fprint(w, sseBody)
	})
	defer srv.Close()
	s := akskSession()
	s.CredentialKind = kindSTS
	s.SecurityToken = "STS-1"
	s.ExpiresAt = time.Now().Add(time.Hour)
	p.creds = []*Session{s}
	if _, err := p.Chat(context.Background(), "ca-glm-5.3", chatReq()); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Security-Token") != "STS-1" {
		t.Fatalf("token=%q", got.Get("X-Security-Token"))
	}
}

func TestChatRequestBody(t *testing.T) {
	var raw []byte
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		fmt.Fprint(w, sseBody)
	})
	defer srv.Close()
	if _, err := p.Chat(context.Background(), "ca-glm-5.3", chatReq()); err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["model"] != "glm-5.3" {
		t.Fatalf("model=%v", obj["model"])
	}
	if obj["temperature"] != 0.5 || obj["max_tokens"] != float64(999) {
		t.Fatalf("obj=%v", obj)
	}
}

func TestChatAggregatesSSE(t *testing.T) {
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sseBody)
	})
	defer srv.Close()
	resp, err := p.Chat(context.Background(), "ca-glm-5.3", chatReq())
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Choices) != 1 || resp.Choices[0].Message.TextContent() != "你好" {
		t.Fatalf("resp=%+v", resp)
	}
	if resp.Model != "ca-glm-5.3" {
		t.Fatalf("model=%s", resp.Model)
	}
}

func TestChatStreamEmits(t *testing.T) {
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sseBody)
	})
	defer srv.Close()
	var chunks int
	err := p.ChatStream(context.Background(), "ca-glm-5.3", chatReq(), func(c *protocol.StreamChunk) error {
		chunks++
		if c.Model != "ca-glm-5.3" {
			t.Errorf("chunk model=%s", c.Model)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if chunks != 1 {
		t.Fatalf("chunks=%d", chunks)
	}
}

func TestChatEmptyBody4xxRetriesStream(t *testing.T) {
	attempts := 0
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusBadRequest)
			return // 空 body 4xx
		}
		fmt.Fprint(w, sseBody)
	})
	defer srv.Close()
	resp, err := p.Chat(context.Background(), "ca-glm-5.3", chatReq())
	if err != nil {
		t.Fatal(err)
	}
	if attempts != 2 {
		t.Fatalf("attempts=%d", attempts)
	}
	if len(resp.Choices) != 1 {
		t.Fatalf("resp=%+v", resp)
	}
}

func TestClassifyCodeArtsError(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{401, `{"error_code":"APIG.1002"}`, "credential"},
		{403, `{"error_code":"TM.00001041"}`, "concurrency"},
		{429, `{"error_code":"TM.00001042"}`, "rate"},
		{400, `{"error_code":"InferHub.xxx.404"}`, "model"},
		{500, `{}`, "server"},
		{400, `{"error_code":"11101"}`, "bad_request"},
	}
	for _, c := range cases {
		if got := classifyCodeArtsError(c.status, []byte(c.body)); got != c.want {
			t.Errorf("classify(%d,%s)=%s want %s", c.status, c.body, got, c.want)
		}
	}
}
