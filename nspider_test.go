package nspider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newTestServer 启动一个本地测试服务器。
func newTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

// TestGet 基本 GET 请求。
func TestGet(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("缺少 User-Agent")
		}
		if r.Header.Get("Referer") != "http://referer.example.com" {
			t.Errorf("Referer 错误: %s", r.Header.Get("Referer"))
		}
		_, _ = w.Write([]byte("hello nspider"))
	})

	sp := New()
	res := sp.Get(srv.URL, OptReferer("http://referer.example.com"))
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	if res.GetStatusCode() != 200 {
		t.Fatalf("状态码错误: %d", res.GetStatusCode())
	}
	if res.GetContent() != "hello nspider" {
		t.Fatalf("内容错误: %s", res.GetContent())
	}
}

// TestJsonHelpersPreserveHeaders 确保 GetJson 补 Accept 时不会覆盖调用方自定义头，
// 且 JSON 方法设置 Content-Type/Accept 时大小写不敏感。
func TestJsonHelpersPreserveHeaders(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Sign") != "s" {
			t.Errorf("X-Sign 被覆盖: %q", r.Header.Get("X-Sign"))
		}
		if r.Header.Get("V-HUCode") != "h" {
			t.Errorf("V-HUCode 被覆盖: %q", r.Header.Get("V-HUCode"))
		}
		if r.Header.Get("Accept") != "application/json, text/plain, */*" {
			t.Errorf("Accept 错误: %q", r.Header.Get("Accept"))
		}
		_, _ = w.Write([]byte("ok"))
	})

	sp := New()
	res := sp.GetJson(srv.URL, OptHeader(map[string]string{
		"X-Sign":   "s",
		"V-HUCode": "h",
	}))
	if res.GetErr() != nil {
		t.Fatalf("GetJson 出错: %v", res.GetErr())
	}

	// GetJson 的 Accept 只是默认值，调用方显式设置（含小写键）应保留。
	srv2 := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "custom/accept" {
			t.Errorf("调用方显式 Accept 被覆盖: %q", r.Header.Get("Accept"))
		}
		_, _ = w.Write([]byte("ok"))
	})
	res2 := sp.GetJson(srv2.URL, OptHeader(map[string]string{"accept": "custom/accept"}))
	if res2.GetErr() != nil {
		t.Fatalf("GetJson 出错: %v", res2.GetErr())
	}

	// PostJson 会强制 JSON 头；大小写不同的同名头应被确定性地替换，而不是随机生效。
	srv3 := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Accept"), "application/json") {
			t.Errorf("Accept 错误: %q", r.Header.Get("Accept"))
		}
		if vals := r.Header.Values("Accept"); len(vals) != 1 {
			t.Errorf("Accept 出现多个值: %v", vals)
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("Content-Type 错误: %q", r.Header.Get("Content-Type"))
		}
		if vals := r.Header.Values("Content-Type"); len(vals) != 1 {
			t.Errorf("Content-Type 出现多个值: %v", vals)
		}
		_, _ = w.Write([]byte("ok"))
	})
	res3 := sp.PostJson(srv3.URL, `{"id":1}`, OptHeader(map[string]string{
		"accept":       "custom/accept",
		"content-type": "text/plain",
	}))
	if res3.GetErr() != nil {
		t.Fatalf("PostJson 出错: %v", res3.GetErr())
	}
}

// TestPostForm 表单 POST。
func TestPostForm(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("方法错误: %s", r.Method)
		}
		ct := r.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
			t.Errorf("Content-Type 错误: %s", ct)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("解析表单失败: %v", err)
		}
		if r.FormValue("name") != "hello" {
			t.Errorf("表单内容错误: name=%s", r.FormValue("name"))
		}
		_, _ = w.Write([]byte("ok:" + r.FormValue("name")))
	})

	sp := New()
	res := sp.PostForm(srv.URL, map[string]string{"name": "hello"})
	if res.GetErr() != nil {
		t.Fatalf("PostForm 出错: %v", res.GetErr())
	}
	if !strings.Contains(res.GetContent(), "ok:hello") {
		t.Fatalf("响应内容错误: %s", res.GetContent())
	}
}

// TestPostJson JSON POST。
func TestPostJson(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("Content-Type 错误: %s", r.Header.Get("Content-Type"))
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"id":1`) {
			t.Errorf("JSON 内容错误: %s", string(body))
		}
		_, _ = w.Write([]byte(`{"code":0}`))
	})

	sp := New()
	res := sp.PostJson(srv.URL, `{"id":1,"name":"test"}`)
	if res.GetErr() != nil {
		t.Fatalf("PostJson 出错: %v", res.GetErr())
	}
	if res.GetContent() != `{"code":0}` {
		t.Fatalf("响应内容错误: %s", res.GetContent())
	}
}

// TestCookies Cookie 获取与设置。
func TestCookies(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie("token")
		if err != nil || ck.Value != "abc123" {
			t.Errorf("服务器收到的 Cookie 错误: %v", err)
		}
		// 下发新 Cookie
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "xyz"})
		_, _ = w.Write([]byte("ok"))
	})

	sp := New()
	// 手动设置 Cookie
	sp.SetCookies(srv.URL, "token=abc123")
	if got := sp.GetCookies(srv.URL); !strings.Contains(got, "token=abc123") {
		t.Fatalf("GetCookies 错误: %s", got)
	}

	res := sp.Get(srv.URL)
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	// 响应 Set-Cookie 应进入 CookieJar
	if got := sp.GetCookies(srv.URL); !strings.Contains(got, "session=xyz") {
		t.Fatalf("响应 Cookie 未入库: %s", got)
	}
	// 清空
	sp.ResetCookies()
	if got := sp.GetCookies(srv.URL); got != "" {
		t.Fatalf("ResetCookies 失败: %s", got)
	}
}

// TestOptCookie 请求级 Cookie。
func TestOptCookie(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie("k")
		if err != nil || ck.Value != "v1" {
			t.Errorf("Cookie 错误: %v", err)
		}
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	res := sp.Get(srv.URL, OptCookie("k=v1"))
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
}

// TestRedirectCount 重定向次数限制。
func TestRedirectCount(t *testing.T) {
	depth := 0
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		depth++
		if r.URL.Query().Get("n") == "" {
			http.Redirect(w, r, "/r?n=1", http.StatusFound)
			return
		}
		http.Redirect(w, r, "/r?n="+r.URL.Query().Get("n")+"x", http.StatusFound)
	})
	sp := New()
	res := sp.Get(srv.URL+"/", OptRedirectCount(3))
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	if depth < 3 || depth > 5 {
		t.Logf("重定向深度: %d（应为 4 左右）", depth)
	}
	if res.GetResUrl() == srv.URL+"/" {
		t.Error("应发生过重定向")
	}
}

// TestTimeout 整体超时。
func TestTimeout(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		_, _ = w.Write([]byte("late"))
	})
	sp := New()
	start := time.Now()
	res := sp.Get(srv.URL, OptTimeout(500*time.Millisecond))
	if res.GetErr() == nil {
		t.Fatal("应发生超时错误")
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("超时未生效，耗时: %s", elapsed)
	}
}

// TestDownloadProgress 下载文件 + 进度回调。
func TestDownloadProgress(t *testing.T) {
	payload := strings.Repeat("A", 200*1024) // 200KB
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
		_, _ = w.Write([]byte(payload))
	})

	sp := New()
	var progressCalls atomic.Int32
	savePath := filepath.Join(t.TempDir(), "dl", "file.bin")
	dr := sp.DownloadFile(srv.URL, savePath, OptOnDownloadProgress(func(done, total int64) {
		progressCalls.Add(1)
	}))
	if dr.Err != nil {
		t.Fatalf("DownloadFile 出错: %v", dr.Err)
	}
	if dr.StatusCode != 200 {
		t.Fatalf("状态码错误: %d", dr.StatusCode)
	}
	if dr.Total != int64(len(payload)) {
		t.Fatalf("Total 错误: %d", dr.Total)
	}
	if dr.Saved != int64(len(payload)) {
		t.Fatalf("Saved 错误: %d", dr.Saved)
	}
	if progressCalls.Load() < 2 {
		t.Fatalf("进度回调次数过少: %d", progressCalls.Load())
	}
	fi, err := os.Stat(savePath)
	if err != nil || fi.Size() != int64(len(payload)) {
		t.Fatalf("落盘文件大小错误: %v", err)
	}
}

// TestDownloadResume 断点续传。
func TestDownloadResume(t *testing.T) {
	full := "0123456789abcdef" // 16 字节
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if strings.HasPrefix(rng, "bytes=8-") {
			w.Header().Set("Content-Range", "bytes 8-15/"+fmt.Sprint(len(full)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte(full[8:]))
			return
		}
		_, _ = w.Write([]byte(full))
	})

	tmp := t.TempDir()
	savePath := filepath.Join(tmp, "part.bin")
	// 模拟已下载前 8 字节
	if err := os.WriteFile(savePath, []byte(full[:8]), 0o644); err != nil {
		t.Fatal(err)
	}

	sp := New()
	dr := sp.DownloadFile(srv.URL, savePath, OptResume(true))
	if dr.Err != nil {
		t.Fatalf("DownloadFile 出错: %v", dr.Err)
	}
	if !dr.Resumed {
		t.Error("未发生续传")
	}
	data, _ := os.ReadFile(savePath)
	if string(data) != full {
		t.Fatalf("续传结果错误: %q", string(data))
	}
}

// TestUploadProgress multipart 上传 + 进度回调。
func TestUploadProgress(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			t.Errorf("Content-Type 错误: %s", r.Header.Get("Content-Type"))
		}
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			t.Errorf("解析 multipart 失败: %v", err)
			return
		}
		if r.FormValue("note") != "hello" {
			t.Errorf("附加字段错误: %s", r.FormValue("note"))
		}
		file, header, err := r.FormFile("upload")
		if err != nil {
			t.Errorf("获取上传文件失败: %v", err)
			return
		}
		defer file.Close()
		if header.Filename != "data.bin" {
			t.Errorf("文件名错误: %s", header.Filename)
		}
		n, _ := io.Copy(io.Discard, file)
		if n != 64*1024 {
			t.Errorf("上传文件大小错误: %d", n)
		}
		_, _ = w.Write([]byte("uploaded"))
	})

	tmp := t.TempDir()
	filePath := filepath.Join(tmp, "data.bin")
	if err := os.WriteFile(filePath, make([]byte, 64*1024), 0o644); err != nil {
		t.Fatal(err)
	}

	sp := New()
	var progressCalls atomic.Int32
	res := sp.UploadFile(srv.URL, "upload", filePath, map[string]string{"note": "hello"},
		OptOnUploadProgress(func(done, total int64) {
			progressCalls.Add(1)
		}))
	if res.GetErr() != nil {
		t.Fatalf("UploadFile 出错: %v", res.GetErr())
	}
	if res.GetContent() != "uploaded" {
		t.Fatalf("响应内容错误: %s", res.GetContent())
	}
	if progressCalls.Load() < 2 {
		t.Fatalf("上传进度回调次数过少: %d", progressCalls.Load())
	}
}

// TestRetry 失败重试（先 500 两次后成功）。
func TestRetry(t *testing.T) {
	var calls atomic.Int32
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	res := sp.Get(srv.URL, OptRetry(3, 10*time.Millisecond))
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	if res.GetContent() != "ok" {
		t.Fatalf("重试后内容错误: %s", res.GetContent())
	}
	if calls.Load() != 3 {
		t.Fatalf("重试次数错误: %d", calls.Load())
	}
}

// TestOnResponse 响应头回调。
func TestOnResponse(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Mark", "yes")
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	var marked atomic.Bool
	res := sp.Get(srv.URL, OptOnResponse(func(resp *http.Response) {
		if resp.Header.Get("X-Mark") == "yes" {
			marked.Store(true)
		}
	}))
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	if !marked.Load() {
		t.Error("OnResponse 回调未触发")
	}
}

// TestEncoding GBK 内容自动转码。
func TestEncoding(t *testing.T) {
	// "中文" 的 GBK 编码字节
	gbk := []byte{0xd6, 0xd0, 0xce, 0xc4}
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=gbk")
		_, _ = w.Write(gbk)
	})
	sp := New()
	res := sp.Get(srv.URL)
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	if res.GetContent() != "中文" {
		t.Fatalf("GBK 转码错误: %q", res.GetContent())
	}
}

// TestFingerprintUA 指纹 UA。
func TestFingerprintUA(t *testing.T) {
	sp := New()
	if !strings.Contains(sp.FingerprintUA(), "Chrome/158") {
		t.Fatalf("默认 UA 错误: %s", sp.FingerprintUA())
	}
	sp.SetFingerprint(BrowserFirefoxStable)
	sp.SetOS(OSWindows)
	if !strings.Contains(sp.FingerprintUA(), "Firefox/") {
		t.Fatalf("Firefox UA 错误: %s", sp.FingerprintUA())
	}
	sp.SetFingerprint(BrowserDisabled)
	if !strings.Contains(sp.FingerprintUA(), "Chrome/158") {
		t.Fatalf("关闭指纹后 UA 错误: %s", sp.FingerprintUA())
	}
}

// TestCancelAll 会话级取消。
func TestCancelAll(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
	})
	sp := New()
	go func() {
		time.Sleep(200 * time.Millisecond)
		sp.CancelAll()
	}()
	res := sp.Get(srv.URL)
	if res.GetErr() == nil {
		t.Fatal("应被会话级取消")
	}
}

// TestCookieDomainSeparation Cookie 按域名隔离（RFC 6265）。
func TestCookieDomainSeparation(t *testing.T) {
	sp := New()

	// A 站设置 Cookie
	sp.SetCookies("http://a.example.com/", "token=aaa")

	// B 站不应看到 A 站 Cookie
	if got := sp.GetCookies("http://b.example.com/"); got != "" {
		t.Errorf("域名隔离失败，B 站读到了 A 站 Cookie: %s", got)
	}

	// host-only Cookie：example.com 设置后，其子域 www.example.com 不应读到
	sp.SetCookies("http://example.com/", "sid=hostonly")
	if got := sp.GetCookies("http://www.example.com/"); strings.Contains(got, "sid=hostonly") {
		t.Errorf("host-only Cookie 泄漏到子域: %s", got)
	}
	if got := sp.GetCookies("http://example.com/"); !strings.Contains(got, "sid=hostonly") {
		t.Errorf("本域 Cookie 丢失: %s", got)
	}

	// ClearSite: 路径隔离（需显式指定 Path，无 Path 时默认路径为 /）
	sp.ResetCookies()
	sp.SetCookies("http://example.com/admin", "role=admin; Path=/admin")
	if got := sp.GetCookies("http://example.com/other"); strings.Contains(got, "role=admin") {
		t.Errorf("路径隔离失败: %s", got)
	}
	if got := sp.GetCookies("http://example.com/admin"); !strings.Contains(got, "role=admin") {
		t.Errorf("本路径 Cookie 丢失: %s", got)
	}
}

// TestContextOpt 请求级上下文取消。
func TestContextOpt(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
	})
	sp := New()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	res := sp.Get(srv.URL, OptContext(ctx))
	if res.GetErr() == nil {
		t.Fatal("应被上下文取消")
	}
}
