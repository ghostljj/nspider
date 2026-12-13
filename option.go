package nspider

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Option 单次请求的可选参数接口（函数式选项模式）。
type Option interface {
	apply(*requestOptions)
}

type funcOption struct {
	fn func(*requestOptions)
}

func (f *funcOption) apply(ro *requestOptions) { f.fn(ro) }

func newOption(fn func(*requestOptions)) Option { return &funcOption{fn: fn} }

// requestOptions 单次请求解析后的完整配置。
type requestOptions struct {
	headers    map[string]string
	headerAdds map[string][]string
	referer    string
	userAgent  string
	explicitUA bool   // 用户是否通过 OptUserAgent 显式指定了 UA
	cookie     string // 为当前 URL 设置 Cookie（写入 CookieJar）
	cookieAll  string // 为当前 URL 及其根域同时设置 Cookie

	// —— 超时配置 ——
	dialTimeout           time.Duration // TCP 拨号超时
	overallTimeout        time.Duration // 整体请求生命周期超时（含响应体读取）
	tlsHandshakeTimeout   time.Duration // TLS 握手超时
	responseHeaderTimeout time.Duration // 等待响应头超时
	readIdleTimeout       time.Duration // 读响应体阶段无数据空闲超时（0=禁用）
	writeIdleTimeout      time.Duration // 上传阶段无进展空闲超时（0=禁用）
	idleConnTimeout       time.Duration // 空闲连接保活时长（0=不主动关闭）
	keepAliveInterval     time.Duration // TCP KeepAlive 探测间隔
	expectContinueTimeout time.Duration // Expect: 100-continue 等待时间（0=不等待）

	// —— 行为配置 ——
	redirectCount     int             // 最大重定向次数
	cacheFullResponse bool            // 是否缓存完整响应体到内存（大文件建议 false）
	closeConn         bool            // 强制短连接
	http3             bool            // 启用 HTTP/3 (QUIC)
	ctx               context.Context // 请求上下文
	retryMax          int             // 额外重试次数（网络错误或 5xx 时）
	retryWait         time.Duration   // 重试间隔
	honorRetryAfter   bool            // 是否尊重响应 Retry-After 头（默认 true）

	// —— 响应体限制与流式 ——
	maxResponseSize int64 // 响应体大小上限（字节，解压后计），0=不限制；超限中断并报错
	streamBody      bool  // 流式模式：不缓存响应体，通过 res.BodyReader() 消费

	// —— 连接池 ——
	maxIdleConns        int // 最大空闲连接总数（0=默认无限制）
	maxIdleConnsPerHost int // 每主机最大空闲连接数（0=Go 默认 2）
	maxConnsPerHost     int // 每主机最大并发连接数（0=不限制）

	// —— DNS ——
	dnsOverTLS string // DNS over TLS 预设名（仅指纹模式生效）："google"/"cloudflare"/"adguard"/"alidns"/"quad9"

	// —— 分组与延迟 ——
	cancelGroup string        // 取消分组名：同组请求可被 CancelGroup 一次取消
	tcpDelay    time.Duration // 连接建立后注入的延迟（限速/调试用）

	// —— HTTP/3 ——
	h3Mode     H3Mode // H3 升级策略（Off/Auto/Force）；OptHTTP3(true) 时视为 Force
	explicitH3 bool   // 用户是否通过 OptHTTP3 显式设置过

	// —— 下载 ——
	resume bool // 断点续传（配合 DownloadFile 使用）

	// —— 回调 ——
	onUploadProgress   func(uploaded, total int64)   // 上传进度回调（节流约 200ms）
	onDownloadProgress func(downloaded, total int64) // 下载进度回调（节流约 200ms）
	onContent          func(chunk []byte)            // 响应体分块回调（解压后数据）
	onResponse         func(resp *http.Response)     // 收到响应头回调
}

// newRequestOptions 构建默认配置并应用可选参数。
func newRequestOptions(sp *Spider, opts ...Option) *requestOptions {
	ro := &requestOptions{
		headers:               map[string]string{},
		headerAdds:            map[string][]string{},
		dialTimeout:           30 * time.Second,
		overallTimeout:        30 * time.Second,
		tlsHandshakeTimeout:   10 * time.Second,
		responseHeaderTimeout: 10 * time.Second,
		readIdleTimeout:       0,
		writeIdleTimeout:      0,
		idleConnTimeout:       90 * time.Second,
		keepAliveInterval:     30 * time.Second,
		expectContinueTimeout: 0,
		redirectCount:         30,
		cacheFullResponse:     true,
		closeConn:             sp.closeConn,
		http3:                 sp.http3,
		h3Mode:                sp.h3Mode,
		retryMax:              0,
		retryWait:             time.Second,
		honorRetryAfter:       true,
		maxResponseSize:       0,
		streamBody:            false,
	}
	for _, opt := range opts {
		if opt != nil {
			opt.apply(ro)
		}
	}
	if ro.userAgent == "" {
		ro.userAgent = sp.userAgent
	}
	return ro
}

// ————————————————————————————— 请求头 —————————————————————————————

// OptHeader 设置自定义请求头（键值对，覆盖默认头）。键大小写不敏感。
func OptHeader(header map[string]string) Option {
	return newOption(func(ro *requestOptions) { ro.headers = header })
}

// OptHeaderAdds 追加请求头（同名可多个值）。
func OptHeaderAdds(headerAdds map[string][]string) Option {
	return newOption(func(ro *requestOptions) { ro.headerAdds = headerAdds })
}

// setHeader 以大小写不敏感的方式设置请求头。
// 直接写 map["Accept"] 时，如果调用方传的是 "accept"，map 里会同时存在两个键，
// send 阶段会随机覆盖；统一走这里可以避免这种不确定性。
func setHeader(headers map[string]string, key, value string) {
	if headers == nil {
		return
	}
	for k := range headers {
		if strings.EqualFold(k, key) {
			delete(headers, k)
			break
		}
	}
	headers[key] = value
}

// optHeaderDefault 仅当调用方未显式设置同名头（大小写不敏感）时写入默认值。
func optHeaderDefault(key, value string) Option {
	return newOption(func(ro *requestOptions) {
		if ro.headers == nil {
			ro.headers = map[string]string{}
		}
		for k := range ro.headers {
			if strings.EqualFold(k, key) {
				return
			}
		}
		ro.headers[key] = value
	})
}

// OptReferer 设置 Referer 请求头（来源页）。
func OptReferer(referer string) Option {
	return newOption(func(ro *requestOptions) { ro.referer = referer })
}

// OptUserAgent 覆盖本次请求的 User-Agent（即使指纹模式下也生效，注意会破坏指纹一致性）。
func OptUserAgent(ua string) Option {
	return newOption(func(ro *requestOptions) {
		ro.userAgent = ua
		ro.explicitUA = true
	})
}

// OptCookie 为当前 URL 设置 Cookie（写入 CookieJar），格式 "k1=v1;k2=v2"。
func OptCookie(cookie string) Option {
	return newOption(func(ro *requestOptions) { ro.cookie = cookie })
}

// OptCookieAll 为当前 URL 及其根域同时设置 Cookie。
func OptCookieAll(cookie string) Option {
	return newOption(func(ro *requestOptions) { ro.cookieAll = cookie })
}

// ————————————————————————————— 超时 —————————————————————————————

// OptTimeout 设置整体请求生命周期超时（含连接、发送、等待响应头、读取响应体）。0 表示不限时。
func OptTimeout(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.overallTimeout = d })
}

// OptDialTimeout 设置 TCP 拨号（建立连接）超时。0 表示禁用。
func OptDialTimeout(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.dialTimeout = d })
}

// OptTLSHandshakeTimeout 设置 TLS 握手超时。
func OptTLSHandshakeTimeout(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.tlsHandshakeTimeout = d })
}

// OptResponseHeaderTimeout 设置发出请求后等待响应头的超时（不含响应体读取）。
func OptResponseHeaderTimeout(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.responseHeaderTimeout = d })
}

// OptReadIdleTimeout 设置读取响应体阶段的空闲超时：超过该时长没有任何数据到达则取消请求。0=禁用。
func OptReadIdleTimeout(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.readIdleTimeout = d })
}

// OptWriteIdleTimeout 设置上传阶段的空闲超时：超过该时长上传无任何进展则取消请求。0=禁用。
func OptWriteIdleTimeout(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.writeIdleTimeout = d })
}

// OptIdleConnTimeout 设置空闲连接保活时长，超时后关闭。0=不主动关闭。
func OptIdleConnTimeout(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.idleConnTimeout = d })
}

// OptKeepAliveInterval 设置 TCP KeepAlive 探测间隔。0=禁用探测。
func OptKeepAliveInterval(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.keepAliveInterval = d })
}

// OptExpectContinueTimeout 设置 Expect: 100-continue 的等待时间。0=不等待直接发送请求体。
func OptExpectContinueTimeout(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.expectContinueTimeout = d })
}

// ————————————————————————————— 行为 —————————————————————————————

// OptRedirectCount 设置最大重定向次数（默认 30）。
// 传 0 或负数表示禁用自动跟随：3xx 原样返回，调用方可读响应头中的 Location 自己决定下一跳。
func OptRedirectCount(n int) Option {
	return newOption(func(ro *requestOptions) { ro.redirectCount = n })
}

// OptCacheFullResponse 设置是否将响应体完整缓存到内存（默认 true）。
// 下载大文件时建议 false 以节省内存（DownloadFile 内部已自动处理）。
func OptCacheFullResponse(cache bool) Option {
	return newOption(func(ro *requestOptions) { ro.cacheFullResponse = cache })
}

// OptCloseConn 强制本次请求使用短连接（Connection: close）。
func OptCloseConn(enable bool) Option {
	return newOption(func(ro *requestOptions) { ro.closeConn = enable })
}

// OptHTTP3 为本次请求启用/关闭 HTTP/3 (QUIC)。true 视为 Force；不支持代理与本地 IP 绑定。
func OptHTTP3(enable bool) Option {
	return newOption(func(ro *requestOptions) {
		ro.http3 = enable
		ro.explicitH3 = true
		if enable {
			ro.h3Mode = H3Force
		} else {
			ro.h3Mode = H3Off // 显式关闭：连 Alt-Svc 自动升级也不做
		}
	})
}

// OptHTTP3Mode 为本次请求设置 H3 升级策略（Off/Auto/Force），比 OptHTTP3 布尔开关更细粒度。
func OptHTTP3Mode(mode H3Mode) Option {
	return newOption(func(ro *requestOptions) {
		ro.h3Mode = mode
		ro.explicitH3 = true
		ro.http3 = mode == H3Force
	})
}

// OptContext 为本次请求绑定上下文，ctx 取消则请求终止。
func OptContext(ctx context.Context) Option {
	return newOption(func(ro *requestOptions) { ro.ctx = ctx })
}

// OptRetry 设置失败重试：网络错误或 HTTP 5xx/429 时额外重试 maxRetries 次，每次间隔 backoff。
// 响应带 Retry-After 头时自动延长等待（上限 5 分钟），可用 OptHonorRetryAfter(false) 关闭。
func OptRetry(maxRetries int, backoff time.Duration) Option {
	return newOption(func(ro *requestOptions) {
		ro.retryMax = maxRetries
		if backoff > 0 {
			ro.retryWait = backoff
		}
	})
}

// OptHonorRetryAfter 设置是否尊重 Retry-After 响应头（默认 true）。
// 服务器返回 429/503 等状态并携带 Retry-After 时，重试等待取 max(backoff, Retry-After)。
func OptHonorRetryAfter(honor bool) Option {
	return newOption(func(ro *requestOptions) { ro.honorRetryAfter = honor })
}

// OptMaxResponseSize 设置响应体大小上限（字节，解压后计）。0=不限制。
// 超限时中断读取并返回错误，防止异常服务器撑爆内存。
func OptMaxResponseSize(max int64) Option {
	return newOption(func(ro *requestOptions) { ro.maxResponseSize = max })
}

// OptStreamBody 启用流式响应：不缓存响应体，用 res.BodyReader() 逐块消费、
// 用 res.Close() 关闭。此模式下 GetBytes/GetContent 返回空。
func OptStreamBody(enable bool) Option {
	return newOption(func(ro *requestOptions) { ro.streamBody = enable })
}

// ————————————————————————————— 连接池 —————————————————————————————

// OptMaxIdleConns 设置所有主机合计的最大空闲连接数（0=默认无限制）。
func OptMaxIdleConns(n int) Option {
	return newOption(func(ro *requestOptions) { ro.maxIdleConns = n })
}

// OptMaxIdleConnsPerHost 设置每主机最大空闲连接数（0=Go 默认 2）。
// 高并发采集同域站点时建议调大（如 100），避免频繁重建连接。
func OptMaxIdleConnsPerHost(n int) Option {
	return newOption(func(ro *requestOptions) { ro.maxIdleConnsPerHost = n })
}

// OptMaxConnsPerHost 设置每主机最大并发连接数（0=不限制）。
// 用于限制对单站点的并发压力。
func OptMaxConnsPerHost(n int) Option {
	return newOption(func(ro *requestOptions) { ro.maxConnsPerHost = n })
}

// ————————————————————————————— DNS —————————————————————————————

// OptDNSOverTLS 设置 DNS over TLS 预设（防 DNS 污染/劫持，仅指纹模式生效）。
// 可选值："google"、"cloudflare"、"adguard"、"alidns"、"quad9"。
func OptDNSOverTLS(provider string) Option {
	return newOption(func(ro *requestOptions) { ro.dnsOverTLS = strings.ToLower(strings.TrimSpace(provider)) })
}

// OptCancelGroup 设置取消分组名：携带同组名的并发请求可被 sp.CancelGroup(name) 一次取消。
func OptCancelGroup(group string) Option {
	return newOption(func(ro *requestOptions) { ro.cancelGroup = group })
}

// OptTcpDelay 设置连接建立后注入的延迟（限速/调试用）。每次新建连接后等待该时长再发送请求。
func OptTcpDelay(d time.Duration) Option {
	return newOption(func(ro *requestOptions) { ro.tcpDelay = d })
}

// OptResume 启用断点续传（仅 DownloadFile 生效）：本地文件已存在时从已下载字节处继续。
func OptResume(enable bool) Option {
	return newOption(func(ro *requestOptions) { ro.resume = enable })
}

// ————————————————————————————— 回调 —————————————————————————————

// OptOnUploadProgress 设置上传进度回调：uploaded 已上传字节，total 总字节（未知时为 -1）。约 200ms 节流。
func OptOnUploadProgress(cb func(uploaded, total int64)) Option {
	return newOption(func(ro *requestOptions) { ro.onUploadProgress = cb })
}

// OptOnDownloadProgress 设置下载进度回调：downloaded 已下载字节，total 总字节（未知时为 -1）。约 200ms 节流。
func OptOnDownloadProgress(cb func(downloaded, total int64)) Option {
	return newOption(func(ro *requestOptions) { ro.onDownloadProgress = cb })
}

// OptOnContent 设置响应体分块回调：chunk 为解压后的数据块（文本流式/二进制均适用）。
func OptOnContent(cb func(chunk []byte)) Option {
	return newOption(func(ro *requestOptions) { ro.onContent = cb })
}

// OptOnResponse 设置响应头回调：收到响应头后立即调用（响应体尚未读取）。
func OptOnResponse(cb func(resp *http.Response)) Option {
	return newOption(func(ro *requestOptions) { ro.onResponse = cb })
}
