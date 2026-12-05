//go:build !windows

package codearts

// ReadDesktopSession 非 Windows 平台不支持 DPAPI 读取 IDE 登录态。
// auth_dir 手工导入（AK/SK、session JSON）仍然可用。
func ReadDesktopSession(userDataDir string) (*Session, error) {
	return nil, ErrUnsupportedPlatform
}
