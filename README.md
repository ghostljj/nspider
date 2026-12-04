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
- **工程化能力**：响应体大小上限防 OOM、连接池调优、会话级 OnRequest/OnResponse 钩子、流式响应体、QPS 限速、并发上限、代理池轮换、Cookie 持久化（断点续爬）、会话克隆、公共后缀 Cookie 防护
- **进阶协议**：WebSocket 拨号（复用代理/TLS 配置）、DNS over TLS 预设（指纹模式）、Alt-Svc 自动升级 HTTP/3、Windows 系统代理（注册表静态代理）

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
sp.SetHTTP3(true)                          // HTTP/3 强制模式（等价 SetHTTP3Mode(H3Force)，不支持代理）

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
res := sp.Get(url, ns.OptRetry(3, 500*time.Millisecond)) // 5xx/429/网络错误自动重试
// Retry-After 头会被自动尊重（重试等待取 max(backoff, Retry-After)，上限 5 分钟）
// 可用 OptHonorRetryAfter(false) 关闭
ctx, cancel := context.WithCancel(context.Background())
res = sp.Get(url, ns.OptContext(ctx))                    // 请求级取消
sp.CancelAll()                                           // 会话级全部取消
sp := ns.SessionWithContext(ctx)                         // 会话绑定外部 ctx
```

## 响应体保护与流式消费

```go
// 大小上限：防异常服务器撑爆内存（解压后计）
res := sp.Get(url, ns.OptMaxResponseSize(64<<20)) // 64MB 上限，超限中断报错

// 流式模式：不缓存响应体，逐块消费（务必 Close）
res := sp.Get(url, ns.OptStreamBody(true))
br := res.BodyReader()
defer res.Close()
io.Copy(os.Stdout, br) // 或自定义读取逻辑
```

## 连接池调优（高并发采集）

```go
res := sp.Get(url,
	ns.OptMaxIdleConns(200),        // 总空闲连接
	ns.OptMaxIdleConnsPerHost(100), // 每主机空闲连接（Go 默认 2，爬同域必调）
	ns.OptMaxConnsPerHost(50),      // 每主机并发连接上限
)
```

## 会话级钩子 / 限速 / 并发控制

```go
sp.OnRequest(func(req *http.Request) {  // 每个请求发出前调用（可改头）
	req.Header.Set("Authorization", "Bearer ...")
})
sp.OnResponse(func(resp *http.Response) { /* 统一记录日志 */ })

sp.SetRateLimit(10)      // 全局 10 QPS
sp.SetMaxConcurrent(8)   // 最多 8 个请求并发
```

## 代理池 / Cookie 持久化 / 会话克隆

```go
sp.SetProxyPool([]string{         // 每请求轮换，重试自动切换
	"socks5://u:p@1.2.3.4:1080",
	"socks5://u:p@5.6.7.8:1080",
	"http://u:p@9.9.9.9:8080",
})

sp.SaveCookies("cookies.json")    // 会话结束前保存
sp2 := ns.New()
sp2.LoadCookies("cookies.json")   // 下次恢复登录态续爬

sp3 := sp.Clone()                 // 克隆配置，全新 Cookie（多任务隔离）
sp.SetSystemProxy()               // Windows：读取系统代理（注册表静态代理，不支持 PAC）
```

## WebSocket

```go
conn, resp, err := sp.WSDial("wss://example.com/ws", // 复用代理/TLS/本地 IP 配置
	http.Header{"Origin": {"https://example.com"}},
	ns.OptTimeout(10*time.Second),
)
if err == nil {
	defer conn.Close()
	defer resp.Body.Close()
	conn.WriteMessage(1, []byte("hi"))
}
```

## DNS over TLS / HTTP/3 自动升级

```go
sp := ns.New()
sp.SetFingerprint(ns.BrowserChromeStable)
res := sp.Get(url,
	ns.OptDNSOverTLS("cloudflare"), // google/cloudflare/adguard/alidns/quad9（指纹模式）
)
```

### HTTP/3 三态模式（整装升级）

```go
// H3Mode：Off（完全禁用） / Auto（默认，Alt-Svc 宣告后自动升级，失败回退） / Force（强制 H3）
sp.SetHTTP3Mode(ns.H3Auto)   // 显式三态设置
sp.SetHTTP3(true)            // 兼容开关：true→Force，false→回到 Auto；彻底禁用请用 SetHTTP3Mode(ns.H3Off)
sp.SetHTTP3(false)

// 请求级覆盖
sp.Get(url, ns.OptHTTP3Mode(ns.H3Force))
sp.Get(url, ns.OptHTTP3(false)) // 本次禁用

// 整装升级预留口：指纹模式构建 Surf 客户端时注入自定义 QUIC 参数等上游未透出能力
// （需要 import "github.com/enetx/surf"）
sp.SetHTTP3Hook(func(b *surf.Builder) *surf.Builder {
	return b // 在此链式调用 surf Builder 的高级选项
})
```

- Alt-Svc 升级依据服务器响应头 `Alt-Svc: h3=":443"; ma=3600`，有效期按 `ma=` 计算（上限 7 天），过期自动失效；无 `ma=` 时会话级有效。
- H3 升级失败自动回退 HTTP/2，对调用方透明。

## 机器指纹差异化（单机防关联）

```go
sp := ns.New()
sp.SetFingerprint(ns.BrowserChromeStable)
// 固定 TLS 指纹，应用层差异化：Chrome 完整版本号(6种)×分辨率(8种)×编码(3种)×DNT(2种)×语言(4种)
// 配置持久化到 JSON：同一台机器每次运行相同，不同机器互不相同（约 1152 种组合）
cfg, _ := sp.EnableMachineFingerprint("machine_config/fingerprint.json")
fmt.Println("本机特征:", cfg.FullVersion, cfg.ScreenWidth, cfg.DNT)
```

## 取消分组 / TcpDelay / 日志注入 / 调试打印

```go
// 命名分组：一次取消一组并发请求（组内最后一个请求结束后自动清理）
res := sp.Get(url, ns.OptCancelGroup("job1"))
sp.CancelGroup("job1")   // 取消整组
sp.CancelGroupAll()      // 取消所有组

sp.Get(url, ns.OptTcpDelay(100*time.Millisecond)) // 连接后注入延迟（限速/调试）

sp.SetLogger(log.New(logFile, "nspider ", log.LstdFlags)) // 调试日志接入自有日志系统

res.PrintInfo()          // 全套调试信息
res.PrintReqHeader("User-Agent")  // 指定头
res.PrintResSetCookie()  // Set-Cookie 列表
res.PrintCookies(url)    // CookieJar 内容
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
