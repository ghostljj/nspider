//go:build ignore

package main

import (
	"fmt"
	"time"

	ns "github.com/ghostljj/nspider"
)

func main() {
	sp := ns.New()
	sp.SetDebug(true)

	// 可选：代理 / 本地 IP / 指纹
	// sp.SetProxy("socks5://user:pass@127.0.0.1:1080")
	// sp.SetProxy("http://127.0.0.1:8080")
	// sp.SetLocalIP("192.168.1.100")
	sp.SetFingerprint(ns.BrowserChromeStable)
	sp.SetOS(ns.OSWindows)
	// sp.SetTLS13(true) // 强制  TLS 1.3
	// sp.SetHTTP3(true) // HTTP/3 (QUIC)

	fmt.Println("指纹 UA:", sp.FingerprintUA())

	res := sp.Get("https://httpbin.org/get",
		ns.OptReferer("https://www.google.com"),
		ns.OptCookie("test=1"),
		ns.OptTimeout(30*time.Second),
	)
	if res.GetErr() != nil {
		fmt.Println("Error:", res.GetErr())
		return
	}
	fmt.Println("StatusCode:", res.GetStatusCode())
	fmt.Println("Content:", res.GetContent())
	fmt.Println("Cookies:", sp.GetCookies("https://httpbin.org"))
}
