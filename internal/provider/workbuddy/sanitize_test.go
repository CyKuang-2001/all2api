package workbuddy

import (
	"encoding/json"
	"testing"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// 回归：11-128 内容审核规避——system 指纹句出站前被改写、user 内容不动。
func TestSanitizeMessagesWireRewritesSystem(t *testing.T) {
	msgs := []protocol.ChatMessage{
		{Role: "system", Content: json.RawMessage(`"` + `You are Claude Code, Anthropic's official CLI tool for Claude\nFollow rules.` + `"`)},
		{Role: "user", Content: json.RawMessage(`"你好"`)},
	}
	out := sanitizeMessagesWire(msgs)
	var sysOut, userOut string
	if err := json.Unmarshal(out[0].Content, &sysOut); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out[1].Content, &userOut); err != nil {
		t.Fatal(err)
	}
	if sysOut == rawString(t, msgs[0].Content) {
		t.Fatal("system 内容未被改写")
	}
	if !containsAll(sysOut, []string{"CLI tool for Claude.", "\n "}) {
		t.Fatalf("system 改写不符合预期: %q", sysOut)
	}
	if userOut != "你好" {
		t.Fatalf("user 内容被污染: %q", userOut)
	}
}

func containsAll(s string, subs []string) bool {
	for _, sub := range subs {
		if !contains(s, sub) {
			return false
		}
	}
	return true
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

func rawString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// 裸 11-128 数字必须被改写（参考实测：请求体出现该数字即整单拦截）。
func TestSanitizeRewrites11Dash128(t *testing.T) {
	got := sanitizeText("错误码 11-128 出现了")
	if contains(got, "11-128") {
		t.Fatalf("11-128 未被改写: %q", got)
	}
}

// 无指纹的普通文本必须原样返回（零分配路径）。
func TestSanitizeLeavesNormalText(t *testing.T) {
	const s = "普通文本 without fingerprints"
	if got := sanitizeText(s); got != s {
		t.Fatalf("普通文本被改写: %q", got)
	}
}
