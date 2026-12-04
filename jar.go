package nspider

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"
)

// jarEntry Cookie 持久化条目。
type jarEntry struct {
	URL      string    `json:"url"` // Cookie 所属 URL（scheme://host）
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Path     string    `json:"path,omitempty"`
	Domain   string    `json:"domain,omitempty"`
	Expires  time.Time `json:"expires,omitempty"` // 过期时间（零值=会话 Cookie）
	Secure   bool      `json:"secure,omitempty"`
	HttpOnly bool      `json:"httponly,omitempty"`
}

// recordingJar 记录式 CookieJar：包装标准 cookiejar（负责发送语义），
// 同时记录所有进出的 Cookie，用于 SaveCookies/LoadCookies 持久化。
//
// 记录覆盖两条来源：用户 SetCookies 与服务器 Set-Cookie（http.Client 内部调用 SetCookies）。
type recordingJar struct {
	inner   http.CookieJar
	mu      sync.Mutex
	entries []jarEntry
}

// newRecordingJar 包装底层 Jar。
func newRecordingJar(inner http.CookieJar) *recordingJar {
	return &recordingJar{inner: inner}
}

// Cookies 按 URL 返回 Cookie（直接委托内层 Jar，发送语义与标准库一致）。
func (j *recordingJar) Cookies(u *url.URL) []*http.Cookie {
	return j.inner.Cookies(u)
}

// SetCookies 写入 Cookie：委托内层 Jar + 更新记录（处理 MaxAge 删除与过期清理）。
func (j *recordingJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.inner.SetCookies(u, cookies)
	j.record(u, cookies)
}

// record 更新 Cookie 记录。
func (j *recordingJar) record(u *url.URL, cookies []*http.Cookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	base := schemeHost(u)
	for _, c := range cookies {
		if c == nil || c.Name == "" {
			continue
		}
		// MaxAge<0 或已过期 → 删除记录
		expired := c.MaxAge < 0
		var exp time.Time
		if c.MaxAge > 0 {
			exp = now.Add(time.Duration(c.MaxAge) * time.Second)
			expired = false
		} else if !c.Expires.IsZero() {
			exp = c.Expires
			expired = !exp.After(now)
		}
		if expired {
			j.deleteLocked(u.Host, c.Name)
			continue
		}
		domain := c.Domain
		if domain == "" {
			domain = u.Host
		}
		path := c.Path
		if path == "" {
			path = "/"
		}
		entry := jarEntry{
			URL:      base,
			Name:     c.Name,
			Value:    c.Value,
			Path:     path,
			Domain:   domain,
			Expires:  exp,
			Secure:   c.Secure,
			HttpOnly: c.HttpOnly,
		}
		replaced := false
		for i := range j.entries {
			if j.entries[i].Name == c.Name && j.entries[i].Domain == domain && j.entries[i].Path == path {
				j.entries[i] = entry
				replaced = true
				break
			}
		}
		if !replaced {
			j.entries = append(j.entries, entry)
		}
	}
	// 顺手清理全部过期条目
	kept := j.entries[:0]
	for _, e := range j.entries {
		if !e.Expires.IsZero() && !e.Expires.After(now) {
			continue
		}
		kept = append(kept, e)
	}
	j.entries = kept
}

// deleteLocked 删除指定主机与名称的记录。
func (j *recordingJar) deleteLocked(host, name string) {
	kept := j.entries[:0]
	for _, e := range j.entries {
		if e.Name == name && (e.Domain == host || e.Domain == "."+host) {
			continue
		}
		kept = append(kept, e)
	}
	j.entries = kept
}

// schemeHost 提取 scheme://host。
func schemeHost(u *url.URL) string {
	if u == nil {
		return ""
	}
	scheme := "http"
	if u.Scheme != "" {
		scheme = u.Scheme
	}
	return scheme + "://" + u.Host
}

// SaveCookies 将会话内全部已知 Cookie 持久化到 JSON 文件（断点续爬用）。
// 仅内置 CookieJar 支持；使用 SetCookieJar 自定义 Jar 时返回错误。
func (sp *Spider) SaveCookies(file string) error {
	jar, ok := sp.cookieJar.(*recordingJar)
	if !ok {
		return errCustomJarNoPersist
	}
	jar.mu.Lock()
	entries := make([]jarEntry, len(jar.entries))
	copy(entries, jar.entries)
	jar.mu.Unlock()
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o600)
}

// LoadCookies 从文件恢复 Cookie（与 SaveCookies 配对使用）。
func (sp *Spider) LoadCookies(file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var entries []jarEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return err
	}
	now := time.Now()
	for _, e := range entries {
		if e.Name == "" || (!e.Expires.IsZero() && !e.Expires.After(now)) {
			continue // 空条目或已过期
		}
		u, err := url.Parse(e.URL)
		if err != nil || u == nil || u.Host == "" {
			continue
		}
		c := &http.Cookie{
			Name:     e.Name,
			Value:    e.Value,
			Path:     e.Path,
			Expires:  e.Expires,
			Secure:   e.Secure,
			HttpOnly: e.HttpOnly,
		}
		// host-only Cookie（记录时 Domain 取自 URL 主机）恢复时不带 Domain 属性；
		// cookiejar 会拒收带端口号的 Domain 属性
		if e.Domain != "" && e.Domain != u.Host && e.Domain != u.Hostname() {
			c.Domain = e.Domain
		}
		sp.cookieJar.SetCookies(u, []*http.Cookie{c})
	}
	return nil
}

// errCustomJarNoPersist 自定义 Jar 不支持持久化。
var errCustomJarNoPersist = &persistError{"使用 SetCookieJar 自定义 Jar 后不支持 SaveCookies/LoadCookies（仅内置 Jar 支持）"}

type persistError struct{ msg string }

func (e *persistError) Error() string { return e.msg }
