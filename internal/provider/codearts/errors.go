package codearts

import (
	"encoding/json"
	"errors"
	"strings"
)

// ErrUnsupportedPlatform 表示当前平台不支持自动读取 IDE 登录态。
// 定义在平台无关文件，Windows 与非 Windows 文件不得重复定义。
var ErrUnsupportedPlatform = errors.New("当前平台不支持自动读取 CodeArts IDE 登录态")

// classifyCodeArtsError 从状态码与 error_code 分类上游错误，返回稳定字符串，只用于日志。
func classifyCodeArtsError(status int, body []byte) string {
	var m struct {
		ErrorCode string `json:"error_code"`
	}
	code := ""
	if json.Unmarshal(body, &m) == nil {
		code = m.ErrorCode
	}
	switch {
	case strings.Contains(code, "APIG.") || strings.Contains(code, "STS5.") || strings.Contains(code, "invalid_grant"):
		return "credential"
	case strings.Contains(code, "TM.00001041"):
		return "concurrency"
	case status == 429 || strings.Contains(code, "TM.00001042"):
		return "rate"
	case strings.Contains(code, "11101"):
		return "bad_request"
	case strings.Contains(code, "InferHub.") && strings.HasSuffix(code, "404"):
		return "model"
	case status >= 500:
		return "server"
	case status == 401 || status == 403:
		return "credential"
	default:
		return "bad_request"
	}
}
