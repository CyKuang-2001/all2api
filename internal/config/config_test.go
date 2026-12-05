package config

import (
	"os"
	"testing"
	"time"
)

func TestLoadDefault(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Listen != "127.0.0.1:18630" {
		t.Fatalf("listen=%s", cfg.Listen)
	}
}

func TestLoadAndValidate(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/config.json"
	body := `{"listen":"127.0.0.1:20000","data_file":"data/state.json","request_timeout":"30s","api_keys":["k1"]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RequestTimeout.Duration != 30*time.Second || len(cfg.APIKeys) != 1 {
		t.Fatalf("cfg=%+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestLoadCodeArtsConfig(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/config.json"
	body := `{"listen":"127.0.0.1:20000","data_file":"data/state.json","request_timeout":"30s","codearts":{"enable":true,"auth_dir":"/tmp/ca-auth","timeout":"45s"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.CodeArts.Enable || cfg.CodeArts.AuthDir != "/tmp/ca-auth" || cfg.CodeArts.Timeout.Duration != 45*time.Second {
		t.Fatalf("codearts cfg=%+v", cfg.CodeArts)
	}
}
