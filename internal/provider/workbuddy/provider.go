package workbuddy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/protocol"
)

// Provider 是 WorkBuddy 上游适配器。
// 首版单账号轮转：每次请求取第一个可用凭据；不实现刷新与运营任务。
type Provider struct {
	cfg         Config
	creds       []*Credential
	muCred      sync.Mutex
	httpClient  *http.Client
	nextCredIdx int
}

// New 创建 WorkBuddy Provider。未启用或凭据为空时返回错误。
func New(cfg Config) (*Provider, error) {
	if cfg.ChatBaseCN == "" {
		cfg.ChatBaseCN = defaultChatBaseCN
	}
	if cfg.ChatBaseGlobal == "" {
		cfg.ChatBaseGlobal = defaultChatBaseGlobal
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 120 * time.Second
	}
	// 凭据目录为空不报错：面板可通过 AddCredential 动态注入账号。
	creds, err := LoadCredentials(cfg.AuthDir)
	if err != nil {
		creds = nil
	}
	return &Provider{
		cfg:   cfg,
		creds: creds,
		// 出站连接加固（transport.go，对齐 workbuddy2api）：禁 h2、缩短空闲池、4xx 清池。
		httpClient: &http.Client{Transport: newOutboundTransport()},
	}, nil
}

// AddCredential 解析并注入一份凭据（面板动态添加账号，纯内存不落盘）。
func (p *Provider) AddCredential(credential string) (string, error) {
	c, err := parseCredentialJSON([]byte(credential))
	if err != nil {
		return "", err
	}
	id := fmt.Sprintf("wb-%s", MaskUID(c.UID))
	p.muCred.Lock()
	// 同 UID 覆盖更新（避免重复添加同一账号）。
	replaced := false
	for i, existing := range p.creds {
		if existing.UID == c.UID {
			p.creds[i] = c
			replaced = true
			break
		}
	}
	if !replaced {
		p.creds = append(p.creds, c)
	}
	p.muCred.Unlock()
	return id, nil
}

// RemoveCredential 按 ID 移除账号（ID 形如 wb-uid 掩码）。
func (p *Provider) RemoveCredential(id string) error {
	p.muCred.Lock()
	defer p.muCred.Unlock()
	out := p.creds[:0]
	found := false
	for _, c := range p.creds {
		if fmt.Sprintf("wb-%s", MaskUID(c.UID)) == id {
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
		out = append(out, fmt.Sprintf("wb-%s", MaskUID(c.UID)))
	}
	return out
}

// Name 返回 Provider 标识。
func (p *Provider) Name() string { return "workbuddy" }

// LoginChatBase 返回跳转登录的上游 base（实现 provider.LoginRedirector）。
// 登录入口默认国内版端点。
func (p *Provider) LoginChatBase() string {
	if p.cfg.ChatBaseCN != "" {
		return strings.TrimRight(p.cfg.ChatBaseCN, "/")
	}
	return defaultChatBaseCN
}

// FetchCredits 按 ID 查询账号积分余额（实现 provider.CreditsFetcher）。
func (p *Provider) FetchCredits(id string) (float64, bool, string) {
	p.muCred.Lock()
	var target *Credential
	for _, c := range p.creds {
		if fmt.Sprintf("wb-%s", MaskUID(c.UID)) == id {
			target = c
			break
		}
	}
	p.muCred.Unlock()
	if target == nil {
		return 0, false, "账号不存在"
	}
	res := p.FetchCreditsFor(target)
	return res.Credits, res.OK, res.Message
}

// RefreshModels 从上游拉取实时模型清单（实现 provider.ModelsRefresher）。
func (p *Provider) RefreshModels() ([]string, error) {
	p.muCred.Lock()
	var target *Credential
	if len(p.creds) > 0 {
		target = p.creds[0]
	}
	p.muCred.Unlock()
	if target == nil {
		return nil, fmt.Errorf("没有可用凭据，无法从上游拉取模型")
	}
	return p.FetchModelsDynamic(target)
}

// Models 返回模型清单：有凭据时实时从上游拉取；无凭据或拉取失败返回空
// （不写死模型名——上游清单以真实获取为准，获取不到就如实为空）。
func (p *Provider) Models() []string {
	p.muCred.Lock()
	var target *Credential
	if len(p.creds) > 0 {
		target = p.creds[0]
	}
	p.muCred.Unlock()
	if target == nil {
		return nil
	}
	models, err := p.FetchModelsDynamic(target)
	if err != nil {
		log.Printf("WARN workbuddy 模型清单获取失败（返回空，可稍后重试刷新）: %v", err)
		return nil
	}
	return models
}

// pickCredential 轮转选择一个凭据。
func (p *Provider) pickCredential() *Credential {
	if len(p.creds) == 0 {
		return nil
	}
	p.nextCredIdx = (p.nextCredIdx + 1) % len(p.creds)
	return p.creds[p.nextCredIdx]
}

// doRequest 构造并发送上游请求，返回响应体。
func (p *Provider) doRequest(ctx context.Context, req *protocol.ChatRequest, model string) (*http.Response, *Credential, []byte, error) {
	c := p.pickCredential()
	if c == nil {
		return nil, nil, nil, fmt.Errorf("没有可用凭据")
	}
	body, err := prepareBody(req)
	if err != nil {
		return nil, c, nil, err
	}
	// 把公开模型名剥掉 workbuddy 前缀后发给上游。
	actual := strings.TrimPrefix(model, "wb-")
	upstreamBody := make(map[string]any)
	if err := json.Unmarshal(body, &upstreamBody); err != nil {
		return nil, c, nil, fmt.Errorf("解析请求体失败: %w", err)
	}
	upstreamBody["model"] = actual
	// prompt_cache_key 注入（对齐参考 prepareBody 最后一步）：官方客户端每请求必带，
	// 缺失是"非官方渠道"特征之一。
	injectPromptCacheKey(upstreamBody, c.UID, "")
	body, err = json.Marshal(upstreamBody)
	if err != nil {
		return nil, c, nil, fmt.Errorf("重新序列化请求体失败: %w", err)
	}
	url := p.chatBaseFor(c) + chatPath
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, c, nil, fmt.Errorf("构造上游请求失败: %w", err)
	}
	if err := p.applyHeaders(httpReq, c, ""); err != nil {
		return nil, c, nil, err
	}
	// 诊断（临时，ALL2API_DIAG_BODY=1 时启用）：上游 4xx 时记录完整出站头组。
	if os.Getenv("ALL2API_DIAG_BODY") == "1" {
		log.Printf("DIAG outbound headers: %s", httpReq.Header)
		log.Printf("DIAG outbound body head: %.300s", string(body))
	}
	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, c, nil, fmt.Errorf("上游请求失败: %w", err)
	}
	// 诊断（临时，ALL2API_DIAG_BODY=1 时启用）：上游 4xx 时落盘完整出站 body 供 diff。
	if os.Getenv("ALL2API_DIAG_BODY") == "1" && resp.StatusCode >= 400 {
		name := fmt.Sprintf("/app/data/diag-out-%d.json", time.Now().UnixMilli())
		_ = os.WriteFile(name, body, 0o600)
		log.Printf("DIAG outbound 4xx body saved: %s", name)
	}
	// 诊断（临时，ALL2API_DIAG_BODY=1 时启用）：出站协议版本（验证 h2 禁用是否生效）。
	if os.Getenv("ALL2API_DIAG_BODY") == "1" {
		log.Printf("DIAG resp proto=%s status=%d", resp.Proto, resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		// 被上游拦截（WAF 绑定连接标记）的连接立即清出空闲池，
		// 防止后续请求复用同一条被标记连接持续 11-128（transport.go 对齐参考 roundTripCloseIdle）。
		roundTripCloseIdle(p.httpClient.Transport)
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		kind := classify(resp.StatusCode, string(raw))
		log.Printf("WARN workbuddy 上游错误 uid=%s status=%d kind=%s", MaskUID(c.UID), resp.StatusCode, kind)
		return nil, c, raw, &UpstreamError{Kind: kind, Status: resp.StatusCode, Message: truncate(string(raw), 200)}
	}
	return resp, c, nil, nil
}

// isContentBlocked 判断错误是否为内容审核拦截（11-128）——参考定性为误杀，降级重试不罚号。
func isContentBlocked(err error) bool {
	if err == nil {
		return false
	}
	var ue *UpstreamError
	if errors.As(err, &ue) {
		return ue.Kind == "content_blocked"
	}
	return false
}

// Chat 执行非流式聊天（上游只给 SSE，本地聚合）。
func (p *Provider) Chat(ctx context.Context, model string, req *protocol.ChatRequest) (*protocol.ChatResponse, error) {
	resp, c, _, err := p.doRequest(ctx, req, model)
	if isContentBlocked(err) {
		// 内容审核误杀：延迟 2s 重试一次（窗口边界首个大请求常被拦，重试多放行；
		// 对齐参考 ErrContentBlocked 的"网关降级重试"策略）。
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(2 * time.Second):
		}
		resp, c, _, err = p.doRequest(ctx, req, model)
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	wrapped := resp.Body
	out, err := aggregate(wrapped, model)
	if err != nil {
		return nil, fmt.Errorf("聚合上游响应失败: %w", err)
	}
	_ = c
	return out, nil
}

// ChatStream 执行流式聊天，逐块透传。
func (p *Provider) ChatStream(ctx context.Context, model string, req *protocol.ChatRequest, emit func(*protocol.StreamChunk) error) error {
	resp, _, _, err := p.doRequest(ctx, req, model)
	if isContentBlocked(err) {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(2 * time.Second):
		}
		resp, _, _, err = p.doRequest(ctx, req, model)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _, _, frames, err := streamFrames(resp.Body, func(chunk *protocol.StreamChunk) error {
		// 对外统一返回公开模型名，避免暴露上游内部型号。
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

// truncate 限制字符串长度，用于日志与错误消息。
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// UpstreamError 是上游错误。
type UpstreamError struct {
	Kind    string
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("workbuddy upstream error: kind=%s status=%d message=%s", e.Kind, e.Status, e.Message)
}

// classify 按状态码与 body 分类上游错误（协议事实，简化版）。
func classify(status int, body string) string {
	lower := strings.ToLower(body)
	if status == http.StatusPaymentRequired {
		return "hard_credit"
	}
	if status == http.StatusTooManyRequests {
		if strings.Contains(lower, "14018") {
			return "hard_credit"
		}
		return "soft_rate"
	}
	// 内容审核拦截（11-128 "Illegal API invocation from an unapproved channel"）：
	// 参考项目定性为"合法流量被审核误杀，非账号问题"，策略是降级重试（不罚号）。
	if strings.Contains(lower, "11-128") || strings.Contains(lower, "unapproved channel") || strings.Contains(lower, "illegal api invocation") {
		return "content_blocked"
	}
	if strings.Contains(lower, "11140") || strings.Contains(lower, "request illegal") {
		return "account_fault"
	}
	if strings.Contains(lower, "11102") || strings.Contains(lower, "service info not found") {
		return "model_blocked"
	}
	if strings.Contains(lower, "11115") || strings.Contains(lower, "prompt is too long") {
		return "prompt_too_long"
	}
	if status == http.StatusUnauthorized || strings.Contains(lower, "12153") {
		return "session_dead"
	}
	if status >= 500 {
		return "server"
	}
	if status == http.StatusNotFound {
		return "not_found"
	}
	if status == http.StatusBadRequest {
		return "bad_params"
	}
	return "client"
}
