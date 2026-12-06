package admin

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/provider"
)

const accountRefreshTimeout = 15 * time.Second

// accountView 是面板账号卡片视图：从凭据 JSON 中提取展示字段（不回传凭据原文）。
type accountView struct {
	ID          string `json:"id"`
	Provider    string `json:"provider"`
	Name        string `json:"name"`
	UID         string `json:"uid"`
	Nickname    string `json:"nickname"`
	Realm       string `json:"realm"` // cn / global / -
	Status      string `json:"status"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	RemainSecs  int64  `json:"remain_secs"`
	TTLSecs     int64  `json:"ttl_secs"`
	IsPermanent bool   `json:"is_permanent"`
	CredDigest  string `json:"cred_digest"`
	CredKind    string `json:"cred_kind"`
}

// credentialStatusFields 从凭据 JSON 提取展示字段（宽容解析，失败给空值）。
func credentialStatusFields(cred string) (uid, nickname, realm string, expiresAt time.Time, kind string) {
	var probe map[string]json.RawMessage
	if json.Unmarshal([]byte(cred), &probe) != nil {
		return
	}
	get := func(m map[string]json.RawMessage, key string) string {
		var s string
		if json.Unmarshal(probe[key], &s) == nil {
			return s
		}
		return ""
	}
	uid = get(probe, "uid")
	if uid == "" {
		uid = get(probe, "domainId")
	}
	nickname = get(probe, "nickname")
	if nickname == "" {
		// account.label 嵌套
		var acc struct {
			Account struct {
				Label string `json:"label"`
			} `json:"account"`
		}
		if json.Unmarshal([]byte(cred), &acc) == nil {
			nickname = acc.Account.Label
		}
	}
	if nickname == "" {
		// desktop v2: session.userName
		var dv2 struct {
			Session struct {
				UserName string `json:"userName"`
			} `json:"session"`
		}
		if json.Unmarshal([]byte(cred), &dv2) == nil {
			nickname = dv2.Session.UserName
		}
	}
	if r := get(probe, "realm"); r != "" {
		realm = r
	} else if strings.Contains(strings.ToLower(get(probe, "domain")), "workbuddy.ai") {
		realm = "global"
	} else {
		realm = "cn"
	}
	kind = get(probe, "credential_kind")
	if kind == "aksk" {
		return uid, nickname, realm, time.Time{}, "aksk"
	}
	// expiresAt：字符串 RFC3339 或数字时间戳
	var expStr struct {
		ExpiresAt  string `json:"expires_at"`
		ExpiresAt2 string `json:"expiresAt"`
	}
	if json.Unmarshal([]byte(cred), &expStr) == nil {
		for _, v := range []string{expStr.ExpiresAt, expStr.ExpiresAt2} {
			if v == "" {
				continue
			}
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				return uid, nickname, realm, t, kind
			}
		}
	}
	var expNum struct {
		ExpiresAt int64 `json:"expiresAt"`
	}
	if json.Unmarshal([]byte(cred), &expNum) == nil && expNum.ExpiresAt > 0 {
		if expNum.ExpiresAt > 1e12 {
			return uid, nickname, realm, time.UnixMilli(expNum.ExpiresAt), kind
		}
		return uid, nickname, realm, time.Unix(expNum.ExpiresAt, 0), kind
	}
	return uid, nickname, realm, time.Time{}, kind
}

// accountStatus 计算账号状态（对齐参考项目的状态分组语义）。
func accountStatus(exp time.Time, isPermanent bool) (status string, remain, ttl int64) {
	if isPermanent {
		return "online", 0, 0
	}
	if exp.IsZero() {
		return "unknown", 0, 0
	}
	remain = int64(time.Until(exp).Seconds())
	// TTL 以 2h STS 常规有效期估算；已过期按 0 处理。
	ttl = int64((2 * time.Hour).Seconds())
	if remain <= 0 {
		return "expired", 0, ttl
	}
	if remain < 600 { // 10 分钟内到期 = 需处理
		return "expiring", remain, ttl
	}
	return "online", remain, ttl
}

// listAccounts 返回账号卡片视图列表。
func (h *Handler) listAccounts(w http.ResponseWriter, r *http.Request) {
	views := make([]accountView, 0, len(h.state.Accounts))
	for _, a := range h.state.Accounts {
		uid, nickname, realm, exp, kind := credentialStatusFields(a.Credential)
		isPerm := kind == "aksk"
		if h.registry != nil {
			if p, ok := h.registry.Get(a.Provider); ok {
				if refresher, ok := p.(provider.CredentialRefresher); ok {
					ctx, cancel := context.WithTimeout(r.Context(), accountRefreshTimeout)
					err := refresher.RefreshCredential(ctx, a.ID)
					cancel()
					if err != nil {
						log.Printf("WARN 管理面板续期账号凭据失败 provider=%s account=%s", a.Provider, a.ID)
					}
				}
				if expiryProvider, ok := p.(provider.CredentialExpiryProvider); ok {
					if liveExpiry, ok := expiryProvider.CredentialExpiry(a.ID); ok {
						exp = liveExpiry
					}
				}
			}
		}
		status, remain, ttl := accountStatus(exp, isPerm)
		if !a.Enable {
			status = "disabled"
		}
		views = append(views, accountView{
			ID: a.ID, Provider: a.Provider, Name: a.Name,
			UID: uid, Nickname: nickname, Realm: realm,
			Status: status, ExpiresAt: toRFC3339IfSet(exp),
			RemainSecs: remain, TTLSecs: ttl,
			IsPermanent: isPerm, CredDigest: credentialDigest(a.Credential), CredKind: kind,
		})
	}
	writeOK(w, map[string]any{"accounts": views})
}

func toRFC3339IfSet(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

var _ = domain.State{} // 保持 domain 引用
