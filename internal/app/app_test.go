package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CyKuang-2001/all2api/internal/config"
	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// writeCred 在目录写一个测试凭据。
func writeCred(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cred := `{"accessToken":"AT","uid":"u-123456","domain":"www.codebuddy.cn","realm":"cn"}`
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(cred), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestBuildWithWorkBuddy 验证启用 WorkBuddy 后模型注入状态且 Provider 注册成功。
func TestBuildWithWorkBuddy(t *testing.T) {
	dir := t.TempDir()
	credDir := filepath.Join(dir, "auths")
	writeCred(t, credDir)

	cfg := config.Default()
	cfg.DataFile = filepath.Join(dir, "state.json")
	cfg.WorkBuddy.Enable = true
	cfg.WorkBuddy.AuthDir = credDir
	cfg.WorkBuddy.Timeout = config.Duration{Duration: 5 * time.Second}

	a, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if _, ok := a.Registry.Get("workbuddy"); !ok {
		t.Fatal("workbuddy provider not registered")
	}
	found := false
	for _, m := range a.State.Models {
		if m.Name == "wb-deepseek" && m.Provider == "workbuddy" {
			found = true
		}
	}
	if !found {
		t.Fatalf("wb-deepseek not in state: %+v", a.State.Models)
	}
}

// TestWorkBuddyThroughGateway 用假上游验证从注册表到 WorkBuddy 上游的完整链路。
// 安全断言：聊天请求绝不携带 X-Refresh-Token。
func TestWorkBuddyThroughGateway(t *testing.T) {
	dir := t.TempDir()
	credDir := filepath.Join(dir, "auths")
	writeCred(t, credDir)

	var gotAuth, gotRefresh string
	fakeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotRefresh = r.Header.Get("X-Refresh-Token")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"id":"up-1","model":"deepseek","created":1700000000,"choices":[{"index":0,"delta":{"role":"assistant","content":"通过网关"}}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer fakeUpstream.Close()

	cfg := config.Default()
	cfg.DataFile = filepath.Join(dir, "state.json")
	cfg.WorkBuddy.Enable = true
	cfg.WorkBuddy.AuthDir = credDir
	cfg.WorkBuddy.ChatBaseCN = fakeUpstream.URL
	cfg.WorkBuddy.Timeout = config.Duration{Duration: 5 * time.Second}

	a, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	p, ok := a.Registry.Get("workbuddy")
	if !ok {
		t.Fatal("no workbuddy provider")
	}
	content, _ := json.Marshal("hi")
	chatReq := &protocol.ChatRequest{
		Model:    "deepseek",
		Messages: []protocol.ChatMessage{{Role: "user", Content: content}},
	}
	resp, err := p.Chat(context.Background(), "wb-deepseek", chatReq)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(resp.Choices) != 1 || !strings.Contains(resp.Choices[0].Message.TextContent(), "通过网关") {
		t.Fatalf("resp=%+v", resp)
	}
	if gotAuth != "Bearer AT" || gotRefresh != "" {
		t.Fatalf("auth=%q refresh=%q", gotAuth, gotRefresh)
	}
}
