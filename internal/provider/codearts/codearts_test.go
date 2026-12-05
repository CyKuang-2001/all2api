package codearts

import "testing"

func TestProviderNameAndDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Endpoint == "" || cfg.TokenEndpoint == "" {
		t.Fatalf("default endpoints empty: %+v", cfg)
	}
	p := &Provider{cfg: cfg}
	if p.Name() != "codearts" {
		t.Fatalf("name=%s", p.Name())
	}
}
