package nspider

import (
	"context"
	"net/http"

	"github.com/gorilla/websocket"
)

// WSDial 建立 WebSocket 连接（wss:// 或 ws://）。
//
// 复用会话的代理（含 SOCKS5）、本地 IP 绑定、TLS 配置（CA/mTLS/TLS1.3）；
// 不支持浏览器指纹（WebSocket 握手由标准传输层完成）。
//
// requestHeader 为握手请求头（如 Cookie、Authorization、Sec-WebSocket-Protocol），可 nil。
// opts 支持 OptTimeout（握手超时）、OptContext、OptTLS13 等。
//
// 返回的 *websocket.Conn 使用完毕后调用 conn.Close()；
// *http.Response 为握手响应（可读取握手返回的 Cookie），gorilla 要求使用后关闭其 Body。
func (sp *Spider) WSDial(rawURL string, requestHeader http.Header, opts ...Option) (*websocket.Conn, *http.Response, error) {
	ro := newRequestOptions(sp, opts...)

	// 会话级限速与并发控制
	waitCtx := ro.ctx
	if waitCtx == nil {
		waitCtx = context.Background()
	}
	release, err := sp.acquire(waitCtx)
	if err != nil {
		return nil, nil, err
	}
	defer release()

	tr := buildTransport(sp, ro)
	dialer := &websocket.Dialer{
		NetDialContext:   tr.DialContext,
		NetDial:          tr.Dial,
		TLSClientConfig:  tr.TLSClientConfig,
		Proxy:            tr.Proxy,
		HandshakeTimeout: ro.overallTimeout,
	}

	// 握手请求头：会话默认头（含 UA）打底，用户传入的优先
	header := http.Header{}
	for k, v := range sp.defaultHeader {
		header.Set(k, v)
	}
	if !isSurfMode(sp) && sp.userAgent != "" && header.Get("User-Agent") == "" {
		header.Set("User-Agent", sp.userAgent)
	}
	for k, vs := range requestHeader {
		header[k] = vs
	}

	conn, resp, err := dialer.Dial(rawURL, header)
	if err == nil && resp != nil {
		sp.runOnResponseHooks(resp)
	}
	return conn, resp, err
}
