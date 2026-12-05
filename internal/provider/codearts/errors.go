package codearts

import "errors"

// ErrUnsupportedPlatform 表示当前平台不支持自动读取 IDE 登录态。
// 定义在平台无关文件，Windows 与非 Windows 文件不得重复定义。
var ErrUnsupportedPlatform = errors.New("当前平台不支持自动读取 CodeArts IDE 登录态")
