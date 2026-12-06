package codearts

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestProviderForRefresh(t *testing.T, handler http.HandlerFunc) (*Provider, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	cfg := DefaultConfig()
	cfg.TokenEndpoint = srv.URL + "/v1/oauth2/tokens"
	cfg.Timeout = 5 * time.Second
	p, err := New(cfg)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	return p, srv
}

func refreshableSession(t *testing.T) *Session {
	t.Helper()
	priv := testPrivateJWK(t)
	return &Session{
		AccountLabel:   "t1",
		DomainID:       "d1",
		AccessKey:      "AK-OLD",
		SecretKey:      "SK-OLD",
		SecurityToken:  "ST-OLD",
		RefreshToken:   "RT",
		CodeVerifier:   "CV",
		DPoPPrivateJWK: priv,
		ExpiresAt:      time.Now().Add(-time.Hour),
	}
}

const refreshOKBody = `{"credentials":{"access_key_id":"AK-NEW","secret_access_key":"SK-NEW","security_token":"ST-NEW","expiration":"2030-01-01T00:00:00Z"},"refresh_token":"RT-NEW"}`

func TestCredentialExpiryTracksRenewedSessionByStableAccountID(t *testing.T) {
	p, srv := newTestProviderForRefresh(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, refreshOKBody)
	})
	defer srv.Close()

	s := refreshableSession(t)
	s.AccountLabel = "CodeArts HSAAA6M"
	s.SourcePath = filepath.Join(t.TempDir(), "login-d446cd53.json")
	p.creds = []*Session{s}
	accountID := p.CredentialIDs()[0]

	if _, err := p.ensureFresh(context.Background(), s); err != nil {
		t.Fatal(err)
	}

	expiresAt, ok := p.CredentialExpiry(accountID)
	if !ok {
		t.Fatalf("CredentialExpiry(%q) did not find the renewed account", accountID)
	}
	want := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if !expiresAt.Equal(want) {
		t.Fatalf("expiry=%s want %s", expiresAt, want)
	}
	if got := p.CredentialIDs()[0]; got != accountID {
		t.Fatalf("account ID changed after key rotation: got %q want %q", got, accountID)
	}
}

func TestRefreshCredentialRenewsExpiredSessionByStableAccountID(t *testing.T) {
	p, srv := newTestProviderForRefresh(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, refreshOKBody)
	})
	defer srv.Close()

	s := refreshableSession(t)
	s.AccountLabel = "CodeArts HSAAA6M"
	s.SourcePath = filepath.Join(t.TempDir(), "login-d446cd53.json")
	p.creds = []*Session{s}
	accountID := p.CredentialIDs()[0]

	if err := p.RefreshCredential(context.Background(), accountID); err != nil {
		t.Fatal(err)
	}

	expiresAt, ok := p.CredentialExpiry(accountID)
	want := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if !ok || !expiresAt.Equal(want) {
		t.Fatalf("expiry=%s ok=%v want %s", expiresAt, ok, want)
	}
	if got := p.CredentialIDs()[0]; got != accountID {
		t.Fatalf("account ID changed after renewal: got %q want %q", got, accountID)
	}
}

func TestCredentialExpiryPermanentAndUnknownAccounts(t *testing.T) {
	p := &Provider{creds: []*Session{{
		AccountLabel: "Permanent", AccessKey: "AK-PERM", SecretKey: "SK-PERM",
		CredentialKind: CredentialKindAKSK,
	}}}

	expiry, ok := p.CredentialExpiry(p.CredentialIDs()[0])
	if !ok || !expiry.IsZero() {
		t.Fatalf("permanent credential expiry=%s ok=%v, want zero and found", expiry, ok)
	}
	if _, ok := p.CredentialExpiry("missing-account"); ok {
		t.Fatal("unknown account unexpectedly matched")
	}
}

func TestRefreshSuccess(t *testing.T) {
	var gotCT, gotDPoP, gotForm string
	p, srv := newTestProviderForRefresh(t, func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		gotDPoP = r.Header.Get("DPoP")
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		gotForm = string(buf[:n])
		fmt.Fprint(w, refreshOKBody)
	})
	defer srv.Close()

	s := refreshableSession(t)
	res, err := p.refresh(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if res.AccessKey != "AK-NEW" || res.SecretKey != "SK-NEW" || res.SecurityToken != "ST-NEW" || res.RefreshToken != "RT-NEW" {
		t.Fatalf("res=%+v", res)
	}
	if !strings.Contains(gotForm, "grant_type=refresh_token") || !strings.Contains(gotForm, "client_id=codearts-agent") || !strings.Contains(gotForm, "refresh_token=RT") {
		t.Fatalf("form=%s", gotForm)
	}
	if gotCT != "application/x-www-form-urlencoded" || gotDPoP == "" {
		t.Fatalf("ct=%s dpop=%s", gotCT, gotDPoP)
	}
}

func TestRefreshResultWrapped(t *testing.T) {
	p, srv := newTestProviderForRefresh(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"result":{"credentials":{"access_key_id":"AK2","secret_access_key":"SK2","security_token":"ST2","expiration":"2030-01-01T00:00:00Z"},"refresh_token":"RT2"}}`)
	})
	defer srv.Close()
	res, err := p.refresh(context.Background(), refreshableSession(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.AccessKey != "AK2" || res.RefreshToken != "RT2" {
		t.Fatalf("res=%+v", res)
	}
}

func TestRefreshError(t *testing.T) {
	p, srv := newTestProviderForRefresh(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"STS5.1806 token used"}`)
	})
	defer srv.Close()
	_, err := p.refresh(context.Background(), refreshableSession(t))
	if err == nil || !strings.Contains(err.Error(), "STS5.1806") {
		t.Fatalf("err=%v", err)
	}
}

func TestEnsureFreshSerialAndWriteBack(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	p, srv := newTestProviderForRefresh(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls.Add(1)
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		fmt.Fprint(w, refreshOKBody)
	})
	defer srv.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "s.json")
	s := refreshableSession(t)
	s.SourcePath = path
	if err := SaveSessionAtomic(path, s); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fresh, err := p.ensureFresh(context.Background(), s)
			if err != nil {
				t.Errorf("ensureFresh: %v", err)
				return
			}
			if fresh.AccessKey != "AK-NEW" {
				t.Errorf("access=%s", fresh.AccessKey)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("token endpoint calls=%d want 1", calls.Load())
	}
	// 写回文件应包含新凭据。
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "AK-NEW") {
		t.Fatalf("write-back missing new key: %s", string(raw))
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm=%v", fi.Mode().Perm())
	}
}

func TestEnsureFreshSkipsValidSession(t *testing.T) {
	var calls atomic.Int32
	p, srv := newTestProviderForRefresh(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, refreshOKBody)
	})
	defer srv.Close()
	s := &Session{AccessKey: "A", SecretKey: "B", ExpiresAt: time.Now().Add(time.Hour)}
	fresh, err := p.ensureFresh(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.AccessKey != "A" || calls.Load() != 0 {
		t.Fatalf("fresh=%+v calls=%d", fresh, calls.Load())
	}
}
