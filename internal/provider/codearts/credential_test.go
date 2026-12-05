package codearts

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const sampleSessionJSON = `{
  "account": {"label": "测试账号"},
  "domainId": "domain-123",
  "accessKey": "AK-TEST",
  "secretKey": "SK-TEST",
  "securitytoken": "STS-TEST",
  "refresh_token": "RT-TEST",
  "expires_at": "2030-01-01T00:00:00Z",
  "loginContext": {
    "pkcePair": {"codeVerifier": "VERIFIER"},
    "dpopKeyPair": {
      "privateKeyJwk": {"kty":"EC","crv":"P-256","x":"x1","y":"y1","d":"d1"},
      "publicKeyJwk": {"kty":"EC","crv":"P-256","x":"x1","y":"y1"}
    }
  }
}`

func writeCredFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAKSKCredential(t *testing.T) {
	dir := t.TempDir()
	writeCredFile(t, dir, "ak.json", `{"credential_kind":"aksk","access_key":"AK1","secret_key":"SK1","account_label":"ak"}`)
	creds, err := LoadCredentials(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 1 {
		t.Fatalf("creds=%d", len(creds))
	}
	s := creds[0]
	if s.CredentialKind != CredentialKindAKSK || s.AccessKey != "AK1" || s.SecretKey != "SK1" {
		t.Fatalf("session=%+v", s)
	}
	if !s.Valid(0) {
		t.Fatal("aksk should always be valid")
	}
	if s.HasRefresh() {
		t.Fatal("aksk should not refresh")
	}
}

func TestSessionJSONCredential(t *testing.T) {
	dir := t.TempDir()
	writeCredFile(t, dir, "sess.json", sampleSessionJSON)
	creds, err := LoadCredentials(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 1 {
		t.Fatalf("creds=%d", len(creds))
	}
	s := creds[0]
	if s.AccountLabel != "测试账号" || s.DomainID != "domain-123" || s.AccessKey != "AK-TEST" {
		t.Fatalf("session=%+v", s)
	}
	if s.SecurityToken != "STS-TEST" || s.RefreshToken != "RT-TEST" || s.CodeVerifier != "VERIFIER" {
		t.Fatalf("session=%+v", s)
	}
	if len(s.DPoPPrivateJWK) == 0 || len(s.DPoPPublicJWK) == 0 {
		t.Fatal("dpop jwk missing")
	}
	if s.CredentialKind == CredentialKindAKSK {
		t.Fatal("session json should be STS kind")
	}
	if !s.HasRefresh() {
		t.Fatal("should have refresh materials")
	}
	if !s.Valid(time.Minute) {
		t.Fatal("should be valid")
	}
}

func TestUpstreamSessionID(t *testing.T) {
	s1 := &Session{DomainID: "d1", AccessKey: "ak1"}
	s2 := &Session{DomainID: "d1", AccessKey: "ak2"}
	id1 := s1.UpstreamSessionID()
	if id1 != s1.UpstreamSessionID() {
		t.Fatal("not stable")
	}
	if id1 == s2.UpstreamSessionID() {
		t.Fatal("different keys should differ")
	}
	if id1[:4] != "ses_" {
		t.Fatalf("prefix=%s", id1[:4])
	}
	fallback := (&Session{AccountLabel: "lbl"}).UpstreamSessionID()
	if fallback == "" {
		t.Fatal("fallback empty")
	}
}

func TestSaveSessionAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.json")
	s := &Session{AccessKey: "AK", SecretKey: "SK", CredentialKind: CredentialKindAKSK}
	if err := SaveSessionAtomic(p, s); err != nil {
		t.Fatal(err)
	}
	creds, err := LoadCredentials(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 1 || creds[0].AccessKey != "AK" {
		t.Fatalf("creds=%+v", creds)
	}
}

func TestExpiredSTSNotValid(t *testing.T) {
	s := &Session{AccessKey: "A", SecretKey: "B", ExpiresAt: time.Now().Add(-time.Hour)}
	if s.Valid(0) {
		t.Fatal("expired session must be invalid")
	}
}
