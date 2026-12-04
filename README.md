<p align="center"><h1>nspider — 新一代 Golang 爬虫 / 采集客户端</h1></p>

<p align="center">仿 Python requests 风格 · 浏览器指纹 · 全维度超时 · 代理 · 上传下载进度 · TLS 1.3</p>

## 安装

```sh
go get -u github.com/ghostljj/nspider
```

## 特性

- **Session 会话模式**：自动管理 Cookie（获取 / 设置 / 迁移 / EditThisCookie JSON 导入导出）
- **全方法覆盖**：`Get / GetJson / Post / PostForm / PostJson / PostBytes / Put / Patch / Delete / Head / Options / Do / Send`（流式）
- **上传带进度**：multipart 文件上传精确 `Content-Length` + 实时进度回调；支持任意 `io.Reader` 流式上传
- **下载带进度**：流式落盘不占内存 + 实时进度回调 + **断点续传**（Range/206）
- **全维度超时**：拨号 / 整体 / TLS 握手 / 响应头 / 读空闲 / 写空闲 / 空闲连接 / TCP KeepAlive / Expect 100-continue
- **浏览器指纹模拟**（基于 enetx/surf v1.0.256，当前最新）：uTLS JA3/JA4 TLS 指纹、HTTP/2 SETTINGS 指纹、HTTP/3 QUIC/QPACK 指纹、头顺序、Client Hints，Chrome 158 / Firefox 160 / Safari 26.3 / iOS / Android 全平台档位
- **代理**：HTTP(S)、SOCKS5（含认证，`socks5://user:pass@host:port`）、环境变量自动代理、本地 IP 绑定
- **TLS**：强制 TLS 1.3、单向 TLS（CA）、双向 mTLS 客户端证书
- **HTTP/3 (QUIC)** 支持
- **失败重试**：网络错误 / 5xx 自动重试 + 退避
- **编码自动检测**：GBK / GB18030 / Big5 / UTF-16 自动转码（基于 golang.org/x/text，替代老旧 mahonia）
- **并发友好**：按请求回调（替代共享 channel，修复旧库并发竞态）、请求级 context、会话级一键取消

## 快速开始

```go
package main

import (
	"fmt"
	"time"

	ns "github.com/ghostljj/nspider"
)

func main() {
	sp := ns.New()

	res := sp.Get("http://2022.ip138.com/ic.asp",
		ns.OptReferer("http://www.baidu.com"),
		ns.OptCookie("aa=11;bb=22"),
		ns.OptHeader(map[string]string{"h1": "v1"}),
		ns.OptTimeout(30*time.Second),
	)
	if res.GetErr() != nil {
		fmt.Println("Error:", res.GetErr())
		return
	}
	fmt.Println("Status:", res.GetStatusCode())
	fmt.Println("Content:", res.GetContent())
	fmt.Println("Cookies:", sp.GetCookies("http://2022.ip138.com"))
}
```

## 浏览器指纹

```go
sp := ns.New()
sp.SetFingerprint(ns.BrowserChromeStable)  // Chrome 158 最新稳定档（TLS 1.3 + HTTP/2 指纹 + Client Hints）
sp.SetOS(ns.OSWindows)                     // 系统：Windows/macOS/Linux/Android/iOS/Random
sp.SetHTTP3(true)                          // HTTP/3 (QUIC) 指纹（不支持代理）

// 指纹档位（surf v1.0.256，随上游升级而更新）：
//   Chrome：BrowserChromeStable / BrowserChrome158（历史 Chrome 版本模板上游已移除）
//   Edge：  BrowserEdgeStable / BrowserEdge85 / BrowserEdge106
//   Firefox：BrowserFirefoxStable / BrowserFirefox160 / BrowserFirefox148 / BrowserFirefox55~120
//   Safari：BrowserSafari / BrowserSafari26_3；iOS：BrowserIOS / BrowserIOS11~14
//   Android：BrowserAndroid；随机：BrowserRandomized / BrowserRandomizedALPN / BrowserRandomizedNoALPN
//   Tor：BrowserTor / BrowserTorPrivate
res := sp.Get("https://tls.peet.ws/api/all") // 验证 JA3/JA4 指纹
```

- 启用指纹后 UA 由档位生成（`sp.FingerprintUA()` 可直接读取）；`SetUserAgent` 被忽略。
- 关闭指纹（`SetFingerprint(ns.BrowserDisabled)`）自动还原原 UA。
- 代理与本地 IP 在指纹模式下自动映射；代理失败自动回退标准传输层重试。

## Cookie 管理

```go
sp.SetCookies("https://example.com", "k1=v1;k2=v2")  // 设置
str := sp.GetCookies("https://example.com")          // 获取 "k1=v1;k2=v2;"
sp.SetCookiesAll(url, "k=v")                         // URL + 根域同时设置
sp.SetCookiesToUrl(oldURL, newURL)                   // 跨域迁移登录态
sp.ResetCookies()                                    // 清空
jsonStr := ns.GetCookieJson(url, "k=v")              // 生成 EditThisCookie 可导入 JSON
sp.CookieJsonToCookies(url, jsonStr)                 // 反向导入
```

## 超时配置（time.Duration）

```go
res := sp.Get(url,
	ns.OptTimeout(30*time.Second),            // 整体生命周期
	ns.OptDialTimeout(10*time.Second),        // TCP 拨号
	ns.OptTLSHandshakeTimeout(10*time.Second),// TLS 握手
	ns.OptResponseHeaderTimeout(10*time.Second), // 等待响应头
	ns.OptReadIdleTimeout(30*time.Second),    // 读响应体空闲超时
	ns.OptWriteIdleTimeout(30*time.Second),   // 上传无进展空闲超时
	ns.OptIdleConnTimeout(90*time.Second),    // 空闲连接保活
	ns.OptKeepAliveInterval(30*time.Second),  // TCP KeepAlive 探测间隔
	ns.OptExpectContinueTimeout(1*time.Second),  // Expect: 100-continue
)
```

## 代理与本地 IP

```go
sp.SetProxy("http://127.0.0.1:8080")                    // HTTP 代理
sp.SetProxy("http://user:pass@127.0.0.1:8080")          // 带认证
sp.SetProxy("socks5://user:pass@127.0.0.1:1080")        // SOCKS5
sp.SetSocks5Proxy("127.0.0.1:1080", "user", "pass")     // 兼容写法
sp.SetProxyAuto(true)                                   // 读 HTTP_PROXY/HTTPS_PROXY 环境变量
sp.SetLocalIP("192.168.1.100")                          // 出站绑定本地 IP
```

## TLS / mTLS / TLS 1.3

```go
sp.SetTLS13(true)                                   // 强制最低 TLS 1.3
sp.SetTLSClientFile("server.ca")                    // 单向 TLS（CA 校验）
sp.SetmTLSClientFile("client.crt", "client.key", "server.ca") // 双向 mTLS
sp.SetVerify(true)                                  // 标准证书校验（默认跳过）
```

## 下载（进度 + 断点续传）

```go
dr := sp.DownloadFile("https://example.com/big.zip", "D:/tmp/big.zip",
	ns.OptOnDownloadProgress(func(done, total int64) {
		fmt.Printf("\r下载 %.1f%%", float64(done)/float64(total)*100)
	}),
	ns.OptResume(true), // 中断后再次调用从已下载字节处续传
)
if dr.Err != nil {
	fmt.Println("下载失败:", dr.Err)
}
```

## 上传（multipart 进度 / 流式）

```go
res := sp.UploadFile("https://example.com/upload", "file", "D:/data.bin",
	map[string]string{"note": "hello"},
	ns.OptOnUploadProgress(func(done, total int64) {
		fmt.Printf("\r上传 %.1f%%", float64(done)/float64(total)*100)
	}),
)

// 任意 io.Reader 流式发送（超大文件 / 动态生成数据）
res2 := sp.Send("PUT", url, reader, knownSize,
	ns.OptOnUploadProgress(cb),
	ns.OptWriteIdleTimeout(30*time.Second),
)
```

## 回调（按请求隔离，并发安全）

```go
res := sp.Get(url,
	ns.OptOnResponse(func(resp *http.Response) { ... }),   // 响应头到达
	ns.OptOnContent(func(chunk []byte) { ... }),           // 响应体分块（解压后）
	ns.OptOnDownloadProgress(func(done, total int64) {}),  // 下载进度
	ns.OptOnUploadProgress(func(done, total int64) {}),    // 上传进度
)
```

## 重试 / 取消 / 上下文

```go
res := sp.Get(url, ns.OptRetry(3, 500*time.Millisecond)) // 5xx/网络错误自动重试 3 次
ctx, cancel := context.WithCancel(context.Background())
res = sp.Get(url, ns.OptContext(ctx))                    // 请求级取消
sp.CancelAll()                                           // 会话级全部取消
sp := ns.SessionWithContext(ctx)                         // 会话绑定外部 ctx
```

## 与 gspider 的差异（重写要点）

| 旧 gspider | 新 nspider |
|---|---|
| 共享 channel 回调（并发请求互相覆盖、竞态） | 按请求 Option 回调，天然并发安全 |
| 超时参数为 int64 秒 | 统一 `time.Duration` |
| `mahonia` 编码转换（长期不维护） | `golang.org/x/text` + charset 自动检测 |
| 默认强制短连接 | 默认 Keep-Alive 长连接（`SetCloseConn(true)` 可改） |
| 上传进度仅支持内存 body | multipart 精确长度 + 任意 `io.Reader` 流式上传 |
| 下载驻留内存 | 流式落盘 + 断点续传 |
| 无重试 | `OptRetry` 网络错误/5xx 自动重试 |
| Cookie 只能字符串读 | 字符串 / map / EditThisCookie JSON 双向导入导出 |

## 注意事项

1. HTTP/3 走 UDP：不支持代理与本地 IP 绑定；服务器不支持时由内部栈回退 HTTP/2。
2. 指纹模式下请勿随意覆盖 `User-Agent`，会破坏与 TLS 指纹的一致性。
3. `Send` 流式上传未知长度时使用分块传输编码（`contentLength` 传 -1），部分服务器不支持。
4. 默认跳过 HTTPS 证书校验（爬虫友好）；生产环境请 `SetVerify(true)`。
