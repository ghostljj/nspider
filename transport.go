package nspider

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

// buildTransport 构建标准模式的 *http.Transport（非指纹模式）。
// 汇总代理（HTTP/SOCKS5/环境变量）、本地 IP 绑定、全部超时与 TLS 配置。
func buildTransport(sp *Spider, ro *requestOptions) *http.Transport {
	ts := &http.Transport{
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   ro.tlsHandshakeTimeout,
		ResponseHeaderTimeout: ro.responseHeaderTimeout,
		ExpectContinueTimeout: ro.expectContinueTimeout,
		IdleConnTimeout:       ro.idleConnTimeout,
	}

	// 连接池参数（高并发采集调优）
	if ro.maxIdleConns > 0 {
		ts.MaxIdleConns = ro.maxIdleConns
	}
	if ro.maxIdleConnsPerHost > 0 {
		ts.MaxIdleConnsPerHost = ro.maxIdleConnsPerHost
	}
	if ro.maxConnsPerHost > 0 {
		ts.MaxConnsPerHost = ro.maxConnsPerHost
	}

	// TLS 配置：证书 / 校验开关 / 最低版本 / 曲线偏好
	ts.TLSClientConfig = buildTLSConfig(sp)

	// 代理：代理池轮换（round-robin）优先，其次默认代理，最后环境变量
	if proxyURL := sp.nextProxy(); proxyURL != "" {
		if u, err := url.Parse(strings.TrimSpace(proxyURL)); err == nil && u != nil {
			switch strings.ToLower(u.Scheme) {
			case "http", "https":
				ts.Proxy = http.ProxyURL(u)
			case "socks5", "socks5h":
				// 传入带本地 IP 绑定的拨号器：LocalIP 同时对 HTTP 代理与 SOCKS5 代理生效
				// （绑定的都是「本机 → 代理服务器」这条 TCP 连接）
				ts.DialContext = socks5DialContext(u, newDialer(sp, ro))
			}
		}
	} else if sp.proxyAuto {
		ts.Proxy = http.ProxyFromEnvironment
	}

	// 未设置 SOCKS5 代理时使用普通拨号器（含本地 IP 绑定）
	if ts.DialContext == nil {
		dialer := newDialer(sp, ro)
		ts.DialContext = dialer.DialContext
	}

	// TcpDelay：连接建立后注入延迟（限速/调试）
	if ro.tcpDelay > 0 {
		base := ts.DialContext
		ts.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := base(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			select {
			case <-ctx.Done():
				conn.Close()
				return nil, ctx.Err()
			case <-time.After(ro.tcpDelay):
				return conn, nil
			}
		}
	}
	return ts
}

// buildTLSConfig 汇总会话级 TLS 配置：CA / 客户端证书、证书校验开关、最低版本、曲线偏好。
// 返回值总是新对象，调用方可安全修改而不影响会话。
func buildTLSConfig(sp *Spider) *tls.Config {
	cfg := &tls.Config{InsecureSkipVerify: !sp.verify}
	if sp.tlsConfig != nil {
		cfg = sp.tlsConfig.Clone()
		cfg.InsecureSkipVerify = !sp.verify
	}
	if sp.tls13Only {
		cfg.MinVersion = tls.VersionTLS13
	}
	if len(sp.tlsCurves) > 0 {
		cfg.CurvePreferences = append([]tls.CurveID(nil), sp.tlsCurves...)
	}
	return cfg
}

// newDialer 构建带本地 IP 绑定与超时的拨号器。
func newDialer(sp *Spider, ro *requestOptions) *net.Dialer {
	d := &net.Dialer{
		Timeout:   ro.dialTimeout,
		KeepAlive: ro.keepAliveInterval,
	}
	if sp.localIP != "" {
		if addr := resolveLocalAddr(sp.localIP); addr != nil {
			d.LocalAddr = addr
		}
	}
	return d
}

// socks5DialContext 构建经 SOCKS5 代理的拨号函数（支持 user:pass 认证与 ctx 取消）。
// base 为底层拨号器（可带本地 IP 绑定），SOCKS5 握手所用的 TCP 连接由它建立。
func socks5DialContext(u *url.URL, base *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	var auth *proxy.Auth
	if u.User != nil {
		pass, _ := u.User.Password()
		auth = &proxy.Auth{User: u.User.Username(), Password: pass}
	}
	host := u.Host
	if host == "" {
		host = u.Path // 兼容省略 // 的写法
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		d, err := proxy.SOCKS5(network, host, auth, base)
		if err != nil {
			return nil, err
		}
		if cd, ok := d.(proxy.ContextDialer); ok {
			return cd.DialContext(ctx, network, addr)
		}
		return d.Dial(network, addr)
	}
}

// resolveLocalAddr 将 IP/域名解析为可绑定的本地 TCP 地址，失败返回 nil。
func resolveLocalAddr(ipOrHost string) *net.TCPAddr {
	if ip := net.ParseIP(ipOrHost); ip != nil {
		return &net.TCPAddr{IP: ip, Port: 0}
	}
	if addr, err := net.ResolveIPAddr("ip4", ipOrHost); err == nil {
		return &net.TCPAddr{IP: addr.IP, Port: 0}
	}
	if addr, err := net.ResolveIPAddr("ip6", ipOrHost); err == nil {
		return &net.TCPAddr{IP: addr.IP, Port: 0}
	}
	return nil
}

// buildClient 组装本次请求使用的 *http.Client（标准模式）。
func buildClient(sp *Spider, ro *requestOptions) *http.Client {
	client := &http.Client{
		Transport: buildTransport(sp, ro),
		Jar:       sp.cookieJar,
	}
	if ro.overallTimeout > 0 {
		client.Timeout = ro.overallTimeout
	}
	if ro.redirectCount > 0 {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= ro.redirectCount {
				return http.ErrUseLastResponse // 达到上限则返回最后一次响应
			}
			return nil
		}
	} else {
		// 0 或负数：显式禁用自动跟随，3xx 原样返回给调用方（由调用方读 Location 自己决定下一跳）。
		// 登录/授权类流程需要逐跳记录 Cookie 与落地 URL，不能交给 Transport 静默跟完。
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return client
}

// isSurfMode 判断当前是否启用浏览器指纹模式。
func isSurfMode(sp *Spider) bool { return sp.fingerprint != BrowserDisabled }

// debugf 输出调试日志：优先使用 SetLogger 注入的日志器，否则打到 stdout（仅 SetDebug(true) 时）。
func debugf(sp *Spider, format string, args ...interface{}) {
	if sp == nil {
		return
	}
	if sp.logger != nil {
		sp.logger.Printf(format, args...)
		return
	}
	if sp.debug {
		fmt.Printf("[nspider-debug] "+format+"\n", args...)
	}
}
