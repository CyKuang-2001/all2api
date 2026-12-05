package codearts

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSaveSessionRoundTrip 复现审查 C1：续期写回的 JSON 必须能被
// LoadCredentials 重新解析（snake_case 与 camelCase 往返兼容），
// 且 refresh 材料（DPoP/PKCE）不能丢失。
func TestSaveSessionRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.json")
	original := &Session{
		AccountLabel:   "acct",
		DomainID:       "d1",
		AccessKey:      "AK-OLD",
		SecretKey:      "SK-OLD",
		SecurityToken:  "ST-OLD",
		RefreshToken:   "RT-OLD",
		CodeVerifier:   "CV-OLD",
		DPoPPrivateJWK: testPrivateJWK(t),
		ExpiresAt:      time.Now().Add(-time.Hour),
	}
	original.SourcePath = path
	if err := SaveSessionAtomic(path, original); err != nil {
		t.Fatal(err)
	}

	// 模拟续期后写回。
	original.AccessKey = "AK-NEW"
	original.SecretKey = "SK-NEW"
	original.SecurityToken = "ST-NEW"
	original.RefreshToken = "RT-NEW"
	original.ExpiresAt = time.Now().Add(time.Hour)
	if err := SaveSessionAtomic(path, original); err != nil {
		t.Fatal(err)
	}

	// 重启场景：重新加载目录必须成功且字段完整。
	creds, err := LoadCredentials(dir)
	if err != nil {
		t.Fatalf("round-trip load failed: %v", err)
	}
	if len(creds) != 1 {
		t.Fatalf("creds=%d", len(creds))
	}
	s := creds[0]
	if s.AccessKey != "AK-NEW" || s.SecretKey != "SK-NEW" || s.SecurityToken != "ST-NEW" {
		t.Fatalf("credentials lost: %+v", s)
	}
	if s.RefreshToken != "RT-NEW" || s.CodeVerifier != "CV-OLD" {
		t.Fatalf("refresh materials lost: %+v", s)
	}
	if len(s.DPoPPrivateJWK) == 0 {
		t.Fatal("dpop private jwk lost")
	}
	if !s.HasRefresh() {
		t.Fatal("round-trip session should still be refreshable")
	}
}

// TestSessionJSONStillParsed 确保 snake_case 往返格式不破坏参考
// camelCase session JSON 的解析（回归保护）。
func TestSessionJSONStillParsed(t *testing.T) {
	dir := t.TempDir()
	writeCredFile(t, dir, "ref.json", sampleSessionJSON)
	creds, err := LoadCredentials(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 1 || creds[0].AccessKey != "AK-TEST" {
		t.Fatalf("creds=%+v", creds)
	}
}

var _ = os.Getpid // 保持 os 引用
