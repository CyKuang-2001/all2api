package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
