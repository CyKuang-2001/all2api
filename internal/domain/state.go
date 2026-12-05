package domain

// APIKey 是网关调用方密钥。M1 暂只做 Bearer 鉴权，不引入分组和预算。
type APIKey struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Name   string `json:"name"`
	Enable bool   `json:"enable"`
}

// ModelEntry 描述一个公开模型名到 Provider 实际模型的映射。
type ModelEntry struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Actual   string `json:"actual"`
	Enable   bool   `json:"enable"`
}

// State 是 all2api 的持久化状态。
type State struct {
	SchemaVersion int          `json:"schema_version"`
	APIKeys       []APIKey     `json:"api_keys"`
	Models        []ModelEntry `json:"models"`
}

// NewState 创建默认状态：内置一个 echo 模型，密钥为空表示仅本机可免鉴权调用。
func NewState() *State {
	return &State{
		SchemaVersion: 1,
		APIKeys:       []APIKey{},
		Models: []ModelEntry{
			{Name: "echo", Provider: "echo", Actual: "echo", Enable: true},
		},
	}
}
