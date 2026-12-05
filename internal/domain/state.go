package domain

// APIKey 是网关调用方密钥。M1 暂只做 Bearer 鉴权，不引入分组和预算。
type APIKey struct {
	ID            string `json:"id"`
	Key           string `json:"key"`
	Name          string `json:"name"`
	Enable        bool   `json:"enable"`
	TotalRequests int64  `json:"total_requests"` // 累计调用次数
	LastUsedAt    string `json:"last_used_at,omitempty"`
}

// ModelEntry 描述一个公开模型名到 Provider 实际模型的映射。
type ModelEntry struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Actual   string `json:"actual"`
	Enable   bool   `json:"enable"`
}

// ProviderAccount 是面板管理的上游平台账号（凭据 JSON 原文）。
type ProviderAccount struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"` // workbuddy | codearts
	Name       string `json:"name"`
	Credential string `json:"credential"` // 凭据 JSON 原文（敏感，仅存本地 state）
	Enable     bool   `json:"enable"`
}

// State 是 all2api 的持久化状态。
type State struct {
	SchemaVersion int               `json:"schema_version"`
	APIKeys       []APIKey          `json:"api_keys"`
	Models        []ModelEntry      `json:"models"`
	Accounts      []ProviderAccount `json:"accounts"`
}

// NewState 创建默认状态：内置一个 echo 模型。
func NewState() *State {
	return &State{
		SchemaVersion: 1,
		APIKeys:       []APIKey{},
		Models: []ModelEntry{
			{Name: "echo", Provider: "echo", Actual: "echo", Enable: true},
		},
		Accounts: []ProviderAccount{},
	}
}
