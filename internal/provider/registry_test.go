package provider

import (
	"context"
	"errors"
	"testing"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(Echo{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(Echo{}); err == nil {
		t.Fatal("duplicate register should fail")
	}
	if _, ok := r.Get("echo"); !ok {
		t.Fatal("echo not found")
	}
}

func TestEchoChatAndStream(t *testing.T) {
	ctx := context.Background()
	req := &protocol.ChatRequest{Model: "echo", Messages: []protocol.ChatMessage{
		{Role: "user", Content: []byte(`"hi"`)},
	}}
	if _, err := (Echo{}).Chat(ctx, "echo", req); err != nil {
		t.Fatal(err)
	}
	chunks := 0
	if err := (Echo{}).ChatStream(ctx, "echo", req, func(c *protocol.StreamChunk) error {
		chunks++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if chunks != 3 {
		t.Fatalf("chunks=%d want 3", chunks)
	}
	if _, err := (Echo{}).Chat(ctx, "echo", nil); err == nil {
		t.Fatal(errors.New("nil request should fail"))
	}
}
