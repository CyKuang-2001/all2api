package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestAdmin(t *testing.T, adminKey string) http.Handler {
	t.Helper()
	h := New(newTestState(t), newTestStore(t), adminKey)
	mux, err := h.Routes()
	if err != nil {
		t.Fatal(err)
	}
	return mux
}

func req(t *testing.T, handler http.Handler, method, path, key string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if key != "" {
		r.Header.Set("X-Admin-Key", key)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

func TestAdminAuth(t *testing.T) {
	h := newTestAdmin(t, "admin-secret")
	rec := req(t, h, "GET", "/api/admin/state", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key: %d", rec.Code)
	}
	rec = req(t, h, "GET", "/api/admin/state", "wrong", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", rec.Code)
	}
	rec = req(t, h, "GET", "/api/admin/state", "admin-secret", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("ok: %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestGetState(t *testing.T) {
	h := newTestAdmin(t, "k")
	rec := req(t, h, "GET", "/api/admin/state", "k", "")
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if _, ok := out["api_keys"]; !ok {
		t.Fatalf("missing api_keys: %s", rec.Body.String())
	}
}

func TestAddAndDeleteKey(t *testing.T) {
	h := newTestAdmin(t, "k")
	rec := req(t, h, "POST", "/api/admin/keys", "k", `{"name":"test","key":"sk-test-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body.String())
	}
	// 添加后 state 可见
	rec = req(t, h, "GET", "/api/admin/state", "k", "")
	if !strings.Contains(rec.Body.String(), "sk-test-1") {
		t.Fatalf("key not in state: %s", rec.Body.String())
	}
	// 删除
	rec = req(t, h, "DELETE", "/api/admin/keys/sk-test-1", "k", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d", rec.Code)
	}
	rec = req(t, h, "GET", "/api/admin/state", "k", "")
	if strings.Contains(rec.Body.String(), "sk-test-1") {
		t.Fatal("key still present")
	}
}

func TestModelsToggle(t *testing.T) {
	h := newTestAdmin(t, "k")
	rec := req(t, h, "PUT", "/api/admin/models/echo", "k", `{"enable":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle: %d %s", rec.Code, rec.Body.String())
	}
	rec = req(t, h, "GET", "/api/admin/state", "k", "")
	if strings.Contains(rec.Body.String(), `"name":"echo","provider":"echo","actual":"echo","enable":true`) {
		t.Fatal("echo should be disabled")
	}
}
