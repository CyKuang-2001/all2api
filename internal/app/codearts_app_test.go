package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CyKuang-2001/all2api/internal/config"
)

func writeCodeArtsAKSK(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"credential_kind":"aksk","access_key":"AK1","secret_key":"SK1","account_label":"ak"}`
	if err := os.WriteFile(filepath.Join(dir, "ak.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBuildWithCodeArts(t *testing.T) {
	dir := t.TempDir()
	authDir := filepath.Join(dir, "auths")
	writeCodeArtsAKSK(t, authDir)

	cfg := config.Default()
	cfg.DataFile = filepath.Join(dir, "state.json")
	cfg.CodeArts.Enable = true
	cfg.CodeArts.AuthDir = authDir

	a, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if _, ok := a.Registry.Get("codearts"); !ok {
		t.Fatal("codearts provider not registered")
	}
	found := false
	for _, m := range a.State.Models {
		if m.Name == "ca-glm-5.3" && m.Provider == "codearts" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ca-glm-5.3 not in state: %+v", a.State.Models)
	}
}

func TestBuildWithCodeArtsNoCredentials(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataFile = filepath.Join(dir, "state.json")
	cfg.CodeArts.Enable = true
	cfg.CodeArts.AuthDir = filepath.Join(dir, "empty-auths")

	a, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build should not fail without credentials: %v", err)
	}
	if _, ok := a.Registry.Get("codearts"); !ok {
		t.Fatal("codearts provider not registered")
	}
}
