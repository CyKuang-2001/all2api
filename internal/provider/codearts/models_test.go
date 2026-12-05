package codearts

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResolveModel(t *testing.T) {
	if got := trimCAPrefix("ca-glm-5.3"); got != "glm-5.3" {
		t.Fatalf("got=%s", got)
	}
	if got := trimCAPrefix("glm-5.3"); got != "glm-5.3" {
		t.Fatalf("bare got=%s", got)
	}
	if got := trimCAPrefix("ca-"); got != "ca-" {
		t.Fatalf("prefix-only got=%s", got)
	}
}

func TestModelsProbeSuccess(t *testing.T) {
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/v1/model/builtin") {
			t.Errorf("path=%s", r.URL.Path)
		}
		// 上游只下发 2 个模型；兜底默认有 3 个，数量差异可区分探测与兜底。
		fmt.Fprint(w, `{"models":[{"id":"glm-5.3"},{"id":"GLM-5.2"}]}`)
	})
	defer srv.Close()

	models := p.Models()
	if len(models) != 2 {
		t.Fatalf("models=%v want 2 probed", models)
	}
	if models[0] != "ca-glm-5.3" || models[1] != "ca-GLM-5.2" {
		t.Fatalf("models=%v", models)
	}
}

func TestModelsFallbackOnProbeFailure(t *testing.T) {
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error_code":"APIG.1002"}`)
	})
	defer srv.Close()
	models := p.Models()
	if len(models) == 0 {
		t.Fatal("fallback models empty")
	}
	for _, m := range models {
		if !strings.HasPrefix(m, "ca-") {
			t.Fatalf("fallback model without prefix: %s", m)
		}
	}
}

func TestModelsFallbackWithoutCredentials(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.Endpoint = srv.URL
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	models := p.Models()
	if len(models) == 0 {
		t.Fatal("no fallback without credentials")
	}
}

func TestChatUsesUpstreamModel(t *testing.T) {
	var gotModelHeader, gotBodyModel string
	p, srv := newTransportProvider(t, func(w http.ResponseWriter, r *http.Request) {
		gotModelHeader = r.Header.Get("Model-Id")
		fmt.Fprint(w, sseBody)
		_ = gotBodyModel
	})
	defer srv.Close()
	resp, err := p.Chat(context.Background(), "ca-deepseek-v4.1-flash", chatReq())
	if err != nil {
		t.Fatal(err)
	}
	if gotModelHeader != "deepseek-v4.1-flash" {
		t.Fatalf("header model=%s", gotModelHeader)
	}
	if resp.Model != "ca-deepseek-v4.1-flash" {
		t.Fatalf("public model=%s", resp.Model)
	}
}
