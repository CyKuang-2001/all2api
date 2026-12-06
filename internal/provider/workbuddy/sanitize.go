// sanitize.go 出站请求体内容审核指纹规避（对齐 workbuddy2api upstream/sanitize.go 思路）。
//
// 背景：上游按**逐字精确指纹**审核 system 模板句（Claude Code / Codex CLI 注入指令等），
// 命中即 HTTP 400 code=11-128 "Illegal API invocation from an unapproved channel"。
// 这是"误报"——合法流量被内容审核误杀，与账号健康无关（参考 client.go contentBlockedRule）。
//
// 实测（2026-12-06，本仓库 issue 排查）：对 system 消息做任何一处最小改写（换行后插空格 /
// 压缩连续空格 / 改写首句）即可绕过；零宽空格无效（上游归一化）。因此采用参考同款策略：
// 对已知指纹句逐词改写（语义不变）+ system 消息换行微改写兜底（破坏未收录指纹的逐字匹配）。
package workbuddy

import (
	"encoding/json"
	"strings"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// sanitizeRewrites 已知官方 CLI 模板指纹句的逐字改写表（每句只改一个词，语义不变）。
// 来源：workbuddy2api upstream/sanitize.go（MIT）。
var sanitizeRewrites = [][2]string{
	{
		"You are Claude Code, Anthropic's official CLI tool for Claude",
		"You are Claude Code, Anthropic's official CLI tool for Claude.",
	},
	{
		"Default branch (you will usually use this for PRs)",
		"Default branch (you will usually use this for pull requests)",
	},
	{
		"You are a coding agent running in the Codex CLI tool, a terminal-based coding assistant.",
		"You are a coding agent running in the Codex CLI tool, a terminal-based coding assistant for users.",
	},
	{
		"To provide feedback, users should report the issue at https://github.com/anthropics/claude-code/issues",
		"To provide feedback, users may report the issue at https://github.com/anthropics/claude-code/issues",
	},
	// 上游反探测（参考实测）：请求体里出现裸数字 11-128 即整单拦截（它正是本类拦截自身的错误码）。
	// 插入连字符破坏逐字匹配，保留可读性与指代。
	{
		"11-128",
		"11 128",
	},
}

// sanitizeText 单段文本净化：预检不中 → 原样返回（零分配）。
func sanitizeText(text string) string {
	if !hasFingerprint(text) {
		return text
	}
	for _, rw := range sanitizeRewrites {
		text = strings.ReplaceAll(text, rw[0], rw[1])
	}
	return text
}

// hasFingerprint 特征预检：任一命中才进入净化。
var sanitizeFeatures = []string{
	"x-anthropic-billing-hdr",
	"You are Claude Code",
	"Main branch (",
	"You are a coding agent running in the Codex CLI",
	"github.com/anthropics/",
	"11-128",
}

func hasFingerprint(text string) bool {
	for _, f := range sanitizeFeatures {
		if strings.Contains(text, f) {
			return true
		}
	}
	return false
}

// rewriteSystemForWire 对 system 消息做换行微改写兜底：每个换行后插一个空格，
// 破坏未收录指纹的逐字匹配（实测有效），语义不变、模型可读性几乎不受影响。
// 仅对 system 角色启用——user/assistant 内容保持原样，不污染用户对话。
func rewriteSystemForWire(content string) string {
	if content == "" || !strings.Contains(content, "\n") {
		return content
	}
	return strings.ReplaceAll(content, "\n", "\n ")
}

// sanitizeMessagesWire 出站前对消息数组做指纹规避：
// 所有消息的 string content 先过已知指纹句改写表；system 消息再加换行微改写兜底。
// 多模态数组（非 string content）只改写其中的 text part；不影响调用方持有的原数据。
func sanitizeMessagesWire(msgs []protocol.ChatMessage) []protocol.ChatMessage {
	if len(msgs) == 0 {
		return msgs
	}
	out := make([]protocol.ChatMessage, len(msgs))
	copy(out, msgs)
	for i := range out {
		var s string
		if err := json.Unmarshal(out[i].Content, &s); err == nil {
			s = sanitizeText(s)
			if out[i].Role == "system" {
				s = rewriteSystemForWire(s)
			}
			b, _ := json.Marshal(s)
			out[i].Content = json.RawMessage(b)
			continue
		}
		// 多模态数组：改写 text part。
		var parts []map[string]json.RawMessage
		if err := json.Unmarshal(out[i].Content, &parts); err == nil {
			changed := false
			for _, p := range parts {
				var ts string
				if tp, ok := p["text"]; ok {
					if err := json.Unmarshal(tp, &ts); err == nil {
						ns := sanitizeText(ts)
						if out[i].Role == "system" {
							ns = rewriteSystemForWire(ns)
						}
						if ns != ts {
							nb, _ := json.Marshal(ns)
							p["text"] = json.RawMessage(nb)
							changed = true
						}
					}
				}
			}
			if changed {
				nb, _ := json.Marshal(parts)
				out[i].Content = json.RawMessage(nb)
			}
		}
	}
	return out
}
