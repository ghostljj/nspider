package nspider

import (
	"context"
	"io"
	"net"
	"net/url"
	"testing"
	"time"
)

// startMiniSocks5 启动一个最小 SOCKS5 服务端（无认证、CONNECT 成功后回显）。
// 返回监听地址。
func startMiniSocks5(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handleMiniSocks5(conn)
		}
	}()
	return ln.Addr().String()
}

// handleMiniSocks5 处理一次 SOCKS5 握手与回显。
func handleMiniSocks5(conn net.Conn) {
	defer conn.Close()
	// 方法协商：VER NMETHODS METHODS → 05 00（无认证）
	buf := make([]byte, 256)
	n, err := conn.Read(buf)
	if err != nil || n < 3 || buf[0] != 5 {
		return
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return
	}
	// CONNECT 请求：VER CMD RSV ATYP ADDR PORT → 05 00 00 01 + 6 字节
	n, err = conn.Read(buf)
	if err != nil || n < 7 || buf[1] != 1 {
		return
	}
	// 回复成功
	if _, err := conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	// 回显数据
	_, _ = io.Copy(conn, conn)
}

// TestSocks5WithLocalIP SOCKS5 代理 + 本地 IP 绑定：绑定不应导致代理拨号失效（回归测试）。
func TestSocks5WithLocalIP(t *testing.T) {
	socksAddr := startMiniSocks5(t)

	u, err := url.Parse("socks5://" + socksAddr)
	if err != nil {
		t.Fatal(err)
	}

	// 带本地 IP 绑定的拨号器
	base := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0}}
	dial := socks5DialContext(u, base)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := dial(ctx, "tcp", "example.com:80")
	if err != nil {
		t.Fatalf("SOCKS5 + LocalIP 拨号失败: %v", err)
	}
	defer conn.Close()

	// 绑定生效：连接的本地地址应为 127.0.0.1
	localIP := conn.LocalAddr().(*net.TCPAddr).IP
	if !localIP.Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("本地 IP 绑定未生效: %s", localIP)
	}

	// 隧道数据可通：写入数据应被回显
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 16)
	n, err := conn.Read(buf)
	if err != nil || string(buf[:n]) != "ping" {
		t.Fatalf("SOCKS5 隧道回显失败: n=%d err=%v", n, err)
	}
}

// TestBuildTransportProxyMatrix 各代理组合下 DialContext/Proxy 的接线正确性。
func TestBuildTransportProxyMatrix(t *testing.T) {
	ro := newRequestOptions(New())

	// 无代理：DialContext 由普通拨号器提供
	sp := New()
	ts := buildTransport(sp, ro)
	if ts.DialContext == nil || ts.Proxy != nil {
		t.Error("无代理配置错误")
	}

	// HTTP 代理：走 ts.Proxy，DialContext 仍是普通拨号器（连接到代理时也带 LocalAddr）
	sp = New()
	sp.SetProxy("http://127.0.0.1:8080")
	sp.SetLocalIP("127.0.0.1")
	ts = buildTransport(sp, ro)
	if ts.Proxy == nil || ts.DialContext == nil {
		t.Error("HTTP 代理配置错误")
	}

	// SOCKS5 代理 + LocalIP：DialContext 为 SOCKS5 拨号（已含本地绑定）
	sp = New()
	sp.SetProxy("socks5://127.0.0.1:1080")
	sp.SetLocalIP("127.0.0.1")
	ts = buildTransport(sp, ro)
	if ts.Proxy != nil || ts.DialContext == nil {
		t.Error("SOCKS5 代理配置错误")
	}
}
