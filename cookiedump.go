package nspider

import (
	"sort"
	"strings"
	"time"
)

// CookieEntry Cookie 快照条目（DumpCookies / CookieEntries 使用）。
//
// 与 jarEntry 的区别：对外暴露、字段更少，不参与 JSON 持久化格式约定。
type CookieEntry struct {
	Domain   string    // Cookie 归属域
	Path     string    // Cookie 路径
	Name     string    // Cookie 名
	Value    string    // Cookie 值
	Secure   bool      // 是否仅 HTTPS 发送
	HttpOnly bool      // 是否脚本不可读
	Expires  time.Time // 过期时间（零值=会话 Cookie）
}

// CookieEntries 导出会话内全部已记录 Cookie 的快照（按记录顺序）。
//
// 用途：登录/授权流程结束后，一次性把整套 Cookie 导出注入到另一个会话（GetCookiesAll 注入、
// 落盘、跨进程传递等）。cookiejar 本身无法枚举，这里依赖内置记录式 Jar 的记录，
// 因此仅内置 Jar 支持；通过 SetCookieJar 换过自定义 Jar 时返回 nil。
func (sp *Spider) CookieEntries() []CookieEntry {
	jar, ok := sp.cookieJar.(*recordingJar)
	if !ok {
		return nil
	}
	jar.mu.Lock()
	defer jar.mu.Unlock()
	now := time.Now()
	out := make([]CookieEntry, 0, len(jar.entries))
	for _, e := range jar.entries {
		if e.Name == "" {
			continue
		}
		if !e.Expires.IsZero() && !e.Expires.After(now) {
			continue // 顺手过滤已过期条目
		}
		out = append(out, CookieEntry{
			Domain:   e.Domain,
			Path:     e.Path,
			Name:     e.Name,
			Value:    e.Value,
			Secure:   e.Secure,
			HttpOnly: e.HttpOnly,
			Expires:  e.Expires,
		})
	}
	return out
}

// DumpCookies 把会话内全部已记录 Cookie 拼成 "k1=v1; k2=v2"（按记录顺序，同名以最后一次为准）。
//
// 典型用法：登录成功后 DumpCookies() 拿到整串，再注入采集侧会话：
//
//	collect.SetCookiesAll(sp.DumpCookies())
//
// 与 CookieEntries 一样，仅内置 Jar 支持；自定义 Jar 时返回空串。
func (sp *Spider) DumpCookies() string {
	entries := sp.CookieEntries()
	if len(entries) == 0 {
		return ""
	}
	// 同名去重：保留最后一次出现的值，整体仍按首次出现顺序输出
	idx := make(map[string]int, len(entries))
	order := make([]string, 0, len(entries))
	val := make(map[string]string, len(entries))
	for _, e := range entries {
		if _, seen := idx[e.Name]; !seen {
			idx[e.Name] = len(order)
			order = append(order, e.Name)
		}
		val[e.Name] = e.Value
	}
	parts := make([]string, 0, len(order))
	for _, name := range order {
		parts = append(parts, name+"="+val[name])
	}
	return strings.Join(parts, "; ")
}

// CookiesMap 导出 name → value 的 Cookie 映射（同名以最后一次为准）。
//
// 与 DumpCookies 相比更适合需要按名取值的场景（如判定登录态是否下发了 Auth）。
func (sp *Spider) CookiesMap() map[string]string {
	entries := sp.CookieEntries()
	if len(entries) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(entries))
	for _, e := range entries {
		out[e.Name] = e.Value
	}
	return out
}

// CookieNames 导出会话内全部 Cookie 名（去重、升序）。
func (sp *Spider) CookieNames() []string {
	m := sp.CookiesMap()
	out := make([]string, 0, len(m))
	for name := range m {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// CookieCount Cookie 名去重后的数量。
func (sp *Spider) CookieCount() int { return len(sp.CookiesMap()) }
