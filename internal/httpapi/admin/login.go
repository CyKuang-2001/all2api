package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/provider"
)

// loginFlow 实现 WorkBuddy 跳转登录三段式：
// start → 上游 POST /v2/plugin/auth/state 得 authUrl；
// poll  → GET /v2/plugin/auth/token（等授权）+ GET /v2/plugin/login/account（账号信息）。
// 协议事实来源：workbuddy-manager server/services/tencent.py（MIT）与 workbuddy2api cmd/login。
type loginFlow struct {
	chatBase string
	client   *http.Client
	mu       sync.Mutex
	// state → 发起时间（TTL 5 分钟，对齐上游 auth state 有效期）
	states map[string]time.Time
}

// loginResult 是一次 poll 的结果。
type loginResult struct {
	Status       string `json:"status"` // waiting / ready / expired / invalid
	UID          string `json:"uid,omitempty"`
	Nickname     string `json:"nickname,omitempty"`
	EnterpriseID string `json:"enterprise_id,omitempty"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresAt    int64  `json:"expires_at,omitempty"`
	Domain       string `json:"domain,omitempty"`
	Realm        string `json:"realm,omitempty"`
}

const loginStateTTL = 5 * time.Minute

func newLoginFlow(chatBase string) *loginFlow {
	return &loginFlow{chatBase: chatBase, client: http.DefaultClient, states: map[string]time.Time{}}
}

// start 发起登录，返回 state 与跳转 URL。
func (f *loginFlow) start() (state, authURL string, err error) {
	body := strings.NewReader(`{}`)
	req, err := http.NewRequest(http.MethodPost, f.chatBase+"/v2/plugin/auth/state?platform=CLI", body)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("请求上游登录失败: %w", err)
	}
	defer resp.Body.Close()
	var env struct {
		Code int `json:"code"`
		Data struct {
			State   string `json:"state"`
			AuthURL string `json:"authUrl"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return "", "", fmt.Errorf("解析登录响应失败: %w", err)
	}
	if env.Code != 0 || env.Data.State == "" {
		return "", "", fmt.Errorf("获取授权链接失败 code=%d", env.Code)
	}
	f.mu.Lock()
	f.states[env.Data.State] = time.Now()
	f.mu.Unlock()
	return env.Data.State, env.Data.AuthURL, nil
}

// poll 轮询扫码结果。
func (f *loginFlow) poll(state string) loginResult {
	f.mu.Lock()
	created, ok := f.states[state]
	f.mu.Unlock()
	if !ok {
		return loginResult{Status: "invalid"}
	}
	if time.Since(created) > loginStateTTL {
		f.mu.Lock()
		delete(f.states, state)
		f.mu.Unlock()
		return loginResult{Status: "expired"}
	}
	// 1. token
	res := f.getJSON(f.chatBase+"/v2/plugin/auth/token?state="+state, "")
	var tokenEnv struct {
		Code int `json:"code"`
		Data struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
			ExpiresIn    int    `json:"expiresIn"`
			Domain       string `json:"domain"`
		} `json:"data"`
	}
	if res != nil && json.Unmarshal(res, &tokenEnv) == nil && tokenEnv.Code == 0 && tokenEnv.Data.AccessToken != "" {
		// 2. account
		acctRes := f.getJSON(f.chatBase+"/v2/plugin/login/account?state="+state, tokenEnv.Data.AccessToken)
		var acctEnv struct {
			Code int `json:"code"`
			Data struct {
				UID          string `json:"uid"`
				Nickname     string `json:"nickname"`
				EnterpriseID string `json:"enterpriseId"`
			} `json:"data"`
		}
		if acctRes != nil && json.Unmarshal(acctRes, &acctEnv) == nil && acctEnv.Code == 0 && acctEnv.Data.UID != "" {
			return loginResult{
				Status:       "ready",
				UID:          acctEnv.Data.UID,
				Nickname:     acctEnv.Data.Nickname,
				EnterpriseID: acctEnv.Data.EnterpriseID,
				AccessToken:  tokenEnv.Data.AccessToken,
				RefreshToken: tokenEnv.Data.RefreshToken,
				ExpiresAt:    time.Now().Add(time.Duration(tokenEnv.Data.ExpiresIn) * time.Second).Unix(),
				Domain:       tokenEnv.Data.Domain,
				Realm:        "cn",
			}
		}
	}
	return loginResult{Status: "waiting"}
}

// getJSON 发起 GET 并读 body（错误/非 200 返回 nil）。
func (f *loginFlow) getJSON(url, token string) []byte {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := f.client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return nil
	}
	defer resp.Body.Close()
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	for {
		n, rerr := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if rerr != nil {
			break
		}
		if len(buf) > 1<<20 {
			break
		}
	}
	return buf
}

// ——— HTTP 端点：start/poll + ready 后自动落盘 ———

// loginStartHandler POST /api/admin/accounts/login/start
func (h *Handler) loginStartHandler(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider string `json:"provider"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体解析失败")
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
	if codeartsLogin, ok := p.(provider.CodeArtsBrowserLogin); ok {
		state, authURL, callbackURL, err := codeartsLogin.StartCodeArtsLogin()
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		h.mu.Lock()
		if h.codeartsLoginFlows == nil {
			h.codeartsLoginFlows = map[string]*codeartsLoginFlow{}
		}
		h.codeartsLoginFlows[state] = &codeartsLoginFlow{provider: codeartsLogin}
		h.mu.Unlock()
		writeOK(w, map[string]string{"state": state, "auth_url": authURL, "callback_url": callbackURL, "provider": in.Provider})
		return
	}
	redirector, ok := p.(provider.LoginRedirector)
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Provider %s 不支持跳转登录", in.Provider))
		return
	}
	flow := newLoginFlow(redirector.LoginChatBase())
	state, authURL, err := flow.start()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	h.mu.Lock()
	if h.loginFlows == nil {
		h.loginFlows = map[string]*loginFlow{}
	}
	h.loginFlows[state] = flow
	h.mu.Unlock()
	writeOK(w, map[string]string{"state": state, "auth_url": authURL, "provider": in.Provider})
}

// loginPollHandler GET /api/admin/accounts/login/poll?state=...
// ready 时自动注入 Provider 并持久化账号。
func (h *Handler) loginPollHandler(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	if state == "" {
		writeErr(w, http.StatusBadRequest, "state 不能为空")
		return
	}
	h.mu.Lock()
	flow, ok := h.loginFlows[state]
	codeartsFlow := h.codeartsLoginFlows[state]
	h.mu.Unlock()
	if codeartsFlow != nil {
		res, err := codeartsFlow.provider.PollCodeArtsLogin(state)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		if res.Status == "ready" {
			credentialMetadata, _ := json.Marshal(map[string]any{
				"credential_source": "auth_dir",
				"account":           map[string]string{"label": res.Name},
				"expires_at":        res.ExpiresAt,
			})
			h.mu.Lock()
			if !codeartsFlow.saved {
				codeartsFlow.saved = true
				exists := false
				for _, account := range h.state.Accounts {
					if account.ID == res.AccountID {
						exists = true
						break
					}
				}
				if !exists {
					h.state.Accounts = append(h.state.Accounts, domain.ProviderAccount{
						ID: res.AccountID, Provider: "codearts", Name: res.Name, Credential: string(credentialMetadata), Enable: true,
					})
				}
			}
			h.mu.Unlock()
			if err := h.persist(); err != nil {
				writeErr(w, http.StatusInternalServerError, fmt.Sprintf("保存账号状态失败: %v", err))
				return
			}
		}
		writeOK(w, map[string]any{
			"status": res.Status, "message": res.Message, "account_id": res.AccountID,
			"nickname": res.Name, "expires_at": res.ExpiresAt,
		})
		return
	}
	if !ok {
		writeOK(w, loginResult{Status: "invalid"})
		return
	}
	res := flow.poll(state)
	if res.Status != "ready" {
		writeOK(w, res)
		return
	}
	// ready：组装凭据 JSON，走 AddCredential 统一落盘。
	cred, _ := json.Marshal(map[string]any{
		"accessToken":  res.AccessToken,
		"refreshToken": res.RefreshToken,
		"expiresAt":    res.ExpiresAt,
		"uid":          res.UID,
		"nickname":     res.Nickname,
		"enterpriseId": res.EnterpriseID,
		"domain":       res.Domain,
		"realm":        res.Realm,
	})
	id, err := h.injectCredential("workbuddy", string(cred))
	if err != nil {
		res.Status = "save_failed"
		res.Nickname = err.Error() // 复用字段承载错误信息（前端展示）
		writeOK(w, res)
		return
	}
	// 成功后丢弃 state
	h.mu.Lock()
	delete(h.loginFlows, state)
	h.mu.Unlock()
	res.Domain = id // 复用字段返回账号 ID
	writeOK(w, res)
}

// loginCallbackHandler 接收远端浏览器未能访问网关回环地址时粘贴的 OAuth 回调 URL。
func (h *Handler) loginCallbackHandler(w http.ResponseWriter, r *http.Request) {
	var in struct {
		State       string `json:"state"`
		CallbackURL string `json:"callback_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || in.State == "" || in.CallbackURL == "" {
		writeErr(w, http.StatusBadRequest, "state 和 callback_url 不能为空")
		return
	}
	h.mu.Lock()
	flow := h.codeartsLoginFlows[in.State]
	h.mu.Unlock()
	if flow == nil {
		writeErr(w, http.StatusNotFound, "登录会话不存在或已过期")
		return
	}
	if err := flow.provider.SubmitCodeArtsCallback(in.State, in.CallbackURL); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{"accepted": true, "message": "已收到授权回调，正在换取凭据"})
}

// injectCredential 按 Provider 名注入凭据并持久化（addAccount 的复用入口）。
func (h *Handler) injectCredential(providerName, credential string) (string, error) {
	p, ok := h.registry.Get(providerName)
	if !ok {
		return "", fmt.Errorf("未知 Provider: %s", providerName)
	}
	acceptor, ok := p.(provider.CredentialAcceptor)
	if !ok {
		return "", fmt.Errorf("Provider %s 不支持动态添加账号", providerName)
	}
	id, err := acceptor.AddCredential(credential)
	if err != nil {
		return "", err
	}
	h.mu.Lock()
	h.state.Accounts = append(h.state.Accounts, domain.ProviderAccount{
		ID: id, Provider: providerName, Name: "登录-" + time.Now().Format("0102-1504"),
		Credential: credential, Enable: true,
	})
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
				Name: m, Provider: providerName, Actual: m, Enable: true,
			})
		}
	}
	h.mu.Unlock()
	if err := h.persist(); err != nil {
		return id, fmt.Errorf("保存失败: %w", err)
	}
	return id, nil
}
