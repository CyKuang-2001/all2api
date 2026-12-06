package codearts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CredentialKind 区分 STS 临时凭据与 IAM 永久 AK/SK。
type CredentialKind string

const (
	// kindSTS 默认零值：STS 临时凭据。
	kindSTS CredentialKind = ""
	// CredentialKindAKSK 永久 AK/SK，不过期。
	CredentialKindAKSK CredentialKind = "aksk"
)

// DefaultCredentialTTL 是拿不到过期时间时的保守有效期（STS 约 2 小时）。
const DefaultCredentialTTL = 110 * time.Minute

// SecretItemKey 是 VS Code secret storage 中存放 CodeArts 登录会话的键。
const SecretItemKey = `secret://{"extensionId":"huaweicloud.authentication","key":"HuaweiCloudSession"}`

// Session 是归一化后的 CodeArts 凭据。
type Session struct {
	AccountLabel   string          `json:"account_label,omitempty"`
	DomainID       string          `json:"domain_id,omitempty"`
	AccessKey      string          `json:"access_key"`
	SecretKey      string          `json:"secret_key"`
	SecurityToken  string          `json:"security_token,omitempty"`
	AccessToken    string          `json:"access_token,omitempty"`
	ExpiresAt      time.Time       `json:"expires_at,omitempty"`
	RefreshToken   string          `json:"refresh_token,omitempty"`
	CredentialKind CredentialKind  `json:"credential_kind,omitempty"`
	DPoPPrivateJWK json.RawMessage `json:"dpop_private_jwk,omitempty"`
	DPoPPublicJWK  json.RawMessage `json:"dpop_public_jwk,omitempty"`
	CodeVerifier   string          `json:"code_verifier,omitempty"`
	SourcePath     string          `json:"source_path,omitempty"`
	raw            map[string]any
}

// IsPermanent 报告是否为不过期的 AK/SK。
func (s *Session) IsPermanent() bool { return s != nil && s.CredentialKind == CredentialKindAKSK }

// Valid 报告凭据在 margin 内是否仍有效。
func (s *Session) Valid(margin time.Duration) bool {
	if s == nil || s.AccessKey == "" || s.SecretKey == "" {
		return false
	}
	if s.IsPermanent() {
		return true
	}
	if s.ExpiresAt.IsZero() {
		return false
	}
	return time.Now().Add(margin).Before(s.ExpiresAt)
}

// HasRefresh 报告是否具备续期材料。
func (s *Session) HasRefresh() bool {
	if s == nil || s.IsPermanent() {
		return false
	}
	return s.RefreshToken != "" && len(s.DPoPPrivateJWK) > 0 && s.CodeVerifier != ""
}

// UpstreamSessionID 返回按凭据稳定复用的上游会话 ID。
// 复刻参考算法：ses_<sha256(DomainID|AccessKey) 前 8 字节 hex>；
// DomainID 与 AccessKey 均空时回退 AccountLabel，AccountLabel 也空返回空串。
func (s *Session) UpstreamSessionID() string {
	if s == nil {
		return ""
	}
	seed := s.DomainID + "|" + s.AccessKey
	if s.DomainID == "" && s.AccessKey == "" {
		if s.AccountLabel == "" {
			return ""
		}
		seed = s.AccountLabel
	}
	sum := sha256.Sum256([]byte(seed))
	return "ses_" + hex.EncodeToString(sum[:8])
}

// LoadCredentials 加载 auth_dir 下的凭据文件，兼容 AK/SK 与参考 session JSON。
func LoadCredentials(dir string) ([]*Session, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取凭据目录失败: %w", err)
	}
	var out []*Session
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取凭据 %s 失败: %w", path, err)
		}
		s, err := parseCredentialFile(raw)
		if err != nil {
			return nil, fmt.Errorf("解析凭据 %s 失败: %w", path, err)
		}
		s.SourcePath = path
		out = append(out, s)
	}
	return out, nil
}

// IsLoginCredentialReference 报告 JSON 是否是浏览器授权账号的非敏感状态引用。
// 实际凭据由 New 从 auth_dir 加载，因此启动恢复时不能重复注入该元数据。
func IsLoginCredentialReference(raw string) bool {
	var reference struct {
		Source string `json:"credential_source"`
	}
	return json.Unmarshal([]byte(raw), &reference) == nil && reference.Source == "auth_dir"
}

// parseCredentialFile 解析单个凭据文件：AK/SK 扁平形或参考 session 嵌套形。
func parseCredentialFile(raw []byte) (*Session, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if _, ok := probe["credential_kind"]; ok && string(probe["credential_kind"]) == `"aksk"` {
		var f struct {
			AccessKey    string `json:"access_key"`
			SecretKey    string `json:"secret_key"`
			AccountLabel string `json:"account_label"`
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, err
		}
		if f.AccessKey == "" || f.SecretKey == "" {
			return nil, fmt.Errorf("aksk 凭据缺少 access_key/secret_key")
		}
		return &Session{
			AccessKey: f.AccessKey, SecretKey: f.SecretKey,
			AccountLabel: f.AccountLabel, CredentialKind: CredentialKindAKSK,
		}, nil
	}
	// 参考嵌套形 / 顶层扁平形都走 parseSessionJSON。
	return parseSessionJSON(raw)
}

// parseSessionJSON 解析参考 session JSON（state.vscdb 明文形态）。
func parseSessionJSON(plain []byte) (*Session, error) {
	var m map[string]any
	if err := json.Unmarshal(plain, &m); err != nil {
		return nil, err
	}
	s := &Session{raw: m}
	s.AccountLabel = str(nested(m, "account"), "label")
	s.DomainID = str(m, "domainId")
	s.AccessKey = str(m, "accessKey")
	s.SecretKey = str(m, "secretKey")
	s.SecurityToken = str(m, "securitytoken")
	s.AccessToken = str(m, "accessToken")
	s.RefreshToken = str(m, "refresh_token")
	if v := str(m, "expires_at"); v != "" {
		if t, err := parseTime(v); err == nil {
			s.ExpiresAt = t
		}
	}
	if s.ExpiresAt.IsZero() {
		s.ExpiresAt = time.Now().Add(DefaultCredentialTTL)
	}
	if lc, ok := m["loginContext"].(map[string]any); ok {
		s.CodeVerifier = str(nested(lc, "pkcePair"), "codeVerifier")
		if pair, ok := lc["dpopKeyPair"].(map[string]any); ok {
			s.DPoPPrivateJWK = marshalRaw(pair["privateKeyJwk"])
			s.DPoPPublicJWK = marshalRaw(pair["publicKeyJwk"])
		}
	}
	if s.AccessKey == "" || s.SecretKey == "" {
		return nil, fmt.Errorf("session 缺少 accessKey/secretKey")
	}
	return s, nil
}

// SaveSessionAtomic 以 0600 tmp+rename 写回凭据 JSON。
// 写出双格式键（snake_case 本格式 + camelCase 参考格式），保证
// LoadCredentials 的 parseSessionJSON 能往返解析；DPoP/PKCE 材料完整保留。
func SaveSessionAtomic(path string, s *Session) error {
	if s == nil {
		return fmt.Errorf("session 不能为空")
	}
	obj := map[string]any{
		// camelCase（参考 session JSON 形态，解析主路径）
		"account":       map[string]any{"label": s.AccountLabel},
		"domainId":      s.DomainID,
		"accessKey":     s.AccessKey,
		"secretKey":     s.SecretKey,
		"securitytoken": s.SecurityToken,
		"accessToken":   s.AccessToken,
		"refresh_token": s.RefreshToken,
		"expires_at":    s.ExpiresAt.Format(time.RFC3339),
		"loginContext": map[string]any{
			"pkcePair":    map[string]any{"codeVerifier": s.CodeVerifier},
			"dpopKeyPair": map[string]any{"privateKeyJwk": json.RawMessage(s.DPoPPrivateJWK), "publicKeyJwk": json.RawMessage(s.DPoPPublicJWK)},
		},
		// snake_case（本格式冗余键，便于人工阅读与未来格式演进）
		"credential_kind": string(s.CredentialKind),
		"account_label":   s.AccountLabel,
		"domain_id":       s.DomainID,
		"access_key":      s.AccessKey,
		"secret_key":      s.SecretKey,
		"security_token":  s.SecurityToken,
		"source_path":     s.SourcePath,
	}
	b, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func parseTime(v string) (time.Time, error) {
	for _, layout := range []string{
		time.RFC3339Nano, time.RFC3339,
		"2006-01-02T15:04:05.000Z", "2006-01-02T15:04:05Z",
	} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return time.Time{}, &time.ParseError{Layout: time.RFC3339, Value: v}
}

// nested 取嵌套 map 字段。
func nested(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return nil
}

// parseDesktopV2 解析新版 CodeArts 桌面端（secretStorage）明文 JSON：
// {"session":{camelCase 凭据},"loginContext":{pkcePair,dpopKeyPair}}。
// dpopKeyPair.privateKey 可能是字符串化的 JWK，自动解包。
func parseDesktopV2(plain []byte) (*Session, error) {
	var m map[string]any
	if err := json.Unmarshal(plain, &m); err != nil {
		return nil, err
	}
	sess := nested(m, "session")
	lc := nested(m, "loginContext")
	if sess == nil {
		return nil, fmt.Errorf("缺少 session 字段")
	}
	s := &Session{raw: m}
	s.AccountLabel = str(sess, "userName")
	s.DomainID = str(sess, "domainId")
	s.AccessKey = str(sess, "accessKey")
	s.SecretKey = str(sess, "secretKey")
	s.SecurityToken = str(sess, "securityToken")
	s.AccessToken = str(sess, "accessToken")
	s.RefreshToken = str(sess, "refreshToken")
	if v := str(sess, "expiresAt"); v != "" {
		if t, err := parseTime(v); err == nil {
			s.ExpiresAt = t
		}
	}
	if s.ExpiresAt.IsZero() {
		// expiresAt 可能是数字时间戳（毫秒/秒）
		if v, ok := sess["expiresAt"].(float64); ok && v > 0 {
			if v > 1e12 {
				s.ExpiresAt = time.UnixMilli(int64(v))
			} else {
				s.ExpiresAt = time.Unix(int64(v), 0)
			}
		}
	}
	if s.ExpiresAt.IsZero() {
		s.ExpiresAt = time.Now().Add(DefaultCredentialTTL)
	}
	if lc != nil {
		s.CodeVerifier = str(nested(lc, "pkcePair"), "codeVerifier")
		if pair := nested(lc, "dpopKeyPair"); pair != nil {
			s.DPoPPrivateJWK = unwrapJWK(pair["privateKey"])
			s.DPoPPublicJWK = unwrapJWK(pair["publicKey"])
		}
	}
	if s.AccessKey == "" || s.SecretKey == "" {
		return nil, fmt.Errorf("desktop v2 缺少 accessKey/secretKey")
	}
	return s, nil
}

// unwrapJWK 把字符串化 JWK 解包为 RawMessage；已是对象则原样序列化。
func unwrapJWK(v any) json.RawMessage {
	switch t := v.(type) {
	case string:
		if t == "" {
			return nil
		}
		return json.RawMessage(t)
	case map[string]any:
		return marshalRaw(t)
	default:
		return nil
	}
}

// marshalRaw 把任意值重新序列化为 RawMessage。
func marshalRaw(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}
