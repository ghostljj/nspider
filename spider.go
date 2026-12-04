// Package nspider 是一个仿 Python requests 风格的 Golang HTTP 爬虫/采集客户端库。
//
// 核心特性：
//   - Session 会话模式：自动管理 Cookie，支持获取/设置/导入导出
//   - Get / Post / Put / Patch / Delete / Head / Options 及 Json / Form 变体
//   - 上传（multipart 与流式）与下载均带实时进度回调
//   - 精细化超时控制：拨号 / 整体 / TLS 握手 / 响应头 / 读空闲 / 写空闲 / 空闲连接 / TCP KeepAlive
//   - 浏览器指纹模拟（JA3/JA4、HTTP/2/3 指纹、UA、头顺序），基于 enetx/surf
//   - HTTP(S) 代理、SOCKS5 代理（含认证）、环境变量代理、本地 IP 绑定
//   - 强制 TLS 1.3、单向 TLS（CA）、双向 mTLS 客户端证书
//   - 请求级上下文、失败重试、断点续传下载
package nspider

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/cookiejar"
	"os"
)

// Spider 会话对象。
// 所有请求共享 Cookie、代理、指纹、TLS 等配置；
// Cookie 操作并发安全；其余配置建议在并发请求前设置完毕。
type Spider struct {
	cookieJar http.CookieJar

	userAgent     string
	defaultHeader map[string]string

	// TLS 配置
	verify    bool        // 是否校验服务器证书（默认 false 跳过校验）
	tlsConfig *tls.Config // 自定义证书配置（CA / 客户端证书），设置后自动开启校验
	tls13Only bool        // 强制最低 TLS 版本为 1.3

	// 代理配置
	proxyURL  string // 代理地址：http(s)://user:pass@host:port 或 socks5://user:pass@host:port
	proxyAuto bool   // 自动读取 HTTP_PROXY/HTTPS_PROXY 环境变量

	// 网络配置
	localIP string // 出站绑定的本地 IP

	// 浏览器指纹配置
	fingerprint     BrowserProfile // 浏览器指纹档位（BrowserDisabled 表示关闭指纹模拟）
	osKind          OSKind         // 操作系统指纹
	http3           bool           // 是否启用 HTTP/3 (QUIC)
	closeConn       bool           // 是否强制短连接（Connection: close）
	uaBeforeFingerp string         // 启用指纹前的 UA（关闭指纹时还原）

	debug bool

	// 会话级取消上下文
	baseCtx         context.Context
	baseCancelCause context.CancelCauseFunc
}

// New 创建 Spider 会话对象（推荐入口）。
//
// 默认值：Chrome 142 桌面 UA、跳过 HTTPS 证书校验、Keep-Alive 长连接、关闭指纹模拟。
func New() *Spider {
	jar, _ := cookiejar.New(nil)
	base, baseCancel := context.WithCancelCause(context.Background())
	return &Spider{
		cookieJar:       jar,
		userAgent:       "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36",
		defaultHeader:   map[string]string{},
		fingerprint:     BrowserDisabled,
		osKind:          OSDefault,
		baseCtx:         base,
		baseCancelCause: baseCancel,
	}
}

// Session 等价于 New，保留习惯写法。
func Session() *Spider { return New() }

// SessionWithContext 创建带外部上下文的会话，ctx 取消时会话内所有请求被取消。
func SessionWithContext(ctx context.Context) *Spider {
	sp := New()
	if ctx != nil {
		base, cancel := context.WithCancelCause(ctx)
		sp.baseCtx = base
		sp.baseCancelCause = cancel
	}
	return sp
}

// CancelAll 取消当前会话中所有正在进行的请求。
func (sp *Spider) CancelAll() {
	if sp.baseCancelCause != nil {
		sp.baseCancelCause(context.Canceled)
	}
}

// ————————————————————————————— 基础配置 —————————————————————————————

// SetUserAgent 设置默认 User-Agent。
// 注意：启用浏览器指纹后 UA 由指纹自动生成，本设置将被忽略（可用 OptUserAgent 强制覆盖）。
func (sp *Spider) SetUserAgent(ua string) { sp.userAgent = ua }

// SetDefaultHeader 设置会话级默认请求头（会随每个请求发送，可被 OptHeader 覆盖）。
func (sp *Spider) SetDefaultHeader(header map[string]string) { sp.defaultHeader = header }

// SetDebug 开启/关闭调试日志（拨号、代理、回退等过程信息）。
func (sp *Spider) SetDebug(enable bool) { sp.debug = enable }

// ————————————————————————————— 代理配置 —————————————————————————————

// SetProxy 设置代理地址，支持以下格式：
//
//	http://127.0.0.1:8080
//	http://user:pass@127.0.0.1:8080
//	https://user:pass@127.0.0.1:443
//	socks5://user:pass@127.0.0.1:1080
func (sp *Spider) SetProxy(proxyURL string) { sp.proxyURL = proxyURL }

// SetProxyAuto 启用后自动读取环境变量 HTTPS_PROXY/HTTP_PROXY 作为代理。
func (sp *Spider) SetProxyAuto(enable bool) { sp.proxyAuto = enable }

// SetSocks5Proxy 设置 SOCKS5 代理（兼容旧式分离参数写法），内部会转换为 socks5:// 形式。
func (sp *Spider) SetSocks5Proxy(addr, user, pass string) {
	if user != "" {
		sp.proxyURL = "socks5://" + user + ":" + pass + "@" + addr
	} else {
		sp.proxyURL = "socks5://" + addr
	}
}

// SetLocalIP 绑定出站本地 IP（仅 HTTP/1.1/HTTP/2 标准模式下生效，HTTP/3 不支持）。
// 支持 IP 地址或可解析为本机地址的域名。
func (sp *Spider) SetLocalIP(ip string) { sp.localIP = ip }

// ————————————————————————————— TLS 配置 —————————————————————————————

// SetVerify 设置是否校验 HTTPS 服务器证书（默认 false 跳过校验）。
func (sp *Spider) SetVerify(verify bool) { sp.verify = verify }

// SetTLS13 强制 TLS 最低版本为 1.3。
// 指纹模式下现代浏览器档位（Chrome 120+/Firefox 105+ 等）默认即使用 TLS 1.3。
func (sp *Spider) SetTLS13(enable bool) { sp.tls13Only = enable }

// SetTLSClient 单向 TLS：使用指定 CA 证书链校验服务器（bytes 形式）。
func (sp *Spider) SetTLSClient(serverCA []byte) {
	sp.tlsConfig = &tls.Config{
		RootCAs:      LoadCA(serverCA),
		Certificates: nil,
	}
	sp.verify = true
}

// SetTLSClientFile 单向 TLS：从文件加载 CA 证书链校验服务器。
func (sp *Spider) SetTLSClientFile(serverCAFile string) {
	data, err := os.ReadFile(serverCAFile)
	if err != nil {
		panic("nspider: 读取 CA 文件失败: " + err.Error())
	}
	sp.SetTLSClient(data)
}

// SetmTLSClient 双向 mTLS：客户端证书 + 服务器 CA 证书链（bytes 形式）。
func (sp *Spider) SetmTLSClient(clientCert, clientKey, serverCA []byte) {
	pair, err := tls.X509KeyPair(clientCert, clientKey)
	if err != nil {
		panic("nspider: 加载客户端证书失败: " + err.Error())
	}
	sp.tlsConfig = &tls.Config{
		RootCAs:      LoadCA(serverCA),
		Certificates: []tls.Certificate{pair},
	}
	sp.verify = true
}

// SetmTLSClientFile 双向 mTLS：从文件加载客户端证书/私钥与服务器 CA。
func (sp *Spider) SetmTLSClientFile(clientCertFile, clientKeyFile, serverCAFile string) {
	cert, err := os.ReadFile(clientCertFile)
	if err != nil {
		panic("nspider: 读取客户端证书失败: " + err.Error())
	}
	key, err := os.ReadFile(clientKeyFile)
	if err != nil {
		panic("nspider: 读取客户端私钥失败: " + err.Error())
	}
	ca, err := os.ReadFile(serverCAFile)
	if err != nil {
		panic("nspider: 读取 CA 文件失败: " + err.Error())
	}
	sp.SetmTLSClient(cert, key, ca)
}

// ————————————————————————————— 浏览器指纹 —————————————————————————————

// SetFingerprint 设置浏览器+版本指纹档位；设置为非 BrowserDisabled 档位即启用指纹模拟（Surf 模式）。
// 启用后 UA 与 TLS/JA3/HTTP2 指纹由档位自动生成并保持一致；关闭指纹时还原启用前的 UA。
func (sp *Spider) SetFingerprint(profile BrowserProfile) {
	if profile != BrowserDisabled {
		if sp.fingerprint == BrowserDisabled {
			sp.uaBeforeFingerp = sp.userAgent
		}
		sp.userAgent = sp.FingerprintUA()
	} else if sp.uaBeforeFingerp != "" {
		sp.userAgent = sp.uaBeforeFingerp
	}
	sp.fingerprint = profile
}

// SetOS 设置操作系统指纹（Windows/macOS/Linux/Android/iOS/Random）。
func (sp *Spider) SetOS(kind OSKind) {
	sp.osKind = kind
	if sp.fingerprint != BrowserDisabled {
		sp.userAgent = sp.FingerprintUA()
	}
}

// SetHTTP3 启用/关闭 HTTP/3 (QUIC)。
// 注意：HTTP/3 走 UDP，不支持代理与本地 IP 绑定；服务器不支持时由内部栈回退。
func (sp *Spider) SetHTTP3(enable bool) { sp.http3 = enable }

// SetCloseConn 强制短连接（每次请求后关闭连接）；默认 false 使用 Keep-Alive 长连接。
func (sp *Spider) SetCloseConn(enable bool) { sp.closeConn = enable }

// FingerprintUA 返回与当前指纹档位+操作系统一致的 User-Agent（不发请求）。
// 未启用指纹时返回会话级 UserAgent。
func (sp *Spider) FingerprintUA() string {
	return fingerprintUserAgent(sp.fingerprint, sp.osKind, sp.userAgent)
}

// ————————————————————————————— Cookie 配置 —————————————————————————————

// SetCookieJar 使用自定义 CookieJar（实现 http.CookieJar 接口）。
func (sp *Spider) SetCookieJar(jar http.CookieJar) { sp.cookieJar = jar }

// GetCookieJar 获取当前 CookieJar。
func (sp *Spider) GetCookieJar() http.CookieJar { return sp.cookieJar }

// ResetCookies 清空 Cookie（新建一个空 CookieJar）。
func (sp *Spider) ResetCookies() { sp.cookieJar, _ = cookiejar.New(nil) }
