// 一次性诊断：读指定键的值前 200 字节（脱敏查看结构，不输出凭据明文）。
package main

import (
	"database/sql"
	"fmt"
	"os"

	_ "modernc.org/sqlite"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: probe-sql <db> [key]")
		os.Exit(1)
	}
	db, err := sql.Open("sqlite", "file:"+os.Args[1]+"?mode=ro&immutable=1")
	if err != nil {
		fmt.Println("open:", err)
		os.Exit(1)
	}
	defer db.Close()
	if len(os.Args) < 3 {
		// 模式 1：列出全部键名。
		rows, err := db.Query(`SELECT key FROM ItemTable`)
		if err != nil {
			fmt.Println("query:", err)
			os.Exit(1)
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			_ = rows.Scan(&k)
			fmt.Println(k)
		}
		return
	}
	// 模式 2：读指定键的值预览。
	var val []byte
	err = db.QueryRow(`SELECT value FROM ItemTable WHERE key = ?`, os.Args[2]).Scan(&val)
	if err != nil {
		fmt.Println("query:", err)
		os.Exit(1)
	}
	n := len(val)
	if n > 200 {
		n = 200
	}
	// 只打印可打印字符预览，避免输出完整凭据
	out := make([]byte, 0, n)
	for _, b := range val[:n] {
		if b >= 32 && b < 127 {
			out = append(out, b)
		} else {
			out = append(out, '.')
		}
	}
	fmt.Printf("len=%d preview=%s\n", len(val), string(out))
}
