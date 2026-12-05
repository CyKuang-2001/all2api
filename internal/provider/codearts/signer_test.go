// 来源：2951461586/CodeArts2API internal/codearts/signer_test.go（Apache-2.0）。
// 迁移时保留金标准期望值，只改包名与少量中文注释。
package codearts

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const (
	vecAK  = "HSTAAAAAAAAAAAAAAAAAAA"
	vecSK  = "sk-secret-0123456789abcdef"
	vecSTS = "sts-token-abc123"
)

func TestSignRequestVectors(t *testing.T) {
	cases := []struct {
		name    string
		ak      string
		sk      string
		sts     string
		method  string
		url     string
		body    string
		headers map[string]string
		want    string
	}{
		{
			name:   "POST with body, STS and padded header value",
			ak:     vecAK,
			sk:     vecSK,
			sts:    vecSTS,
			method: "POST",
			url:    "https://snap-access.cn-north-4.myhuaweicloud.com/api/v2/chat/completions",
			body:   `{"model":"glm-5.3-flash","stream":false}`,
			headers: map[string]string{
				"Content-Type":  "application/json",
				"X-Sdk-Date":    "20260101T000000Z",
				"maas_type":     "benefit",
				"model-id":      "glm-5.3-flash",
				"X-Ot-Function": "  agent-general  ",
			},
			want: "SDK-HMAC-SHA256 Access=" + vecAK +
				", SignedHeaders=content-type;host;maas_type;model-id;x-ot-function;x-sdk-date;x-security-token" +
				", Signature=d74d70f38c5d7e69b73c728740a2c7397a4191737d93f207d1a6f5fce49e99c4",
		},
		{
			name:    "GET with query, body must not be signed",
			ak:      "AKID",
			sk:      "SECRET",
			method:  "GET",
			url:     "https://opengw.developer.huaweicloud.com/api/v1/user/tokens/balance?b=2&a=1&a=0",
			body:    `{"ignored":true}`,
			headers: map[string]string{"X-Sdk-Date": "20260203T040506Z"},
			want: "SDK-HMAC-SHA256 Access=AKID, SignedHeaders=host;x-sdk-date" +
				", Signature=0acd5e903f49fd4e91d71aee6188d446d6f76863c5d8f13a4d428c0af017af45",
		},
		{
			name:   "path and query need JS urlencode",
			ak:     "AKID",
			sk:     "SECRET",
			sts:    "TOK",
			method: "POST",
			url:    "https://snap-access.cn-north-4.myhuaweicloud.com/api/v2/models/模型 名称/a$b+c?q=a b&z=~-._",
			body:   `{}`,
			headers: map[string]string{
				"X-Sdk-Date":      "20260304T050607Z",
				"x-ot-session-id": "ses_deadbeefdeadbeef",
			},
			want: "SDK-HMAC-SHA256 Access=AKID, SignedHeaders=host;x-ot-session-id;x-sdk-date;x-security-token" +
				", Signature=177aeae3dc48dc4b2dec46b1754ee2e1ea3af8d3f76044c33fe74f74df5f7224",
		},
		{
			name:    "PUT with empty body",
			ak:      "AKID",
			sk:      "SECRET",
			method:  "PUT",
			url:     "https://snap-access.cn-north-4.myhuaweicloud.com/v1/ops/claim",
			body:    "",
			headers: map[string]string{"X-Sdk-Date": "20260405T060708Z"},
			want: "SDK-HMAC-SHA256 Access=AKID, SignedHeaders=host;x-sdk-date" +
				", Signature=1ee2960c0fad87a352395c32d2e4cb4f1fc2755cd92d09822dea0994700f3f79",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := signRequest(tc.ak, tc.sk, tc.sts, tc.method, tc.url, []byte(tc.body), tc.headers)
			if err != nil {
				t.Fatalf("signRequest 返回错误: %v", err)
			}
			if got["Authorization"] != tc.want {
				t.Errorf("Authorization 不匹配\n got: %s\nwant: %s", got["Authorization"], tc.want)
			}
			if _, ok := got["host"]; !ok {
				t.Error("缺少 host 头")
			}
			if tc.sts == "" {
				if _, ok := got["x-security-token"]; ok {
					t.Error("security token 为空时不应注入 x-security-token")
				}
			}
		})
	}
}

func TestSignRequestHeaderNameIsNotTrimmed(t *testing.T) {
	got, err := signRequest("AK", "SK", "", "GET", "https://h/p", nil, map[string]string{"X-Sdk-Date": "20260101T000000Z"})
	if err != nil {
		t.Fatal(err)
	}
	if got["Authorization"] == "" {
		t.Fatal("未生成 Authorization")
	}
	if _, ok := got["x-sdk-date"]; !ok {
		t.Error("header 键应被小写化")
	}
}

func TestSignRequestDoesNotMutateInput(t *testing.T) {
	in := map[string]string{"Content-Type": "application/json", "X-Sdk-Date": "20260101T000000Z"}
	before := len(in)
	if _, err := signRequest("AK", "SK", "STS", "POST", "https://h/p", []byte("{}"), in); err != nil {
		t.Fatal(err)
	}
	if len(in) != before {
		t.Errorf("入参 headers 被就地修改：%d → %d", before, len(in))
	}
	if _, ok := in["host"]; ok {
		t.Error("不应把 host 写回调用方的 map")
	}
	if in["Content-Type"] != "application/json" {
		t.Error("入参 headers 的值被修改")
	}
}

func TestSignRequestAutoDate(t *testing.T) {
	got, err := signRequest("AK", "SK", "", "GET", "https://h/p", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d{8}T\d{6}Z$`).MatchString(got["x-sdk-date"]) {
		t.Errorf("自动生成的 x-sdk-date 格式不对: %q", got["x-sdk-date"])
	}
	if !strings.HasPrefix(got["Authorization"], sdkSigningAlgorithm+" Access=AK, ") {
		t.Errorf("Authorization 前缀不对: %q", got["Authorization"])
	}
}

func TestCanonicalURI(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"https://h/api/v2/chat/completions", "/api/v2/chat/completions/"},
		{"https://h/", "/"},
		{"https://h", "/"},
		{"https://h/a/b/", "/a/b/"},
		{"https://h/a$b+c", "/a%24b%2Bc/"},
		{"https://h/模型 名称", "/%E6%A8%A1%E5%9E%8B%20%E5%90%8D%E7%A7%B0/"},
	}
	for _, c := range cases {
		u, err := url.Parse(c.raw)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", c.raw, err)
		}
		if got := canonicalURI(u); got != c.want {
			t.Errorf("canonicalURI(%s) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestCanonicalQuery(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"", ""},
		{"b=2&a=1&a=0", "a=0&a=1&b=2"},
		{"z=~-._", "z=~-._"},
		{"q=a b", "q=a%20b"},
	}
	for _, c := range cases {
		u, err := url.Parse("https://h/p?" + c.raw)
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", c.raw, err)
		}
		if got := canonicalQuery(u); got != c.want {
			t.Errorf("canonicalQuery(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestJSURLEncode(t *testing.T) {
	cases := []struct{ in, want string }{
		{"abcXYZ019-._~", "abcXYZ019-._~"},
		{"a b", "a%20b"},
		{"$&+,:;=@", "%24%26%2B%2C%3A%3B%3D%40"},
		{"模型", "%E6%A8%A1%E5%9E%8B"},
		{"a/b", "a%2Fb"},
		{"100%", "100%25"},
	}
	for _, c := range cases {
		if got := jsURLEncode(c.in); got != c.want {
			t.Errorf("jsURLEncode(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSignCreditOnlyHasNoMaasType(t *testing.T) {
	got, err := signRequest("AK", "SK", "", "POST", "https://h/api/v2/chat/completions", []byte("{}"), map[string]string{
		"Content-Type": "application/json",
		"X-Sdk-Date":   "20260101T000000Z",
		"model-id":     "glm-5.3",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got["Authorization"], "maas_type") {
		t.Fatalf("credit-only 签名不应包含 maas_type: %s", got["Authorization"])
	}
	if !strings.Contains(got["Authorization"], "Signature=") {
		t.Fatal("缺少签名")
	}
}
