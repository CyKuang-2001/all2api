// Package inference 实现 OpenAI 兼容推理接口。
package inference

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/protocol"
	"github.com/CyKuang-2001/all2api/internal/provider"
	"github.com/CyKuang-2001/all2api/internal/storage"
)

// Handler 持有推理接口依赖。
type Handler struct {
	state    *domain.State
	keys     []string
	registry *provider.Registry
	store    storage.Store
	muLog    sync.Mutex
	// usageRecorder 可选：记录每次调用的 key 用量（面板展示）。
	usageRecorder func(apiKey string)
}

// New 创建推理 Handler。
func New(state *domain.State, keys []string, registry *provider.Registry) *Handler {
	return &Handler{state: state, keys: keys, registry: registry}
}

// SetStore 注入持久化存储（调用日志落盘用）。
func (h *Handler) SetStore(s storage.Store) { h.store = s }

// SetUsageRecorder 注入用量记录回调（app 装配时接 storage）。
func (h *Handler) SetUsageRecorder(fn func(apiKey string)) { h.usageRecorder = fn }

// Routes 返回已注册的路由。
func (h *Handler) Routes() (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", h.withAuth(h.models))
	mux.HandleFunc("POST /v1/chat/completions", h.withAuth(h.chatCompletions))
	return mux, nil
}

func (h *Handler) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// keys = 面板密钥（state，实时读取）∪ 配置文件密钥。面板动态添加的 key 立即生效。
		// 两处都没有配置任何 key → 放行（向后兼容：未启用鉴权的部署）。
		all := h.allKeys()
		if len(all) == 0 {
			next(w, r)
			return
		}
		provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			protocol.WriteError(w, http.StatusUnauthorized, "invalid_request_error", "invalid api key")
			return
		}
		if h.matchKey(provided) {
			if h.usageRecorder != nil {
				h.usageRecorder(provided)
			}
			next(w, r)
			return
		}
		protocol.WriteError(w, http.StatusUnauthorized, "invalid_request_error", "invalid api key")
	}
}

// allKeys 返回当前全部有效 key：state.APIKeys（面板）+ config APIKeys。
func (h *Handler) allKeys() []string {
	out := make([]string, 0, len(h.keys)+len(h.state.APIKeys))
	out = append(out, h.keys...)
	for _, k := range h.state.APIKeys {
		if k.Enable && k.Key != "" {
			out = append(out, k.Key)
		}
	}
	return out
}

func (h *Handler) matchKey(provided string) bool {
	matched := false
	for _, k := range h.allKeys() {
		if k != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(k)) == 1 {
			matched = true
		}
	}
	return matched
}

func (h *Handler) models(w http.ResponseWriter, r *http.Request) {
	data := make([]protocol.ModelEntry, 0, len(h.state.Models))
	for _, m := range h.state.Models {
		if !m.Enable {
			continue
		}
		data = append(data, protocol.ModelEntry{
			ID:      m.Name,
			Object:  "model",
			Created: 0,
			OwnedBy: m.Provider,
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(protocol.ModelList{Object: "list", Data: data})
}

func (h *Handler) resolve(name string) (domain.ModelEntry, bool) {
	for _, m := range h.state.Models {
		if m.Enable && m.Name == name {
			return m, true
		}
	}
	return domain.ModelEntry{}, false
}

func (h *Handler) chatCompletions(w http.ResponseWriter, r *http.Request) {
	// 诊断（临时）：落盘入站 body 供 11-128 风控差异分析。定位后移除。
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if os.Getenv("ALL2API_DIAG_BODY") == "1" && len(raw) > 0 {
		name := fmt.Sprintf("diag-body-%d.json", time.Now().UnixMilli())
		if err := os.WriteFile("/app/data/"+name, raw, 0o600); err != nil {
			log.Printf("WARN 诊断落盘失败: %v", err)
		}
	}
	var req protocol.ChatRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		protocol.WriteError(w, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("请求体解析失败: %v", err))
		return
	}
	if req.Model == "" {
		protocol.WriteError(w, http.StatusBadRequest, "invalid_request_error", "model 不能为空")
		return
	}
	if len(req.Messages) == 0 {
		protocol.WriteError(w, http.StatusBadRequest, "invalid_request_error", "messages 不能为空")
		return
	}
	entry, ok := h.resolve(req.Model)
	if !ok {
		protocol.WriteError(w, http.StatusBadRequest, "invalid_request_error", "未知模型: "+req.Model)
		return
	}
	p, ok := h.registry.Get(entry.Provider)
	if !ok {
		protocol.WriteError(w, http.StatusBadGateway, "server_error", "provider 未注册: "+entry.Provider)
		return
	}
	start := time.Now()
	keyID, keyName := h.resolveKey(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	ip := clientIP(r)
	if req.Stream {
		h.stream(w, r, p, entry.Actual, &req, start, keyID, keyName, ip)
		return
	}
	resp, err := p.Chat(r.Context(), entry.Actual, &req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		h.logRequest(keyID, keyName, ip, req.Model, entry.Actual, http.StatusBadGateway, 0, 0, latency, 0, false, err.Error())
		protocol.WriteError(w, http.StatusBadGateway, "server_error", err.Error())
		return
	}
	pt, ct := 0, 0
	if resp.Usage != nil {
		pt, ct = resp.Usage.PromptTokens, resp.Usage.CompletionTokens
	}
	h.logRequest(keyID, keyName, ip, req.Model, entry.Actual, http.StatusOK, pt, ct, latency, 0, false, "")
	protocol.WriteChatResponse(w, resp)
}

// resolveKey 返回 Bearer key 对应的 (id, name)；未匹配返回空。
func (h *Handler) resolveKey(provided string) (string, string) {
	for _, k := range h.state.APIKeys {
		if k.Key == provided {
			return k.ID, k.Name
		}
	}
	return "", ""
}

// clientIP 提取调用方 IP（X-Forwarded-For 优先，其次 RemoteAddr）。
func clientIP(r *http.Request) string {
	if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
		return strings.TrimSpace(strings.Split(xf, ",")[0])
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		return host[:i]
	}
	return host
}

// logRequest 写一条调用日志并持久化（失败仅告警，不影响主流程）。
func (h *Handler) logRequest(keyID, keyName, ip, model, mapped string, status int, pt, ct int, latency, firstToken int64, stream bool, errMsg string) {
	h.muLog.Lock()
	h.state.AddRequestLog(domain.RequestLog{
		TS: time.Now().Unix(), KeyID: keyID, KeyName: keyName, IP: ip,
		Model: model, MappedModel: mapped, Status: status,
		PromptTokens: pt, CompletionTokens: ct,
		LatencyMs: latency, FirstTokenMs: firstToken, Stream: stream, Error: errMsg,
	})
	h.muLog.Unlock()
	if h.store != nil {
		if err := h.store.Save(h.state); err != nil {
			log.Printf("WARN 保存调用日志失败: %v", err)
		}
	}
}

func (h *Handler) stream(w http.ResponseWriter, r *http.Request, p provider.Provider, model string, req *protocol.ChatRequest, start time.Time, keyID, keyName, ip string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		protocol.WriteError(w, http.StatusInternalServerError, "server_error", "当前响应不支持流式输出")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	var pt, ct int
	var firstToken int64
	err := p.ChatStream(r.Context(), model, req, func(chunk *protocol.StreamChunk) error {
		if firstToken == 0 && len(chunk.Choices) > 0 && len(chunk.Choices[0].Delta.Content) > 2 {
			firstToken = time.Since(start).Milliseconds()
		}
		if chunk.Usage != nil {
			pt, ct = chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens
			return nil // usage 帧不写出站，仅采集
		}
		return protocol.WriteStreamChunk(w, flusher, chunk)
	})
	latency := time.Since(start).Milliseconds()
	if err != nil {
		h.logRequest(keyID, keyName, ip, req.Model, model, http.StatusBadGateway, pt, ct, latency, firstToken, true, err.Error())
		// OpenAI 兼容错误事件：payload 必须经 json.Marshal 转义——
		// 上游错误文本常含引号/JSON 片段，字符串拼接会产生非法 JSON（客户端报 malformed SSE）。
		payload, _ := json.Marshal(map[string]any{
			"error": map[string]string{
				"message": err.Error(),
				"type":    "server_error",
			},
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
		flusher.Flush()
		return
	}
	h.logRequest(keyID, keyName, ip, req.Model, model, http.StatusOK, pt, ct, latency, firstToken, true, "")
	protocol.WriteStreamDone(w, flusher)
}
