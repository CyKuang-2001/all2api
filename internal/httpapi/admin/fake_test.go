package admin

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/protocol"
	"github.com/CyKuang-2001/all2api/internal/provider"
	"github.com/CyKuang-2001/all2api/internal/storage"
)

// fakeProvider 模拟支持凭据注入的 Provider。
type fakeProvider struct {
	name   string
	creds  map[string]string
	nextID int
}

func (f *fakeProvider) Name() string { return f.name }
func (f *fakeProvider) Models() []string {
	return []string{f.name + "-m1"}
}
func (f *fakeProvider) Chat(ctx context.Context, model string, req *protocol.ChatRequest) (*protocol.ChatResponse, error) {
	return nil, fmt.Errorf("not implemented")
}
func (f *fakeProvider) ChatStream(ctx context.Context, model string, req *protocol.ChatRequest, emit func(*protocol.StreamChunk) error) error {
	return fmt.Errorf("not implemented")
}
func (f *fakeProvider) AddCredential(credential string) (string, error) {
	if !strings.Contains(credential, "accessToken") && !strings.Contains(credential, "access_key") {
		return "", fmt.Errorf("凭据格式无效")
	}
	f.nextID++
	id := fmt.Sprintf("%s-%d", f.name, f.nextID)
	f.creds[id] = credential
	return id, nil
}
func (f *fakeProvider) RemoveCredential(id string) error {
	if _, ok := f.creds[id]; !ok {
		return fmt.Errorf("账号不存在")
	}
	delete(f.creds, id)
	return nil
}
func (f *fakeProvider) CredentialIDs() []string {
	out := make([]string, 0, len(f.creds))
	for id := range f.creds {
		out = append(out, id)
	}
	return out
}

var (
	_ provider.CredentialAcceptor = (*fakeProvider)(nil)
	_ provider.Provider           = (*fakeProvider)(nil)
)

// newAdminWithFake 创建带 fake provider 的已登录 admin handler。
func newAdminWithFake(t *testing.T) (http.Handler, *http.Cookie, *fakeProvider) {
	t.Helper()
	reg := provider.NewRegistry()
	fake := &fakeProvider{name: "testprovider", creds: map[string]string{}}
	if err := reg.Register(fake); err != nil {
		t.Fatal(err)
	}
	// 占位 echo 以便 state 有内容
	_ = reg.Register(provider.Echo{})
	h := New(domain.NewState(), storage.NewJSONStore(t.TempDir()+"/state.json"), "test-pass")
	h.SetRegistry(reg)
	mux, err := h.Routes()
	if err != nil {
		t.Fatal(err)
	}
	lr := loginReq(t, mux, "admin", "test-pass")
	var cookie *http.Cookie
	for _, c := range lr.Result().Cookies() {
		if c.Name == "admin_session" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	return mux, cookie, fake
}

func TestAddAccountInvalidCredential(t *testing.T) {
	mux, cookie, _ := newAdminWithFake(t)
	rec := authedReq(t, mux, cookie, "POST", "/api/admin/accounts", `{"provider":"testprovider","name":"a1","credential":"{\"bad\":1}"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid credential should 400: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAddAndListAndDeleteAccount(t *testing.T) {
	mux, cookie, fake := newAdminWithFake(t)
	// 添加
	rec := authedReq(t, mux, cookie, "POST", "/api/admin/accounts",
		`{"provider":"testprovider","name":"账号1","credential":"{\"accessToken\":\"AT\"}"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body.String())
	}
	if len(fake.creds) != 1 {
		t.Fatalf("provider creds=%d", len(fake.creds))
	}
	// 列表
	rec = authedReq(t, mux, cookie, "GET", "/api/admin/state", "")
	if !strings.Contains(rec.Body.String(), `"provider":"testprovider"`) {
		t.Fatalf("account not in state: %s", rec.Body.String())
	}
	// 模型应被注入 state（fake 模型 testprovider-m1）
	if !strings.Contains(rec.Body.String(), "testprovider-m1") {
		t.Fatal("model not injected")
	}
	// 删除
	rec = authedReq(t, mux, cookie, "DELETE", "/api/admin/accounts/testprovider-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if len(fake.creds) != 0 {
		t.Fatal("provider cred not removed")
	}
}

func TestAddAccountUnknownProvider(t *testing.T) {
	mux, cookie, _ := newAdminWithFake(t)
	rec := authedReq(t, mux, cookie, "POST", "/api/admin/accounts",
		`{"provider":"nonexistent","name":"x","credential":"{\"accessToken\":\"AT\"}"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider: %d", rec.Code)
	}
}
