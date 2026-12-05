// 来源：2951461586/CodeArts2API internal/codearts/signer.go（Apache-2.0）。
// 迁移时保持算法逐字节不变，仅调整包名与注释语言。
package codearts

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	sdkSigningAlgorithm = "SDK-HMAC-SHA256"
	sdkDateFormat       = "20060102T150405Z"
)

// signRequest 为一次请求生成完整的签名请求头。
func signRequest(ak, sk, securityToken, method, rawURL string, body []byte, headers map[string]string) (map[string]string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, v := range headers {
		out[strings.ToLower(k)] = v
	}
	out["host"] = u.Host
	if _, ok := out["x-sdk-date"]; !ok {
		out["x-sdk-date"] = time.Now().UTC().Format(sdkDateFormat)
	}
	if securityToken != "" {
		out["x-security-token"] = securityToken
	}
	payload := body
	switch method {
	case "PUT", "PATCH", "POST":
	default:
		payload = nil
	}
	names := make([]string, 0, len(out))
	for k := range out {
		names = append(names, k)
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, k := range names {
		ch.WriteString(k)
		ch.WriteByte(':')
		ch.WriteString(strings.TrimSpace(out[k]))
		ch.WriteByte('\n')
	}
	signedHeaders := strings.Join(names, ";")
	payloadHash := sha256Hex(payload)
	canonicalRequest := strings.Join([]string{
		method, canonicalURI(u), canonicalQuery(u), ch.String(), signedHeaders, payloadHash,
	}, "\n")
	stringToSign := strings.Join([]string{
		sdkSigningAlgorithm, out["x-sdk-date"], sha256Hex([]byte(canonicalRequest)),
	}, "\n")
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(stringToSign))
	signature := hex.EncodeToString(mac.Sum(nil))
	out["Authorization"] = sdkSigningAlgorithm + " Access=" + ak +
		", SignedHeaders=" + signedHeaders + ", Signature=" + signature
	return out, nil
}

func canonicalURI(u *url.URL) string {
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if dec, err := url.PathUnescape(s); err == nil {
			segs[i] = jsURLEncode(dec)
		} else {
			segs[i] = jsURLEncode(s)
		}
	}
	out := strings.Join(segs, "/")
	if !strings.HasSuffix(out, "/") {
		out += "/"
	}
	return out
}

func canonicalQuery(u *url.URL) string {
	if u.RawQuery == "" {
		return ""
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := q[k]
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, jsURLEncode(k)+"="+jsURLEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

func jsURLEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
	}
	return b.String()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
