package workbuddy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCredentialNested(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	body := `{"auth":{"accessToken":"at1","refreshToken":"rt1","expiresAt":1800000000,"domain":"www.codebuddy.cn","realm":"cn"},"account":{"uid":"u-123456789","nickname":"n"},"device_token":"dt"}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadCredential(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.AccessToken != "at1" || c.UID != "u-123456789" || c.Realm != "cn" || c.DeviceToken != "dt" {
		t.Fatalf("cred=%+v", c)
	}
	if MaskUID(c.UID) != "u-1***789" {
		t.Fatalf("mask=%s", MaskUID(c.UID))
	}
}

func TestLoadCredentialFlatGlobal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.json")
	body := `{"accessToken":"at2","domain":"www.workbuddy.ai","uid":"g1"}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadCredential(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Realm != "global" {
		t.Fatalf("realm=%s", c.Realm)
	}
}

func TestLoadCredentialMissingToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	if err := os.WriteFile(path, []byte(`{"uid":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCredential(path); err == nil {
		t.Fatal("missing token should fail")
	}
}
