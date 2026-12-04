package nspider

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SetCookies 设置当前 URL 的 Cookie（写入 CookieJar，会自动合并）。
//
// strCookie 格式："NewKey1=NewValue1;NewKey2=NewValue2"
func (sp *Spider) SetCookies(strUrl, strCookie string) {
	if sp.cookieJar == nil {
		return
	}
	uri, err := url.Parse(strUrl)
	if err != nil || uri == nil {
		return
	}
	sp.cookieJar.SetCookies(uri, parseCookieString(strCookie))
}

// SetCookiesAll 同时为当前 URL 及其根域（scheme://host）设置 Cookie。
func (sp *Spider) SetCookiesAll(strUrl, strCookie string) {
	uri, err := url.Parse(strUrl)
	if err != nil || uri == nil {
		return
	}
	sp.SetCookies(strUrl, strCookie)
	sp.SetCookies(uri.Scheme+"://"+uri.Host, strCookie)
}

// SetCookiesToUrl 将旧 URL 的 Cookie 迁移到新 URL（常用于跨域登录态转移）。
func (sp *Spider) SetCookiesToUrl(strUrlOld, strUrlNew string) {
	sp.SetCookies(strUrlNew, sp.GetCookies(strUrlOld))
}

// cookieStringFromMap 将 Cookie map 序列化为 "k1=v1;k2=v2;" 字符串。
// 按 Cookie 名排序，保证同一组 Cookie 输出稳定可复现；
// 尾部分号保留（parseCookieString 解析空段自动跳过，可直接回填 SetCookies）。
func cookieStringFromMap(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteString("=")
		sb.WriteString(m[k])
		sb.WriteString(";")
	}
	return sb.String()
}

// GetCookies 获取当前 URL 的 Cookie 字符串，格式 "k1=v1;k2=v2;"（按名称排序）。
func (sp *Spider) GetCookies(strUrl string) string {
	return cookieStringFromMap(sp.GetCookiesMap(strUrl))
}

// GetCookiesAll 获取当前 URL 与其根域合并后的 Cookie 字符串（按名称排序）。
func (sp *Spider) GetCookiesAll(strUrl string) string {
	uri, err := url.Parse(strUrl)
	if err != nil || uri == nil {
		return sp.GetCookies(strUrl)
	}
	m := sp.GetCookiesMap(strUrl)
	for k, v := range sp.GetCookiesMap(uri.Scheme + "://" + uri.Host) {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	return cookieStringFromMap(m)
}

// GetCookiesMap 获取当前 URL 的 Cookie（map 形式）。
func (sp *Spider) GetCookiesMap(strUrl string) map[string]string {
	result := map[string]string{}
	if sp.cookieJar == nil {
		return result
	}
	uri, err := url.Parse(strUrl)
	if err != nil || uri == nil {
		return result
	}
	for _, c := range sp.cookieJar.Cookies(uri) {
		result[c.Name] = c.Value
	}
	return result
}

// parseCookieString 解析浏览器风格 Cookie 字符串为 Cookie 列表。
//
// 除 "k=v" 键值对外，还支持 RFC 6265 属性（作用域后续所有 Cookie）：
// "k1=v1; Path=/admin; Domain=.example.com; Secure; HttpOnly; SameSite=Lax; Max-Age=3600; Expires=..."
// 旧版 gspider 会把 Path/Domain 当成普通 Cookie 写入，导致脏数据；本版本已修正。
func parseCookieString(strCookie string) []*http.Cookie {
	var cookies []*http.Cookie
	cur := &http.Cookie{}
	hasName := false
	flush := func() {
		if hasName {
			cookies = append(cookies, cur)
			cur = &http.Cookie{}
			hasName = false
		}
	}
	for _, part := range strings.Split(strings.TrimSpace(strCookie), ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value := part, ""
		if j := strings.Index(part, "="); j >= 0 {
			name, value = part[:j], part[j+1:]
		}
		// RFC 6265 属性关键字：应用到当前 Cookie，不作为键值对
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "path":
			cur.Path = value
			continue
		case "domain":
			cur.Domain = value
			continue
		case "secure":
			cur.Secure = true
			continue
		case "httponly":
			cur.HttpOnly = true
			continue
		case "samesite":
			switch strings.ToLower(value) {
			case "strict":
				cur.SameSite = http.SameSiteStrictMode
			case "lax":
				cur.SameSite = http.SameSiteLaxMode
			case "none":
				cur.SameSite = http.SameSiteNoneMode
			}
			continue
		case "max-age":
			if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
				cur.MaxAge = n
			}
			continue
		case "expires":
			if t, err := http.ParseTime(strings.TrimSpace(value)); err == nil {
				cur.Expires = t
			}
			continue
		}
		flush()
		cur.Name = name
		cur.Value = value
		hasName = true
	}
	flush()
	return cookies
}

// cookieJson 将 "k=v;k2=v2" Cookie 转为可导入 Chrome EditThisCookie 插件的 JSON。
// 用于记录登录态，日后导入即可免登录（注意 Cookie 有效期）。
func cookieJson(strUrl, strCookie string) string {
	uri, _ := url.Parse(strUrl)
	host := ""
	path := "/"
	if uri != nil {
		host = uri.Host
		if uri.Path != "" {
			path = uri.Path
		}
	}
	var arr []map[string]interface{}
	for i, c := range parseCookieString(strCookie) {
		arr = append(arr, map[string]interface{}{
			"domain":         host,
			"name":           c.Name,
			"path":           path,
			"value":          c.Value,
			"expirationDate": time.Now().Add(2 * time.Hour).Unix(),
			"id":             strconv.Itoa(i + 1),
		})
	}
	data, _ := json.Marshal(arr)
	return string(data)
}

// CookieJsonToCookies 解析 EditThisCookie 导出的 JSON（反向导入）。
// 返回可直接通过 SetCookieJar 使用的 Cookie 列表按 URL 写入。
func (sp *Spider) CookieJsonToCookies(strUrl, jsonStr string) {
	var arr []map[string]interface{}
	if err := json.Unmarshal([]byte(jsonStr), &arr); err != nil {
		return
	}
	var cookies []*http.Cookie
	for _, item := range arr {
		name, _ := item["name"].(string)
		value, _ := item["value"].(string)
		if name == "" {
			continue
		}
		cookies = append(cookies, &http.Cookie{Name: name, Value: value})
	}
	if sp.cookieJar == nil {
		sp.cookieJar, _ = cookiejar.New(nil)
	}
	if uri, err := url.Parse(strUrl); err == nil && uri != nil {
		sp.cookieJar.SetCookies(uri, cookies)
	}
}
