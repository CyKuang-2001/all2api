package codearts

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// Provider 是 CodeArts 上游适配器。
type Provider struct {
	cfg        Config
	creds      []*Session
	muCred     sync.Mutex
	probe      modelProbeState
	httpClient *http.Client
}

// New 创建 CodeArts Provider。
func New(cfg Config) (*Provider, error) {
	if cfg.Endpoint == "" {
		cfg.Endpoint = defaultEndpoint
	}
	if cfg.TokenEndpoint == "" {
		cfg.TokenEndpoint = defaultTokenEndpoint
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 120 * time.Second
	}
	if cfg.IdentityHeaders == nil {
		cfg.IdentityHeaders = DefaultConfig().IdentityHeaders
	}
	// 传输层必须克隆默认 Transport：自定义参数组合（禁 h2/短 keepalive 等）
	// 会导致华为云网关间歇性 APIG.0301 签名校验失败（真机验证发现）。
	var creds []*Session
	if cfg.AuthDir != "" {
		loaded, err := LoadCredentials(cfg.AuthDir)
		// 目录为空/不存在不报错：面板可通过 AddCredential 动态注入账号。
		if err != nil {
			creds = nil
		} else {
			creds = loaded
		}
	}
	// 传输层：真机验证结论——必须使用 http.DefaultClient（或其等价克隆且不改
	// TLS/HTTP 协议参数）。任何自定义 Transport 参数组合（禁 h2、精简 keepalive
	// 等）都会触发华为云网关 APIG.0301 签名校验间歇失败。超时用 context 控制。
	return &Provider{cfg: cfg, creds: creds, httpClient: http.DefaultClient}, nil
}

// Name 返回 Provider 标识。
func (p *Provider) Name() string { return "codearts" }

// chatPath 是上游推理端点路径。
const chatPath = "/api/v2/chat/completions"

// newMessageID 生成消息级随机 ID。
func newMessageID() string { return RandomHex(16) }

// doChat 构造并发送上游请求。retried 防止重试无限递归。
func (p *Provider) doChat(ctx context.Context, s *Session, publicModel string, req *protocol.ChatRequest, stream bool, retried bool) (*http.Response, error) {
	actual := trimCAPrefix(publicModel)
	body, err := buildUpstreamBody(req, actual)
	if err != nil {
		return nil, err
	}
	// STS 凭据先续期。
	fresh, err := p.ensureFresh(ctx, s)
	if err != nil {
		return nil, err
	}
	s = fresh
	url := p.cfg.Endpoint + chatPath
	msgID := newMessageID()
	signed, err := p.signedHeaders(s, http.MethodPost, url, body, actual, msgID)
	if err != nil {
		return nil, fmt.Errorf("签名失败: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytesReader(body))
	if err != nil {
		return nil, err
	}
	if err := applyHeaders(httpReq, signed); err != nil {
		return nil, err
	}
	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("上游请求失败: %w", err)
	}
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		kind := classifyCodeArtsError(resp.StatusCode, raw)
		// 真机验证：APIG.0301 签名校验在上游多节点间呈间歇性失败（同头同 body
		// 重试即成功，探测 GET 几乎必成功、聊天 POST 偶发 401）。对 401 做
		// 一次自动重试作为缓解；根因（上游验签节点状态）待进一步确认。
		if resp.StatusCode == http.StatusUnauthorized && !retried {
			log.Printf("WARN codearts 401 签名校验失败，自动重试一次 kind=%s", kind)
			return p.doChat(ctx, s, publicModel, req, stream, true)
		}
		// 空 body 的 4xx：上游对只支持流式的模型拒绝非流式请求，改流式重试一次。
		if !stream && !retried && len(raw) == 0 && resp.StatusCode >= 400 && resp.StatusCode < 500 {
			log.Printf("WARN codearts 空 body %d，改流式重试 model=%s", resp.StatusCode, actual)
			return p.doChat(ctx, s, publicModel, req, true, true)
		}
		log.Printf("WARN codearts 上游错误 status=%d kind=%s body=%s", resp.StatusCode, kind, truncateStr(string(raw), 200))
		return nil, &UpstreamError{Kind: kind, Status: resp.StatusCode, Message: truncateStr(string(raw), 200)}
	}
	return resp, nil
}

// Chat 执行非流式聊天（上游 SSE 本地聚合）。
func (p *Provider) Chat(ctx context.Context, model string, req *protocol.ChatRequest) (*protocol.ChatResponse, error) {
	s, err := p.pickSession()
	if err != nil {
		return nil, err
	}
	resp, err := p.doChat(ctx, s, model, req, false, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return aggregate(resp.Body, model)
}

// ChatStream 执行流式聊天，逐块透传；对外模型名统一为公开名。
func (p *Provider) ChatStream(ctx context.Context, model string, req *protocol.ChatRequest, emit func(*protocol.StreamChunk) error) error {
	s, err := p.pickSession()
	if err != nil {
		return err
	}
	resp, err := p.doChat(ctx, s, model, req, true, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	frames, err := streamFrames(resp.Body, func(chunk *protocol.StreamChunk) error {
		chunk.Model = model
		return emit(chunk)
	})
	if err != nil {
		return err
	}
	if frames == 0 {
		return fmt.Errorf("上游返回空流")
	}
	return nil
}

// pickSession 返回第一个有效凭据；无凭据时报错。
func (p *Provider) pickSession() (*Session, error) {
	if len(p.creds) == 0 {
		return nil, fmt.Errorf("没有可用的 CodeArts 凭据（请在 auth_dir 放置凭据或配置 user_data_dir）")
	}
	return p.creds[0], nil
}

// AddCredential 解析并注入一份凭据（面板动态添加账号）。
func (p *Provider) AddCredential(credential string) (string, error) {
	s, err := parseCredentialFile([]byte(credential))
	if err != nil {
		return "", err
	}
	p.muCred.Lock()
	id := fmt.Sprintf("ca-%s-%s", MaskLabel(s.AccountLabel), s.UpstreamSessionID()[4:12])
	p.creds = append(p.creds, s)
	p.muCred.Unlock()
	return id, nil
}

// RemoveCredential 按 ID 移除账号。
func (p *Provider) RemoveCredential(id string) error {
	p.muCred.Lock()
	defer p.muCred.Unlock()
	out := p.creds[:0]
	found := false
	for _, c := range p.creds {
		if fmt.Sprintf("ca-%s-%s", MaskLabel(c.AccountLabel), c.UpstreamSessionID()[4:12]) == id {
			found = true
			continue
		}
		out = append(out, c)
	}
	p.creds = out
	if !found {
		return fmt.Errorf("账号不存在: %s", id)
	}
	return nil
}

// CredentialIDs 返回当前账号 ID 列表。
func (p *Provider) CredentialIDs() []string {
	p.muCred.Lock()
	defer p.muCred.Unlock()
	out := make([]string, 0, len(p.creds))
	for _, c := range p.creds {
		out = append(out, fmt.Sprintf("ca-%s-%s", MaskLabel(c.AccountLabel), c.UpstreamSessionID()[4:12]))
	}
	return out
}

// MaskLabel 账号标签掩码（日志/ID 安全展示）。
func MaskLabel(label string) string {
	if label == "" {
		return "-"
	}
	r := []rune(label)
	if len(r) <= 4 {
		return "***"
	}
	return string(r[:2]) + "***" + string(r[len(r)-2:])
}

// UpstreamError 是上游错误。
type UpstreamError struct {
	Kind    string
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("codearts upstream error: kind=%s status=%d message=%s", e.Kind, e.Status, e.Message)
}
