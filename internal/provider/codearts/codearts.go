package codearts

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
	"github.com/CyKuang-2001/all2api/internal/provider"
)

// Provider 是 CodeArts 上游适配器。
type Provider struct {
	cfg        Config
	creds      []*Session
	muCred     sync.Mutex
	probe      modelProbeState
	httpClient *http.Client
	login      *LoginManager
}

// New 创建 CodeArts Provider。
func New(cfg Config) (*Provider, error) {
	if cfg.AuthDir == "" {
		cfg.AuthDir = "./auths/codearts"
	}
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
	p := &Provider{cfg: cfg, creds: creds, httpClient: http.DefaultClient}
	p.login = newLoginManager(p)
	return p, nil
}

// StartCodeArtsLogin 启动浏览器 OAuth 登录。
func (p *Provider) StartCodeArtsLogin() (string, string, string, error) {
	pluginVersion := p.cfg.IdentityHeaders["plugin-version"]
	flow, err := p.login.Start(LoginOptions{PluginVersion: pluginVersion, CallbackPort: p.cfg.CallbackPort})
	if err != nil {
		return "", "", "", err
	}
	callback := fmt.Sprintf("http://127.0.0.1:%d%s", flow.Port, AuthRedirectPath)
	return flow.ID, flow.AuthURL, callback, nil
}

// CodeArtsOAuthCallback 返回由 all2api 主 HTTP 服务承载的 OAuth 回调处理器。
func (p *Provider) CodeArtsOAuthCallback() http.Handler {
	return p.login.CallbackHandler()
}

// SubmitCodeArtsCallback 接收远端部署用户粘贴的本机回调 URL。
func (p *Provider) SubmitCodeArtsCallback(state, callbackURL string) error {
	return p.login.SubmitCallback(state, callbackURL)
}

// PollCodeArtsLogin 查询登录状态，完成后凭据写入 auth_dir。
func (p *Provider) PollCodeArtsLogin(state string) (provider.CodeArtsLoginResult, error) {
	result, err := p.login.Poll(state)
	if err != nil {
		return provider.CodeArtsLoginResult{}, err
	}
	return provider.CodeArtsLoginResult{
		Status: result.Status, Message: result.Message, AccountID: result.AccountID,
		Name: result.Name, ExpiresAt: result.ExpiresAt.Format(time.RFC3339),
	}, nil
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
			// APIG.0301 在上游节点间存在间歇差异。释放已拒绝请求的空闲连接，
			// 让重试重新建立连接并有机会命中其他节点。
			p.httpClient.CloseIdleConnections()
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
	hasAssistantOutput := false
	frames, err := streamFrames(resp.Body, func(chunk *protocol.StreamChunk) error {
		chunk.Model = model
		if chunk.Usage == nil {
			for _, choice := range chunk.Choices {
				if parseContent(choice.Delta.Content) != "" || len(choice.Delta.ToolCalls) > 0 {
					hasAssistantOutput = true
					break
				}
			}
		}
		return emit(chunk)
	})
	if err != nil {
		return err
	}
	if frames == 0 {
		return fmt.Errorf("上游返回空流")
	}
	if !hasAssistantOutput {
		return fmt.Errorf("上游响应没有文本或工具调用")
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
	id := credentialID(s)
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
		if credentialID(c) == id {
			if c.SourcePath != "" {
				if err := os.Remove(c.SourcePath); err != nil && !os.IsNotExist(err) {
					return fmt.Errorf("删除 CodeArts 凭据文件失败: %w", err)
				}
			}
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
		out = append(out, credentialID(c))
	}
	return out
}

// CredentialExpiry 返回当前凭据到期时间。锁与 STS 续期共用，避免读取到更新中间态。
func (p *Provider) CredentialExpiry(id string) (time.Time, bool) {
	target := p.credentialForID(id)
	if target == nil {
		return time.Time{}, false
	}
	mu := lockFor(target)
	mu.Lock()
	expiresAt := target.ExpiresAt
	mu.Unlock()
	return expiresAt, true
}

// RefreshCredential 在需要时续期指定账号的凭据。
func (p *Provider) RefreshCredential(ctx context.Context, id string) error {
	target := p.credentialForID(id)
	if target == nil {
		return fmt.Errorf("CodeArts 账号不存在: %s", id)
	}
	_, err := p.ensureFresh(ctx, target)
	return err
}

func (p *Provider) credentialForID(id string) *Session {
	p.muCred.Lock()
	defer p.muCred.Unlock()
	for _, c := range p.creds {
		if credentialID(c) == id {
			return c
		}
	}
	return nil
}

// credentialID 返回面板使用的账号 ID。OAuth 登录凭据从 login 文件名恢复初始后缀，
// 使 AK 轮换后账号 ID 不变。其他凭据继续使用当前上游会话 ID 后缀。
func credentialID(s *Session) string {
	suffix := ""
	if s != nil && s.SourcePath != "" {
		name := filepath.Base(s.SourcePath)
		if strings.HasPrefix(name, "login-") && strings.HasSuffix(name, ".json") {
			candidate := strings.TrimSuffix(strings.TrimPrefix(name, "login-"), ".json")
			if len(candidate) == 8 {
				if _, err := hex.DecodeString(candidate); err == nil {
					suffix = candidate
				}
			}
		}
	}
	if suffix == "" && s != nil {
		sessionID := s.UpstreamSessionID()
		if len(sessionID) >= 12 {
			suffix = sessionID[4:12]
		}
	}
	if s == nil || suffix == "" {
		return ""
	}
	return fmt.Sprintf("ca-%s-%s", MaskLabel(s.AccountLabel), suffix)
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
