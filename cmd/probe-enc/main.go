//go:build windows

// 一次性诊断：解密新版 CodeArts secretStorage .enc 文件，只输出 JSON 顶层键名（脱敏）。
package main

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

func dpapiUnprotect(in []byte) ([]byte, error) {
	crypt32 := syscall.NewLazyDLL("crypt32.dll")
	proc := crypt32.NewProc("CryptUnprotectData")
	type blob struct {
		cbData uint32
		pbData *byte
	}
	var inB, outB blob
	inB.cbData = uint32(len(in))
	inB.pbData = &in[0]
	r, _, err := proc.Call(uintptr(unsafe.Pointer(&inB)), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&outB)))
	if r == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(outB.pbData)))
	out := make([]byte, outB.cbData)
	copy(out, unsafe.Slice(outB.pbData, outB.cbData))
	return out, nil
}

func main() {
	dir := os.Args[1]
	encFile := os.Args[2]
	// 1. Local State 主密钥
	raw, err := os.ReadFile(filepath.Join(dir, "Local State"))
	if err != nil {
		fmt.Println("local state:", err)
		os.Exit(1)
	}
	var ls struct {
		OSCrypt struct {
			EncryptedKey string `json:"encrypted_key"`
		} `json:"os_crypt"`
	}
	json.Unmarshal(raw, &ls)
	blob, err := base64.StdEncoding.DecodeString(ls.OSCrypt.EncryptedKey)
	if err != nil {
		fmt.Println("b64:", err)
		os.Exit(1)
	}
	key, err := dpapiUnprotect(blob[5:])
	if err != nil {
		fmt.Println("dpapi:", err)
		os.Exit(1)
	}
	fmt.Println("master key OK, len=", len(key))
	// 2. 解 .enc（base64 → v10 格式）
	encRaw, err := os.ReadFile(encFile)
	if err != nil {
		fmt.Println("enc read:", err)
		os.Exit(1)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(encRaw))
	if err != nil {
		// 可能不是 base64，直接当二进制
		decoded = encRaw
	}
	fmt.Println("decoded len=", len(decoded), "prefix=", string(decoded[:min(3, len(decoded))]))
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, decoded[3:15], decoded[15:], nil)
	if err != nil {
		fmt.Println("gcm open:", err)
		os.Exit(1)
	}
	fmt.Println("decrypt OK, plain len=", len(plain))
	// 3. 只输出 JSON 顶层/子层键名（脱敏）
	var m map[string]json.RawMessage
	if json.Unmarshal(plain, &m) == nil {
		// dpopKeyPair 形态探查：只看类型与字段名
		var lc struct {
			LoginContext struct {
				DpopKeyPair struct {
					PrivateKey json.RawMessage `json:"privateKey"`
					PublicKey  json.RawMessage `json:"publicKey"`
				} `json:"dpopKeyPair"`
				PkcePair struct {
					CodeVerifier string `json:"codeVerifier"`
				} `json:"pkcePair"`
			} `json:"loginContext"`
		}
		if json.Unmarshal(plain, &lc) == nil {
			priv := string(lc.LoginContext.DpopKeyPair.PrivateKey)
			if len(priv) > 120 {
				priv = priv[:120]
			}
			fmt.Println("dpop privateKey type preview:", priv)
			fmt.Println("codeVerifier present:", lc.LoginContext.PkcePair.CodeVerifier != "")
			fmt.Println("session.expiresAt preview:", jsonKeyStr(plain, "expiresAt"))
		}
	} else {
		// 不是对象，输出前 80 个可打印字符
		out := make([]byte, 0, 80)
		for _, b := range plain[:min(80, len(plain))] {
			if b >= 32 && b < 127 {
				out = append(out, b)
			} else {
				out = append(out, '.')
			}
		}
		fmt.Println("not json object, preview:", string(out))
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func jsonKeyStr(plain []byte, key string) string {
	var m struct {
		Session struct {
			ExpiresAt string `json:"expiresAt"`
		} `json:"session"`
	}
	json.Unmarshal(plain, &m)
	return m.Session.ExpiresAt
}
