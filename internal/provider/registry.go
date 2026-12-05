package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// Registry 保存已注册 Provider。
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

// NewRegistry 创建空注册表。
func NewRegistry() *Registry {
	return &Registry{providers: map[string]Provider{}}
}

// Register 注册 Provider，同名会报错。
func (r *Registry) Register(p Provider) error {
	if p == nil {
		return fmt.Errorf("provider 不能为空")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.providers[p.Name()]; ok {
		return fmt.Errorf("provider %q 已注册", p.Name())
	}
	r.providers[p.Name()] = p
	return nil
}

// Get 按名称查找 Provider。
func (r *Registry) Get(name string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[name]
	return p, ok
}

// All 返回全部已注册 Provider（顺序不保证）。
func (r *Registry) All() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, p)
	}
	return out
}

// Echo 是用于本地验证的占位 Provider，不调用任何外部服务。
type Echo struct{}

// Name 返回标识。
func (Echo) Name() string { return "echo" }

// Models 返回 echo 模型。
func (Echo) Models() []string { return []string{"echo"} }

// Chat 返回拼接后的用户输入。
func (Echo) Chat(ctx context.Context, model string, req *protocol.ChatRequest) (*protocol.ChatResponse, error) {
	if req == nil || len(req.Messages) == 0 {
		return nil, fmt.Errorf("messages 不能为空")
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	parts := make([]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		parts = append(parts, m.TextContent())
	}
	content, err := json.Marshal("echo: " + strings.Join(parts, "\n"))
	if err != nil {
		return nil, fmt.Errorf("编码回复失败: %w", err)
	}
	return &protocol.ChatResponse{
		ID:      fmt.Sprintf("echo-%d", time.Now().UnixNano()),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: []protocol.ChatChoice{{
			Index:        0,
			Message:      protocol.ChatMessage{Role: "assistant", Content: content},
			FinishReason: "stop",
		}},
	}, nil
}

// ChatStream 分块输出 echo 结果。
func (e Echo) ChatStream(ctx context.Context, model string, req *protocol.ChatRequest, emit func(*protocol.StreamChunk) error) error {
	resp, err := e.Chat(ctx, model, req)
	if err != nil {
		return err
	}
	text := resp.Choices[0].Message.TextContent()
	if !strings.HasPrefix(text, "echo: ") {
		text = "echo: " + text
	}
	body := strings.TrimPrefix(text, "echo: ")
	id := resp.ID
	created := resp.Created
	for _, piece := range []string{"echo", ": ", body} {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		content, err := json.Marshal(piece)
		if err != nil {
			return fmt.Errorf("编码流式块失败: %w", err)
		}
		chunk := &protocol.StreamChunk{
			ID:      id,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   model,
			Choices: []protocol.StreamChoice{{
				Index: 0,
				Delta: protocol.ChatMessage{Role: "assistant", Content: content},
			}},
		}
		if err := emit(chunk); err != nil {
			return err
		}
	}
	return nil
}
