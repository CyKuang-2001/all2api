package codearts

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

func TestStreamFramesPreservesReasoningToolCallsAndUsage(t *testing.T) {
	input := strings.Join([]string{
		`data: {"id":"cmpl-1","model":"deepseek-v4.1-flash-1017","created":1,"choices":[{"index":0,"delta":{"reasoning_content":"先分析"}}]}`,
		`data: {"id":"cmpl-1","model":"deepseek-v4.1-flash-1017","created":1,"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
		`data: {"id":"cmpl-1","model":"deepseek-v4.1-flash-1017","created":1,"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}`,
		`data: [DONE]`,
		"",
	}, "\n")

	var chunks []*protocol.StreamChunk
	frames, err := streamFrames(strings.NewReader(input), func(chunk *protocol.StreamChunk) error {
		chunks = append(chunks, chunk)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if frames != 3 || len(chunks) != 3 {
		t.Fatalf("frames=%d chunks=%d, want 3 each", frames, len(chunks))
	}

	if chunks[0].Choices[0].Delta.ReasoningContent != "先分析" {
		t.Errorf("reasoning_content=%q", chunks[0].Choices[0].Delta.ReasoningContent)
	}
	if len(chunks[1].Choices[0].Delta.ToolCalls) != 1 {
		t.Fatalf("tool_calls=%+v", chunks[1].Choices[0].Delta.ToolCalls)
	}
	toolCall := chunks[1].Choices[0].Delta.ToolCalls[0]
	if toolCall.Index == nil || *toolCall.Index != 0 || toolCall.ID != "call-1" || toolCall.Function.Name != "read_file" || toolCall.Function.Arguments != `{"path":` {
		t.Errorf("tool call not preserved: %+v", toolCall)
	}
	if chunks[2].Usage == nil || chunks[2].Usage.PromptTokens != 12 || chunks[2].Usage.CompletionTokens != 3 {
		t.Errorf("usage not preserved: %+v", chunks[2].Usage)
	}
}

func TestAggregatePreservesReasoningAndAssemblesToolCalls(t *testing.T) {
	input := strings.Join([]string{
		`data: {"id":"cmpl-2","created":1,"choices":[{"index":0,"delta":{"reasoning_content":"计划"}}]}`,
		`data: {"id":"cmpl-2","created":1,"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-2","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
		`data: {"id":"cmpl-2","created":1,"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"README.md\"}"}}]},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		"",
	}, "\n")

	response, err := aggregate(strings.NewReader(input), "ca-deepseek-v4.1-flash-1017")
	if err != nil {
		t.Fatal(err)
	}
	message := response.Choices[0].Message
	if message.ReasoningContent != "计划" {
		t.Errorf("reasoning_content=%q", message.ReasoningContent)
	}
	if len(message.ToolCalls) != 1 {
		t.Fatalf("tool_calls=%+v", message.ToolCalls)
	}
	call := message.ToolCalls[0]
	if call.ID != "call-2" || call.Function.Name != "read_file" || call.Function.Arguments != `{"path":"README.md"}` {
		t.Errorf("aggregated tool call=%+v", call)
	}
	if response.Choices[0].FinishReason != "tool_calls" {
		t.Errorf("finish_reason=%q", response.Choices[0].FinishReason)
	}

	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"tool_calls"`) || !strings.Contains(string(encoded), `"reasoning_content":"计划"`) {
		t.Errorf("response omitted structured output: %s", encoded)
	}
}
