package codearts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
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
	tr := &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	var creds []*Session
	if cfg.AuthDir != "" {
		loaded, err := LoadCredentials(cfg.AuthDir)
		if err != nil && !os.IsNotExist(err) && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("加载 CodeArts 凭据失败: %w", err)
		}
		creds = loaded
	}
	return &Provider{cfg: cfg, creds: creds, httpClient: &http.Client{Transport: tr}}, nil
}

// Name 返回 Provider 标识。
func (p *Provider) Name() string { return "codearts" }

// chatPath 是上游推理端点路径。
const chatPath = "/api/v2/chat/completions"

// newMessageID 生成消息级随机 ID。
func newMessageID() string { return RandomHex(16) }

// doChat 构造并发送上游请求。非流式请求遇空 body 4xx 时，用同一凭据改流式重试一次。
func (p *Provider) doChat(ctx context.Context, s *Session, publicModel string, req *protocol.ChatRequest, stream bool) (*http.Response, error) {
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
		// 空 body 的 4xx：上游对只支持流式的模型拒绝非流式请求，改流式重试一次。
		if !stream && len(raw) == 0 && resp.StatusCode >= 400 && resp.StatusCode < 500 {
			log.Printf("WARN codearts 空 body %d，改流式重试 model=%s", resp.StatusCode, actual)
			return p.doChat(ctx, s, publicModel, req, true)
		}
		kind := classifyCodeArtsError(resp.StatusCode, raw)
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
	resp, err := p.doChat(ctx, s, model, req, false)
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
	resp, err := p.doChat(ctx, s, model, req, true)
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

// UpstreamError 是上游错误。
type UpstreamError struct {
	Kind    string
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("codearts upstream error: kind=%s status=%d message=%s", e.Kind, e.Status, e.Message)
}
