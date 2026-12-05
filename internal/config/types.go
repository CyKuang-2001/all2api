package config

import (
	"encoding/json"
	"fmt"
	"time"
)

// Duration 兼容 "120s" 字符串与纳秒整数。
type Duration struct {
	time.Duration
}

// UnmarshalJSON 解析时长字符串或整数纳秒。
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		v, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("解析时长 %q 失败: %w", s, err)
		}
		d.Duration = v
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("时长必须是字符串或整数纳秒: %w", err)
	}
	d.Duration = time.Duration(n)
	return nil
}

// MarshalJSON 输出可读时长字符串。
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.Duration.String())
}

// WorkBuddyConfig 是 WorkBuddy Provider 配置。
type WorkBuddyConfig struct {
	Enable         bool     `json:"enable"`
	AuthDir        string   `json:"auth_dir"`
	ChatBaseCN     string   `json:"chat_base_cn"`
	ChatBaseGlobal string   `json:"chat_base_global"`
	ClientVersion  string   `json:"client_version"`
	CliVersion     string   `json:"cli_version"`
	UserAgent      string   `json:"user_agent"`
	DeviceToken    string   `json:"device_token"`
	Timeout        Duration `json:"timeout"`
}

// CodeArtsConfig 是 CodeArts Provider 配置。
type CodeArtsConfig struct {
	Enable          bool              `json:"enable"`
	AuthDir         string            `json:"auth_dir"`
	UserDataDir     string            `json:"user_data_dir"`
	Endpoint        string            `json:"endpoint"`
	TokenEndpoint   string            `json:"token_endpoint"`
	Timeout         Duration          `json:"timeout"`
	Models          []string          `json:"models"`
	IdentityHeaders map[string]string `json:"identity_headers"`
}

// Config 是 M4 启动配置。
type Config struct {
	Listen         string          `json:"listen"`
	DataFile       string          `json:"data_file"`
	RequestTimeout Duration        `json:"request_timeout"`
	LogLevel       string          `json:"log_level"`
	APIKeys        []string        `json:"api_keys"`
	AdminPassword  string          `json:"admin_password"`
	WorkBuddy      WorkBuddyConfig `json:"workbuddy"`
	CodeArts       CodeArtsConfig  `json:"codearts"`
}

// Default 返回默认配置。
func Default() Config {
	return Config{
		Listen:         "127.0.0.1:18630",
		DataFile:       "./data/state.json",
		RequestTimeout: Duration{120 * time.Second},
		LogLevel:       "info",
		APIKeys:        []string{},
		CodeArts: CodeArtsConfig{
			Endpoint:      "https://snap-access.cn-north-4.myhuaweicloud.com",
			TokenEndpoint: "https://sts.cn-north-4.myhuaweicloud.com/v1/oauth2/tokens",
			Timeout:       Duration{120 * time.Second},
			AuthDir:       "./auths/codearts",
			Models:        []string{"ca-glm-5.3", "ca-deepseek-v4.1-flash", "ca-openpangu-2.0-pro"},
			IdentityHeaders: map[string]string{
				"plugin-name": "codemate_vscode", "plugin-version": "26.9.902",
				"ide-name": "VSCode", "ide-version": "26.9.902",
			},
		},
	}
}
