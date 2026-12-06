package codearts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// modelProbePath 是上游模型清单端点。
const modelProbePath = "/v1/model/builtin"

// modelProbeTTL / modelProbeFailCooldown 探测缓存：成功 1h，失败 5min 负缓存。
const (
	modelProbeTTL          = time.Hour
	modelProbeFailCooldown = 5 * time.Minute
)

// modelProbeState 保存探测缓存。
type modelProbeState struct {
	mu       sync.Mutex
	models   []string
	fetched  time.Time
	lastFail time.Time
	probing  bool
	lastRaw  []byte
}

// builtinResponse 是 /v1/model/builtin 响应（真实上游形态：builtinModels[].model_id）。
type builtinResponse struct {
	Count         int `json:"count"`
	BuiltinModels []struct {
		ModelID       string `json:"model_id"`
		ModelName     string `json:"model_name"`
		ModelCategory string `json:"model_category"`
		Enable        *bool  `json:"enable"`
		DisplayEnable *bool  `json:"display_enabled"`
		Provider      string `json:"provider"`
		ChannelSource string `json:"channel_source"`
	} `json:"builtinModels"`
	// 兼容旧解析形态
	Models []struct {
		ID     string `json:"id"`
		Enable *bool  `json:"enable"`
	} `json:"models"`
	Data []struct {
		ID     string `json:"id"`
		Enable *bool  `json:"enable"`
	} `json:"data"`
}

// Models 返回模型列表：优先探测上游 /v1/model/builtin（加 ca- 前缀），
// 探测失败或无凭据时返回配置兜底模型。
func (p *Provider) Models() []string {
	// 无凭据：直接兜底，不发探测请求。
	if len(p.creds) == 0 {
		return p.cfg.Models
	}
	if models, ok := p.probeModelsCacheHit(); ok {
		return models
	}
	models, err := p.probeModels()
	if err != nil {
		// 冷却期/并发探测中：静默走兜底（避免每请求刷日志）；真实探测失败记一次。
		if !strings.Contains(err.Error(), "冷却期") && !strings.Contains(err.Error(), "进行中") {
			log.Printf("WARN codearts 模型探测失败（使用配置兜底）: %v", err)
		}
		return p.cfg.Models
	}
	return models
}

// probeModelsCacheHit 命中缓存时返回探测结果。
func (p *Provider) probeModelsCacheHit() ([]string, bool) {
	p.probe.mu.Lock()
	defer p.probe.mu.Unlock()
	if p.probe.models == nil {
		return nil, false
	}
	if time.Since(p.probe.fetched) >= modelProbeTTL {
		return nil, false
	}
	return p.probe.models, true
}

// ProbeRawForTesting 返回最近一次探测的原始响应体（诊断用）。
func (p *Provider) ProbeRawForTesting() []byte {
	p.probe.mu.Lock()
	defer p.probe.mu.Unlock()
	return p.probe.lastRaw
}

// RefreshModels 强制探测上游实时清单（实现 provider.ModelsRefresher）。
// 绕过缓存与冷却；无凭据返回空（不回落配置兜底——实时清单以真实获取为准）。
func (p *Provider) RefreshModels() ([]string, error) {
	if len(p.creds) == 0 {
		return nil, fmt.Errorf("没有可用凭据，无法从上游拉取模型")
	}
	// 重置缓存与冷却，强制全新探测。
	p.probe.mu.Lock()
	p.probe.models = nil
	p.probe.lastFail = time.Time{}
	p.probe.mu.Unlock()
	return p.probeModels()
}

// probeModels 发起探测并写缓存。
func (p *Provider) probeModels() ([]string, error) {
	p.probe.mu.Lock()
	if p.probe.probing || time.Since(p.probe.lastFail) < modelProbeFailCooldown {
		fallback := p.cfg.Models
		p.probe.mu.Unlock()
		return fallback, fmt.Errorf("探测进行中或冷却期内")
	}
	p.probe.probing = true
	p.probe.mu.Unlock()

	defer func() {
		p.probe.mu.Lock()
		p.probe.probing = false
		p.probe.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s := p.creds[0]
	fresh, err := p.ensureFresh(ctx, s)
	if err != nil {
		p.recordProbeFail()
		return nil, err
	}
	s = fresh
	url := p.cfg.Endpoint + modelProbePath
	msgID := newMessageID()
	signed, err := p.signedHeaders(s, http.MethodGet, url, nil, "", msgID)
	if err != nil {
		p.recordProbeFail()
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		p.recordProbeFail()
		return nil, err
	}
	if err := applyHeaders(req, signed); err != nil {
		p.recordProbeFail()
		return nil, err
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		p.recordProbeFail()
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		p.recordProbeFail()
		return nil, fmt.Errorf("探测失败 HTTP %d: %s", resp.StatusCode, truncateStr(string(raw), 200))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		p.recordProbeFail()
		return nil, err
	}
	p.probe.mu.Lock()
	p.probe.lastRaw = raw
	p.probe.mu.Unlock()
	var br builtinResponse
	if err := json.Unmarshal(raw, &br); err != nil {
		p.recordProbeFail()
		return nil, fmt.Errorf("探测响应解析失败: %w", err)
	}
	var out []string
	appendModel := func(id string, enable *bool) {
		if id == "" {
			return
		}
		if enable != nil && !*enable {
			return
		}
		out = append(out, "ca-"+id)
	}
	for _, m := range br.BuiltinModels {
		id := m.ModelID
		if id == "" {
			id = m.ModelName
		}
		appendModel(id, m.Enable)
	}
	for _, m := range br.Models {
		appendModel(m.ID, m.Enable)
	}
	for _, m := range br.Data {
		appendModel(m.ID, m.Enable)
	}
	if len(out) == 0 {
		p.recordProbeFail()
		return nil, fmt.Errorf("探测结果为空")
	}
	p.probe.mu.Lock()
	p.probe.models = out
	p.probe.fetched = time.Now()
	p.probe.mu.Unlock()
	return out, nil
}

func (p *Provider) recordProbeFail() {
	p.probe.mu.Lock()
	p.probe.lastFail = time.Now()
	p.probe.mu.Unlock()
}
