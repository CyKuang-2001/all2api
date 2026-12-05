//go:build windows

// 一次性真实验证脚本（不属于生产代码，Windows 专属——需 DPAPI 读取凭据）。
// 用途：验证 DPAPI 凭据读取 → 模型探测 → 最小聊天。
// 运行：bin/verify-live.exe（设 VERIFY_CHAT=1 才会真实聊天消耗积分）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
	"github.com/CyKuang-2001/all2api/internal/provider/codearts"
)

func main() {
	cfg := codearts.DefaultConfig()
	// 新版桌面端数据目录（CodeArts 桌面 App）；旧版 IDE 为 codearts-agent。
	cfg.UserDataDir = os.Getenv("CA_USER_DATA")
	if cfg.UserDataDir == "" {
		cfg.UserDataDir = `C:\Users\18097\AppData\Roaming\codearts`
	}

	// 1. DPAPI 读取
	sess, err := codearts.ReadDesktopSession(cfg.UserDataDir)
	if err != nil {
		fmt.Println("STEP1 DPAPI 读取失败:", err)
		os.Exit(1)
	}
	fmt.Println("STEP1 DPAPI 读取 OK: label=", sess.AccountLabel, " domain=", mask(sess.DomainID), " ak=", mask(sess.AccessKey), " expires=", sess.ExpiresAt.Format(time.RFC3339))
	fmt.Println("     sessionID=", sess.UpstreamSessionID(), " hasRefresh=", sess.HasRefresh())

	// 2. Provider 模型探测
	ca, err := codearts.New(codearts.Config{
		Endpoint: cfg.Endpoint, TokenEndpoint: cfg.TokenEndpoint,
		Timeout: 30 * time.Second,
	})
	if err != nil {
		fmt.Println("STEP2 Provider 创建失败:", err)
		os.Exit(1)
	}
	ca.SetSessionsForTesting([]*codearts.Session{sess})

	fmt.Println("STEP2 探测模型列表...")
	models := ca.Models()
	fmt.Println("STEP2 探测结果:", models)
	if len(models) == 0 {
		fmt.Println("STEP2 探测为空（可能凭据无效或上游限制）")
		if raw := ca.ProbeRawForTesting(); raw != nil {
			preview := string(raw)
			if len(preview) > 400 {
				preview = preview[:400]
			}
			fmt.Println("RAW_RESPONSE:", preview)
		} else {
			fmt.Println("RAW_RESPONSE: nil（HTTP 层错误，未读到 body 或被负缓存吞掉）")
		}
		// 重试一次探测（绕过负缓存观察第二次结果）
		fmt.Println("RETRY probe...")
		models2 := ca.Models()
		fmt.Println("RETRY result:", models2)
		if len(models2) > 0 {
			models = models2
		} else {
			os.Exit(2)
		}
	}

	// 3. 最小聊天（消耗积分！仅当 VERIFY_CHAT=1 时执行）
	if os.Getenv("VERIFY_CHAT") != "1" {
		fmt.Println("VERIFY_DONE_NO_CHAT（设置 VERIFY_CHAT=1 才会真实聊天消耗积分）")
		return
	}
	target := models[0]
	content, _ := json.Marshal("你好，请只回复一个字：好")
	fmt.Println("STEP3 最小聊天 model=", target, "（将消耗真实积分）...")
	resp, err := ca.Chat(context.Background(), target, &protocol.ChatRequest{
		Model:    target,
		Messages: []protocol.ChatMessage{{Role: "user", Content: content}},
	})
	if err != nil {
		fmt.Println("STEP3 聊天失败:", err)
		if raw := ca.ChatRawForTesting(); raw != nil {
			preview := string(raw)
			if len(preview) > 500 {
				preview = preview[:500]
			}
			fmt.Println("CHAT_RAW:", preview)
		}
		if hdrs := ca.LastHeadersForTesting(); hdrs != "" {
			fmt.Println("SENT_HEADERS:", hdrs)
		}
		os.Exit(3)
	}
	if len(resp.Choices) > 0 {
		fmt.Println("STEP3 聊天回复:", resp.Choices[0].Message.TextContent())
	}
	fmt.Println("VERIFY_DONE")
}

func mask(s string) string {
	if len(s) <= 6 {
		return "***"
	}
	return s[:3] + "***" + s[len(s)-3:]
}
