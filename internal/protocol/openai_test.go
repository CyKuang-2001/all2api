package protocol

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteError(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusUnauthorized, "invalid_request_error", "bad key")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"type":"invalid_request_error"`) {
		t.Fatalf("body=%s", rec.Body.String())
	}
}

func TestChatMessageTextContent(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"string", `"你好"`, "你好"},
		{"parts", `[{"type":"text","text":"a"},{"type":"text","text":"b"}]`, "ab"},
		{"empty", ``, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := ChatMessage{Content: []byte(tt.raw)}
			if got := m.TextContent(); got != tt.want {
				t.Fatalf("got=%q want=%q", got, tt.want)
			}
		})
	}
}

func TestWriteStreamChunkAndDone(t *testing.T) {
	rec := httptest.NewRecorder()
	chunk := &StreamChunk{ID: "c1", Choices: []StreamChoice{{Index: 0, Delta: ChatMessage{Role: "assistant"}}}}
	if err := WriteStreamChunk(rec, rec, chunk); err != nil {
		t.Fatalf("WriteStreamChunk: %v", err)
	}
	WriteStreamDone(rec, rec)
	if !strings.Contains(rec.Body.String(), "data: ") || !strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("body=%s", rec.Body.String())
	}
}
