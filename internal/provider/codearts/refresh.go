package codearts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ClientID 是 OAuth 客户端标识（对齐 CodeArts Agent）。
const ClientID = "codearts-agent"

// RefreshResult 是一次续期的结果。
type RefreshResult struct {
	AccessKey     string
	SecretKey     string
	SecurityToken string
	ExpiresAt     time.Time
	RefreshToken  string
}

type refreshEnvelope struct {
	Credentials *struct {
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
		SecurityToken   string `json:"security_token"`
		Expiration      string `json:"expiration"`
	} `json:"credentials"`
	RefreshToken string `json:"refresh_token"`
	Result       *struct {
		Credentials *struct {
			AccessKeyID     string `json:"access_key_id"`
			SecretAccessKey string `json:"secret_access_key"`
			SecurityToken   string `json:"security_token"`
			Expiration      string `json:"expiration"`
		} `json:"credentials"`
		RefreshToken string `json:"refresh_token"`
	} `json:"result"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// refresh 用 refresh_token 换取新的 STS 临时凭据。
func (p *Provider) refresh(ctx context.Context, s *Session) (*RefreshResult, error) {
	if !s.HasRefresh() {
		return nil, fmt.Errorf("缺少 refresh_token / DPoP 私钥 / PKCE verifier，无法续期")
	}
	proof, err := dpopProof(s.DPoPPrivateJWK, s.DPoPPublicJWK, http.MethodPost, p.cfg.TokenEndpoint)
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("client_id", ClientID)
	form.Set("code_verifier", s.CodeVerifier)
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", s.RefreshToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("DPoP", proof)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("续期请求失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var env refreshEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("续期响应解析失败 HTTP %d: %s", resp.StatusCode, truncateStr(string(raw), 300))
	}
	creds := env.Credentials
	refreshToken := env.RefreshToken
	if creds == nil && env.Result != nil {
		creds = env.Result.Credentials
		if refreshToken == "" {
			refreshToken = env.Result.RefreshToken
		}
	}
	if creds == nil || creds.AccessKeyID == "" {
		msg := env.ErrorDescription
		if msg == "" {
			msg = env.Error
		}
		if msg == "" {
			msg = truncateStr(string(raw), 300)
		}
		return nil, fmt.Errorf("续期失败 HTTP %d: %s", resp.StatusCode, msg)
	}
	out := &RefreshResult{
		AccessKey:     creds.AccessKeyID,
		SecretKey:     creds.SecretAccessKey,
		SecurityToken: creds.SecurityToken,
		RefreshToken:  refreshToken,
	}
	if creds.Expiration != "" {
		if t, err := parseTime(creds.Expiration); err == nil {
			out.ExpiresAt = t
		}
	}
	if out.ExpiresAt.IsZero() {
		out.ExpiresAt = time.Now().Add(DefaultCredentialTTL)
	}
	return out, nil
}

// accountLocks 保存按凭据标识串行的互斥锁。
var accountLocks = struct {
	sync.Mutex
	m map[string]*sync.Mutex
}{m: map[string]*sync.Mutex{}}

// lockFor 返回该会话的账号锁（按 Session 指针地址标识）。
func lockFor(s *Session) *sync.Mutex {
	accountLocks.Lock()
	defer accountLocks.Unlock()
	key := fmt.Sprintf("%p", s)
	mu, ok := accountLocks.m[key]
	if !ok {
		mu = &sync.Mutex{}
		accountLocks.m[key] = mu
	}
	return mu
}

// ensureFresh 在凭据临近过期时续期并按账号串行。
func (p *Provider) ensureFresh(ctx context.Context, s *Session) (*Session, error) {
	if s.Valid(30 * time.Second) {
		return s, nil
	}
	mu := lockFor(s)
	mu.Lock()
	defer mu.Unlock()
	// 拿到锁后复核：并发排队者可能已由前一次调用完成续期。
	if s.Valid(30 * time.Second) {
		return s, nil
	}
	res, err := p.refresh(ctx, s)
	if err != nil {
		return nil, err
	}
	s.AccessKey = res.AccessKey
	s.SecretKey = res.SecretKey
	s.SecurityToken = res.SecurityToken
	s.ExpiresAt = res.ExpiresAt
	if res.RefreshToken != "" {
		s.RefreshToken = res.RefreshToken
	}
	// DPAPI 来源无 SourcePath，只内存替换；auth_dir 来源写回 JSON 副本。
	if s.SourcePath != "" {
		if err := SaveSessionAtomic(s.SourcePath, s); err != nil {
			return nil, fmt.Errorf("写回续期凭据失败: %w", err)
		}
	}
	return s, nil
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
