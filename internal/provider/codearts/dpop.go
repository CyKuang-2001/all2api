// 来源：2951461586/CodeArts2API internal/codearts/refresh.go（Apache-2.0）。
// 迁移时保持 ES256 JWS 拼装语义，公钥缺失时从私钥派生并剥掉 d。
package codearts

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// dpopProof 生成 DPoP 证明（ES256 紧凑 JWS）。
func dpopProof(privateJWK, publicJWK json.RawMessage, htm, htu string) (string, error) {
	key, err := parseECPrivateJWK(privateJWK)
	if err != nil {
		return "", err
	}
	pub, err := publicJWKMap(privateJWK, publicJWK)
	if err != nil {
		return "", err
	}
	header := map[string]any{"alg": "ES256", "typ": "dpop+jwt", "jwk": pub}
	payload := map[string]any{
		"htm": htm,
		"htu": htu,
		"iat": time.Now().Unix(),
		"jti": RandomHex(32),
	}
	hb, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	pb, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	signingInput := b64url(hb) + "." + b64url(pb)
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signingInput + "." + b64url(sig), nil
}

// publicJWKMap 返回用于 DPoP protected header 的公钥 JWK（只含 kty/crv/x/y）。
func publicJWKMap(privateJWK, publicJWK json.RawMessage) (map[string]any, error) {
	if len(publicJWK) > 0 && string(publicJWK) != "null" {
		var pub map[string]any
		if err := json.Unmarshal(publicJWK, &pub); err != nil {
			return nil, fmt.Errorf("DPoP 公钥解析失败: %w", err)
		}
		delete(pub, "d")
		if str(pub, "x") != "" && str(pub, "y") != "" {
			return pub, nil
		}
	}
	var j ecJWK
	if err := json.Unmarshal(privateJWK, &j); err != nil {
		return nil, fmt.Errorf("DPoP 私钥解析失败: %w", err)
	}
	if j.X == "" || j.Y == "" {
		return nil, fmt.Errorf("DPoP 公钥缺失，且无法从私钥派生")
	}
	return map[string]any{"kty": j.Kty, "crv": j.Crv, "x": j.X, "y": j.Y}, nil
}

type ecJWK struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	D   string `json:"d"`
}

func parseECPrivateJWK(raw json.RawMessage) (*ecdsa.PrivateKey, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("DPoP 私钥缺失")
	}
	var j ecJWK
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, fmt.Errorf("DPoP 私钥解析失败: %w", err)
	}
	if j.Kty != "EC" || j.Crv != "P-256" {
		return nil, fmt.Errorf("DPoP 私钥类型不支持: kty=%s crv=%s", j.Kty, j.Crv)
	}
	x, err := b64urlDecode(j.X)
	if err != nil {
		return nil, fmt.Errorf("DPoP 私钥 x 解析失败: %w", err)
	}
	y, err := b64urlDecode(j.Y)
	if err != nil {
		return nil, fmt.Errorf("DPoP 私钥 y 解析失败: %w", err)
	}
	d, err := b64urlDecode(j.D)
	if err != nil {
		return nil, fmt.Errorf("DPoP 私钥 d 解析失败: %w", err)
	}
	curve := elliptic.P256()
	key := &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: curve, X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)},
		D:         new(big.Int).SetBytes(d),
	}
	if !curve.IsOnCurve(key.X, key.Y) {
		return nil, fmt.Errorf("DPoP 公钥不在 P-256 曲线上")
	}
	return key, nil
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func b64urlDecode(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	return base64.RawURLEncoding.DecodeString(s)
}

// RandomHex 生成 n 字节随机十六进制串。
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strings.Repeat("0", n*2)
	}
	return hex.EncodeToString(b)
}

func str(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}
