package codearts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// Provider 是 CodeArts 上游适配器。
type Provider struct {
	cfg        Config
	creds      []*Session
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
		if err != nil && !os.IsNotExist(err) && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("加载 CodeArts 凭据失败: %w", err)
		}
		creds = loaded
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
	// 诊断记录已发头
	chatRawMu.Lock()
	var sb strings.Builder
	for k, v := range signed {
		sb.WriteString(k + "=" + v + "\n")
	}
	lastHeadersForTest = sb.String()
	chatRawMu.Unlock()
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
	// 诊断记录：Tee 到内存（截断 64KiB），不影响聚合。
	var tee bytes.Buffer
	teeReader := io.TeeReader(io.LimitReader(resp.Body, 64<<10), &tee)
	out, aggErr := aggregate(teeReader, model)
	chatRawMu.Lock()
	chatRawForTest = tee.Bytes()
	chatRawMu.Unlock()
	return out, aggErr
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

// SetSessionsForTesting 供验证脚本注入凭据；生产代码不得调用。
func (p *Provider) SetSessionsForTesting(s []*Session) { p.creds = s }

// chatRawMu 保护诊断字段。
var chatRawMu sync.Mutex

// chatRawForTest 最近一次聊天响应体（诊断用）。
var chatRawForTest []byte

// ChatRawForTesting 返回最近一次聊天响应体（诊断用）。
func (p *Provider) ChatRawForTesting() []byte {
	chatRawMu.Lock()
	defer chatRawMu.Unlock()
	return chatRawForTest
}

// lastHeadersForTest 最近一次聊天发送的头（诊断用）。
var lastHeadersForTest string

// LastHeadersForTesting 返回最近一次聊天发送的头（诊断用）。
func (p *Provider) LastHeadersForTesting() string {
	chatRawMu.Lock()
	defer chatRawMu.Unlock()
	return lastHeadersForTest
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
