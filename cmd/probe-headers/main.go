//go:build windows

// 一次性诊断：二分定位签名 401 的头部差异。
package main

import (
	"fmt"
	"os"

	"github.com/CyKuang-2001/all2api/internal/provider/codearts"
)

func main() {
	sess, err := codearts.ReadDesktopSession(os.Getenv("CA_USER_DATA"))
	if err != nil {
		fmt.Println("read:", err)
		os.Exit(1)
	}
	url := "https://snap-access.cn-north-4.myhuaweicloud.com/v1/model/builtin"
	// 用导出的诊断入口做头集合对比
	// 循环 5 次观察间歇性
	for i := 0; i < 3; i++ {
		b, _, err := codearts.ProbeWithHeadersForTesting(sess, url, map[string]string{
			"Content-Type": "application/json",
			"Agent-Type":   "PromptCenter",
		})
		if err != nil {
			fmt.Printf("min%d FAIL: %v\n", i, err)
		} else {
			fmt.Printf("min%d OK (%d bytes)\n", i, len(b))
		}
	}
	// 逐头二分
	base := map[string]string{
		"plugin-name": "codemate_vscode", "plugin-version": "26.9.902",
		"ide-name": "VSCode", "ide-version": "26.9.902",
		"app-id": "CodeAgent3.0", "X-Language": "zh-cn",
		"x-ot-client-type": "IDE", "x-ot-function": "agent-general",
		"Agent-Type":      "PromptCenter",
		"x-ot-session-id": sess.UpstreamSessionID(), "user-session-id": sess.UpstreamSessionID(),
		"x-ot-trace-id": codearts.RandomHex(16), "x-ot-span-id": codearts.RandomHex(8),
		"x-snap-traceid":   codearts.RandomHex(16),
		"user-msg-id":      "msg_" + codearts.RandomHex(16),
		"X-Security-token": sess.SecurityToken,
	}
	try := func(name string, extra map[string]string) {
		h := map[string]string{}
		for k, v := range base {
			h[k] = v
		}
		for k, v := range extra {
			h[k] = v
		}
		if _, _, err := codearts.ProbeWithHeadersForTesting(sess, url, h); err != nil {
			fmt.Printf("%-14s FAIL\n", name)
		} else {
			fmt.Printf("%-14s OK\n", name)
		}
	}
	try("base", nil)
	try("+created-time", map[string]string{"created-time": "2026-12-05T10:00:00+08:00"})
	try("+createdZ", map[string]string{"created-time": "2026-12-05T02:00:00Z"})
	// POST chat 对照（最小头 + 中文 body，复刻 verify-live）
	chatURL := "https://snap-access.cn-north-4.myhuaweicloud.com/api/v2/chat/completions"
	chatBody := []byte(`{"model":"GLM-5.2","messages":[{"role":"user","content":"你好，请只回复一个字：好"}]}`)
	// Provider 全量头复刻（POST chat 形态，精确对齐 verify-live 打印的 22 头）
	fullPost := map[string]string{
		"Content-Type": "application/json", "Agent-Type": "PromptCenter",
		"plugin-name": "codemate_vscode", "plugin-version": "26.9.902",
		"ide-name": "VSCode", "ide-version": "26.9.902",
		"app-id": "CodeAgent3.0", "X-Language": "zh-cn",
		"x-ot-client-type": "IDE", "x-ot-function": "agent-general",
		"x-ot-session-id": sess.UpstreamSessionID(), "user-session-id": sess.UpstreamSessionID(),
		"x-ot-trace-id": codearts.RandomHex(16), "x-ot-span-id": codearts.RandomHex(8),
		"x-snap-traceid": codearts.RandomHex(16),
		"user-msg-id":    "msg_" + codearts.RandomHex(16),
		"created-time":   "2026-12-05T02:00:00Z",
		"model-id":       "GLM-5.2", "model-name": "GLM-5.2",
		"X-Security-token": sess.SecurityToken,
		"X-Request-Id":     codearts.RandomHex(16),
	}
	// 连发 3 次 POST 观察间歇性（中文 body，复刻 verify-live）
	for i := 0; i < 3; i++ {
		fullPost["user-msg-id"] = "msg_" + codearts.RandomHex(16)
		fullPost["X-Request-Id"] = codearts.RandomHex(16)
		signedFull, err := codearts.SignForTesting(sess, "POST", chatURL, chatBody, fullPost)
		if err != nil {
			fmt.Println("sign fail:", err)
			os.Exit(1)
		}
		respFull, herrFull := codearts.PostForTesting(chatURL, chatBody, signedFull)
		if herrFull != nil {
			fmt.Printf("POST%d FAIL: %v\n", i, herrFull)
		} else {
			fmt.Printf("POST%d OK, %d bytes\n", i, len(respFull))
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
