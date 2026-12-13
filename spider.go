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
	"fmt"
	"log"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/enetx/surf"
	"golang.org/x/net/publicsuffix"
	"golang.org/x/time/rate"
)

// Spider 会话对象。
// 所有请求共享 Cookie、代理、指纹、TLS 等配置；
// Cookie 操作并发安全；其余配置建议在并发请求前设置完毕。
type Spider struct {
	cookieJar http.CookieJar

	userAgent     string
	defaultHeader map[string]string

	// TLS 配置
	verify    bool          // 是否校验服务器证书（默认 false 跳过校验）
	tlsConfig *tls.Config   // 自定义证书配置（CA / 客户端证书），设置后自动开启校验
	tls13Only bool          // 强制最低 TLS 版本为 1.3
	tlsCurves []tls.CurveID // 显式声明的椭圆曲线偏好（nil 表示使用 Go 默认集合，含 PQ 组）

	// 代理配置
	proxyURL  string   // 默认代理地址：http(s)://user:pass@host:port 或 socks5://user:pass@host:port
	proxyAuto bool     // 自动读取 HTTP_PROXY/HTTPS_PROXY 环境变量
	proxyPool []string // 代理池（非空时按轮换策略取代 proxyURL）

	// 网络配置
	localIP string // 出站绑定的本地 IP

	// 浏览器指纹配置
	fingerprint     BrowserProfile                    // 浏览器指纹档位（BrowserDisabled 表示关闭指纹模拟）
	osKind          OSKind                            // 操作系统指纹
	http3           bool                              // H3 强制开关（SetHTTP3(true) 时置位，等价于 H3Force）
	h3Mode          H3Mode                            // HTTP/3 升级策略（H3Off/H3Auto/H3Force，默认 H3Auto）
	h3Hook          func(*surf.Builder) *surf.Builder // H3 注入钩子（预留：自定义 QUIC 参数/UDP 绑定等）
	closeConn       bool                              // 是否强制短连接（Connection: close）
	uaBeforeFingerp string                            // 启用指纹前的 UA（关闭指纹时还原）

	debug bool

	// 会话级限速与并发控制
	limiter  *rate.Limiter // QPS 限速器（nil 表示不限速）
	sem      chan struct{} // 最大并发数信号量（nil 表示不限制）
	proxyIdx atomic.Uint64 // 代理池轮换计数器

	// 会话级钩子（对会话内所有请求生效）
	mu              sync.Mutex
	onRequestHooks  []func(req *http.Request)
	onResponseHooks []func(resp *http.Response)

	// 会话级取消上下文
	baseCtx         context.Context
	baseCancelCause context.CancelCauseFunc

	// Alt-Svc 缓存：服务器宣告 HTTP/3 后，后续请求自动尝试 QUIC 升级（仅指纹模式）
	altSvc   map[string]*altSvcEntry // key: host:port
	altSvcMu sync.Mutex

	// 取消分组：OptCancelGroup(name) 的请求挂到对应组上下文，CancelGroup 一次取消全组
	groups map[string]*groupEntry

	// 自定义日志器（SetLogger 注入；nil 时 debug 输出到 stdout）
	logger *log.Logger

	// 机器指纹差异化配置（EnableMachineFingerprint 启用）
	machineFP *MachineConfig
}

// groupEntry 取消分组条目（引用计数，组内最后一个请求结束后自动清理）。
type groupEntry struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	count  int
}

// New 创建 Spider 会话对象（推荐入口）。
//
// 默认值：Chrome 158 桌面 UA、跳过 HTTPS 证书校验、Keep-Alive 长连接、关闭指纹模拟；
// CookieJar 内置公共后缀列表（PublicSuffixList）保护，阻止 Domain=co.uk 类公共后缀 Cookie 注入。
func New() *Spider {
	inner, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	base, baseCancel := context.WithCancelCause(context.Background())
	return &Spider{
		cookieJar:       newRecordingJar(inner),
		userAgent:       "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36",
		defaultHeader:   map[string]string{},
		fingerprint:     BrowserDisabled,
		osKind:          OSDefault,
		h3Mode:          H3Auto,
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

// SetDebug 开启/关闭调试日志（拨号、代理、回退等过程信息），输出到 stdout。
func (sp *Spider) SetDebug(enable bool) { sp.debug = enable }

// SetLogger 注入自定义日志器：debug 信息写入该 logger（带时间与调用位置），
// 同时自动开启 debug。传入 nil 恢复默认 stdout 输出。
func (sp *Spider) SetLogger(l *log.Logger) {
	sp.logger = l
	if l != nil {
		sp.debug = true
	}
}

// ————————————————————————————— 代理配置 —————————————————————————————

// SetProxy 设置默认代理地址，支持以下格式：
//
//	http://127.0.0.1:8080
//	http://user:pass@127.0.0.1:8080
//	https://user:pass@127.0.0.1:443
//	socks5://user:pass@127.0.0.1:1080
func (sp *Spider) SetProxy(proxyURL string) { sp.proxyURL = proxyURL }

// SetProxyPool 设置代理池：每个请求自动轮换使用池内代理（round-robin），
// 请求失败重试时自动切换下一个。设置后 SetProxy 的单代理地址不再生效。
// 支持与 SetProxy 相同的 URL 格式。
func (sp *Spider) SetProxyPool(proxies []string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.proxyPool = append(sp.proxyPool[:0], proxies...)
}

// nextProxy 取下一个代理地址：代理池非空时按 round-robin 轮换，否则返回默认代理。
func (sp *Spider) nextProxy() string {
	sp.mu.Lock()
	pool := sp.proxyPool
	fallback := sp.proxyURL
	sp.mu.Unlock()
	if len(pool) == 0 {
		return fallback
	}
	idx := sp.proxyIdx.Add(1) - 1
	return pool[idx%uint64(len(pool))]
}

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

// SetTLSCurves 设置客户端在 ClientHello 中声明支持的椭圆曲线（对应 tls.Config.CurvePreferences）。
// 不调用或传空参数表示使用 Go 默认曲线集合（含 X25519MLKEM768 等后量子组）。
//
// 用途：部分站点前置网关对 "supported_versions 同时含 TLS 1.2/1.3 + TLS 1.3 专属或
// 后量子组" 的 ClientHello 走兼容回退分支并直接断连（典型表现为
// `PROTOCOL_ERROR`、`server closed abruptly`、`status=0`）。此时将曲线收紧为
// 传统组（如 []tls.CurveID{tls.X25519}）即可在保留 TLS 1.2+1.3 全版本范围的前提下规避，
// 相比 SetTLS13(true) 不牺牲低版本兼容性。
//
// 示例：
//
//	sp.SetTLSCurves(tls.X25519, tls.CurveP256) // 只声明传统曲线组
//	sp.SetTLSCurves()                          // 恢复默认（含 PQ 组）
//
// 注意：仅标准模式生效；指纹模式的 ClientHello 由档位（uTLS）决定，
// 显式覆盖会破坏指纹一致性，故不参与。
func (sp *Spider) SetTLSCurves(curves ...tls.CurveID) {
	if len(curves) == 0 {
		sp.tlsCurves = nil
		return
	}
	sp.tlsCurves = append([]tls.CurveID(nil), curves...)
}

// SetTLSClient 单向 TLS：使用指定 CA 证书链校验服务器（bytes 形式）。
func (sp *Spider) SetTLSClient(serverCA []byte) {
	sp.tlsConfig = &tls.Config{
		RootCAs:      LoadCA(serverCA),
		Certificates: nil,
	}
	sp.verify = true
}

// SetTLSClientFile 单向 TLS：从文件加载 CA 证书链校验服务器。
// 文件读取失败返回错误且不修改会话 TLS 配置。
func (sp *Spider) SetTLSClientFile(serverCAFile string) error {
	data, err := os.ReadFile(serverCAFile)
	if err != nil {
		return fmt.Errorf("nspider: 读取 CA 文件失败: %w", err)
	}
	sp.SetTLSClient(data)
	return nil
}

// SetmTLSClient 双向 mTLS：客户端证书 + 服务器 CA 证书链（bytes 形式）。
// 证书/私钥解析失败返回错误且不修改会话 TLS 配置。
func (sp *Spider) SetmTLSClient(clientCert, clientKey, serverCA []byte) error {
	pair, err := tls.X509KeyPair(clientCert, clientKey)
	if err != nil {
		return fmt.Errorf("nspider: 加载客户端证书失败: %w", err)
	}
	sp.tlsConfig = &tls.Config{
		RootCAs:      LoadCA(serverCA),
		Certificates: []tls.Certificate{pair},
	}
	sp.verify = true
	return nil
}

// SetmTLSClientFile 双向 mTLS：从文件加载客户端证书/私钥与服务器 CA。
// 任一文件读取失败返回错误且不修改会话 TLS 配置。
func (sp *Spider) SetmTLSClientFile(clientCertFile, clientKeyFile, serverCAFile string) error {
	cert, err := os.ReadFile(clientCertFile)
	if err != nil {
		return fmt.Errorf("nspider: 读取客户端证书失败: %w", err)
	}
	key, err := os.ReadFile(clientKeyFile)
	if err != nil {
		return fmt.Errorf("nspider: 读取客户端私钥失败: %w", err)
	}
	ca, err := os.ReadFile(serverCAFile)
	if err != nil {
		return fmt.Errorf("nspider: 读取 CA 文件失败: %w", err)
	}
	return sp.SetmTLSClient(cert, key, ca)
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

// SetHTTP3 启用/关闭 HTTP/3 (QUIC)，与 OptHTTP3 语义对称：true→Force，false→Off（完全禁用）。
// 三态控制（含默认的 Alt-Svc 自动升级 H3Auto）请使用 SetHTTP3Mode。
// 注意：HTTP/3 走 UDP，不支持代理与本地 IP 绑定；服务器不支持时由内部栈回退。
func (sp *Spider) SetHTTP3(enable bool) {
	if enable {
		sp.http3 = true
		sp.h3Mode = H3Force
		return
	}
	sp.http3 = false
	sp.h3Mode = H3Off
}

// H3Mode HTTP/3 升级策略。
type H3Mode int

const (
	H3Off   H3Mode = iota // 完全禁用 HTTP/3（连 Alt-Svc 自动升级也不做）
	H3Auto                // 默认：仅当服务器 Alt-Svc 宣告 h3 且有效期未过时自动升级（失败自动回退）
	H3Force               // 强制走 HTTP/3（仅指纹模式生效；不支持代理与本地 IP）
)

// SetHTTP3Mode 设置 HTTP/3 升级策略（Off/Auto/Force），细粒度替代 SetHTTP3 布尔开关。
func (sp *Spider) SetHTTP3Mode(mode H3Mode) {
	sp.h3Mode = mode
	sp.http3 = mode == H3Force
}

// SetHTTP3Hook 注册 H3 构建注入钩子：指纹模式构建 Surf 客户端时，
// 在应用完 H3 设置后调用，可用于注入自定义 QUIC 参数、未来的 UDP 本地绑定等
// 上游尚未通过 nspider 透出的能力（整装升级预留口）。
// 返回修改后的 Builder；注册 nil 清除钩子。
func (sp *Spider) SetHTTP3Hook(fn func(b *surf.Builder) *surf.Builder) {
	sp.h3Hook = fn
}

// SetCloseConn 强制短连接（每次请求后关闭连接）；默认 false 使用 Keep-Alive 长连接。
func (sp *Spider) SetCloseConn(enable bool) { sp.closeConn = enable }

// FingerprintUA 返回与当前指纹档位+操作系统一致的 User-Agent（不发请求）。
// 未启用指纹时返回会话级 UserAgent。
func (sp *Spider) FingerprintUA() string {
	return fingerprintUserAgent(sp.fingerprint, sp.osKind, sp.userAgent)
}

// ————————————————————————————— 取消分组 —————————————————————————————

// CancelGroup 取消指定分组的所有并发请求（配合 OptCancelGroup 使用）。
func (sp *Spider) CancelGroup(name string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if e, ok := sp.groups[name]; ok && e != nil {
		e.cancel(fmt.Errorf("cancel group %q", name))
		delete(sp.groups, name)
	}
}

// CancelGroupAll 取消所有分组的并发请求。
func (sp *Spider) CancelGroupAll() {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for name, e := range sp.groups {
		if e != nil {
			e.cancel(fmt.Errorf("cancel group %q", name))
		}
	}
	sp.groups = nil
}

// joinGroup 加入分组：返回分组上下文并增加引用计数（组不存在时从 parent 派生创建）。
func (sp *Spider) joinGroup(name string, parent context.Context) context.Context {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if e, ok := sp.groups[name]; ok && e != nil {
		e.count++
		return e.ctx
	}
	if sp.groups == nil {
		sp.groups = map[string]*groupEntry{}
	}
	ctx, cancel := context.WithCancelCause(parent)
	sp.groups[name] = &groupEntry{ctx: ctx, cancel: cancel, count: 1}
	return ctx
}

// leaveGroup 离开分组：引用计数归零时清理组条目。
func (sp *Spider) leaveGroup(name string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if e, ok := sp.groups[name]; ok {
		e.count--
		if e.count <= 0 {
			delete(sp.groups, name)
		}
	}
}

// ————————————————————————————— 机器指纹差异化 —————————————————————————————

// EnableMachineFingerprint 启用机器指纹差异化（移植自老项目 testMachineFingerprint 方案）：
// TLS/JA3 指纹保持同档位一致，但通过应用层特征让每台机器呈现不同"浏览器"：
// Chrome 完整版本号(6种) × 屏幕分辨率(8种) × Accept-Encoding 组合(3种) × DNT(2种) × 语言(4种)。
//
// 配置持久化到 configPath（首次运行生成随机种子，之后可重现）；
// 同一台机器每次运行生成相同配置，不同机器互不相同。
// 返回本机配置，可用于日志或展示。
func (sp *Spider) EnableMachineFingerprint(configPath string) (*MachineConfig, error) {
	cfg, err := loadOrCreateMachineConfig(configPath)
	if err != nil {
		return nil, err
	}
	sp.machineFP = cfg
	// 会话级 UA 替换为差异化完整版本（非指纹模式直接生效；指纹模式下由请求头覆盖）
	sp.userAgent = replaceChromeVersion(sp.userAgent, cfg.FullVersion)
	return cfg, nil
}

// machineFPHeaders 返回机器差异化的请求头（UA/编码/DNT/视口/语言）。
func (sp *Spider) machineFPHeaders() (ua string, headers map[string]string) {
	cfg := sp.machineFP
	if cfg == nil {
		return "", nil
	}
	return cfg.UA, cfg.headers()
}

// ————————————————————————————— Cookie 配置 —————————————————————————————

// SetCookieJar 使用自定义 CookieJar（实现 http.CookieJar 接口）。
// 注意：使用自定义 Jar 后 SaveCookies/LoadCookies 持久化不可用（仅内置 Jar 支持）。
func (sp *Spider) SetCookieJar(jar http.CookieJar) { sp.cookieJar = jar }

// GetCookieJar 获取当前 CookieJar。
func (sp *Spider) GetCookieJar() http.CookieJar { return sp.cookieJar }

// ResetCookies 清空 Cookie（新建一个带公共后缀保护的空 CookieJar）。
func (sp *Spider) ResetCookies() {
	inner, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	sp.cookieJar = newRecordingJar(inner)
}

// ————————————————————————————— 会话级钩子 —————————————————————————————

// OnRequest 注册会话级请求钩子：会话内所有请求发出前调用，可修改请求头等。
// 可注册多个，按注册顺序执行。
func (sp *Spider) OnRequest(cb func(req *http.Request)) {
	if cb == nil {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onRequestHooks = append(sp.onRequestHooks, cb)
}

// OnResponse 注册会话级响应钩子：会话内每个请求收到响应头后调用（响应体未读取）。
// 可注册多个，按注册顺序执行。
func (sp *Spider) OnResponse(cb func(resp *http.Response)) {
	if cb == nil {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onResponseHooks = append(sp.onResponseHooks, cb)
}

// runOnRequestHooks 执行请求钩子。
func (sp *Spider) runOnRequestHooks(req *http.Request) {
	sp.mu.Lock()
	hooks := make([]func(*http.Request), len(sp.onRequestHooks))
	copy(hooks, sp.onRequestHooks)
	sp.mu.Unlock()
	for _, cb := range hooks {
		cb(req)
	}
}

// runOnResponseHooks 执行响应钩子。
func (sp *Spider) runOnResponseHooks(resp *http.Response) {
	sp.mu.Lock()
	hooks := make([]func(*http.Response), len(sp.onResponseHooks))
	copy(hooks, sp.onResponseHooks)
	sp.mu.Unlock()
	for _, cb := range hooks {
		cb(resp)
	}
}

// ————————————————————————————— 限速与并发控制 —————————————————————————————

// SetRateLimit 设置会话级 QPS 限速（每秒请求数）；qps<=0 取消限速。
// 每个请求发出前等待令牌，超出的请求在限速窗口内排队。
func (sp *Spider) SetRateLimit(qps float64) {
	if qps <= 0 {
		sp.limiter = nil
		return
	}
	sp.limiter = rate.NewLimiter(rate.Limit(qps), 1)
}

// SetMaxConcurrent 设置会话内最大并发请求数；n<=0 取消限制。
// 超出上限的请求排队等待（遵守 OptContext 的取消）。
func (sp *Spider) SetMaxConcurrent(n int) {
	if n <= 0 {
		sp.sem = nil
		return
	}
	sp.sem = make(chan struct{}, n)
}

// acquire 获取请求执行许可（限速令牌 + 并发槽位），返回释放函数。
func (sp *Spider) acquire(ctx context.Context) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if sp.limiter != nil {
		if err := sp.limiter.Wait(ctx); err != nil {
			return func() {}, err
		}
	}
	if sp.sem != nil {
		select {
		case sp.sem <- struct{}{}:
		case <-ctx.Done():
			return func() {}, ctx.Err()
		}
	}
	release := func() {
		if sp.sem != nil {
			<-sp.sem
		}
	}
	return release, nil
}

// Clone 克隆会话：复制代理/指纹/TLS/超时默认值等全部配置，
// 但使用全新的 CookieJar 与取消上下文，限速器/并发控制/Alt-Svc 缓存不继承（需重新积累）。
func (sp *Spider) Clone() *Spider {
	clone := New()
	// 复制全部可共享配置
	clone.userAgent = sp.userAgent
	clone.defaultHeader = make(map[string]string, len(sp.defaultHeader))
	for k, v := range sp.defaultHeader {
		clone.defaultHeader[k] = v
	}
	clone.verify = sp.verify
	if sp.tlsConfig != nil {
		clone.tlsConfig = sp.tlsConfig.Clone()
	}
	clone.tls13Only = sp.tls13Only
	clone.tlsCurves = append([]tls.CurveID(nil), sp.tlsCurves...)
	clone.proxyURL = sp.proxyURL
	clone.proxyAuto = sp.proxyAuto
	sp.mu.Lock()
	clone.proxyPool = append([]string{}, sp.proxyPool...)
	clone.onRequestHooks = append([]func(*http.Request){}, sp.onRequestHooks...)
	clone.onResponseHooks = append([]func(*http.Response){}, sp.onResponseHooks...)
	sp.mu.Unlock()
	clone.localIP = sp.localIP
	clone.fingerprint = sp.fingerprint
	clone.osKind = sp.osKind
	clone.http3 = sp.http3
	clone.h3Mode = sp.h3Mode
	clone.h3Hook = sp.h3Hook
	clone.closeConn = sp.closeConn
	clone.uaBeforeFingerp = sp.uaBeforeFingerp
	clone.debug = sp.debug
	return clone
}

// ————————————————————————————— Alt-Svc 自动升级 HTTP/3 —————————————————————————————

// altSvcEntry Alt-Svc 缓存条目（含 ma 有效期）。
type altSvcEntry struct {
	authority string
	expires   time.Time // 零值表示无有效期
}

// altSvcSet 记录服务器通过 Alt-Svc 头宣告的 h3 authority（含有效期）。
func (sp *Spider) altSvcSet(host, authority string, expires time.Time) {
	sp.altSvcMu.Lock()
	defer sp.altSvcMu.Unlock()
	if sp.altSvc == nil {
		sp.altSvc = map[string]*altSvcEntry{}
	}
	sp.altSvc[host] = &altSvcEntry{authority: authority, expires: expires}
}

// altSvcGet 查询主机是否已宣告 HTTP/3 且宣告未过期，返回 authority（未宣告/已过期返回空串）。
func (sp *Spider) altSvcGet(host string) string {
	sp.altSvcMu.Lock()
	defer sp.altSvcMu.Unlock()
	e, ok := sp.altSvc[host]
	if !ok || e == nil {
		return ""
	}
	if !e.expires.IsZero() && !e.expires.After(time.Now()) {
		delete(sp.altSvc, host) // 宣告过期，清理
		return ""
	}
	return e.authority
}

// recordAltSvcFromResponse 从响应头解析 Alt-Svc 并缓存 h3 宣告（含 ma 有效期）。
func (sp *Spider) recordAltSvcFromResponse(httpRes *http.Response) {
	if httpRes == nil || httpRes.Request == nil || httpRes.Request.URL == nil {
		return
	}
	alt := httpRes.Header.Get("Alt-Svc")
	if alt == "" {
		return
	}
	// 格式：h3=":443"; ma=86400, h3-29=":443" 或 h3="host:443"
	for _, part := range strings.Split(alt, ",") {
		part = strings.TrimSpace(part)
		authority := ""
		var expires time.Time
		for _, field := range strings.Split(part, ";") {
			field = strings.TrimSpace(field)
			if strings.HasPrefix(field, "h3=") {
				authority = strings.Trim(strings.TrimPrefix(field, "h3="), `"`)
				continue
			}
			if strings.HasPrefix(field, "ma=") {
				if ma, err := strconv.Atoi(strings.TrimPrefix(field, "ma=")); err == nil && ma > 0 {
					// 有效期上限 7 天，防止异常大值
					if ma > 7*24*3600 {
						ma = 7 * 24 * 3600
					}
					expires = time.Now().Add(time.Duration(ma) * time.Second)
				}
			}
		}
		if authority == "" || authority == "clear" {
			continue
		}
		sp.altSvcSet(httpRes.Request.URL.Host, authority, expires)
		return
	}
}
