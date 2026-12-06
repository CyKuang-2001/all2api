package workbuddy

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// stableID 按 uid + 用途派生 36 hex 稳定标识，跨重启恒定。
// 这是协议事实的实现，不使用参考项目函数名或代码。
func stableID(uid, purpose string) string {
	sum := sha256.Sum256([]byte("all2api:workbuddy:" + purpose + ":" + uid))
	return hex.EncodeToString(sum[:18])
}

// newID 生成 32 hex 随机标识（用 crypto/rand）。
func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := randRead(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// userAgentFor 按 realm 生成三段式 User-Agent。
func (p *Provider) userAgentFor(c *Credential) string {
	if p.cfg.UserAgent != "" {
		return p.cfg.UserAgent
	}
	clientVer := p.cfg.ClientVersion
	if clientVer == "" {
		clientVer = defaultClientVersion
	}
	cliVer := p.cfg.CliVersion
	if cliVer == "" {
		cliVer = defaultCliVersion
	}
	platform := "WorkBuddy"
	if c.Realm == "global" {
		platform = "WorkBuddy AI"
	}
	return "WorkBuddy/" + clientVer + " " + platform + "/" + clientVer + " CLI/" + cliVer
}

// chatBaseFor 返回该账号的上游 base。
func (p *Provider) chatBaseFor(c *Credential) string {
	if c.Realm == "global" {
		if p.cfg.ChatBaseGlobal != "" {
			return strings.TrimRight(p.cfg.ChatBaseGlobal, "/")
		}
		return defaultChatBaseGlobal
	}
	if p.cfg.ChatBaseCN != "" {
		return strings.TrimRight(p.cfg.ChatBaseCN, "/")
	}
	return defaultChatBaseCN
}

// originFor 返回 Origin/Referer 的域。
func originFor(c *Credential) string {
	if c.Realm == "global" {
		return "https://www.workbuddy.ai"
	}
	return "https://www.codebuddy.cn"
}

// applyHeaders 按协议事实构造出站聊天请求头。
// 安全红线：绝不注入 X-Refresh-Token。
func (p *Provider) applyHeaders(req *http.Request, c *Credential, conversationID string) error {
	h := req.Header
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json, text/event-stream")
	h.Set("X-Requested-With", "XMLHttpRequest")
	origin := originFor(c)
	h.Set("Origin", origin)
	h.Set("Referer", origin+"/")
	h.Set("User-Agent", p.userAgentFor(c))
	h.Set("X-CodeBuddy-Request", "1")
	if c.Realm == "global" {
		h.Set("Accept-Language", "en-US")
	} else {
		h.Set("Accept-Language", "zh-CN")
	}
	// 认证头
	if c.AccessToken != "" {
		h.Set("Authorization", "Bearer "+c.AccessToken)
	} else {
		h.Set("X-No-Authorization", "1")
	}
	// 用户标识头
	if c.UID != "" {
		h.Set("X-User-Id", c.UID)
		h.Set("X-Machine-ID", stableID(c.UID, "machine"))
		h.Set("X-Session-ID", stableID(c.UID, "session"))
	} else {
		h.Set("X-No-User-Id", "1")
	}
	// 企业与域头：CN 与 global 分流
	if c.Realm == "global" {
		h.Set("X-No-Enterprise-Id", "1")
		h.Set("X-Domain", "www.workbuddy.ai")
	} else {
		if c.EnterpriseID != "" {
			h.Set("X-Enterprise-Id", c.EnterpriseID)
		} else {
			h.Set("X-No-Enterprise-Id", "1")
		}
		if c.Domain != "" {
			h.Set("X-Domain", c.Domain)
		} else {
			h.Set("X-No-Department-Info", "1")
		}
	}
	// 设备 token：账号优先，其次全局配置
	deviceToken := c.DeviceToken
	if deviceToken == "" {
		deviceToken = p.cfg.DeviceToken
	}
	if deviceToken != "" {
		h.Set("X-Device-Token", deviceToken)
	}
	// 用量归属头：对齐官方桌面端 banner 白名单头组（参考 workbuddy2api injectAttribution）——
	// X-IDE-Name/Type/Product 同值，X-IDE-Version 必须与 UA 客户端版本段一致
	// （缺版本号会被上游按"未批准渠道"风控，11-128）。
	name := "WorkBuddy"
	h.Set("X-Agent-Purpose", "conversation")
	h.Set("X-IDE-Name", name)
	h.Set("X-IDE-Type", name)
	h.Set("X-IDE-Version", p.clientVersion())
	h.Set("X-Product", name)
	// 会话头族
	convReqID, err := newID()
	if err != nil {
		return fmt.Errorf("生成会话请求 ID 失败: %w", err)
	}
	msgID, err := newID()
	if err != nil {
		return fmt.Errorf("生成消息 ID 失败: %w", err)
	}
	if conversationID != "" {
		h.Set("X-Conversation-ID", conversationID)
	}
	h.Set("X-Conversation-Request-ID", convReqID)
	h.Set("X-Root-Request-ID", convReqID)
	h.Set("X-Conversation-Message-ID", msgID)
	h.Set("X-Request-ID", msgID)
	h.Set("X-Trace-ID", convReqID)
	// B3 链路藏头（对齐参考 injectConversationHeaders）。
	h.Set("X-B3-TraceId", convReqID)
	h.Set("X-B3-SpanId", msgID[:16])
	h.Set("X-B3-Sampled", "1")
	return nil
}

// clientVersion 返回归属头/UA 用的客户端版本（配置覆盖，默认 5.5.4）。
func (p *Provider) clientVersion() string {
	if p.cfg.ClientVersion != "" {
		return p.cfg.ClientVersion
	}
	return defaultClientVersion
}

// randRead 是 rand.Read 的包装，便于测试替换。
var randRead = rand.Read

// prepareBody 把对外 ChatRequest 改写为上游请求体。
// 协议事实：上游强制 stream:true；max_completion_tokens 翻译为 max_tokens；
// 缺 stream_options 时补 include_usage；tool_choice 对象归一为字符串。
// 出站前对 messages 做审核指纹规避（sanitize.go，对齐 workbuddy2api 同名机制）。
func prepareBody(req *protocol.ChatRequest) ([]byte, error) {
	obj := map[string]any{
		"model":    req.Model,
		"messages": sanitizeMessagesWire(req.Messages),
		"stream":   true,
	}
	if _, ok := obj["stream_options"]; !ok {
		obj["stream_options"] = map[string]any{"include_usage": true}
	}
	if req.Temperature != nil {
		obj["temperature"] = *req.Temperature
	}
	if req.MaxTokens != nil {
		obj["max_tokens"] = *req.MaxTokens
	}
	// 归一 tool_choice：如果客户端传的是对象，取第一个可用值转字符串。
	if tc, ok := requestExtra(req, "tool_choice"); ok {
		switch v := tc.(type) {
		case string:
			obj["tool_choice"] = v
		case map[string]any:
			if name, _ := v["name"].(string); name != "" {
				obj["tool_choice"] = name
			} else {
				obj["tool_choice"] = "auto"
			}
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("序列化上游请求体失败: %w", err)
	}
	return b, nil
}

// requestExtra 占位：M1 的 ChatRequest 尚无 Extra 字段，返回 false。
// M2 只按已知字段改写，避免为未知字段提前抽象。
func requestExtra(req *protocol.ChatRequest, key string) (any, bool) {
	if req == nil {
		return nil, false
	}
	return nil, false
}

// injectPromptCacheKey 注入上游 prompt_cache_key（对齐 workbuddy2api InjectPromptCacheKey，P0）。
// 官方客户端每个请求都带该字段；缺失是"非官方渠道"的显著特征之一。
// key = "wb2a-<uid前8>-<sha256(uid|conversationID)[:16]hex>"。
func injectPromptCacheKey(obj map[string]any, uid, conversationID string) {
	if existing, ok := obj["prompt_cache_key"].(string); ok && existing != "" {
		return
	}
	uid8 := uid
	if len(uid8) > 8 {
		uid8 = uid8[:8]
	}
	if uid8 == "" {
		uid8 = "-"
	}
	sum := sha256.Sum256([]byte(uid + "|" + conversationID))
	convHex := hex.EncodeToString(sum[:16])
	obj["prompt_cache_key"] = "wb2a-" + uid8 + "-" + convHex
}
