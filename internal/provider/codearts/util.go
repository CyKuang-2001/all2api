package codearts

import "bytes"

// bytesReader 返回字节的 Reader。
func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

// trimCAPrefix 剥掉精确的 ca- 前缀；无前缀视为裸名。
func trimCAPrefix(model string) string {
	const prefix = "ca-"
	if len(model) > len(prefix) && model[:len(prefix)] == prefix {
		return model[len(prefix):]
	}
	return model
}
