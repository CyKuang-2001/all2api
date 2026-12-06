package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/protocol"
	"github.com/CyKuang-2001/all2api/internal/provider"
	"github.com/CyKuang-2001/all2api/internal/storage"
)

// fakeLoginUpstream 模拟 WorkBuddy 登录上游三段式：state → token → account。
func setupLoginUpstream(t *testing.T) (*httptest.Server, *loginFlowState) {
	t.Helper()
	st := &loginFlowState{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v2/plugin/auth/state", func(w http.ResponseWriter, r *http.Request) {
		st.state = "st-" + fmt.Sprintf("%d", time.Now().UnixNano())
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"code":0,"data":{"state":%q,"authUrl":"https://upstream.example/login?state=%s"}}`, st.state, st.state)
	})
	mux.HandleFunc("GET /v2/plugin/auth/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !st.authorized {
			fmt.Fprint(w, `{"code":11401,"message":"待扫码"}`)
			return
		}
		fmt.Fprint(w, `{"code":0,"data":{"accessToken":"AT-NEW","refreshToken":"RT-NEW","expiresIn":3600,"domain":"www.codebuddy.cn"}}`)
	})
	mux.HandleFunc("GET /v2/plugin/login/account", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !st.authorized {
			fmt.Fprint(w, `{"code":11401}`)
			return
		}
		fmt.Fprint(w, `{"code":0,"data":{"uid":"u-999","nickname":"测试号","enterpriseId":"ent1"}}`)
	})
	srv := httptest.NewServer(mux)
	return srv, st
}

type fakeCodeArtsLoginProvider struct {
	creds map[string]string
}

func (p *fakeCodeArtsLoginProvider) Name() string     { return "codearts" }
func (p *fakeCodeArtsLoginProvider) Models() []string { return []string{"ca-test"} }
func (p *fakeCodeArtsLoginProvider) Chat(context.Context, string, *protocol.ChatRequest) (*protocol.ChatResponse, error) {
	return nil, nil
}
func (p *fakeCodeArtsLoginProvider) ChatStream(context.Context, string, *protocol.ChatRequest, func(*protocol.StreamChunk) error) error {
	return nil
}
func (p *fakeCodeArtsLoginProvider) StartCodeArtsLogin() (string, string, string, error) {
	return "login-state", "https://codearts.example/authorize", "http://127.0.0.1:12345/oauth/callback", nil
}
func (p *fakeCodeArtsLoginProvider) PollCodeArtsLogin(state string) (provider.CodeArtsLoginResult, error) {
	if state != "login-state" {
		return provider.CodeArtsLoginResult{Status: "invalid"}, nil
	}
	return provider.CodeArtsLoginResult{Status: "ready", AccountID: "ca-account", Name: "CodeArts 测试账号", ExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339)}, nil
}
func (p *fakeCodeArtsLoginProvider) SubmitCodeArtsCallback(state, callbackURL string) error {
	p.creds[state] = callbackURL
	return nil
}

func TestCodeArtsLoginFlowPersistsOnlyAccountMetadata(t *testing.T) {
	loginProvider := &fakeCodeArtsLoginProvider{creds: map[string]string{}}
	reg := provider.NewRegistry()
	if err := reg.Register(loginProvider); err != nil {
		t.Fatal(err)
	}
	state := domain.NewState()
	h := New(state, storage.NewJSONStore(t.TempDir()+"/state.json"), "test-pass")
	h.SetRegistry(reg)
	mux, err := h.Routes()
	if err != nil {
		t.Fatal(err)
	}
	login := loginReq(t, mux, "admin", "test-pass")
	cookie := login.Result().Cookies()[0]

	start := authedReq(t, mux, cookie, http.MethodPost, "/api/admin/accounts/login/start", `{"provider":"codearts"}`)
	if start.Code != http.StatusOK || !strings.Contains(start.Body.String(), "callback_url") {
		t.Fatalf("start: %d %s", start.Code, start.Body.String())
	}
	callback := authedReq(t, mux, cookie, http.MethodPost, "/api/admin/accounts/login/callback", `{"state":"login-state","callback_url":"http://127.0.0.1:12345/oauth/callback?code=abc"}`)
	if callback.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", callback.Code, callback.Body.String())
	}
	poll := authedReq(t, mux, cookie, http.MethodGet, "/api/admin/accounts/login/poll?state=login-state", "")
	if poll.Code != http.StatusOK || !strings.Contains(poll.Body.String(), `"status":"ready"`) {
		t.Fatalf("poll: %d %s", poll.Code, poll.Body.String())
	}
	if len(state.Accounts) != 1 || !strings.Contains(state.Accounts[0].Credential, `"credential_source":"auth_dir"`) ||
		strings.Contains(state.Accounts[0].Credential, "refresh_token") || strings.Contains(state.Accounts[0].Credential, "access_key") {
		t.Fatalf("state must contain only safe account metadata: %+v", state.Accounts)
	}
	_, nickname, _, expiresAt, _ := credentialStatusFields(state.Accounts[0].Credential)
	status, _, _ := accountStatus(expiresAt, false)
	if nickname != "CodeArts 测试账号" || status != "online" {
		t.Fatalf("safe account metadata did not preserve display status: name=%q status=%q", nickname, status)
	}
}

type loginFlowState struct {
	state      string
	authorized bool
}

func TestLoginFlowWaitingThenReady(t *testing.T) {
	srv, st := setupLoginUpstream(t)
	defer srv.Close()

	// 这里只测 login 流程本身，不真实调用 Chat。
	flow := newLoginFlow(srv.URL)
	state, authURL, err := flow.start()
	if err != nil {
		t.Fatal(err)
	}
	if state == "" || !strings.Contains(authURL, "login?state=") {
		t.Fatalf("start: state=%q url=%q", state, authURL)
	}

	// 未授权：waiting
	res := flow.poll(state)
	if res.Status != "waiting" {
		t.Fatalf("pre-auth status=%s", res.Status)
	}

	// 模拟用户扫码授权
	st.authorized = true
	res = flow.poll(state)
	if res.Status != "ready" {
		t.Fatalf("post-auth status=%s", res.Status)
	}
	if res.AccessToken != "AT-NEW" || res.UID != "u-999" || res.Nickname != "测试号" {
		t.Fatalf("res=%+v", res)
	}
}

func TestLoginFlowExpired(t *testing.T) {
	flow := newLoginFlow("https://unused.example")
	// 未知 state → invalid/expired
	res := flow.poll("bogus")
	if res.Status != "invalid" {
		t.Fatalf("bogus status=%s", res.Status)
	}
}

var _ = context.Background
