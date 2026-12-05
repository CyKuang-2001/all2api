//go:build windows

// 来源：2951461586/CodeArts2API internal/codearts/session_windows.go（Apache-2.0）。
// 适配差异：SQLite 读取用 modernc.org/sqlite（纯 Go），只读不回写 IDE 数据库。
package codearts

import (
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	// Windows 专属 SQLite 驱动（纯 Go），仅用于只读 state.vscdb。
	_ "modernc.org/sqlite"
)

var (
	crypt32                = syscall.NewLazyDLL("crypt32.dll")
	procCryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

// dpapiUnprotect 调用 CryptUnprotectData 解密 DPAPI 保护的数据。
func dpapiUnprotect(in []byte) ([]byte, error) {
	if len(in) == 0 {
		return nil, errors.New("dpapi: empty input")
	}
	var inBlob, outBlob dataBlob
	inBlob.cbData = uint32(len(in))
	inBlob.pbData = &in[0]
	r, _, err := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r == 0 {
		return nil, fmt.Errorf("dpapi: CryptUnprotectData failed: %w", err)
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(outBlob.pbData)))
	out := make([]byte, outBlob.cbData)
	copy(out, unsafe.Slice(outBlob.pbData, outBlob.cbData))
	return out, nil
}

// localStateKey 从 Local State 取出并解密 Chromium 的 AES 主密钥。
func localStateKey(userData string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(userData, "Local State"))
	if err != nil {
		return nil, err
	}
	var ls struct {
		OSCrypt struct {
			EncryptedKey string `json:"encrypted_key"`
		} `json:"os_crypt"`
	}
	if err := json.Unmarshal(raw, &ls); err != nil {
		return nil, fmt.Errorf("Local State 解析失败: %w", err)
	}
	if ls.OSCrypt.EncryptedKey == "" {
		return nil, errors.New("Local State 中缺少 os_crypt.encrypted_key")
	}
	blob, err := base64.StdEncoding.DecodeString(ls.OSCrypt.EncryptedKey)
	if err != nil {
		return nil, err
	}
	if len(blob) < 5 || string(blob[:5]) != "DPAPI" {
		return nil, errors.New("encrypted_key 前缀不是 DPAPI")
	}
	return dpapiUnprotect(blob[5:])
}

// aesGCMDecrypt 解密 "v10" 前缀的 OSCrypt 密文。
func aesGCMDecrypt(key, raw []byte) ([]byte, error) {
	if len(raw) < 3+12+16 {
		return nil, errors.New("密文过短")
	}
	if string(raw[:3]) != "v10" {
		return nil, errors.New("密文前缀不是 v10")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, raw[3:15], raw[15:], nil)
}

// ReadDesktopSession 读取并解密 CodeArts Agent 的登录会话（仅 Windows）。
// 只读取，不回写 IDE 数据库。
func ReadDesktopSession(userDataDir string) (*Session, error) {
	if userDataDir == "" {
		return nil, errors.New("user_data_dir 不能为空")
	}
	dbPath := filepath.Join(userDataDir, "User", "globalStorage", "state.vscdb")
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("state.vscdb 不存在: %w", err)
	}
	dsn := "file:" + dbPath + "?mode=ro&immutable=1"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 state.vscdb 失败: %w", err)
	}
	defer db.Close()
	var encoded []byte
	err = db.QueryRow(
		`SELECT value FROM ItemTable WHERE key = ?`,
		SecretItemKey,
	).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("state.vscdb 中未找到 CodeArts 登录会话（请先在 IDE 里登录）")
	}
	if err != nil {
		return nil, fmt.Errorf("查询 state.vscdb 失败: %w", err)
	}
	key, err := localStateKey(userDataDir)
	if err != nil {
		return nil, err
	}
	plain, err := decryptSecretPayload(key, encoded)
	if err != nil {
		return nil, err
	}
	s, err := parseSessionJSON(plain)
	if err != nil {
		return nil, err
	}
	s.SourcePath = "" // DPAPI 来源不写回
	return s, nil
}

// decryptSecretPayload 把 ItemTable 里的 {"type":"Buffer","data":[…]} 解成明文 JSON。
func decryptSecretPayload(masterKey, encoded []byte) ([]byte, error) {
	var wrap struct {
		Type string `json:"type"`
		Data []byte `json:"data"`
	}
	if err := json.Unmarshal(encoded, &wrap); err != nil {
		return nil, fmt.Errorf("secret 包装解析失败: %w", err)
	}
	if len(wrap.Data) == 0 {
		return nil, errors.New("secret 内容为空")
	}
	return aesGCMDecrypt(masterKey, wrap.Data)
}
