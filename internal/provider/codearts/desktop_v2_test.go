package codearts

import (
	"encoding/json"
	"testing"
	"time"
)

// TestParseDesktopV2 解析新版桌面端 secretStorage 明文 JSON。
func TestParseDesktopV2(t *testing.T) {
	priv := testPrivateJWK(t)
	plain, err := json.Marshal(map[string]any{
		"session": map[string]any{
			"id": "sid", "userId": "u1", "userName": "测试用户", "domainId": "d1",
			"accessKey": "AK2", "secretKey": "SK2", "securityToken": "ST2",
			"refreshToken": "RT2", "clientId": "codearts-agent",
			"expiresAt": "2030-01-01T00:00:00Z",
		},
		"loginContext": map[string]any{
			"pkcePair":    map[string]any{"codeChallenge": "cc", "codeVerifier": "CV2"},
			"dpopKeyPair": map[string]any{"privateKey": string(priv), "publicKey": `{"kty":"EC"}`},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := parseDesktopV2(plain)
	if err != nil {
		t.Fatal(err)
	}
	if s.AccessKey != "AK2" || s.SecretKey != "SK2" || s.SecurityToken != "ST2" {
		t.Fatalf("session fields: %+v", s)
	}
	if s.RefreshToken != "RT2" || s.CodeVerifier != "CV2" {
		t.Fatalf("refresh fields: %+v", s)
	}
	if len(s.DPoPPrivateJWK) == 0 {
		t.Fatal("dpop jwk not extracted")
	}
	if !s.HasRefresh() {
		t.Fatal("should be refreshable")
	}
	if !s.Valid(time.Minute) {
		t.Fatal("should be valid")
	}
	if s.DomainID != "d1" || s.AccountLabel != "测试用户" {
		t.Fatalf("label/domain: %+v", s)
	}
}

// jwkToString 已不需要：测试改用 json.Marshal 构造。

func TestParseDesktopV2MissingFields(t *testing.T) {
	if _, err := parseDesktopV2([]byte(`{"session":{"accessKey":"A"}}`)); err == nil {
		t.Fatal("missing secretKey should fail")
	}
}
