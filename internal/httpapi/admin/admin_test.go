package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestAdmin(t *testing.T, adminPassword string) (http.Handler, string) {
	t.Helper()
	h := New(newTestState(t), newTestStore(t), adminPassword)
	mux, err := h.Routes()
	if err != nil {
		t.Fatal(err)
	}
	return mux, h.Password()
}

func loginReq(t *testing.T, handler http.Handler, user, pass string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"username":"` + user + `","password":"` + pass + `"}`
	r := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

func authedReq(t *testing.T, handler http.Handler, cookie *http.Cookie, method, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

func TestLoginSuccess(t *testing.T) {
	h, _ := newTestAdmin(t, "secret-pass")
	rec := loginReq(t, h, "admin", "secret-pass")
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("token missing: %s", rec.Body.String())
	}
	// cookie 已下发
	found := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "admin_session" && c.Value == out.Token {
			found = true
		}
	}
	if !found {
		t.Fatal("session cookie not set")
	}
}

func TestLoginWrongPassword(t *testing.T) {
	h, _ := newTestAdmin(t, "real")
	rec := loginReq(t, h, "admin", "wrong")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong pass: %d", rec.Code)
	}
}

func TestPasswordGeneratedWhenEmpty(t *testing.T) {
	h, pass := newTestAdmin(t, "")
	if len(pass) < 16 {
		t.Fatalf("generated password too short: %q", pass)
	}
	rec := loginReq(t, h, "admin", pass)
	if rec.Code != http.StatusOK {
		t.Fatalf("generated pass login: %d", rec.Code)
	}
}

func TestStateRequiresSession(t *testing.T) {
	h, _ := newTestAdmin(t, "p")
	rec := authedReq(t, h, nil, "GET", "/api/admin/state", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no cookie: %d", rec.Code)
	}
	// 登录拿 cookie
	lr := loginReq(t, h, "admin", "p")
	var token string
	for _, c := range lr.Result().Cookies() {
		if c.Name == "admin_session" {
			token = c.Value
		}
	}
	rec = authedReq(t, h, &http.Cookie{Name: "admin_session", Value: token}, "GET", "/api/admin/state", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("with cookie: %d", rec.Code)
	}
}

func TestChangePassword(t *testing.T) {
	h, _ := newTestAdmin(t, "old-pass")
	lr := loginReq(t, h, "admin", "old-pass")
	var token string
	for _, c := range lr.Result().Cookies() {
		if c.Name == "admin_session" {
			token = c.Value
		}
	}
	cookie := &http.Cookie{Name: "admin_session", Value: token}
	rec := authedReq(t, h, cookie, "POST", "/api/admin/password", `{"old_password":"old-pass","new_password":"new-pass-123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("change: %d %s", rec.Code, rec.Body.String())
	}
	// 旧密码失效
	if r := loginReq(t, h, "admin", "old-pass"); r.Code != http.StatusUnauthorized {
		t.Fatal("old pass still works")
	}
	// 新密码可用
	if r := loginReq(t, h, "admin", "new-pass-123"); r.Code != http.StatusOK {
		t.Fatal("new pass does not work")
	}
}
