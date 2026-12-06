// Package codearts 实现 CodeArts 上游适配器。
package codearts

import "time"

const (
	defaultEndpoint      = "https://snap-access.cn-north-4.myhuaweicloud.com"
	defaultTokenEndpoint = "https://sts.cn-north-4.myhuaweicloud.com/v1/oauth2/tokens"
)

// Config 是 CodeArts Provider 配置。
type Config struct {
	Enable          bool              `json:"enable"`
	AuthDir         string            `json:"auth_dir"`
	CallbackPort    int               `json:"callback_port,omitempty"`
	UserDataDir     string            `json:"user_data_dir"`
	Endpoint        string            `json:"endpoint"`
	TokenEndpoint   string            `json:"token_endpoint"`
	Timeout         time.Duration     `json:"timeout"`
	Models          []string          `json:"models"`
	IdentityHeaders map[string]string `json:"identity_headers"`
}

// DefaultConfig 返回默认配置。
func DefaultConfig() Config {
	return Config{
		AuthDir:       "./auths/codearts",
		Endpoint:      defaultEndpoint,
		TokenEndpoint: defaultTokenEndpoint,
		Timeout:       120 * time.Second,
		Models: []string{
			"ca-glm-5.3",
			"ca-deepseek-v4.1-flash",
			"ca-openpangu-2.0-pro",
		},
		IdentityHeaders: map[string]string{
			"plugin-name":    "codemate_vscode",
			"plugin-version": "26.9.902",
			"ide-name":       "VSCode",
			"ide-version":    "26.9.902",
		},
	}
}
