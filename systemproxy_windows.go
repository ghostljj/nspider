//go:build windows

package nspider

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// SetSystemProxy 读取 Windows 系统代理（注册表 HKCU Internet Settings）并应用为会话代理。
//
// 支持"静态代理"配置：ProxyEnable=1 且 ProxyServer 为 "host:port" 或
// "http=host:port;https=host:port;socks=host:port" 形式（优先取 https，其次 http，最后 socks）。
// 注意：PAC 脚本（AutoConfigURL）不做解析——如需 PAC，请改用 SetProxyAuto(true) 读环境变量，
// 或手动指定代理地址。非 Windows 平台调用返回错误（见 systemproxy_other.go）。
func (sp *Spider) SetSystemProxy() error {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	enable, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil {
		return err
	}
	if enable == 0 {
		sp.SetProxy("") // 系统未开启代理 → 直连
		return nil
	}

	server, _, err := k.GetStringValue("ProxyServer")
	if err != nil {
		return err
	}
	return applySystemProxyString(sp, server)
}

// applySystemProxyString 解析 ProxyServer 值并应用。
func applySystemProxyString(sp *Spider, server string) error {
	server = strings.TrimSpace(server)
	if server == "" {
		sp.SetProxy("")
		return nil
	}
	// 单一 host:port 形式（对所有协议生效）
	if !strings.Contains(server, "=") {
		sp.SetProxy("http://" + server)
		return nil
	}
	// 按协议分开的 "http=...;https=...;socks=..." 形式
	schemeMap := map[string]string{}
	for _, kv := range strings.Split(server, ";") {
		kv = strings.TrimSpace(kv)
		if i := strings.Index(kv, "="); i > 0 {
			schemeMap[strings.ToLower(strings.TrimSpace(kv[:i]))] = strings.TrimSpace(kv[i+1:])
		}
	}
	for _, scheme := range []string{"https", "http", "socks"} {
		if addr := schemeMap[scheme]; addr != "" {
			if scheme == "socks" {
				sp.SetProxy("socks5://" + addr)
			} else {
				sp.SetProxy(scheme + "://" + addr)
			}
			return nil
		}
	}
	sp.SetProxy("http://" + server)
	return nil
}
