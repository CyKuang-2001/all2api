// 来源：2951461586/CodeArts2API DPoP JWS 行为（Apache-2.0）。
package codearts

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func testPrivateJWK(t *testing.T) json.RawMessage {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	jwk := map[string]any{
		"kty": "EC", "crv": "P-256",
		"x": b64(key.X.Bytes()), "y": b64(key.Y.Bytes()), "d": b64(key.D.Bytes()),
	}
	raw, err := json.Marshal(jwk)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func decodeJWSPart(t *testing.T, part string) map[string]any {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		t.Fatalf("base64url decode: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("json decode: %v", err)
	}
	return out
}

func TestDPoPProof(t *testing.T) {
	priv := testPrivateJWK(t)
	proof, err := dpopProof(priv, nil, "POST", "https://sts.example/v1/oauth2/tokens")
	if err != nil {
		t.Fatalf("dpopProof: %v", err)
	}
	parts := splitJWS(t, proof)
	header := decodeJWSPart(t, parts[0])
	payload := decodeJWSPart(t, parts[1])
	if header["alg"] != "ES256" || header["typ"] != "dpop+jwt" {
		t.Fatalf("header=%v", header)
	}
	jwk, ok := header["jwk"].(map[string]any)
	if !ok {
		t.Fatalf("jwk missing: %v", header)
	}
	if _, ok := jwk["d"]; ok {
		t.Fatalf("jwk must not contain private d: %v", jwk)
	}
	if payload["htm"] != "POST" || payload["htu"] != "https://sts.example/v1/oauth2/tokens" || payload["iat"] == nil || payload["jti"] == nil {
		t.Fatalf("payload=%v", payload)
	}
}

func TestDPoPProofWithPublicJWKStripsD(t *testing.T) {
	priv := testPrivateJWK(t)
	// 模拟错误导出：publicKeyJwk 里也带了私钥 d。
	pub := priv
	proof, err := dpopProof(priv, pub, "POST", "https://sts.example/token")
	if err != nil {
		t.Fatalf("dpopProof: %v", err)
	}
	parts := splitJWS(t, proof)
	header := decodeJWSPart(t, parts[0])
	jwk := header["jwk"].(map[string]any)
	if _, ok := jwk["d"]; ok {
		t.Fatalf("public jwk must strip d: %v", jwk)
	}
}

func splitJWS(t *testing.T, proof string) []string {
	t.Helper()
	var out []string
	start := 0
	for i := 0; i < len(proof); i++ {
		if proof[i] == '.' {
			out = append(out, proof[start:i])
			start = i + 1
		}
	}
	out = append(out, proof[start:])
	if len(out) != 3 {
		t.Fatalf("jws parts=%d proof=%s", len(out), proof)
	}
	return out
}
