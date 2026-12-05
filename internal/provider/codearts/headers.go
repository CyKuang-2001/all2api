package codearts

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"
)

// 默认身份头值（对齐 CodeArts Agent 26.9.902）。
const (
	defaultAppID         = "CodeAgent3.0"
	defaultLanguage      = "zh-cn"
	defaultClientType    = "IDE"
	defaultOTFunction    = "agent-general"
	defaultPluginName    = "codemate_vscode"
	defaultPluginVersion = "26.9.902"
	defaultIDEName       = "VSCode"
	defaultIDEVersion    = "26.9.902"
)

// buildIdentityHeaders 构造身份头（不含签名 Authorization）。
// Config.IdentityHeaders 只覆盖 plugin-name/plugin-version/ide-name/ide-version 四项。
func (p *Provider) buildIdentityHeaders(s *Session, actualModel string, msgID string) map[string]string {
	id := p.cfg.IdentityHeaders
	pluginName := id["plugin-name"]
	if pluginName == "" {
		pluginName = defaultPluginName
	}
	pluginVersion := id["plugin-version"]
	if pluginVersion == "" {
		pluginVersion = defaultPluginVersion
	}
	ideName := id["ide-name"]
	if ideName == "" {
		ideName = defaultIDEName
	}
	ideVersion := id["ide-version"]
	if ideVersion == "" {
		ideVersion = defaultIDEVersion
	}
	h := map[string]string{
		"plugin-name":      pluginName,
		"plugin-version":   pluginVersion,
		"ide-name":         ideName,
		"ide-version":      ideVersion,
		"app-id":           defaultAppID,
		"X-Language":       defaultLanguage,
		"x-ot-client-type": defaultClientType,
		"x-ot-function":    defaultOTFunction,
		"Agent-Type":       "PromptCenter",
		"x-ot-session-id":  s.UpstreamSessionID(),
		"user-session-id":  s.UpstreamSessionID(),
		"x-ot-trace-id":    RandomHex(16),
		"x-ot-span-id":     RandomHex(8),
		"x-snap-traceid":   RandomHex(16),
		"user-msg-id":      "msg_" + msgID,
		"created-time":     time.Now().UTC().Format(time.RFC3339),
		"model-id":         actualModel,
		"model-name":       actualModel,
		"X-Security-token": s.SecurityToken,
		"X-Request-Id":     msgID,
	}
	// AK/SK 永久凭据不携带 security token。
	if s.IsPermanent() {
		delete(h, "X-Security-token")
	}
	return h
}

// signedHeaders 组合身份头并调用签名器，返回完整请求头 map。
// 空值头必须在签名前剔除：Go http 会丢弃空值头，导致上游重算签名时头缺失 → APIG.0301。
func (p *Provider) signedHeaders(s *Session, method, rawURL string, body []byte, actualModel, msgID string) (map[string]string, error) {
	identity := p.buildIdentityHeaders(s, actualModel, msgID)
	identity["Content-Type"] = "application/json"
	for k, v := range identity {
		if v == "" {
			delete(identity, k)
		}
	}
	return signRequest(s.AccessKey, s.SecretKey, s.SecurityToken, method, rawURL, body, identity)
}

// applyHeaders 把签名器输出的头写入 http.Request。
func applyHeaders(req *http.Request, signed map[string]string) error {
	if signed == nil {
		return fmt.Errorf("签名结果为空")
	}
	for k, v := range signed {
		req.Header.Set(k, v)
	}
	return nil
}

// SignForTesting 暴露签名器给诊断工具（生产代码不得调用）。
func SignForTesting(s *Session, method, rawURL string, body []byte, headers map[string]string) (map[string]string, error) {
	clean := map[string]string{}
	for k, v := range headers {
		if v != "" {
			clean[k] = v
		}
	}
	return signRequest(s.AccessKey, s.SecretKey, s.SecurityToken, method, rawURL, body, clean)
}

// PostForTesting 用给定签名头发送 POST（诊断用）。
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

// ProbeWithHeadersForTesting 用给定头集合（+签名）请求 URL，返回响应体与已发头。
// 仅诊断用：定位签名 401 的头部差异；生产代码不得调用。
func ProbeWithHeadersForTesting(s *Session, rawURL string, headers map[string]string) ([]byte, map[string]string, error) {
	signed, err := signRequest(s.AccessKey, s.SecretKey, s.SecurityToken, "GET", rawURL, nil, headers)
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
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	for {
		n, rerr := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if rerr != nil {
			break
		}
		if len(buf) > 64<<10 {
			break
		}
	}
	out := map[string]string{}
	for k := range signed {
		out[k] = signed[k]
	}
	if resp.StatusCode != http.StatusOK {
		return nil, out, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncateStr(string(buf), 300))
	}
	return buf, out, nil
}
