//go:build windows

// 诊断测试钩子：仅 cmd/verify-live 使用，生产代码不得调用。
// 集中放置以便未来一并删除。
package codearts

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"sync"
)

// SetSessionsForTesting 注入凭据（verify-live 用）。
func (p *Provider) SetSessionsForTesting(s []*Session) { p.creds = s }

// diagMu 保护诊断字段。
var diagMu sync.Mutex

var chatRawForTest []byte
var lastHeadersForTest string

// ChatRawForTesting 最近一次聊天响应体。
func (p *Provider) ChatRawForTesting() []byte {
	diagMu.Lock()
	defer diagMu.Unlock()
	return chatRawForTest
}

// LastHeadersForTesting 最近一次聊天发送的头。
func (p *Provider) LastHeadersForTesting() string {
	diagMu.Lock()
	defer diagMu.Unlock()
	return lastHeadersForTest
}

// SignForTesting 暴露签名器。
func SignForTesting(s *Session, method, rawURL string, body []byte, headers map[string]string) (map[string]string, error) {
	clean := map[string]string{}
	for k, v := range headers {
		if v != "" {
			clean[k] = v
		}
	}
	return signRequest(s.AccessKey, s.SecretKey, s.SecurityToken, method, rawURL, body, clean)
}

// PostForTesting 用给定签名头发送 POST。
func PostForTesting(rawURL string, body []byte, signed map[string]string) ([]byte, error) {
	req, err := http.NewRequest("POST", rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range signed {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if resp.StatusCode != http.StatusOK {
		return buf, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncateStr(string(buf), 300))
	}
	return buf, nil
}

// ProbeWithHeadersForTesting 用给定头集合（+签名）GET 请求。
func ProbeWithHeadersForTesting(s *Session, rawURL string, headers map[string]string) ([]byte, map[string]string, error) {
	clean := map[string]string{}
	for k, v := range headers {
		if v != "" {
			clean[k] = v
		}
	}
	signed, err := signRequest(s.AccessKey, s.SecretKey, s.SecurityToken, "GET", rawURL, nil, clean)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range signed {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return nil, signed, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncateStr(string(buf), 300))
	}
	return buf, signed, nil
}
