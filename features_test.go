package nspider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// mustParseURL 测试辅助：解析 URL（失败 panic）。
func mustParseURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}

// TestMaxResponseSize 响应体大小上限。
func TestMaxResponseSize(t *testing.T) {
	payload := strings.Repeat("A", 10*1024)
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	})
	sp := New()
	res := sp.Get(srv.URL, OptMaxResponseSize(1024))
	if res.GetErr() == nil || !strings.Contains(res.GetErr().Error(), "OptMaxResponseSize") {
		t.Fatalf("应触发大小上限错误: %v", res.GetErr())
	}
	// 不超限正常
	res2 := sp.Get(srv.URL, OptMaxResponseSize(64*1024))
	if res2.GetErr() != nil {
		t.Fatalf("正常请求出错: %v", res2.GetErr())
	}
	if res2.GetContent() != payload {
		t.Fatal("内容不完整")
	}
}

// TestConnectionPoolOptions 连接池参数透传。
func TestConnectionPoolOptions(t *testing.T) {
	ro := newRequestOptions(New(),
		OptMaxIdleConns(100),
		OptMaxIdleConnsPerHost(50),
		OptMaxConnsPerHost(10),
	)
	ts := buildTransport(New(), ro)
	if ts.MaxIdleConns != 100 || ts.MaxIdleConnsPerHost != 50 || ts.MaxConnsPerHost != 10 {
		t.Fatalf("连接池参数未生效: %d/%d/%d", ts.MaxIdleConns, ts.MaxIdleConnsPerHost, ts.MaxConnsPerHost)
	}
	// 实际请求验证可用
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	res := New().Get(srv.URL, OptMaxIdleConnsPerHost(8))
	if res.GetErr() != nil {
		t.Fatalf("请求出错: %v", res.GetErr())
	}
}

// TestSessionHooks 会话级 OnRequest/OnResponse 钩子。
func TestSessionHooks(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Hook") != "injected" {
			t.Errorf("OnRequest 钩子未生效: %s", r.Header.Get("X-Hook"))
		}
		w.Header().Set("X-Mark", "yes")
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	var responseSeen atomic.Bool
	sp.OnRequest(func(req *http.Request) { req.Header.Set("X-Hook", "injected") })
	sp.OnResponse(func(resp *http.Response) {
		if resp.Header.Get("X-Mark") == "yes" {
			responseSeen.Store(true)
		}
	})
	res := sp.Get(srv.URL)
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	if !responseSeen.Load() {
		t.Error("OnResponse 钩子未生效")
	}
}

// TestStreamBody 流式响应体。
func TestStreamBody(t *testing.T) {
	payload := strings.Repeat("x", 100*1024)
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	})
	sp := New()
	res := sp.Get(srv.URL, OptStreamBody(true), OptCacheFullResponse(false))
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	if res.GetBytes() != nil && len(res.GetBytes()) > 0 {
		t.Error("流式模式不应缓存响应体")
	}
	br := res.BodyReader()
	if br == nil {
		t.Fatal("BodyReader 应可用")
	}
	var got strings.Builder
	buf := make([]byte, 8192)
	for {
		n, err := br.Read(buf)
		got.Write(buf[:n])
		if err != nil {
			break
		}
	}
	_ = res.Close()
	if got.Len() != len(payload) {
		t.Fatalf("流式读取长度错误: %d", got.Len())
	}
	// Close 后 BodyReader 不再可用
	if res.BodyReader() != nil {
		t.Error("Close 后 BodyReader 应返回 nil")
	}
}

// TestRetryAfter 服务器 Retry-After 被尊重。
func TestRetryAfter(t *testing.T) {
	var calls atomic.Int32
	start := time.Now()
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	res := sp.Get(srv.URL, OptRetry(2, 10*time.Millisecond))
	if res.GetErr() != nil || res.GetContent() != "ok" {
		t.Fatalf("请求失败: %v", res.GetErr())
	}
	// 第一次 503 + Retry-After: 1 → 第二次尝试应在约 1 秒后
	elapsed := time.Since(start)
	if elapsed < 900*time.Millisecond {
		t.Fatalf("Retry-After 未生效，耗时仅 %s", elapsed)
	}
}

// TestRetryAfterZero Retry-After: 0 → 立即重试。
func TestRetryAfterZero(t *testing.T) {
	var calls atomic.Int32
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	start := time.Now()
	res := sp.Get(srv.URL, OptRetry(2, 100*time.Millisecond))
	if res.GetErr() != nil {
		t.Fatalf("请求失败: %v", res.GetErr())
	}
	if time.Since(start) > 150*time.Millisecond {
		t.Fatalf("Retry-After:0 应立即重试（backoff 100ms 内），耗时 %s", time.Since(start))
	}
}

// TestProxyPool 代理池轮换。
func TestProxyPool(t *testing.T) {
	sp := New()
	sp.SetProxyPool([]string{"http://10.0.0.1:8080", "http://10.0.0.2:8080", "socks5://10.0.0.3:1080"})
	seen := map[string]int{}
	for i := 0; i < 6; i++ {
		seen[sp.nextProxy()]++
	}
	if len(seen) != 3 {
		t.Fatalf("轮换应覆盖全部 3 个代理: %v", seen)
	}
	for addr, count := range seen {
		if count != 2 {
			t.Fatalf("round-robin 分布不均: %s=%d", addr, count)
		}
	}
	// 清空池后回退默认代理
	sp.SetProxyPool(nil)
	sp.SetProxy("http://10.9.9.9:8080")
	if sp.nextProxy() != "http://10.9.9.9:8080" {
		t.Fatal("清空代理池后应回退默认代理")
	}
}

// TestSaveLoadCookies Cookie 持久化。
func TestSaveLoadCookies(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc123", Path: "/"})
		_, _ = w.Write([]byte("ok"))
	})
	file := filepath.Join(t.TempDir(), "cookies.json")

	sp := New()
	sp.Get(srv.URL) // 响应 Set-Cookie 入库
	if !strings.Contains(sp.GetCookies(srv.URL), "session=abc123") {
		t.Fatalf("Cookie 未入库: %s", sp.GetCookies(srv.URL))
	}
	if err := sp.SaveCookies(file); err != nil {
		t.Fatalf("SaveCookies 出错: %v", err)
	}
	// 校验文件内容结构
	data, _ := os.ReadFile(file)
	var entries []jarEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("持久化文件不是合法 JSON: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("持久化文件为空")
	}

	// 新会话恢复
	sp2 := New()
	if err := sp2.LoadCookies(file); err != nil {
		t.Fatalf("LoadCookies 出错: %v", err)
	}
	if !strings.Contains(sp2.GetCookies(srv.URL), "session=abc123") {
		t.Fatalf("Cookie 未恢复: %s", sp2.GetCookies(srv.URL))
	}
	// 恢复后的 Cookie 应随请求发送
	srv2 := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie("session")
		if err != nil || ck.Value != "abc123" {
			t.Errorf("恢复的 Cookie 未发送: %v", err)
		}
		_, _ = w.Write([]byte("ok"))
	})
	if res := sp2.Get(srv2.URL); res.GetErr() != nil {
		t.Fatalf("请求出错: %v", res.GetErr())
	}
}

// TestRateLimit 会话级 QPS 限速。
func TestRateLimit(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	sp := New()
	sp.SetRateLimit(10) // 10 QPS → 每请求间隔 100ms
	start := time.Now()
	for i := 0; i < 3; i++ {
		if res := sp.Get(srv.URL); res.GetErr() != nil {
			t.Fatalf("请求出错: %v", res.GetErr())
		}
	}
	elapsed := time.Since(start)
	// 3 个请求 = 3 个令牌间隔 → 至少约 200ms
	if elapsed < 150*time.Millisecond {
		t.Fatalf("限速未生效，3 个请求仅耗时 %s", elapsed)
	}
	// 取消限速后应立即
	sp.SetRateLimit(0)
	start = time.Now()
	for i := 0; i < 3; i++ {
		_ = sp.Get(srv.URL)
	}
	if time.Since(start) > 50*time.Millisecond {
		t.Fatalf("取消限速后仍被限速: %s", time.Since(start))
	}
}

// TestMaxConcurrent 并发上限。
func TestMaxConcurrent(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	sp.SetMaxConcurrent(2)
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = sp.Get(srv.URL)
		}()
	}
	wg.Wait()
	// 4 个请求、并发 2 → 至少两批 ≈ 200ms
	if elapsed := time.Since(start); elapsed < 180*time.Millisecond {
		t.Fatalf("并发上限未生效，耗时仅 %s", elapsed)
	}
}

// TestClone 会话克隆。
func TestClone(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Base") != "v" {
			t.Errorf("克隆会话未继承默认头: %s", r.Header.Get("X-Base"))
		}
		http.SetCookie(w, &http.Cookie{Name: "k", Value: "v", Path: "/"})
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	sp.SetDefaultHeader(map[string]string{"X-Base": "v"})
	sp.Get(srv.URL)

	clone := sp.Clone()
	if clone.GetCookies(srv.URL) != "" {
		t.Fatal("克隆会话不应继承 Cookie")
	}
	// 原会话 Cookie 不影响克隆
	clone.Get(srv.URL)
	if clone.GetCookies(srv.URL) == "" {
		t.Fatal("克隆会话 Cookie 未入库")
	}
}

// TestPublicSuffixProtection 公共后缀 Cookie 注入防护。
func TestPublicSuffixProtection(t *testing.T) {
	sp := New()
	// Domain=com（公共后缀）应被 cookiejar 拒绝
	sp.SetCookies("http://example.com/", "evil=1; Domain=com")
	sp.SetCookies("http://foo.co.uk/", "evil=2; Domain=co.uk")
	// example.com 自身可设
	sp.SetCookies("http://example.com/", "good=1")
	if got := sp.GetCookies("http://example.com/"); !strings.Contains(got, "good=1") {
		t.Fatalf("正常 Cookie 丢失: %s", got)
	}
	if strings.Contains(sp.GetCookies("http://any.com/"), "evil=1") {
		t.Error("公共后缀 Cookie 注入未被阻止")
	}
	if strings.Contains(sp.GetCookies("http://www.foo.co.uk/"), "evil=2") {
		t.Error("co.uk 公共后缀 Cookie 注入未被阻止")
	}
}

// TestWebSocket WebSocket 回环测试。
func TestWebSocket(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-WS-Mark") != "hello" {
			t.Errorf("握手请求头缺失: %s", r.Header.Get("X-WS-Mark"))
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		mt, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.WriteMessage(mt, append([]byte("echo:"), msg...))
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	sp := New()
	sp.SetDefaultHeader(map[string]string{"X-WS-Mark": "hello"})
	conn, resp, err := sp.WSDial(wsURL, nil, OptTimeout(5*time.Second))
	if err != nil {
		t.Fatalf("WSDial 失败: %v", err)
	}
	defer conn.Close()
	if resp != nil {
		defer resp.Body.Close()
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte("hi")); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil || string(msg) != "echo:hi" {
		t.Fatalf("回显错误: msg=%q err=%v", string(msg), err)
	}
}

// TestAltSvcParsing Alt-Svc 头解析与自动升级标记。
func TestAltSvcParsing(t *testing.T) {
	sp := New()
	sp.recordAltSvcFromResponse(&http.Response{
		Header:  http.Header{"Alt-Svc": []string{`h3=":443"; ma=86400, h3-29=":443"`}},
		Request: &http.Request{URL: mustParseURL("https://example.com")},
	})
	if got := sp.altSvcGet("example.com"); got != ":443" {
		t.Fatalf("Alt-Svc 解析错误: %q", got)
	}
	// clear 指令不记录
	sp.recordAltSvcFromResponse(&http.Response{
		Header:  http.Header{"Alt-Svc": []string{`clear`}},
		Request: &http.Request{URL: mustParseURL("https://example.com")},
	})
	if sp.altSvcGet("example.com") != ":443" {
		t.Fatal("clear 不应清除已有记录（本实现忽略 clear）")
	}
}

// TestDNSTLSOption DoT 选项透传（仅验证构建不报错，需要真实网络才能验证解析）。
func TestDNSTLSOption(t *testing.T) {
	sp := New()
	sp.SetFingerprint(BrowserChromeStable)
	ro := newRequestOptions(sp, OptDNSOverTLS("cloudflare"))
	if ro.dnsOverTLS != "cloudflare" {
		t.Fatalf("DoT 预设未记录: %s", ro.dnsOverTLS)
	}
}

// TestParseRetryAfterUnit Retry-After 解析单元测试。
func TestParseRetryAfterUnit(t *testing.T) {
	now := time.Now()
	if d := parseRetryAfter("30", now); d != 30*time.Second {
		t.Fatalf("秒数解析错误: %s", d)
	}
	if d := parseRetryAfter("0", now); d != 0 {
		t.Fatalf("0 解析错误: %s", d)
	}
	if d := parseRetryAfter("invalid", now); d != 0 {
		t.Fatalf("非法值解析错误: %s", d)
	}
	future := now.Add(2 * time.Minute).UTC().Format(http.TimeFormat)
	if d := parseRetryAfter(future, now); d < 110*time.Second || d > 130*time.Second {
		t.Fatalf("HTTP 日期解析错误: %s", d)
	}
}

// TestTLSFileError 证书文件加载失败返回错误且不 panic、不破坏会话配置。
func TestTLSFileError(t *testing.T) {
	if _, err := LoadCAFile("not-exist.ca"); err == nil {
		t.Fatal("LoadCAFile 不存在的文件应返回错误")
	}
	sp := New()
	if err := sp.SetTLSClientFile("not-exist.ca"); err == nil {
		t.Fatal("SetTLSClientFile 不存在的文件应返回错误")
	}
	if err := sp.SetmTLSClientFile("no.crt", "no.key", "no.ca"); err == nil {
		t.Fatal("SetmTLSClientFile 不存在的文件应返回错误")
	}
	if err := sp.SetmTLSClient([]byte("bad"), []byte("bad"), nil); err == nil {
		t.Fatal("SetmTLSClient 非法证书对应返回错误")
	}
	// 失败后会话 TLS 配置未被污染（可正常请求）
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	if res := sp.Get(srv.URL); res.GetErr() != nil {
		t.Fatalf("失败配置不应影响后续请求: %v", res.GetErr())
	}
}

// TestGetCookiesSorted GetCookies 输出确定性（按名称排序）。
func TestGetCookiesSorted(t *testing.T) {
	sp := New()
	sp.SetCookies("https://example.com/path", "zebra=1; apple=2; mango=3")
	if got := sp.GetCookies("https://example.com/path"); got != "apple=2;mango=3;zebra=1;" {
		t.Fatalf("Cookie 输出应按名称排序: %q", got)
	}
}

// TestConcurrentUpload 并发上传：会话并发上限控制 + 每请求进度回调隔离。
func TestConcurrentUpload(t *testing.T) {
	var received atomic.Int32
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		buf, _ := io.ReadAll(r.Body)
		if len(buf) < 4096 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received.Add(1)
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	sp.SetMaxConcurrent(2) // 会话级并发上限：4 个并发上传排队执行

	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := filepath.Join(dir, fmt.Sprintf("f%d.bin", i))
			if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 4096), 0o644); err != nil {
				t.Errorf("写测试文件失败: %v", err)
				return
			}
			var lastDone atomic.Int64
			res := sp.UploadFile(srv.URL, "file", p, nil,
				OptOnUploadProgress(func(done, total int64) { lastDone.Store(done) }))
			if res.GetErr() != nil {
				t.Errorf("上传 %d 失败: %v", i, res.GetErr())
				return
			}
			if lastDone.Load() < 4096 {
				t.Errorf("上传 %d 进度回调未到终点: %d", i, lastDone.Load())
			}
		}(i)
	}
	wg.Wait()
	if n := received.Load(); n != 4 {
		t.Fatalf("应收到 4 个上传，实际 %d", n)
	}
}

// TestDownloadGroupCancelPauseResume 分组取消下载（等效"暂停"）→ 断点续传恢复。
func TestDownloadGroupCancelPauseResume(t *testing.T) {
	full := bytes.Repeat([]byte("A"), 256*1024)
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			var start int64
			_, _ = fmt.Sscanf(rng, "bytes=%d-", &start)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(full)-1, len(full)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(full[start:])
			return
		}
		// 慢速分块输出，保证取消落在传输中途
		flusher := w.(http.Flusher)
		for i := 0; i < len(full); i += 4096 {
			end := min(i+4096, len(full))
			_, _ = w.Write(full[i:end])
			flusher.Flush()
			time.Sleep(10 * time.Millisecond)
		}
	})

	tmp := t.TempDir()
	savePath := filepath.Join(tmp, "big.bin")
	sp := New()

	var wg sync.WaitGroup
	var dr *DownloadResult
	wg.Add(1)
	go func() {
		defer wg.Done()
		dr = sp.DownloadFile(srv.URL, savePath, OptCancelGroup("dl"))
	}()
	time.Sleep(100 * time.Millisecond)
	sp.CancelGroup("dl") // 等效"暂停"
	wg.Wait()

	if dr == nil || dr.Err == nil {
		t.Fatal("取消后下载应报错")
	}
	fi, err := os.Stat(savePath)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("取消后应保留部分文件: %v size=%d", err, dr.Saved)
	}
	if fi.Size() != dr.Saved {
		t.Fatalf("落盘大小与报告不一致: file=%d saved=%d", fi.Size(), dr.Saved)
	}
	if dr.Saved >= int64(len(full)) {
		t.Fatal("取消应发生在传输中途")
	}

	// 恢复：断点续传补齐剩余部分
	dr2 := sp.DownloadFile(srv.URL, savePath, OptResume(true))
	if dr2.Err != nil {
		t.Fatalf("续传出错: %v", dr2.Err)
	}
	if !dr2.Resumed {
		t.Error("未发生续传")
	}
	got, _ := os.ReadFile(savePath)
	if !bytes.Equal(got, full) {
		t.Fatalf("续传后内容不完整: %d/%d", len(got), len(full))
	}
}

// TestStreamUploadNoRetry 流式请求体不可重试：即使设置 OptRetry 也只发送一次。
func TestStreamUploadNoRetry(t *testing.T) {
	var attempts atomic.Int32
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusInternalServerError)
	})
	sp := New()
	dir := t.TempDir()
	p := filepath.Join(dir, "f.bin")
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	res := sp.UploadFile(srv.URL, "file", p, nil, OptRetry(2, 10*time.Millisecond))
	if attempts.Load() != 1 {
		t.Fatalf("流式上传不可重试，实际发送 %d 次", attempts.Load())
	}
	if res.GetStatusCode() != 500 {
		t.Fatalf("应返回 500，实际 %d", res.GetStatusCode())
	}
}
