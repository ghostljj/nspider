package nspider

import (
	"crypto/tls"
	"net/http"
	"os"
	"strings"

	"github.com/enetx/g"
	"github.com/enetx/surf"
)

// OSKind 操作系统指纹枚举。
type OSKind int

const (
	OSDefault       OSKind = iota // 默认（桌面 Windows）
	OSWindows                     // Windows
	OSMacOS                       // macOS
	OSLinux                       // Linux
	OSAndroid                     // Android
	OSIOS                         // iOS
	OSRandomDesktop               // 随机桌面系统（Windows/macOS/Linux）
	OSRandomMobile                // 随机移动系统（Android/iOS）
)

// BrowserProfile 浏览器+版本指纹档位枚举。
// BrowserDisabled 表示关闭指纹模拟；未知档位自动回退到对应家族稳定版。
type BrowserProfile int

const (
	BrowserDisabled BrowserProfile = iota // 关闭指纹模拟
	BrowserDefault                        // 默认稳定档

	// Chrome 家族（surf v1.0.256+ 仅保留最新模板 Chrome 158，历史版本已移除）
	BrowserChromeStable // Chrome 最新稳定档（158）
	BrowserChrome158    // Chrome 158（桌面/Android 共用模板）

	// Edge 家族
	BrowserEdgeStable // Edge 最新稳定档
	BrowserEdge85
	BrowserEdge106

	// Firefox 家族
	BrowserFirefoxStable // Firefox 最新稳定档（160）
	BrowserFirefox55
	BrowserFirefox56
	BrowserFirefox63
	BrowserFirefox65
	BrowserFirefox99
	BrowserFirefox102
	BrowserFirefox105
	BrowserFirefox120
	BrowserFirefox148 // Firefox 148（原生模板）
	BrowserFirefox160 // Firefox 160（最新）

	// Tor（按 Firefox 家族处理）
	BrowserTor
	BrowserTorPrivate

	// Safari / iOS 家族
	BrowserSafari     // Safari 自动档
	BrowserSafari26_3 // Safari 26.3
	BrowserIOS
	BrowserIOS11
	BrowserIOS12
	BrowserIOS13
	BrowserIOS14

	// Android OkHttp 指纹
	BrowserAndroid

	// 随机指纹
	BrowserRandomized
	BrowserRandomizedALPN
	BrowserRandomizedNoALPN
)

// isFirefoxProfile 判断档位是否属于 Firefox/Tor 家族。
func isFirefoxProfile(p BrowserProfile) bool {
	switch p {
	case BrowserFirefoxStable, BrowserFirefox55, BrowserFirefox56, BrowserFirefox63, BrowserFirefox65,
		BrowserFirefox99, BrowserFirefox102, BrowserFirefox105, BrowserFirefox120,
		BrowserFirefox148, BrowserFirefox160,
		BrowserTor, BrowserTorPrivate:
		return true
	}
	return false
}

// fingerprintUserAgent 返回与指纹档位+系统一致的 UA；未启用指纹时回退 fallback。
func fingerprintUserAgent(profile BrowserProfile, osKind OSKind, fallback string) string {
	if profile == BrowserDisabled {
		return fallback
	}
	// 归一化系统：随机档位映射为具体代表值
	switch osKind {
	case OSDefault, OSRandomDesktop:
		osKind = OSWindows
	case OSRandomMobile:
		osKind = OSAndroid
	}
	if profile == BrowserTor || profile == BrowserTorPrivate {
		return uaTor(osKind)
	}
	if isFirefoxProfile(profile) {
		return uaFirefox(osKind)
	}
	return uaChrome(osKind)
}

// buildSurfClient 组装指纹模式（Surf）客户端：JA3/JA4、HTTP/2 指纹、UA、头顺序由档位生成。
// 返回标准 *http.Client 与错误。
func buildSurfClient(sp *Spider, ro *requestOptions) (*http.Client, error) {
	imp := surf.NewClient().Builder().Impersonate()

	// 操作系统档位
	switch sp.osKind {
	case OSWindows, OSDefault:
		imp = imp.Windows()
	case OSMacOS:
		imp = imp.MacOS()
	case OSLinux:
		imp = imp.Linux()
	case OSAndroid:
		imp = imp.Android()
	case OSIOS:
		imp = imp.IOS()
	case OSRandomDesktop, OSRandomMobile:
		imp = imp.RandomOS()
	default:
		imp = imp.Windows()
	}

	// 浏览器家族档位
	var b *surf.Builder
	if isFirefoxProfile(sp.fingerprint) {
		b = imp.Firefox()
	} else {
		b = imp.Chrome()
	}

	// TLS 指纹（JA3/JA4）版本档位
	ja := b.JA()
	switch sp.fingerprint {
	case BrowserChromeStable, BrowserChrome158, BrowserDefault:
		b = ja.Chrome() // Chrome 158
	case BrowserEdgeStable:
		b = ja.Edge()
	case BrowserEdge85:
		b = ja.Edge85()
	case BrowserEdge106:
		b = ja.Edge106()
	case BrowserFirefoxStable, BrowserFirefox160:
		b = ja.Firefox() // Firefox 160
	case BrowserFirefox55:
		b = ja.Firefox55()
	case BrowserFirefox56:
		b = ja.Firefox56()
	case BrowserFirefox63:
		b = ja.Firefox63()
	case BrowserFirefox65:
		b = ja.Firefox65()
	case BrowserFirefox99:
		b = ja.Firefox99()
	case BrowserFirefox102:
		b = ja.Firefox102()
	case BrowserFirefox105:
		b = ja.Firefox105()
	case BrowserFirefox120:
		b = ja.Firefox120()
	case BrowserFirefox148:
		b = ja.Firefox148()
	case BrowserTor, BrowserTorPrivate:
		b = ja.Firefox()
	case BrowserSafari:
		b = ja.Safari()
	case BrowserSafari26_3:
		b = ja.Safari26_3()
	case BrowserIOS:
		b = ja.IOS()
	case BrowserIOS11:
		b = ja.IOS11()
	case BrowserIOS12:
		b = ja.IOS12()
	case BrowserIOS13:
		b = ja.IOS13()
	case BrowserIOS14:
		b = ja.IOS14()
	case BrowserAndroid:
		b = ja.Android()
	case BrowserRandomized:
		b = ja.Randomized()
	case BrowserRandomizedALPN:
		b = ja.RandomizedALPN()
	case BrowserRandomizedNoALPN:
		b = ja.RandomizedNoALPN()
	}

	// 代理映射：代理池轮换优先，其次默认代理（HTTP/SOCKS5 URL 均支持），最后环境变量
	if proxyURL := sp.nextProxy(); proxyURL != "" {
		b = b.Proxy(g.String(strings.TrimSpace(proxyURL)))
	} else if sp.proxyAuto {
		if env := envProxy(); env != "" {
			b = b.Proxy(g.String(env))
		}
	}

	// 本地 IP 绑定（非 HTTP/3 场景生效）
	if sp.localIP != "" {
		b = b.InterfaceAddr(g.String(strings.TrimSpace(sp.localIP)))
	}

	// HTTP/3 (QUIC) 指纹
	if ro.http3 {
		b = b.ForceHTTP3()
	}
	// H3 注入钩子（整装升级预留口：自定义 QUIC 参数 / 未来 UDP 本地绑定等）
	if sp.h3Hook != nil {
		b = sp.h3Hook(b)
	}

	// DNS over TLS（防 DNS 污染/劫持，仅指纹模式生效）
	if ro.dnsOverTLS != "" {
		dot := b.DNSOverTLS()
		switch ro.dnsOverTLS {
		case "google":
			b = dot.Google()
		case "cloudflare":
			b = dot.Cloudflare()
		case "adguard":
			b = dot.AdGuard()
		case "alidns", "ali":
			b = dot.Ali()
		case "quad9":
			b = dot.Quad9()
		default:
			debugf(sp, "未知的 DNSOverTLS 预设: %s（可选 google/cloudflare/adguard/alidns/quad9）", ro.dnsOverTLS)
		}
	}

	result := b.Build()
	if result.IsErr() {
		return nil, result.Err()
	}
	client := result.Unwrap().Std()

	// 将 TLS/mTLS 证书配置与超时应用到标准传输层（仅 *http.Transport 下生效）
	if tr, ok := client.Transport.(*http.Transport); ok {
		if sp.tlsConfig != nil {
			cfg := sp.tlsConfig.Clone()
			cfg.InsecureSkipVerify = !sp.verify
			tr.TLSClientConfig = cfg
		} else if !sp.verify {
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		}
		if sp.tls13Only && tr.TLSClientConfig != nil {
			tr.TLSClientConfig.MinVersion = tls.VersionTLS13
		}
		if ro.closeConn {
			tr.DisableKeepAlives = true
		}
		tr.TLSHandshakeTimeout = ro.tlsHandshakeTimeout
		tr.ResponseHeaderTimeout = ro.responseHeaderTimeout
		tr.IdleConnTimeout = ro.idleConnTimeout
	}
	client.Jar = sp.cookieJar
	if ro.overallTimeout > 0 {
		client.Timeout = ro.overallTimeout
	}
	if ro.redirectCount > 0 {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= ro.redirectCount {
				return http.ErrUseLastResponse
			}
			return nil
		}
	} else {
		// 0 或负数：禁用自动跟随，3xx 原样返回（与标准模式 buildClient 语义一致）
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return client, nil
}

// envProxy 读取环境变量中的代理地址。
func envProxy() string {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

// uaChrome Chrome 家族 UA 表（与 surf 档位版本一致：Chrome 158）。
func uaChrome(osKind OSKind) string {
	switch osKind {
	case OSMacOS:
		return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"
	case OSLinux:
		return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"
	case OSAndroid:
		return "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Mobile Safari/537.36"
	case OSIOS:
		return "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/158.0.7651.80 Mobile/15E148 Safari/604.1"
	default: // Windows
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"
	}
}

// uaFirefox Firefox 家族 UA 表（与 surf 档位版本一致：Firefox 160）。
func uaFirefox(osKind OSKind) string {
	switch osKind {
	case OSMacOS:
		return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:160.0) Gecko/20100101 Firefox/160.0"
	case OSLinux:
		return "Mozilla/5.0 (X11; Linux x86_64; rv:160.0) Gecko/20100101 Firefox/160.0"
	case OSAndroid:
		return "Mozilla/5.0 (Android 16; Mobile; rv:160.0) Gecko/160.0 Firefox/160.0"
	case OSIOS:
		return "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/161.0 Mobile/15E148 Safari/605.1.15"
	default: // Windows
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:160.0) Gecko/20100101 Firefox/160.0"
	}
}

// uaTor Tor Browser UA 表（版本固定 128）。
func uaTor(osKind OSKind) string {
	switch osKind {
	case OSMacOS:
		return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:128.0) Gecko/20100101 Firefox/128.0"
	case OSLinux:
		return "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"
	case OSAndroid:
		return "Mozilla/5.0 (Android 10; Mobile; rv:128.0) Gecko/134.0 Firefox/128.0"
	case OSIOS:
		return "Mozilla/5.0 (iPhone; CPU iPhone OS 18_6_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/128.3 Mobile/15E148 Safari/605.1.15"
	default: // Windows
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:128.0) Gecko/20100101 Firefox/128.0"
	}
}
