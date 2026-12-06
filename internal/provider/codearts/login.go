package codearts

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultPortalHost = "https://codearts.huaweicloud.com/portal"
	LoginPluginName   = "snap_AIIDE"
	AuthRedirectPath  = "/oauth/callback"
	loginTimeout      = 5 * time.Minute
	minCallbackPort   = 10000
)

// LoginOptions 控制 CodeArts OAuth 授权流程。
type LoginOptions struct {
	PortalHost    string
	Locale        string
	Theme         int
	PluginVersion string
	CallbackPort  int
	Timeout       time.Duration
}

// LoginCompletion 是登录轮询对外返回的非敏感结果。
type LoginCompletion struct {
	Status    string
	Message   string
	AccountID string
	Name      string
	ExpiresAt time.Time
}

type pkcePair struct {
	CodeVerifier        string
	CodeChallenge       string
	CodeChallengeMethod string
}

type dpopKeyPair struct {
	PrivateKeyJWK json.RawMessage
	PublicKeyJWK  json.RawMessage
}

type LoginFlow struct {
	ID        string
	AuthURL   string
	Port      int
	Status    string
	Message   string
	Session   *Session
	Finished  time.Time
	Saved     bool
	AccountID string
	Name      string
	ExpiresAt time.Time

	provider        *Provider
	options         LoginOptions
	pkce            pkcePair
	dpop            dpopKeyPair
	server          *http.Server
	mu              sync.Mutex
	done            chan struct{}
	closed          bool
	exchangeStarted bool
}

// LoginManager 管理待完成的浏览器授权。
type LoginManager struct {
	provider *Provider
	mu       sync.Mutex
	flows    map[string]*LoginFlow
}

func newLoginManager(p *Provider) *LoginManager {
	return &LoginManager{provider: p, flows: map[string]*LoginFlow{}}
}

// Start 在本机回环地址启动 OAuth 回调并返回授权链接。
func (m *LoginManager) Start(opt LoginOptions) (*LoginFlow, error) {
	if opt.PortalHost == "" {
		opt.PortalHost = DefaultPortalHost
	}
	if opt.Locale == "" {
		opt.Locale = "zh-cn"
	}
	if opt.Theme == 0 {
		opt.Theme = 2
	}
	if opt.PluginVersion == "" {
		opt.PluginVersion = defaultPluginVersion
	}
	if opt.Timeout <= 0 {
		opt.Timeout = loginTimeout
	}
	if err := validatePortalHost(opt.PortalHost); err != nil {
		return nil, err
	}
	pkce, err := newPKCEPair()
	if err != nil {
		return nil, err
	}
	dpop, err := newDPoPKeyPair()
	if err != nil {
		return nil, err
	}
	var listener net.Listener
	port := opt.CallbackPort
	if port == 0 {
		listener, err = listenCallback()
		if err != nil {
			return nil, fmt.Errorf("启动 CodeArts 回调监听失败: %w", err)
		}
		port = listener.Addr().(*net.TCPAddr).Port
	}
	flow := &LoginFlow{
		ID: RandomHex(16), Port: port, Status: "waiting", provider: m.provider,
		options: opt, pkce: *pkce, dpop: *dpop, done: make(chan struct{}),
	}
	flow.AuthURL = buildAuthorizeURL(opt, port, pkce)
	if listener != nil {
		mux := http.NewServeMux()
		mux.HandleFunc(AuthRedirectPath, flow.handleCallback(opt))
		flow.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = flow.server.Serve(listener) }()
	}
	go flow.watchdog(opt.Timeout)

	m.mu.Lock()
	if opt.CallbackPort != 0 {
		for _, old := range m.flows {
			old.mu.Lock()
			active := !old.closed && old.Port == opt.CallbackPort
			old.mu.Unlock()
			if active {
				m.mu.Unlock()
				if flow.server != nil {
					_ = flow.server.Close()
				}
				flow.finish("failed", "", nil)
				return nil, fmt.Errorf("已有 CodeArts 登录正在进行，请先完成或取消后再试")
			}
		}
	}
	for id, old := range m.flows {
		if !old.Finished.IsZero() && time.Since(old.Finished) > 10*time.Minute {
			delete(m.flows, id)
		}
	}
	m.flows[flow.ID] = flow
	m.mu.Unlock()
	return flow, nil
}

// CallbackHandler 返回由主 HTTP 服务承载的 OAuth 回调处理器。
func (m *LoginManager) CallbackHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		var active *LoginFlow
		for _, flow := range m.flows {
			flow.mu.Lock()
			isActive := !flow.closed
			flow.mu.Unlock()
			if !isActive {
				continue
			}
			if active != nil {
				http.Error(w, "存在多个 CodeArts 登录流程，请取消后重新发起", http.StatusConflict)
				m.mu.Unlock()
				return
			}
			active = flow
		}
		m.mu.Unlock()
		if active == nil {
			http.Error(w, "CodeArts 登录流程不存在或已过期", http.StatusNotFound)
			return
		}
		active.handleCallback(active.options).ServeHTTP(w, r)
	})
}

// Poll 返回登录状态，成功时将会话安全写入 auth_dir 并加载到 Provider。
func (m *LoginManager) Poll(id string) (LoginCompletion, error) {
	m.mu.Lock()
	flow := m.flows[id]
	m.mu.Unlock()
	if flow == nil {
		return LoginCompletion{Status: "invalid"}, nil
	}
	flow.mu.Lock()
	defer flow.mu.Unlock()
	result := LoginCompletion{Status: flow.Status, Message: flow.Message}
	if flow.Status != "ready" || flow.Session == nil || flow.Saved {
		if flow.Saved {
			result.AccountID = flow.AccountID
			result.Name = flow.Name
			result.ExpiresAt = flow.ExpiresAt
		}
		return result, nil
	}
	accountID, err := m.provider.saveLoginSession(flow.Session)
	if err != nil {
		flow.Status = "save_failed"
		flow.Message = "保存 CodeArts 凭据失败: " + err.Error()
		return LoginCompletion{Status: flow.Status, Message: flow.Message}, nil
	}
	flow.Saved = true
	flow.AccountID = accountID
	flow.Name = flow.Session.AccountLabel
	flow.ExpiresAt = flow.Session.ExpiresAt
	return LoginCompletion{Status: "ready", AccountID: flow.AccountID, Name: flow.Name, ExpiresAt: flow.ExpiresAt}, nil
}

// SubmitCallback 从用户粘贴的本流程回调 URL 提取授权码并继续换取凭据。
func (m *LoginManager) SubmitCallback(id, raw string) error {
	m.mu.Lock()
	flow := m.flows[id]
	m.mu.Unlock()
	if flow == nil {
		return fmt.Errorf("登录流程不存在或已过期")
	}
	flow.mu.Lock()
	if flow.closed || flow.exchangeStarted {
		flow.mu.Unlock()
		return fmt.Errorf("CodeArts 登录流程已结束或已收到回调")
	}
	flow.mu.Unlock()
	code, err := flow.chaseCallback(raw)
	if err != nil {
		return err
	}
	return flow.startExchange(code)
}

func (f *LoginFlow) chaseCallback(raw string) (string, error) {
	current := strings.TrimSpace(raw)
	client := &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for hop := 0; hop < 10; hop++ {
		u, err := url.Parse(current)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("回调 URL 无效")
		}
		if (u.Scheme == "http" || u.Scheme == "https") && isLoopbackName(u.Hostname()) {
			if u.Path != AuthRedirectPath || (u.Port() != "" && u.Port() != strconv.Itoa(f.Port)) {
				return "", fmt.Errorf("回调 URL 不属于当前 CodeArts 登录流程")
			}
			q, err := url.ParseQuery(u.RawQuery)
			if err != nil {
				return "", fmt.Errorf("回调参数无效")
			}
			if code := f.callbackCode(u.RawQuery); code != "" {
				return code, nil
			}
			if next := q.Get("redirect"); next != "" && q.Get("secret") != "" {
				current = next
				continue
			}
			return "", fmt.Errorf("回调 URL 缺少授权码")
		}
		if !allowedCallbackHost(u) {
			return "", fmt.Errorf("回调跳转目标不在允许范围内")
		}
		req, err := http.NewRequest(http.MethodGet, current, nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("读取 CodeArts 回调跳转失败: %w", err)
		}
		location := resp.Header.Get("Location")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if location == "" {
			return "", fmt.Errorf("CodeArts 回调没有继续跳转，请粘贴浏览器最终显示的回调 URL")
		}
		next, err := u.Parse(location)
		if err != nil {
			return "", fmt.Errorf("CodeArts 回调跳转地址无效")
		}
		current = next.String()
	}
	return "", fmt.Errorf("CodeArts 回调跳转次数过多")
}

func isLoopbackName(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func allowedCallbackHost(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range []string{".huaweicloud.com", ".huaweicloud.cn", ".huawei.com", ".myhuaweicloud.com", ".myhuaweicloud.cn"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func allowedCallbackRedirect(u *url.URL) bool {
	if u == nil {
		return false
	}
	if isLoopbackName(u.Hostname()) {
		return (u.Scheme == "http" || u.Scheme == "https") && u.Path == AuthRedirectPath
	}
	return allowedCallbackHost(u)
}

func (f *LoginFlow) handleCallback(opt LoginOptions) http.HandlerFunc {
	successURL := strings.TrimRight(opt.PortalHost, "/") + "/login?login_succeed=true&uri_scheme=" + ClientID + "&locale=" + url.QueryEscape(opt.Locale)
	failureURL := strings.TrimRight(opt.PortalHost, "/") + "/login?login_succeed=false&uri_scheme=" + ClientID + "&locale=" + url.QueryEscape(opt.Locale)
	return func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("secret") != "" {
			target, err := url.Parse(query.Get("redirect"))
			if err != nil || !allowedCallbackRedirect(target) ||
				(isLoopbackName(target.Hostname()) && target.Port() != "" && target.Port() != strconv.Itoa(f.Port)) {
				f.finish("failed", "CodeArts 返回了无效的授权跳转地址", nil)
				http.Redirect(w, r, failureURL, http.StatusTemporaryRedirect)
				return
			}
			http.Redirect(w, r, target.String(), http.StatusTemporaryRedirect)
			return
		}
		code := f.callbackCode(r.URL.RawQuery)
		if code == "" {
			f.finish("failed", "CodeArts 授权未完成", nil)
			http.Redirect(w, r, failureURL, http.StatusTemporaryRedirect)
			return
		}
		http.Redirect(w, r, successURL, http.StatusTemporaryRedirect)
		_ = f.startExchange(code)
	}
}

func (f *LoginFlow) startExchange(code string) error {
	f.mu.Lock()
	if f.closed || f.exchangeStarted {
		f.mu.Unlock()
		return fmt.Errorf("CodeArts 授权码已提交或登录流程已结束")
	}
	f.exchangeStarted = true
	f.mu.Unlock()
	go f.exchange(code)
	return nil
}

func (f *LoginFlow) callbackCode(rawQuery string) string {
	q, err := url.ParseQuery(rawQuery)
	if err != nil || q.Get("code") == "" || q.Get("error") != "" {
		return ""
	}
	return q.Get("code")
}

func (f *LoginFlow) exchange(code string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	session, err := f.provider.exchangeAuthorizationCode(ctx, code, &f.pkce, &f.dpop, f.Port)
	if err != nil {
		f.finish("failed", "换取 CodeArts 凭据失败: "+err.Error(), nil)
		return
	}
	f.finish("ready", "登录成功", session)
}

func (f *LoginFlow) watchdog(timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-f.done:
	case <-timer.C:
		f.finish("expired", "登录超时，请重新发起授权", nil)
	}
}

func (f *LoginFlow) finish(status, message string, session *Session) {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	f.Status = status
	f.Message = message
	f.Finished = time.Now()
	f.Session = session
	f.mu.Unlock()
	close(f.done)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if f.server != nil {
		_ = f.server.Shutdown(ctx)
	}
}

func (p *Provider) exchangeAuthorizationCode(ctx context.Context, code string, pkce *pkcePair, dpop *dpopKeyPair, port int) (*Session, error) {
	proof, err := dpopProof(dpop.PrivateKeyJWK, dpop.PublicKeyJWK, http.MethodPost, p.cfg.TokenEndpoint)
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("client_id", ClientID)
	form.Set("code", code)
	form.Set("code_verifier", pkce.CodeVerifier)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", "http://127.0.0.1:"+strconv.Itoa(port)+AuthRedirectPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("DPoP", proof)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("授权码换取凭据请求失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var env refreshEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("授权响应解析失败 HTTP %d: %w", resp.StatusCode, err)
	}
	creds := env.Credentials
	refreshToken := env.RefreshToken
	if creds == nil && env.Result != nil {
		creds = env.Result.Credentials
		if refreshToken == "" {
			refreshToken = env.Result.RefreshToken
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || creds == nil || creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
		message := env.ErrorDescription
		if message == "" {
			message = env.Error
		}
		if message == "" {
			message = truncateStr(string(raw), 300)
		}
		return nil, fmt.Errorf("CodeArts 返回 HTTP %d: %s", resp.StatusCode, message)
	}
	session := &Session{
		AccountLabel: "CodeArts " + MaskLabel(creds.AccessKeyID),
		AccessKey:    creds.AccessKeyID, SecretKey: creds.SecretAccessKey,
		SecurityToken: creds.SecurityToken, RefreshToken: refreshToken,
		DPoPPrivateJWK: dpop.PrivateKeyJWK, DPoPPublicJWK: dpop.PublicKeyJWK,
		CodeVerifier: pkce.CodeVerifier,
	}
	if expires, err := parseTime(creds.Expiration); err == nil {
		session.ExpiresAt = expires
	}
	if session.ExpiresAt.IsZero() {
		session.ExpiresAt = time.Now().Add(DefaultCredentialTTL)
	}
	return session, nil
}

func buildAuthorizeURL(opt LoginOptions, port int, pkce *pkcePair) string {
	q := url.Values{}
	q.Set("theme", strconv.Itoa(opt.Theme))
	q.Set("locale", opt.Locale)
	q.Set("uri_scheme", ClientID)
	q.Set("client_id", ClientID)
	q.Set("port", strconv.Itoa(port))
	q.Set("code_challenge", pkce.CodeChallenge)
	q.Set("code_challenge_method", pkce.CodeChallengeMethod)
	q.Set("ticket_id", RandomHex(32))
	q.Set("plugin-name", LoginPluginName)
	q.Set("plugin-version", opt.PluginVersion)
	return strings.TrimRight(opt.PortalHost, "/") + "/authorize?" + q.Encode()
}

func newPKCEPair() (*pkcePair, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	verifier := fmt.Sprintf("%x", random)
	sum := sha256.Sum256([]byte(verifier))
	return &pkcePair{CodeVerifier: verifier, CodeChallenge: b64url(sum[:]), CodeChallengeMethod: "SHA-256"}, nil
}

func newDPoPKeyPair() (*dpopKeyPair, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	private, err := json.Marshal(map[string]string{"kty": "EC", "crv": "P-256", "x": b64url(pad32(key.X)), "y": b64url(pad32(key.Y)), "d": b64url(pad32(key.D))})
	if err != nil {
		return nil, err
	}
	public, err := json.Marshal(map[string]string{"kty": "EC", "crv": "P-256", "x": b64url(pad32(key.X)), "y": b64url(pad32(key.Y))})
	if err != nil {
		return nil, err
	}
	return &dpopKeyPair{PrivateKeyJWK: private, PublicKeyJWK: public}, nil
}

func pad32(value *big.Int) []byte {
	out := make([]byte, 32)
	value.FillBytes(out)
	return out
}

func listenCallback() (net.Listener, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	if listener.Addr().(*net.TCPAddr).Port >= minCallbackPort {
		return listener, nil
	}
	_ = listener.Close()
	for i := 0; i < 8; i++ {
		port := minCallbackPort + int(uint32FromCryptoRand()%55536)
		listener, err = net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err == nil {
			return listener, nil
		}
	}
	return nil, fmt.Errorf("无法分配大于 %d 的回调端口", minCallbackPort)
}

func (p *Provider) saveLoginSession(session *Session) (string, error) {
	if p.cfg.AuthDir == "" {
		return "", fmt.Errorf("CodeArts auth_dir 未配置")
	}
	path := filepath.Join(p.cfg.AuthDir, "login-"+session.UpstreamSessionID()[4:12]+".json")
	session.SourcePath = path
	id := credentialID(session)
	if err := SaveSessionAtomic(path, session); err != nil {
		return "", err
	}
	p.muCred.Lock()
	defer p.muCred.Unlock()
	for _, existing := range p.creds {
		if existing.UpstreamSessionID() == session.UpstreamSessionID() {
			return id, nil
		}
	}
	p.creds = append(p.creds, session)
	return id, nil
}

func uint32FromCryptoRand() uint32 {
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return 0
	}
	return uint32(raw[0])<<24 | uint32(raw[1])<<16 | uint32(raw[2])<<8 | uint32(raw[3])
}

func validatePortalHost(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("CodeArts 授权门户地址无效")
	}
	if u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")) {
		return nil
	}
	return fmt.Errorf("CodeArts 授权门户必须使用 HTTPS")
}
