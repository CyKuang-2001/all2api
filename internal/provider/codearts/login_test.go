package codearts

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildAuthorizeURLUsesPKCEAndCallbackPort(t *testing.T) {
	pkce, err := newPKCEPair()
	if err != nil {
		t.Fatal(err)
	}
	if len(pkce.CodeVerifier) != 64 {
		t.Fatalf("verifier length = %d, want 64", len(pkce.CodeVerifier))
	}
	sum := sha256.Sum256([]byte(pkce.CodeVerifier))
	if pkce.CodeChallenge != b64url(sum[:]) || pkce.CodeChallengeMethod != "SHA-256" {
		t.Fatal("PKCE challenge does not match verifier")
	}

	raw := buildAuthorizeURL(LoginOptions{PortalHost: DefaultPortalHost, Locale: "zh-cn", Theme: 2, PluginVersion: "26.9.902"}, 64361, pkce)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	for key, want := range map[string]string{
		"client_id": ClientID, "uri_scheme": ClientID, "port": "64361",
		"code_challenge": pkce.CodeChallenge, "code_challenge_method": "SHA-256",
		"plugin-name": LoginPluginName, "plugin-version": "26.9.902",
	} {
		if q.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
	if len(q.Get("ticket_id")) != 64 {
		t.Errorf("ticket_id length = %d, want 64", len(q.Get("ticket_id")))
	}
}

func TestBuildAuthorizeURLRejectsUnsafePortalHost(t *testing.T) {
	for _, host := range []string{"http://example.com/portal", "file:///tmp", "https://"} {
		if err := validatePortalHost(host); err == nil {
			t.Errorf("validatePortalHost(%q) should fail", host)
		}
	}
}

func TestPublishedCallbackPortHandlesOAuthRedirect(t *testing.T) {
	p, err := New(Config{AuthDir: t.TempDir(), CallbackPort: 18630})
	if err != nil {
		t.Fatal(err)
	}
	state, _, callbackURL, err := p.StartCodeArtsLogin()
	if err != nil {
		t.Fatal(err)
	}
	flow := p.login.flows[state]
	if flow.Port != 18630 {
		t.Fatalf("callback port = %d, want the published service port 18630", flow.Port)
	}
	if callbackURL != "http://127.0.0.1:18630/oauth/callback" {
		t.Fatalf("callback URL = %q, want service callback URL", callbackURL)
	}

	request := httptest.NewRequest(http.MethodGet, AuthRedirectPath+"?error=access_denied", nil)
	response := httptest.NewRecorder()
	p.login.CallbackHandler().ServeHTTP(response, request)
	if response.Code != http.StatusTemporaryRedirect {
		t.Fatalf("callback status = %d, want %d", response.Code, http.StatusTemporaryRedirect)
	}
	if flow.Status != "failed" {
		t.Fatalf("flow status = %q, want failed", flow.Status)
	}
}

func TestLoginCallbackOnlyAcceptsAuthorizationCode(t *testing.T) {
	flow := &LoginFlow{Port: 64361}
	cases := []struct {
		query string
		want  string
	}{
		{"code=abc", "abc"},
		{"secret=secret&redirect=https://evil.example", ""},
		{"error=access_denied", ""},
	}
	for _, tc := range cases {
		got := flow.callbackCode(tc.query)
		if got != tc.want {
			t.Errorf("callbackCode(%q) = %q, want %q", tc.query, got, tc.want)
		}
	}
}

func TestNewDPoPKeyPairProducesPrivateAndPublicJWK(t *testing.T) {
	pair, err := newDPoPKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dpopProof(pair.PrivateKeyJWK, pair.PublicKeyJWK, "POST", "https://example.com/token"); err != nil {
		t.Fatal(err)
	}
	var private, public map[string]string
	if err := json.Unmarshal(pair.PrivateKeyJWK, &private); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(pair.PublicKeyJWK, &public); err != nil {
		t.Fatal(err)
	}
	if private["d"] == "" || public["d"] != "" || public["x"] == "" || public["y"] == "" {
		t.Fatalf("unexpected JWKs: private=%v public=%v", private, public)
	}
	if strings.Contains(string(pair.PublicKeyJWK), `"d"`) {
		t.Fatal("public JWK contains private parameter d")
	}
}

func TestExchangeAuthorizationCodeSendsPKCEAndDPoP(t *testing.T) {
	var form url.Values
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("DPoP") == "" {
			t.Errorf("request method=%s DPoP=%q", r.Method, r.Header.Get("DPoP"))
		}
		body, _ := io.ReadAll(r.Body)
		form, _ = url.ParseQuery(string(body))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"credentials":{"access_key_id":"ak-login","secret_access_key":"sk-login","security_token":"st-login","expiration":"2030-01-02T03:04:05Z"},"refresh_token":"rt-login"}`)
	}))
	defer server.Close()

	p, err := New(Config{AuthDir: t.TempDir(), TokenEndpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	p.httpClient = server.Client()
	pair, _ := newDPoPKeyPair()
	pkce, _ := newPKCEPair()
	session, err := p.exchangeAuthorizationCode(context.Background(), "oauth-code", pkce, pair, 64361)
	if err != nil {
		t.Fatal(err)
	}
	if form.Get("client_id") != ClientID || form.Get("code") != "oauth-code" || form.Get("code_verifier") != pkce.CodeVerifier || form.Get("grant_type") != "authorization_code" {
		t.Fatalf("unexpected exchange form: %v", form)
	}
	if form.Get("redirect_uri") != "http://127.0.0.1:64361"+AuthRedirectPath {
		t.Errorf("redirect_uri = %q", form.Get("redirect_uri"))
	}
	if session.AccessKey != "ak-login" || session.SecretKey != "sk-login" || session.RefreshToken != "rt-login" || session.CodeVerifier != pkce.CodeVerifier || session.ExpiresAt.Year() != 2030 {
		t.Fatalf("unexpected session: %+v", session)
	}
}

func TestPollSavesLoginCredentialOutsideState(t *testing.T) {
	credentialsDir := t.TempDir()
	p, err := New(Config{AuthDir: credentialsDir})
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{
		AccountLabel: "login-test", AccessKey: "ak-one", SecretKey: "sk-one", SecurityToken: "st-one",
		RefreshToken: "rt-one", CodeVerifier: "verifier", ExpiresAt: time.Now().Add(time.Hour),
		DPoPPrivateJWK: json.RawMessage(`{"kty":"EC","crv":"P-256","x":"x","y":"y","d":"d"}`),
		DPoPPublicJWK:  json.RawMessage(`{"kty":"EC","crv":"P-256","x":"x","y":"y"}`),
	}
	flow := &LoginFlow{ID: "flow", Status: "ready", Session: session, done: make(chan struct{})}
	p.login.flows[flow.ID] = flow
	result, err := p.login.Poll(flow.ID)
	if err != nil || result.Status != "ready" || result.AccountID == "" {
		t.Fatalf("Poll = %+v, %v", result, err)
	}
	if len(p.CredentialIDs()) != 1 {
		t.Fatalf("CredentialIDs = %v", p.CredentialIDs())
	}
	entries, err := filepath.Glob(filepath.Join(credentialsDir, "login-*.json"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("saved files=%v err=%v", entries, err)
	}
	info, err := os.Stat(entries[0])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credential file mode check failed: %v", err)
	}
	content, err := os.ReadFile(entries[0])
	if err != nil || !strings.Contains(string(content), "rt-one") {
		t.Fatal("saved session is missing refresh material")
	}
	if _, err := p.login.Poll(flow.ID); err != nil || len(p.CredentialIDs()) != 1 {
		t.Fatalf("repeated poll duplicated credential: ids=%v err=%v", p.CredentialIDs(), err)
	}
	if err := p.RemoveCredential(result.AccountID); err != nil {
		t.Fatalf("RemoveCredential: %v", err)
	}
	if _, err := os.Stat(entries[0]); !os.IsNotExist(err) {
		t.Fatalf("credential file still exists after account removal: %v", err)
	}
}

func TestChaseCallbackRejectsNonHuaweiRedirect(t *testing.T) {
	flow := &LoginFlow{Port: 64361}
	_, err := flow.chaseCallback("http://127.0.0.1:64361/oauth/callback?secret=s&redirect=https%3A%2F%2Fevil.example%2F")
	if err == nil || !strings.Contains(err.Error(), "不在允许范围") {
		t.Fatalf("unexpected error: %v", err)
	}
}
