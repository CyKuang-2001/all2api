package codearts

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// Provider 是 CodeArts 上游适配器。
// M3 Task 1 只完成骨架；Models/Chat/ChatStream 在后续任务补齐。
type Provider struct {
	cfg        Config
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
	return &Provider{cfg: cfg, httpClient: &http.Client{Transport: tr}}, nil
}

// Name 返回 Provider 标识。
func (p *Provider) Name() string { return "codearts" }

// Models 返回模型列表。Task 8 实现。
func (p *Provider) Models() []string { return p.cfg.Models }

// Chat 执行非流式聊天。Task 8 实现。
func (p *Provider) Chat(ctx context.Context, model string, req *protocol.ChatRequest) (*protocol.ChatResponse, error) {
	return nil, fmt.Errorf("codearts Chat 尚未实现")
}

// ChatStream 执行流式聊天。Task 8 实现。
func (p *Provider) ChatStream(ctx context.Context, model string, req *protocol.ChatRequest, emit func(*protocol.StreamChunk) error) error {
	return fmt.Errorf("codearts ChatStream 尚未实现")
}
