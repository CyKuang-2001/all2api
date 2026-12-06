package admin

import (
	"context"
	"encoding/json"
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

type liveExpiryTestProvider struct {
	expires        map[string]time.Time
	refreshExpiry  time.Time
	credits        float64
	creditsOK      bool
	creditsMessage string
}

func (p *liveExpiryTestProvider) Name() string     { return "codearts" }
func (p *liveExpiryTestProvider) Models() []string { return nil }
func (p *liveExpiryTestProvider) Chat(context.Context, string, *protocol.ChatRequest) (*protocol.ChatResponse, error) {
	return nil, nil
}
func (p *liveExpiryTestProvider) ChatStream(context.Context, string, *protocol.ChatRequest, func(*protocol.StreamChunk) error) error {
	return nil
}
func (p *liveExpiryTestProvider) CredentialExpiry(id string) (time.Time, bool) {
	expiresAt, ok := p.expires[id]
	return expiresAt, ok
}
func (p *liveExpiryTestProvider) RefreshCredential(_ context.Context, id string) error {
	if _, ok := p.expires[id]; ok && !p.refreshExpiry.IsZero() {
		p.expires[id] = p.refreshExpiry
	}
	return nil
}
func (p *liveExpiryTestProvider) FetchCredits(string) (float64, bool, string) {
	return p.credits, p.creditsOK, p.creditsMessage
}

func TestListAccountsLiveExpiry(t *testing.T) {
	storedExpiry := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	liveExpiry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	p := &liveExpiryTestProvider{expires: map[string]time.Time{
		"ca-live":     liveExpiry,
		"ca-disabled": liveExpiry,
	}}
	registry := provider.NewRegistry()
	if err := registry.Register(p); err != nil {
		t.Fatal(err)
	}
	state := &domain.State{Accounts: []domain.ProviderAccount{
		{ID: "ca-live", Provider: "codearts", Credential: `{"expires_at":"2020-01-01T00:00:00Z"}`, Enable: true},
		{ID: "missing-provider", Provider: "unknown", Credential: `{"expires_at":"2020-01-01T00:00:00Z"}`, Enable: true},
		{ID: "missing-id", Provider: "codearts", Credential: `{"expires_at":"2020-01-01T00:00:00Z"}`, Enable: true},
		{ID: "ca-disabled", Provider: "codearts", Credential: `{"expires_at":"2020-01-01T00:00:00Z"}`, Enable: false},
	}}
	h := New(state, storage.NewJSONStore(t.TempDir()+"/state.json"), "test-pass")
	h.SetRegistry(registry)
	rec := httptest.NewRecorder()
	h.listAccounts(rec, httptest.NewRequest(http.MethodGet, "/api/admin/accounts", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list accounts status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Accounts []accountView `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Accounts) != 4 {
		t.Fatalf("accounts=%d want 4", len(out.Accounts))
	}
	if got := out.Accounts[0]; got.ExpiresAt != liveExpiry.Format(time.RFC3339) || got.Status != "online" {
		t.Errorf("live account expiry/status=%q/%q", got.ExpiresAt, got.Status)
	}
	if got := out.Accounts[1]; got.ExpiresAt != storedExpiry.Format(time.RFC3339) {
		t.Errorf("fallback expiry=%q want %q", got.ExpiresAt, storedExpiry.Format(time.RFC3339))
	}
	if got := out.Accounts[2]; got.ExpiresAt != storedExpiry.Format(time.RFC3339) {
		t.Errorf("unmatched account fallback expiry=%q want %q", got.ExpiresAt, storedExpiry.Format(time.RFC3339))
	}
	if got := out.Accounts[3]; got.ExpiresAt != liveExpiry.Format(time.RFC3339) || got.Status != "disabled" {
		t.Errorf("disabled account expiry/status=%q/%q", got.ExpiresAt, got.Status)
	}
}

func TestListAccountsRefreshesCredentialBeforeReadingExpiry(t *testing.T) {
	oldExpiry := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	refreshedExpiry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	p := &liveExpiryTestProvider{
		expires:       map[string]time.Time{"ca-refresh": oldExpiry},
		refreshExpiry: refreshedExpiry,
	}
	registry := provider.NewRegistry()
	if err := registry.Register(p); err != nil {
		t.Fatal(err)
	}
	state := &domain.State{Accounts: []domain.ProviderAccount{{
		ID: "ca-refresh", Provider: "codearts", Credential: `{"expires_at":"2020-01-01T00:00:00Z"}`, Enable: true,
	}}}
	h := New(state, storage.NewJSONStore(t.TempDir()+"/state.json"), "test-pass")
	h.SetRegistry(registry)
	rec := httptest.NewRecorder()
	h.listAccounts(rec, httptest.NewRequest(http.MethodGet, "/api/admin/accounts", nil))
	var out struct {
		Accounts []accountView `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Accounts) != 1 || out.Accounts[0].ExpiresAt != refreshedExpiry.Format(time.RFC3339) || out.Accounts[0].Status != "online" {
		t.Fatalf("refreshed account = %+v", out.Accounts)
	}
}

func TestAccountCreditsUsesProviderFetcher(t *testing.T) {
	p := &liveExpiryTestProvider{
		expires:   map[string]time.Time{"ca-live": time.Now()},
		credits:   679,
		creditsOK: true,
	}
	registry := provider.NewRegistry()
	if err := registry.Register(p); err != nil {
		t.Fatal(err)
	}
	h := New(&domain.State{Accounts: []domain.ProviderAccount{{ID: "ca-live", Provider: "codearts"}}}, storage.NewJSONStore(t.TempDir()+"/state.json"), "test-pass")
	h.SetRegistry(registry)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/accounts/ca-live/credits", nil)
	req.SetPathValue("id", "ca-live")
	h.accountCredits(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"credits":679`) {
		t.Fatalf("credits response status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAccountCreditsDoesNotReturnZeroOnQueryFailure(t *testing.T) {
	p := &liveExpiryTestProvider{
		expires:        map[string]time.Time{"ca-live": time.Now()},
		creditsMessage: "上游查询失败",
	}
	registry := provider.NewRegistry()
	if err := registry.Register(p); err != nil {
		t.Fatal(err)
	}
	h := New(&domain.State{Accounts: []domain.ProviderAccount{{ID: "ca-live", Provider: "codearts"}}}, storage.NewJSONStore(t.TempDir()+"/state.json"), "test-pass")
	h.SetRegistry(registry)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/accounts/ca-live/credits", nil)
	req.SetPathValue("id", "ca-live")
	h.accountCredits(rec, req)
	var out struct {
		Credits *float64 `json:"credits"`
		OK      bool     `json:"ok"`
		Message string   `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Credits != nil || out.OK || out.Message != "上游查询失败" {
		t.Fatalf("failed credits response=%+v, want null/false/error", out)
	}
}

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
