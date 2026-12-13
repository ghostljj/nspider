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
- **TLS**：强制 TLS 1.3、加密曲线偏好（CurvePreferences，可摘掉 PQ 组规避网关协议错误）、单向 TLS（CA）、双向 mTLS 客户端证书
- **HTTP/3 (QUIC)** 三态模式：Off / Auto（Alt-Svc 自动升级，`ma=` 有效期）/ Force（强制 QUIC）+ 构建钩子预留口
- **失败重试**：网络错误 / 5xx 自动重试 + 退避
- **编码自动检测**：GBK / GB18030 / Big5 / UTF-16 自动转码（基于 golang.org/x/text）
- **并发友好**：按请求 Option 回调（天然并发安全）、请求级 context、会话级一键取消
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

## 自定义请求头

四个层级，优先级从低到高，逐层覆盖：

```go
sp := ns.New()

// 1. 会话级默认头：本会话每次请求都携带
sp.SetDefaultHeader(map[string]string{"X-App": "collector"})

// 2. 请求级追加：同名头多个值（先删后逐个 Add），适合多值场景
sp.Get(url, ns.OptHeaderAdds(map[string][]string{"Set-Token": {"a", "b"}}))

// 3. 请求级单项便捷写法
sp.Get(url, ns.OptReferer("https://www.google.com"), ns.OptUserAgent("custom-ua"))

// 4. 请求级覆盖：最后应用，优先级最高
res := sp.Get(url, ns.OptHeader(map[string]string{
	"Authorization": "Bearer xxx",
	"X-Trace-Id":    "abc123",
}))

// 万能钩子：任意修改请求头（含指纹模式；需 import "net/http"）
sp.OnRequest(func(req *http.Request) { req.Header.Set("X-Hook", "injected") })
```

- 指纹模式下 `User-Agent` 由档位接管（`SetUserAgent`/`OptUserAgent` 被忽略），保持 UA 与 TLS 指纹一致；其他自定义头不受影响，并参与 Header-Order 排序。
- 指纹模式代理失败回退标准传输层时，`Header-Order:` 魔法头自动剔除，普通自定义头原样保留。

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

### 整套 Cookie 导出（登录态跨会话传递）

`http.CookieJar` 本身无法枚举，登录/授权流程结束后往往需要把整套 Cookie 一次性导出。内置记录式 Jar 会保留写入记录，因此可直接快照：

```go
entries := sp.CookieEntries()   // []CookieEntry：Domain/Path/Name/Value/Secure/HttpOnly/Expires，已过滤过期条目
s := sp.DumpCookies()           // "k1=v1; k2=v2"，同名以最后一次为准，按记录顺序
m := sp.CookiesMap()            // map[string]string，需要按名取值时用
names := sp.CookieNames()       // []string，去重升序
n := sp.CookieCount()           // 去重后的 Cookie 名数量

collect.SetCookiesAll(sp.DumpCookies())  // 登录会话 -> 采集会话
```

- 仅**内置 Jar** 支持；通过 `SetCookieJar` 换成自定义 Jar 时，`CookieEntries` 返回 `nil`，其余导出方法返回空值。
- `DumpCookies` 与 `SaveCookies` 的区别：前者是内存快照的整串拼接（便于注入/跨进程、不含域与过期信息），后者是落盘 JSON（保留域、路径、过期时间，可 `LoadCookies` 还原）。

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
err := sp.SetTLSClientFile("server.ca")             // 单向 TLS（CA 校验），文件读取失败返回错误
err = sp.SetmTLSClientFile("client.crt", "client.key", "server.ca") // 双向 mTLS
sp.SetVerify(true)                                  // 标准证书校验（默认跳过）
```

### 加密曲线（CurvePreferences）

Go 从 1.24 起在 ClientHello 默认带后量子组（`X25519MLKEM768` 等）。少数站点的前置网关
在 `supported_versions` 同时含 TLS 1.2/1.3 时走兼容回退分支，遇到 PQ / TLS 1.3 专属组会直接断连，
表现为 `stream error: ... PROTOCOL_ERROR`、`server closed abruptly (missing close_notify)` 或 `status=0`。
此时把曲线收紧为传统组即可，TLS 版本范围不必动：

```go
sp.SetTLSCurves(tls.X25519)                  // 只声明 X25519，保留 TLS 1.2 + 1.3
sp.SetTLSCurves(tls.X25519, tls.CurveP256)   // 需要兼容老服务端时多留一组
sp.SetTLSCurves()                            // 不传参 = 恢复 Go 默认集合（含 PQ 组）
```

- 仅标准模式生效；指纹模式的 ClientHello 由档位（uTLS）决定，不做覆盖（否则破坏指纹一致性）。
- 相比 `SetTLS13(true)`，曲线收紧不牺牲 TLS 1.2 兼容性，是这类网关问题的首选解法。
- `SetTLSCurves` 与 `SetTLS13`、`SetTLSClient`/`SetmTLSClient`（CA / 客户端证书）互不覆盖，可叠加使用。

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

### 并发下载与"暂停/恢复"

```go
sp := ns.New()
sp.SetMaxConcurrent(4) // 会话级并发上限（也可用 SetRateLimit 限 QPS）
for _, u := range urls {
	go func(u, save string) {
		dr := sp.DownloadFile(u, save,
			ns.OptCancelGroup("dl"), // 归组，可一键暂停
			ns.OptResume(true),      // 便于恢复
		)
		_ = dr.Err
	}(u, save)
}
sp.CancelGroup("dl") // "暂停"：中止全部，已下载字节保留在磁盘
// "恢复"：重新调用并带 OptResume(true)，从断点继续
```

- 下载与上传共享会话级限速/并发控制、分组取消、代理池轮换。
- HTTP 没有"暂停"语义：**暂停 = 取消**（`OptCancelGroup`/`OptContext`），部分文件保留在磁盘（`dr.Saved` 为已落盘字节数）；**恢复 = 再次调用 `DownloadFile` 带 `OptResume(true)`**（服务器需支持 Range）。
- 上传不支持断点续传（HTTP 无标准上传续传协议），取消后需重传整个文件。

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

### 并发上传

```go
sp := ns.New()
sp.SetMaxConcurrent(4)         // 会话级上限：超出的上传自动排队（也可用 SetRateLimit 限 QPS）

// 每个文件一个 goroutine；进度回调按请求隔离，并发安全
var wg sync.WaitGroup
for _, f := range files {
	wg.Add(1)
	go func(f string) {
		defer wg.Done()
		res := sp.UploadFile(url, "file", f, nil,
			ns.OptOnUploadProgress(func(done, total int64) { /* 单文件进度 */ }),
			ns.OptCancelGroup("job1"),   // 可选：归组，sp.CancelGroup("job1") 一键中止全部
		)
		_ = res.GetErr()
	}(f)
}
wg.Wait()
```

- 上传走 send 核心：会话级限速/并发控制、`OptCancelGroup` 分组取消、代理池轮换对上传同样生效。
- **流式请求体不可重试**：`UploadFile`/`Send` 设置 `OptRetry` 会被忽略（io.Reader 无法重读，重试会发出损坏的请求体），并记录一条 debug 日志。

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
sp.SetHTTP3(true)            // 兼容开关：true→Force，false→Off（与 OptHTTP3 语义对称）；恢复自动升级用 SetHTTP3Mode(ns.H3Auto)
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

## 取消分组（按任务批量取消）

一个采集任务开 N 个 goroutine 并发抓取，任务被中止/超时时，一次调用即可取消该任务所有在途请求——
无需自己给每个请求传递和跟踪 context。请求通过 `OptCancelGroup("任务名")` 归组；
组内最后一个请求结束后组自动清理，取消后用同名发起新请求不受影响。被取消的请求 `GetErr()` 返回 `context.Canceled`。

```go
sp := ns.New()
for i := 0; i < 100; i++ { // 一个任务 100 个并发请求，同属 job1
	go func() {
		res := sp.Get(url, ns.OptCancelGroup("job1"), ns.OptTimeout(30*time.Second))
		if res.GetErr() != nil {
			// context.Canceled：任务被中止
		}
	}()
}

// 任意时刻中止整个任务：
sp.CancelGroup("job1") // 取消 job1 所有在途请求
sp.CancelGroupAll()    // 或取消所有分组
```

## TcpDelay / 日志注入 / 调试打印

```go
sp.Get(url, ns.OptTcpDelay(100*time.Millisecond)) // 连接后注入延迟（限速/调试）

sp.SetLogger(log.New(logFile, "nspider ", log.LstdFlags)) // 调试日志接入自有日志系统

res.PrintInfo()          // 全套调试信息
res.PrintReqHeader("User-Agent")  // 指定头
res.PrintResSetCookie()  // Set-Cookie 列表
res.PrintCookies(url)    // CookieJar 内容
```

## API 一览（完整参考）

### 会话创建与取消控制

| 方法 | 说明 |
|---|---|
| `ns.New()` | 创建会话（推荐入口） |
| `ns.Session()` | 等价于 `New` |
| `ns.SessionWithContext(ctx)` | 会话绑定外部 ctx，ctx 取消即全部取消 |
| `sp.CancelAll()` | 取消会话内所有在途请求 |
| `sp.CancelGroup(name)` | 取消指定分组（配合 `OptCancelGroup`） |
| `sp.CancelGroupAll()` | 取消所有分组 |
| `sp.Clone()` | 克隆全部配置，全新 Cookie/限速状态 |

### 请求方法（均支持 `opts ...Option`，返回 `*Response`）

```go
sp.Get(url)                          // GET
sp.GetJson(url)                      // GET + Accept: application/json
sp.Post(url, "a=1&b=2")              // POST 原始字符串（表单编码）
sp.PostForm(url, map[string]string{"a": "1"}) // POST 表单（自动 URL 编码）
sp.PostJson(url, `{"a":1}`)          // POST JSON
sp.PostBytes(url, data)              // POST 二进制（Content-Type 自定义）
sp.Put / sp.PutJson                  // PUT
sp.Patch / sp.PatchJson              // PATCH
sp.Delete / sp.DeleteJson            // DELETE
sp.Head(url)                         // HEAD（轻量探针）
sp.Options(url)                      // OPTIONS
sp.Do("PROPFIND", url, data)         // 任意 HTTP 方法
sp.Send("PUT", url, reader, size)    // 流式发送任意 io.Reader（size 未知传 -1，分块传输）
sp.GetBase64Image(imgURL)            // 图片内容 Base64 字符串
sp.GetBase64ImageSrc(imgURL)         // 可直接用于 img src 的 Data URI（data:<Content-Type>;base64,xxx）
sp.DownloadFile(url, savePath, ...)  // 流式下载（进度/断点续传），返回 *DownloadResult
sp.UploadFile(url, "file", path, extra, ...) // multipart 上传（进度）
sp.WSDial(wssURL, header, ...)       // WebSocket 拨号（复用代理/TLS）
```

### 会话级配置

| 分类 | 方法 |
|---|---|
| 基础 | `SetUserAgent` · `SetDefaultHeader` · `SetCloseConn` |
| 代理 | `SetProxy` · `SetProxyPool` · `SetProxyAuto` · `SetSocks5Proxy` · `SetSystemProxy`(Windows) · `SetLocalIP` |
| TLS | `SetVerify` · `SetTLS13` · `SetTLSCurves`(变参) · `SetTLSClient`(bytes) · `SetTLSClientFile`(→error) · `SetmTLSClient`(bytes) · `SetmTLSClientFile`(→error) |
| 指纹 | `SetFingerprint` · `SetOS` · `FingerprintUA` · `EnableMachineFingerprint` |
| HTTP/3 | `SetHTTP3` · `SetHTTP3Mode` · `SetHTTP3Hook` |
| 流控 | `SetRateLimit(qps)` · `SetMaxConcurrent(n)` |
| 钩子 | `OnRequest` · `OnResponse` |
| Cookie | `SetCookies` · `SetCookiesAll` · `SetCookiesToUrl` · `GetCookies` · `GetCookiesAll` · `GetCookiesMap` · `CookieEntries` · `DumpCookies` · `CookiesMap` · `CookieNames` · `CookieCount` · `ResetCookies` · `SetCookieJar` · `GetCookieJar` · `SaveCookies`(→error) · `LoadCookies`(→error) · `CookieJsonToCookies` |
| 日志 | `SetDebug(bool)` · `SetLogger(*log.Logger)` |

### 请求级 Option（全部 35 个）

| Option | 默认值 | 说明 |
|---|---|---|
| `OptHeader` / `OptHeaderAdds` | - | 自定义头 / 同名多值追加 |
| `OptReferer` / `OptUserAgent` | - | 来源页 / 本次覆盖 UA |
| `OptCookie` / `OptCookieAll` | - | 请求级 Cookie（写入 Jar）/ 根域同设 |
| `OptTimeout(d)` | 30s | 整体生命周期（0=不限） |
| `OptDialTimeout(d)` | 30s | TCP 拨号 |
| `OptTLSHandshakeTimeout(d)` | 10s | TLS 握手 |
| `OptResponseHeaderTimeout(d)` | 10s | 等待响应头 |
| `OptReadIdleTimeout(d)` | 0（禁用） | 读响应体空闲超时 |
| `OptWriteIdleTimeout(d)` | 0（禁用） | 上传无进展超时 |
| `OptIdleConnTimeout(d)` | 90s | 空闲连接保活 |
| `OptKeepAliveInterval(d)` | 30s | TCP KeepAlive 探测 |
| `OptExpectContinueTimeout(d)` | 0 | Expect: 100-continue |
| `OptRedirectCount(n)` | 30 | 最大重定向次数（0 或负数=禁用自动跟随，3xx 原样返回） |
| `OptCacheFullResponse(bool)` | true | 响应体缓存到内存（大文件建议 false） |
| `OptCloseConn(bool)` | false | 强制短连接 |
| `OptHTTP3(bool)` / `OptHTTP3Mode(mode)` | Auto | HTTP/3 开关 / 三态 |
| `OptContext(ctx)` | - | 请求级取消 |
| `OptRetry(n, backoff)` | 0 次 / 1s | 重试（流式请求体自动忽略） |
| `OptHonorRetryAfter(bool)` | true | 尊重 Retry-After 头 |
| `OptMaxResponseSize(n)` | 0（不限） | 响应体上限（解压后计） |
| `OptStreamBody(bool)` | false | 流式响应体 |
| `OptMaxIdleConns` / `OptMaxIdleConnsPerHost` / `OptMaxConnsPerHost` | 0 | 连接池调优 |
| `OptDNSOverTLS(name)` | - | DoT 预设（仅指纹模式） |
| `OptCancelGroup(name)` | - | 取消分组 |
| `OptTcpDelay(d)` | 0 | 连接建立后延迟 |
| `OptResume(bool)` | false | 下载断点续传 |
| `OptOnUploadProgress` / `OptOnDownloadProgress` / `OptOnContent` / `OptOnResponse` | - | 回调 |

### Response 方法

```go
res.GetErr()          // 错误（nil 表示成功；分组取消返回 context.Canceled）
res.GetStatusCode()   // HTTP 状态码
res.GetContent()      // 响应体文本（自动编码转换）
res.GetBytes()        // 响应体原始字节
res.GetResHeader()    // 响应头 http.Header
res.GetReqHeader()    // 实际发出的请求头（调试用）
res.GetResCookies()   // 本次响应的 Set-Cookie
res.GetReqUrl()       // 请求 URL
res.GetResUrl()       // 最终响应 URL（跟随重定向后）
res.GetReqPostData()  // 请求体（记录用，超 12KB 截断）
res.BodyReader()      // 流式模式下的响应体 Reader（配合 OptStreamBody）
res.Close()           // 关闭流式响应体（务必在读取完毕后调用）

res.Encode = "gbk"    // 公开字段：手动指定编码（默认 "Auto"，自动检测）
```

### 调试打印族（Response 方法，输出到 stdout）

`PrintInfo` · `PrintReqHeader(key)` · `PrintResHeader(key)` · `PrintResSetCookie` · `PrintReqUrl` · `PrintResUrl` · `PrintReqPostData` · `PrintStatusCode` · `PrintCookies(url)`

### 包级函数与类型

| 名称 | 说明 |
|---|---|
| `ns.GetCookieJson(url, "k=v")` | Cookie 字符串转 EditThisCookie 可导入 JSON |
| `ns.LoadCA(caBytes)` / `ns.LoadCAFile(path)` | 加载 CA 证书池（File 版失败返回 error） |
| `DownloadResult` | 下载结果：`StatusCode` · `FilePath` · `Saved`(已落盘字节) · `Total`(未知 -1) · `Resumed`(是否续传) · `Err` |
| `MachineConfig` | 机器指纹差异化配置（`EnableMachineFingerprint` 返回，可日志展示） |
| `H3Mode` | `H3Off` / `H3Auto` / `H3Force` |
| `BrowserProfile` / `OSKind` | 指纹档位与操作系统常量（见「浏览器指纹」章节） |

## 版本与发布

Go 模块的版本号就是 git tag（语义化版本），代码内嵌版本可用 `nspider.Version` 读取。
完整发布流程（含版本规则、验证与撤回处理）见 [docs/RELEASE.md](docs/RELEASE.md)。

```sh
# 发新版本：自动更新 version.go → 提交 → 打 tag（本地操作）
./scripts/release.sh v1.2.3   # v 前缀可省略

# 确认后推送到远程
git push origin main --tags
```

- 用户锁定版本：`go get github.com/ghostljj/nspider@v1.2.3`
- 查看全部版本：`go list -m -versions github.com/ghostljj/nspider`
- 版本号规则（配合 Conventional Commits）：`fix:` → patch +1，`feat:` → minor +1，破坏性变更 → major +1
- 主版本 ≥2 时模块路径须加后缀：go.mod 改为 `github.com/ghostljj/nspider/v2`，导入方同步更新

## 注意事项

1. HTTP/3 走 UDP：不支持代理与本地 IP 绑定；服务器不支持时由内部栈回退 HTTP/2。
2. 指纹模式下请勿随意覆盖 `User-Agent`，会破坏与 TLS 指纹的一致性。
3. `Send` 流式上传未知长度时使用分块传输编码（`contentLength` 传 -1），部分服务器不支持。
4. 默认跳过 HTTPS 证书校验（爬虫友好）；生产环境请 `SetVerify(true)`。
5. 默认曲线集合含后量子组（Go 1.24+）。若某站点报 `PROTOCOL_ERROR` / `server closed abruptly` / 连接被意外关闭，先用 `SetTLSCurves(tls.X25519)` 收紧曲线复测，再考虑 `SetTLS13(true)`。
