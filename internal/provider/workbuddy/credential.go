// Package workbuddy 实现 WorkBuddy 上游适配器（重写实现）。
// 本包只记录协议事实，不复制参考项目的受限代码文件。
package workbuddy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config 是 WorkBuddy Provider 配置。
type Config struct {
	// Enable 是否启用该 Provider。
	Enable bool `json:"enable"`
	// AuthDir 凭据目录；目录内每个 .json 文件是一个账号。
	AuthDir string `json:"auth_dir"`
	// ChatBaseCN CN 上游 base，默认 https://copilot.tencent.com。
	ChatBaseCN string `json:"chat_base_cn"`
	// ChatBaseGlobal 国际版上游 base，默认 https://www.workbuddy.ai。
	ChatBaseGlobal string `json:"chat_base_global"`
	// ClientVersion / CliVersion 用于构造 User-Agent，空则用内置默认。
	ClientVersion string `json:"client_version"`
	CliVersion    string `json:"cli_version"`
	// UserAgent 显式覆盖 User-Agent，空则按 realm 生成。
	UserAgent string `json:"user_agent"`
	// DeviceToken 全局设备 token；账号文件里的 device_token 优先。
	DeviceToken string `json:"device_token"`
	// Timeout 单次读取超时。
	Timeout time.Duration `json:"timeout"`
}

const (
	defaultChatBaseCN     = "https://copilot.tencent.com"
	defaultChatBaseGlobal = "https://www.workbuddy.ai"
	defaultClientVersion  = "5.5.4"
	defaultCliVersion     = "2.137.1"
	chatPath              = "/v2/chat/completions"
)

// DefaultConfig 返回默认配置。
func DefaultConfig() Config {
	return Config{
		ChatBaseCN:     defaultChatBaseCN,
		ChatBaseGlobal: defaultChatBaseGlobal,
		Timeout:        120 * time.Second,
	}
}

// Credential 是归一化后的单账号凭据。
// 注意：凭据只在内存中，不写入 all2api 的 state.json。
type Credential struct {
	AccessToken  string
	RefreshToken string // 仅解析用于识别，绝不注入聊天请求
	ExpiresAt    int64
	Domain       string
	Realm        string // "cn" 或 "global"
	UID          string
	EnterpriseID string
	Nickname     string
	DeviceToken  string
	FilePath     string
}

// LoadCredential 解析单个 auth JSON 文件。
func LoadCredential(path string) (*Credential, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取凭据文件失败: %w", err)
	}
	c, err := parseCredentialJSON(raw)
	if err != nil {
		return nil, err
	}
	c.FilePath = path
	return c, nil
}

// parseCredentialJSON 纯内存解析凭据 JSON（面板动态添加用，无需落盘）。
func parseCredentialJSON(raw []byte) (*Credential, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, fmt.Errorf("凭据 JSON 解析失败: %w", err)
	}
	var c Credential
	if _, nested := probe["auth"]; nested {
		var n struct {
			Auth struct {
				AccessToken  string `json:"accessToken"`
				RefreshToken string `json:"refreshToken"`
				ExpiresAt    int64  `json:"expiresAt"`
				Domain       string `json:"domain"`
				Realm        string `json:"realm"`
			} `json:"auth"`
			Account struct {
				UID          string `json:"uid"`
				EnterpriseID string `json:"enterpriseId"`
				Nickname     string `json:"nickname"`
			} `json:"account"`
			DeviceToken string `json:"device_token"`
		}
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, fmt.Errorf("嵌套凭据解析失败: %w", err)
		}
		c = Credential{
			AccessToken: n.Auth.AccessToken, RefreshToken: n.Auth.RefreshToken,
			ExpiresAt: n.Auth.ExpiresAt, Domain: n.Auth.Domain, Realm: n.Auth.Realm,
			UID: n.Account.UID, EnterpriseID: n.Account.EnterpriseID,
			Nickname: n.Account.Nickname, DeviceToken: n.DeviceToken,
		}
	} else {
		var f struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
			ExpiresAt    int64  `json:"expiresAt"`
			Domain       string `json:"domain"`
			Realm        string `json:"realm"`
			UID          string `json:"uid"`
			EnterpriseID string `json:"enterpriseId"`
			Nickname     string `json:"nickname"`
			DeviceToken  string `json:"device_token"`
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("扁平凭据解析失败: %w", err)
		}
		c = Credential{
			AccessToken: f.AccessToken, RefreshToken: f.RefreshToken,
			ExpiresAt: f.ExpiresAt, Domain: f.Domain, Realm: f.Realm,
			UID: f.UID, EnterpriseID: f.EnterpriseID,
			Nickname: f.Nickname, DeviceToken: f.DeviceToken,
		}
	}
	if strings.TrimSpace(c.AccessToken) == "" {
		return nil, fmt.Errorf("凭据缺少 accessToken")
	}
	if c.Realm == "" {
		if strings.Contains(strings.ToLower(c.Domain), "workbuddy.ai") {
			c.Realm = "global"
		} else {
			c.Realm = "cn"
		}
	}
	return &c, nil
}

// LoadCredentials 加载目录下所有 .json 凭据。
func LoadCredentials(dir string) ([]*Credential, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取凭据目录失败: %w", err)
	}
	var out []*Credential
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		c, err := LoadCredential(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// MaskUID 返回用于日志的安全账号标识。
func MaskUID(uid string) string {
	if uid == "" {
		return "-"
	}
	if len(uid) <= 6 {
		return strings.Repeat("*", len(uid))
	}
	return uid[:3] + "***" + uid[len(uid)-3:]
}
