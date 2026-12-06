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
	// RequestLogs 调用日志（环形，最新在前，上限 requestLogCap）。
	RequestLogs []RequestLog `json:"request_logs"`
}

// requestLogCap 是调用日志环形上限（JSON state 存储，防无限膨胀）。
const requestLogCap = 500

// RequestLog 是一次推理调用的日志（对齐参考项目 request_logs 核心字段）。
type RequestLog struct {
	TS               int64  `json:"ts"` // Unix 秒
	KeyID            string `json:"key_id,omitempty"`
	KeyName          string `json:"key_name,omitempty"`
	IP               string `json:"ip,omitempty"`
	Model            string `json:"model"`                  // 请求公开名
	MappedModel      string `json:"mapped_model,omitempty"` // 实际上游模型
	Status           int    `json:"status"`                 // HTTP 状态码（200/4xx/5xx）
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	LatencyMs        int64  `json:"latency_ms"`
	FirstTokenMs     int64  `json:"first_token_ms,omitempty"` // 首字延迟；0=未采集
	Stream           bool   `json:"stream"`
	Error            string `json:"error,omitempty"`
}

// AddRequestLog 追加一条日志（最新在前），超限截断。
func (s *State) AddRequestLog(log RequestLog) {
	s.RequestLogs = append([]RequestLog{log}, s.RequestLogs...)
	if len(s.RequestLogs) > requestLogCap {
		s.RequestLogs = s.RequestLogs[:requestLogCap]
	}
}

// NewState 创建默认状态：内置一个 echo 模型。
func NewState() *State {
	return &State{
		SchemaVersion: 1,
		APIKeys:       []APIKey{},
		Models: []ModelEntry{
			{Name: "echo", Provider: "echo", Actual: "echo", Enable: true},
		},
		Accounts:    []ProviderAccount{},
		RequestLogs: []RequestLog{},
	}
}
