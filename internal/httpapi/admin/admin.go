// Package admin 实现管理 HTTP API（/api/admin/*）。
// 鉴权：默认管理员账号 admin + 密码；登录签发 HttpOnly session cookie。
// 密码来源：配置 admin_password；未配置则首次启动生成随机密码并打印到日志。
package admin

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/provider"
	"github.com/CyKuang-2001/all2api/internal/storage"
)

const (
	sessionCookie = "admin_session"
	// sessionTTL 会话有效期 24h。
	sessionTTL = 24 * time.Hour
	// generatedPasswordLen 自动生成密码的长度（hex 字符数）。
	generatedPasswordLen = 24
)

// Handler 持有管理 API 依赖。
type Handler struct {
	mu       sync.Mutex
	state    *domain.State
	store    storage.Store
	password string // 当前管理员密码（admin 账号）
	sessions map[string]time.Time
	registry *provider.Registry
	// loginFlows 进行中的跳转登录流程（state → flow）
	loginFlows         map[string]*loginFlow
	codeartsLoginFlows map[string]*codeartsLoginFlow
}

type codeartsLoginFlow struct {
	provider provider.CodeArtsBrowserLogin
	saved    bool
}

// New 创建管理 Handler。
// adminPassword 为空时生成随机密码（调用方应通过 Password() 取出并展示）。
func New(state *domain.State, store storage.Store, adminPassword string) *Handler {
	if strings.TrimSpace(adminPassword) == "" {
		adminPassword = generatePassword()
	}
	return &Handler{
		state:    state,
		store:    store,
		password: adminPassword,
		sessions: map[string]time.Time{},
	}
}

// Password 返回当前管理员密码（首次启动自动生成时用于展示）。
func (h *Handler) Password() string { return h.password }

// SetRegistry 注入 Provider 注册表（账号动态注入能力用）。
func (h *Handler) SetRegistry(r *provider.Registry) { h.registry = r }

// generatePassword 生成随机 hex 密码。
func generatePassword() string {
	b := make([]byte, generatedPasswordLen/2)
	if _, err := rand.Read(b); err != nil {
		// 随机源失败属于系统级故障，拒绝启动比固定弱密码安全。
		panic(fmt.Sprintf("生成管理员密码失败: %v", err))
	}
	return hexEncode(b)
}

func hexEncode(b []byte) string {
	const hexChars = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = hexChars[v>>4]
		out[i*2+1] = hexChars[v&0x0f]
	}
	return string(out)
}

// Routes 返回管理路由。
func (h *Handler) Routes() (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/login", h.login)
	mux.HandleFunc("POST /api/admin/logout", h.guard(h.logout))
	mux.HandleFunc("POST /api/admin/password", h.guard(h.changePassword))
	mux.HandleFunc("GET /api/admin/me", h.guard(h.me))
	mux.HandleFunc("GET /api/admin/state", h.guard(h.getState))
	mux.HandleFunc("POST /api/admin/keys", h.guard(h.addKey))
	mux.HandleFunc("DELETE /api/admin/keys/{key}", h.guard(h.deleteKey))
	mux.HandleFunc("PUT /api/admin/models/{name}", h.guard(h.setModel))
	mux.HandleFunc("POST /api/admin/accounts", h.guard(h.addAccount))
	mux.HandleFunc("DELETE /api/admin/accounts/{id}", h.guard(h.deleteAccount))
	mux.HandleFunc("GET /api/admin/accounts", h.guard(h.listAccounts))
	mux.HandleFunc("POST /api/admin/models/refresh", h.guard(h.refreshModels))
	mux.HandleFunc("GET /api/admin/accounts/{id}/credits", h.guard(h.accountCredits))
	mux.HandleFunc("GET /api/admin/logs", h.guard(h.logsHandler))
	mux.HandleFunc("GET /api/admin/usage/summary", h.guard(h.usageSummaryHandler))
	mux.HandleFunc("POST /api/admin/accounts/login/start", h.guard(h.loginStartHandler))
	mux.HandleFunc("GET /api/admin/accounts/login/poll", h.guard(h.loginPollHandler))
	mux.HandleFunc("POST /api/admin/accounts/login/callback", h.guard(h.loginCallbackHandler))
	return mux, nil
}

// login 校验账号密码并签发 session cookie。
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("请求体解析失败: %v", err))
		return
	}
	// 用户名固定 admin；密码常量时间比较防时序探测。
	userOK := subtle.ConstantTimeCompare([]byte(in.Username), []byte("admin")) == 1
	passOK := subtle.ConstantTimeCompare([]byte(in.Password), []byte(h.password)) == 1
	if !userOK || !passOK {
		writeErr(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	token := generatePassword()
	h.mu.Lock()
	h.sessions[token] = time.Now().Add(sessionTTL)
	// 顺带清理过期会话
	now := time.Now()
	for k, exp := range h.sessions {
		if exp.Before(now) {
			delete(h.sessions, k)
		}
	}
	h.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeOK(w, map[string]any{
		"username":   "admin",
		"token":      token,
		"expires_in": int(sessionTTL.Seconds()),
	})
}

// guard 会话校验中间件。
func (h *Handler) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			writeErr(w, http.StatusUnauthorized, "未登录")
			return
		}
		h.mu.Lock()
		exp, ok := h.sessions[c.Value]
		h.mu.Unlock()
		if !ok || exp.Before(time.Now()) {
			writeErr(w, http.StatusUnauthorized, "会话已过期，请重新登录")
			return
		}
		next(w, r)
	}
}

// logout 注销当前会话。
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		h.mu.Lock()
		delete(h.sessions, c.Value)
		h.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	writeOK(w, map[string]string{"status": "logged_out"})
}

// me 返回当前登录状态。
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	writeOK(w, map[string]string{"username": "admin"})
}

// changePassword 修改管理员密码，并吊销全部已有会话。
func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("请求体解析失败: %v", err))
		return
	}
	if subtle.ConstantTimeCompare([]byte(in.OldPassword), []byte(h.password)) != 1 {
		writeErr(w, http.StatusUnauthorized, "原密码错误")
		return
	}
	if len(in.NewPassword) < 8 {
		writeErr(w, http.StatusBadRequest, "新密码至少 8 位")
		return
	}
	h.mu.Lock()
	h.password = in.NewPassword
	// 密码变更吊销所有会话，强制重新登录。
	h.sessions = map[string]time.Time{}
	h.mu.Unlock()
	writeOK(w, map[string]string{"status": "password_changed"})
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
	// 凭据原文不回传前端（避免浏览器缓存/截图泄露），只回掩码摘要。
	type accView struct {
		ID         string `json:"id"`
		Provider   string `json:"provider"`
		Name       string `json:"name"`
		Enable     bool   `json:"enable"`
		CredDigest string `json:"cred_digest"`
	}
	accounts := make([]accView, 0, len(h.state.Accounts))
	for _, a := range h.state.Accounts {
		accounts = append(accounts, accView{
			ID: a.ID, Provider: a.Provider, Name: a.Name, Enable: a.Enable,
			CredDigest: credentialDigest(a.Credential),
		})
	}
	writeOK(w, map[string]any{
		"api_keys": h.state.APIKeys,
		"models":   h.state.Models,
		"accounts": accounts,
	})
}

// credentialDigest 返回凭据的掩码摘要。
func credentialDigest(cred string) string {
	cred = strings.TrimSpace(cred)
	if cred == "" {
		return ""
	}
	if len(cred) <= 16 {
		return "•••"
	}
	return cred[:8] + "•••" + fmt.Sprintf("(%d 字节)", len(cred))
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

// accountCredits 查询单账号实时积分余额。
func (h *Handler) accountCredits(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	prov := h.findProviderOf(id)
	if prov == nil {
		writeErr(w, http.StatusNotFound, "账号不存在")
		return
	}
	fetcher, ok := prov.(provider.CreditsFetcher)
	if !ok {
		writeOK(w, map[string]any{"id": id, "credits": nil, "ok": false, "message": "该平台暂不支持积分查询"})
		return
	}
	credits, ok, msg := fetcher.FetchCredits(id)
	var reportedCredits any
	if ok {
		reportedCredits = credits
	}
	writeOK(w, map[string]any{"id": id, "credits": reportedCredits, "ok": ok, "message": msg})
}

// findProviderOf 从 state 找账号对应的 Provider。
func (h *Handler) findProviderOf(id string) provider.Provider {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, a := range h.state.Accounts {
		if a.ID == id {
			if h.registry != nil {
				if p, ok := h.registry.Get(a.Provider); ok {
					return p
				}
			}
		}
	}
	return nil
}

// refreshModels 一键刷新：调 Provider 实时 Models()（探测/清单），同步 state。
// 只新增/恢复启用，不删除用户手动添加的条目。
// Provider 实现 ModelsRefresher 时走实时拉取，否则用静态 Models()。
func (h *Handler) refreshModels(w http.ResponseWriter, r *http.Request) {
	if h.registry == nil {
		writeErr(w, http.StatusInternalServerError, "Provider 注册表未就绪")
		return
	}
	type refreshed struct {
		Provider string   `json:"provider"`
		Models   []string `json:"models"`
		Error    string   `json:"error,omitempty"`
	}
	var out []refreshed
	for _, p := range h.registry.All() {
		// echo 是内置验证 Provider，跳过刷新。
		if p.Name() == "echo" {
			continue
		}
		models := p.Models()
		// 优先实时拉取（ModelsRefresher）；失败返回空清单——
		// 以实时为准，不回落写死列表（获取不到就如实同步为空）。
		var fetchErr string
		if refresher, ok := p.(provider.ModelsRefresher); ok {
			if live, err := refresher.RefreshModels(); err == nil {
				models = live
			} else {
				fetchErr = err.Error()
				models = nil
			}
		}
		item := refreshed{Provider: p.Name(), Models: models, Error: fetchErr}
		h.replaceProviderModels(p.Name(), models)
		out = append(out, item)
	}
	if err := h.persist(); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("保存失败: %v", err))
		return
	}
	writeOK(w, map[string]any{"refreshed": out})
}

// replaceProviderModels 全量同步某 Provider 的模型：新清单为准，
// 清单外该 Provider 的旧条目移除（凭据缺失/上游失败时清空，如实呈现“无法获取”）。
func (h *Handler) replaceProviderModels(providerName string, models []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// 保留旧条目的启停状态（同名模型仍存在时）。
	prevEnable := map[string]bool{}
	var kept []domain.ModelEntry
	for _, m := range h.state.Models {
		if m.Provider == providerName {
			prevEnable[m.Name] = m.Enable
			continue // 旧条目全部移出，下面按新清单重建
		}
		kept = append(kept, m)
	}
	for _, name := range models {
		enable := true
		if e, ok := prevEnable[name]; ok {
			enable = e // 沿用用户手动停用状态
		}
		kept = append(kept, domain.ModelEntry{
			Name: name, Provider: providerName, Actual: name, Enable: enable,
		})
	}
	h.state.Models = kept
}
func (h *Handler) addAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider   string `json:"provider"`
		Name       string `json:"name"`
		Credential string `json:"credential"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("请求体解析失败: %v", err))
		return
	}
	if h.registry == nil {
		writeErr(w, http.StatusInternalServerError, "Provider 注册表未就绪")
		return
	}
	p, ok := h.registry.Get(in.Provider)
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("未知 Provider: %s", in.Provider))
		return
	}
	acceptor, ok := p.(provider.CredentialAcceptor)
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Provider %s 不支持动态添加账号", in.Provider))
		return
	}
	id, err := acceptor.AddCredential(in.Credential)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("凭据校验失败: %v", err))
		return
	}
	h.mu.Lock()
	acc := domain.ProviderAccount{
		ID: id, Provider: in.Provider, Name: in.Name,
		Credential: in.Credential, Enable: true,
	}
	h.state.Accounts = append(h.state.Accounts, acc)
	// 注入该 Provider 的模型（去重）。
	for _, m := range p.Models() {
		exists := false
		for _, em := range h.state.Models {
			if em.Name == m {
				exists = true
				break
			}
		}
		if !exists {
			h.state.Models = append(h.state.Models, domain.ModelEntry{
				Name: m, Provider: in.Provider, Actual: m, Enable: true,
			})
		}
	}
	h.mu.Unlock()
	if err := h.persist(); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("保存失败: %v", err))
		return
	}
	writeOK(w, map[string]string{"id": id, "status": "created"})
}

// deleteAccount 删除账号：移除 Provider 凭据与 state 记录。
func (h *Handler) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// 先查 Provider（state 移除后就查不到了），再移除两侧。
	h.mu.Lock()
	prov := ""
	found := false
	var removed domain.ProviderAccount
	out := h.state.Accounts[:0]
	for _, a := range h.state.Accounts {
		if a.ID == id {
			found = true
			prov = a.Provider
			removed = a
			continue
		}
		out = append(out, a)
	}
	h.state.Accounts = out
	h.mu.Unlock()
	if !found {
		writeErr(w, http.StatusNotFound, "账号不存在")
		return
	}
	if h.registry != nil {
		if p, ok := h.registry.Get(prov); ok {
			if acceptor, ok := p.(provider.CredentialAcceptor); ok {
				if err := acceptor.RemoveCredential(id); err != nil && prov == "codearts" {
					h.mu.Lock()
					h.state.Accounts = append(h.state.Accounts, removed)
					h.mu.Unlock()
					writeErr(w, http.StatusInternalServerError, fmt.Sprintf("删除 CodeArts 凭据失败: %v", err))
					return
				}
			}
		}
	}
	if err := h.persist(); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("保存失败: %v", err))
		return
	}
	writeOK(w, map[string]string{"status": "deleted"})
}
