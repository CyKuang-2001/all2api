// Package provider 定义上游平台适配器契约。
// 具体 Provider 只依赖 protocol 与 domain，不依赖 HTTP 层。
package provider

import (
	"context"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// Provider 是积分模型上游的最小契约。
// M1 用 echo 实现；M2/M3 分别实现 WorkBuddy 与 CodeArts。
type Provider interface {
	// Name 是 Provider 唯一标识。
	Name() string
	// Models 返回该 Provider 可提供的模型 ID。
	Models() []string
	// Chat 执行一次非流式聊天；如果上游只有流式，则在适配器内聚合。
	Chat(ctx context.Context, model string, req *protocol.ChatRequest) (*protocol.ChatResponse, error)
	// ChatStream 执行一次流式聊天，通过回调逐块输出。
	ChatStream(ctx context.Context, model string, req *protocol.ChatRequest, emit func(*protocol.StreamChunk) error) error
}

// CredentialAcceptor 是支持面板动态注入账号凭据的 Provider 可选能力。
// credential 是凭据 JSON 原文；实现负责解析与校验，失败返回错误（面板据此拒绝保存）。
type CredentialAcceptor interface {
	// AddCredential 解析并注入一份凭据；返回稳定账号标识。
	AddCredential(credential string) (string, error)
	// RemoveCredential 按 ID 移除账号。
	RemoveCredential(id string) error
	// Credentials 返回当前账号 ID 列表。
	CredentialIDs() []string
}

// LoginRedirector 是支持跳转登录的 Provider 可选能力（WorkBuddy 扫码/手机号授权）。
type LoginRedirector interface {
	// LoginChatBase 返回发起登录的上游 base（如 https://copilot.tencent.com）。
	LoginChatBase() string
}

// CreditsFetcher 是支持查询账号积分余额的 Provider 可选能力。
type CreditsFetcher interface {
	// FetchCredits 查询该 Provider 当前账号的积分余额（返回掩码 ID 对应的最新凭据账号）。
	FetchCredits(id string) (float64, bool, string)
}

// ModelsRefresher 是支持从上游拉取实时模型清单的 Provider 可选能力。
type ModelsRefresher interface {
	// RefreshModels 从上游拉取实时模型清单（需要有效凭据），返回模型 ID 列表。
	RefreshModels() ([]string, error)
}
