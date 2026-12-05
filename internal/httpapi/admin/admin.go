// Package admin 实现管理 HTTP API（/api/admin/*）。
// 鉴权：X-Admin-Key 头（常量时间比较）；adminKey 为空时仅允许本机直连。
package admin

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/storage"
)

// Handler 持有管理 API 依赖。
type Handler struct {
	mu       sync.Mutex
	state    *domain.State
	store    storage.Store
	adminKey string
}

// New 创建管理 Handler。
func New(state *domain.State, store storage.Store, adminKey string) *Handler {
	return &Handler{state: state, store: store, adminKey: adminKey}
}

// Routes 返回管理路由。
func (h *Handler) Routes() (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/admin/state", h.guard(h.getState))
	mux.HandleFunc("POST /api/admin/keys", h.guard(h.addKey))
	mux.HandleFunc("DELETE /api/admin/keys/{key}", h.guard(h.deleteKey))
	mux.HandleFunc("PUT /api/admin/models/{name}", h.guard(h.setModel))
	return mux, nil
}

// guard 鉴权中间件：adminKey 为空时仅允许回环直连。
func (h *Handler) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.adminKey != "" {
			provided := r.Header.Get("X-Admin-Key")
			if subtle.ConstantTimeCompare([]byte(provided), []byte(h.adminKey)) != 1 {
				writeErr(w, http.StatusUnauthorized, "invalid admin key")
				return
			}
		} else {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil || !isLoopback(host) {
				writeErr(w, http.StatusUnauthorized, "管理密钥未配置，仅允许本机直连")
				return
			}
		}
		next(w, r)
	}
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func writeOK(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

// persist 加锁保存状态。
func (h *Handler) persist() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.store.Save(h.state)
}

func (h *Handler) getState(w http.ResponseWriter, r *http.Request) {
	writeOK(w, map[string]any{
		"api_keys": h.state.APIKeys,
		"models":   h.state.Models,
	})
}

func (h *Handler) addKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("请求体解析失败: %v", err))
		return
	}
	if strings.TrimSpace(in.Key) == "" {
		writeErr(w, http.StatusBadRequest, "key 不能为空")
		return
	}
	h.mu.Lock()
	for _, k := range h.state.APIKeys {
		if k.Key == in.Key {
			h.mu.Unlock()
			writeErr(w, http.StatusConflict, "key 已存在")
			return
		}
	}
	id := fmt.Sprintf("key-%d", len(h.state.APIKeys)+1)
	h.state.APIKeys = append(h.state.APIKeys, domain.APIKey{ID: id, Key: in.Key, Name: in.Name, Enable: true})
	h.mu.Unlock()
	if err := h.persist(); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("保存失败: %v", err))
		return
	}
	writeOK(w, map[string]string{"id": id, "status": "created"})
}

func (h *Handler) deleteKey(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	h.mu.Lock()
	found := false
	out := h.state.APIKeys[:0]
	for _, k := range h.state.APIKeys {
		if k.Key == key {
			found = true
			continue
		}
		out = append(out, k)
	}
	h.state.APIKeys = out
	h.mu.Unlock()
	if !found {
		writeErr(w, http.StatusNotFound, "key 不存在")
		return
	}
	if err := h.persist(); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("保存失败: %v", err))
		return
	}
	writeOK(w, map[string]string{"status": "deleted"})
}

func (h *Handler) setModel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var in struct {
		Enable *bool `json:"enable"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("请求体解析失败: %v", err))
		return
	}
	if in.Enable == nil {
		writeErr(w, http.StatusBadRequest, "enable 不能为空")
		return
	}
	h.mu.Lock()
	found := false
	for i := range h.state.Models {
		if h.state.Models[i].Name == name {
			h.state.Models[i].Enable = *in.Enable
			found = true
		}
	}
	h.mu.Unlock()
	if !found {
		writeErr(w, http.StatusNotFound, "模型不存在")
		return
	}
	if err := h.persist(); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("保存失败: %v", err))
		return
	}
	writeOK(w, map[string]any{"name": name, "enable": *in.Enable})
}
