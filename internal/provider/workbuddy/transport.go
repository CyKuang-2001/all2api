// transport.go 出站连接层加固（对齐 workbuddy2api upstream/transport.go，MIT）。
//
// 关键事实：上游 WAF（NGI）会把"被内容审核拦截（11-128）"的请求绑定到其 TCP/TLS 连接上，
// 该连接随后被放回 Go http.Transport 空闲池；下一个请求复用到它时**即使 body 合法也会再次
// 被拦**（2026-12-06 harness 排查实测：同一 sanitized body 经网关重放成功、harness 原发持续
// 失败，唯一稳定差异是连接复用状态）。
//
// 对策（三件，均为参考项目 kongjianguan 实测吸收）：
//  1. 强制 HTTP/1.1（空 TLSNextProto 禁 h2）——h2 多路复用让"连接标记"跨请求传染；
//  2. 空闲池 90s→30s——WAF 风控后上游常把连接置死，缩短复用窗口；
//  3. 上游 4xx 后 CloseIdleConnections——被标记连接立即从池中清除（roundTripCloseIdle 语义）。
package workbuddy

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"
)

const (
	dialTimeout           = 10 * time.Second
	dialKeepAlive         = 15 * time.Second
	tlsHandshakeTimeout   = 10 * time.Second
	idleConnTimeout       = 30 * time.Second
	responseHeaderTimeout = 60 * time.Second
	maxIdleConns          = 100
	maxIdleConnsPerHost   = 20
)

// newOutboundTransport 构造加固后的出站 Transport。
func newOutboundTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: dialKeepAlive,
	}
	return &http.Transport{
		DialContext: dialer.DialContext,
		// 空 TLSNextProto（非 nil）真正禁 h2：nil 会让标准库注入默认 h2 映射
		//（参考项目 kongjianguan 实测陷阱：ForceAttemptHTTP2=false 仍报 h2 timeout）。
		TLSNextProto:          make(map[string]func(string, *tls.Conn) http.RoundTripper),
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		MaxIdleConns:          maxIdleConns,
		MaxIdleConnsPerHost:   maxIdleConnsPerHost,
		IdleConnTimeout:       idleConnTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
	}
}

// closeIdler 支持 ClearIdle 的 RoundTripper。
type closeIdler interface {
	CloseIdleConnections()
}

// roundTripCloseIdle 上游请求失败/被拦后清空空闲池：被标记连接立即出局，
// 不等 IdleConnTimeout。CloseIdleConnections 只关空闲连接，不影响在途请求。
func roundTripCloseIdle(rt http.RoundTripper) {
	if rt == nil {
		return
	}
	if ci, ok := rt.(closeIdler); ok {
		ci.CloseIdleConnections()
	}
}
