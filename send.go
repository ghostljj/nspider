package nspider

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/andybalholm/brotli"
)

// progressReader 带进度回调与上下文取消的读取器（上传/下载通用）。
type progressReader struct {
	r        io.Reader
	total    int64
	count    atomic.Int64
	cb       func(done, total int64)
	lastSend time.Time
	ctx      context.Context
}

// newProgressReader 包装底层读取器；total 未知时传 -1。
func newProgressReader(r io.Reader, total int64, ctx context.Context, cb func(done, total int64)) *progressReader {
	return &progressReader{r: r, total: total, ctx: ctx, cb: cb, lastSend: time.Now()}
}

// Close 关闭底层读取器（若实现 io.Closer）：
// 上传失败/被拒时调用，解除 io.Pipe 写协程的阻塞（如 UploadFile 的管道写协程）。
func (p *progressReader) Close() error {
	if rc, ok := p.r.(io.Closer); ok {
		return rc.Close()
	}
	return nil
}

func (p *progressReader) Read(b []byte) (int, error) {
	if p.ctx != nil {
		select {
		case <-p.ctx.Done():
			return 0, p.ctx.Err()
		default:
		}
	}
	n, err := p.r.Read(b)
	if n > 0 {
		cur := p.count.Add(int64(n))
		if p.cb != nil && time.Since(p.lastSend) >= 200*time.Millisecond {
			p.lastSend = time.Now()
			p.cb(cur, p.total)
		}
	}
	return n, err
}

// finish 触发最终进度回调（确保 100% 通知）。
func (p *progressReader) finish() {
	if p.cb != nil {
		p.cb(p.count.Load(), p.total)
	}
}

// readIdleMonitor 读空闲监控：超过 idle 时长无数据到达则取消请求。
func readIdleMonitor(ctx context.Context, cancel context.CancelCauseFunc, idle time.Duration, getCount func() int64) (stop func()) {
	if idle <= 0 || getCount == nil {
		return func() {}
	}
	stopCh := make(chan struct{})
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		last := getCount()
		lastChange := time.Now()
		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				cur := getCount()
				if cur != last {
					last = cur
					lastChange = time.Now()
					continue
				}
				if time.Since(lastChange) >= idle {
					cancel(fmt.Errorf("read idle timeout: no data for %s", idle))
					return
				}
			}
		}
	}()
	return func() { close(stopCh) }
}

// decompressReader 按 Content-Encoding 解压响应体；无法识别时返回原始流。
func decompressReader(httpRes *http.Response) io.Reader {
	var reader io.Reader = httpRes.Body
	switch strings.ToLower(strings.TrimSpace(httpRes.Header.Get("Content-Encoding"))) {
	case "br", "brotli":
		reader = brotli.NewReader(httpRes.Body)
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(httpRes.Body)
		if err != nil {
			// 解压失败回退原始流（可能已被底层解压）
			reader = httpRes.Body
		} else {
			reader = zr
		}
	case "deflate", "x-deflate", "zlib":
		zr, err := zlib.NewReader(httpRes.Body)
		if err != nil {
			reader = flate.NewReader(httpRes.Body)
		} else {
			reader = zr
		}
	}
	return reader
}

// newResponse 创建响应对象。
func newResponse(sp *Spider) *Response {
	return &Response{
		Encode: "Auto",
		sp:     sp,
	}
}

// send 请求核心入口：构建客户端、应用 Header/Cookie/超时/进度回调、重试、解压、回调。
//
// 参数 body：内存中的请求体（可为 nil）；bodyReader：流式请求体（与 body 二选一）。
func (sp *Spider) send(method, rawURL string, body []byte, bodyReader io.Reader, contentLength int64, ro *requestOptions) *Response {
	res := newResponse(sp)

	u, err := url.Parse(rawURL)
	if err != nil || u == nil || u.Scheme == "" {
		res.err = fmt.Errorf("无效的 URL %q: %v", rawURL, err)
		res.resBytes = []byte(res.err.Error())
		return res
	}
	res.reqUrl = u.String()

	// 请求级 Cookie 写入 CookieJar
	if ro.cookie != "" {
		sp.SetCookies(rawURL, ro.cookie)
	}
	if ro.cookieAll != "" {
		sp.SetCookiesAll(rawURL, ro.cookieAll)
	}

	// 会话级限速与并发控制（限速等待不计入 OptTimeout）
	waitCtx := ro.ctx
	if waitCtx == nil {
		waitCtx = context.Background()
	}
	release, aerr := sp.acquire(waitCtx)
	if aerr != nil {
		res.err = aerr
		res.resBytes = []byte(aerr.Error())
		return res
	}
	defer release()

	// 流式请求体（Send/UploadFile 的 io.Reader）是一次性的，重试会发出损坏的请求体：禁用重试
	if bodyReader != nil && ro.retryMax > 0 {
		debugf(sp, "stream request body cannot be retried, OptRetry ignored")
		ro.retryMax = 0
	}
	// 重试循环：网络错误或 5xx/429 时重试
	maxTry := 1 + ro.retryMax
	retryDelay := ro.retryWait
	for attempt := 0; attempt < maxTry; attempt++ {
		if attempt > 0 {
			debugf(sp, "retry attempt=%d url=%s delay=%s", attempt, res.reqUrl, retryDelay)
			time.Sleep(retryDelay)
			// 重置响应对象
			res = newResponse(sp)
			res.reqUrl = u.String()
		}
		sp.sendOnce(method, rawURL, body, bodyReader, contentLength, ro, res)
		if res.err == nil && res.statusCode < 500 && res.statusCode != 429 {
			return res
		}
		if attempt == maxTry-1 {
			return res
		}
		// 计算下次重试间隔：尊重 Retry-After（上限 5 分钟）
		retryDelay = ro.retryWait
		if ro.honorRetryAfter && res.resHeader != nil {
			if ra := res.resHeader.Get("Retry-After"); ra != "" {
				if d := parseRetryAfter(ra, time.Now()); d > retryDelay && d <= 5*time.Minute {
					retryDelay = d
				}
			}
		}
	}
	return res
}

// parseRetryAfter 解析 Retry-After 头：秒数或 HTTP 日期。
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if secs, err := strconv.Atoi(value); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// sendOnce 单次请求尝试。
func (sp *Spider) sendOnce(method, rawURL string, body []byte, bodyReader io.Reader, contentLength int64, ro *requestOptions, res *Response) {
	method = strings.ToUpper(method)

	// HTTP/3 升级判定（仅指纹模式）：
	//   Force（OptHTTP3(true) / SetHTTP3(true) / OptHTTP3Mode(H3Force)）→ 直接强制
	//   Auto（默认）→ 服务器 Alt-Svc 宣告且未过期时自动升级，失败自动回退
	//   Off（OptHTTP3(false) / SetHTTP3(false) / OptHTTP3Mode(H3Off)）→ 完全禁用
	roCopy := *ro
	h3Used := false
	if isSurfMode(sp) {
		switch {
		case roCopy.h3Mode == H3Force:
			roCopy.http3 = true
			h3Used = true
		case roCopy.h3Mode == H3Auto && !roCopy.http3:
			if pu, perr := url.Parse(rawURL); perr == nil && pu != nil && sp.altSvcGet(pu.Host) != "" {
				roCopy.http3 = true
				h3Used = true
				debugf(sp, "alt-svc upgrade to http/3 for %s", pu.Host)
			}
		}
	}

	// 客户端：指纹模式用 Surf；失败时回退标准模式
	var client *http.Client
	if isSurfMode(sp) {
		c, err := buildSurfClient(sp, &roCopy)
		if err != nil {
			debugf(sp, "surf build failed: %v, fallback to std transport", err)
		} else {
			client = c
		}
	}
	if client == nil {
		client = buildClient(sp, &roCopy)
	}

	// 上下文：外部 ctx / 分组 ctx / 会话 ctx → 派生可取消 ctx
	parent := ro.ctx
	if parent == nil {
		parent = sp.baseCtx
	}
	if ro.cancelGroup != "" {
		parent = sp.joinGroup(ro.cancelGroup, parent)
		defer sp.leaveGroup(ro.cancelGroup)
	}
	ctx, cancel := context.WithCancelCause(parent)
	// 流式模式下响应体归调用方消费，ctx 取消延迟到 res.Close()；其他模式随 sendOnce 返回取消
	defer func() {
		if !ro.streamBody {
			cancel(nil)
		}
	}()

	// 组装请求体与上传进度
	var reqBody io.Reader
	var pr *progressReader
	var total int64 = -1
	switch {
	case body != nil:
		total = int64(len(body))
		reqBody = bytes.NewReader(body)
	case bodyReader != nil:
		total = contentLength
		reqBody = bodyReader
	}
	if reqBody != nil {
		pr = newProgressReader(reqBody, total, ctx, func(done, t int64) {
			if ro.onUploadProgress != nil {
				ro.onUploadProgress(done, t)
			}
		})
		reqBody = pr
	}

	// 写空闲监控（按已发送字节计数，无进展超时则取消请求）
	var stopWriteMonitor func()
	if ro.writeIdleTimeout > 0 && pr != nil {
		stopWriteMonitor = writeIdleMonitor(ctx, cancel, ro.writeIdleTimeout, &pr.count)
	}
	// 上传开始：先触发一次 0 进度回调
	if pr != nil && ro.onUploadProgress != nil {
		ro.onUploadProgress(0, pr.total)
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, rawURL, reqBody)
	if err != nil {
		res.err = err
		res.resBytes = []byte(err.Error())
		if stopWriteMonitor != nil {
			stopWriteMonitor()
		}
		return
	}
	// 支持重定向时重发请求体
	if len(body) > 0 {
		httpReq.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(body)), nil
		}
		httpReq.ContentLength = int64(len(body))
	} else if bodyReader != nil && contentLength >= 0 {
		httpReq.ContentLength = contentLength
	}

	// 合并请求头：Referer → UA → 会话默认头 → Accept/Content-Type → 自定义头
	if ro.referer != "" {
		httpReq.Header.Set("Referer", ro.referer)
	}
	if !isSurfMode(sp) && ro.userAgent != "" {
		httpReq.Header.Set("User-Agent", ro.userAgent)
	}
	for k, v := range sp.defaultHeader {
		httpReq.Header.Set(k, v)
	}
	if !isSurfMode(sp) {
		httpReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/webp,image/apng,*/*;q=0.8")
		httpReq.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	}
	if ro.closeConn {
		httpReq.Close = true
	}
	for k, vs := range ro.headerAdds {
		httpReq.Header.Del(k)
		for _, v := range vs {
			httpReq.Header.Add(k, v)
		}
	}
	// 自定义头最后应用（优先级最高）
	for k, v := range ro.headers {
		if v == "" {
			httpReq.Header.Del(k)
		} else {
			httpReq.Header.Set(k, v)
		}
	}

	// 机器指纹差异化特征（用户显式设置的头优先）
	sp.applyMachineFingerprintHeaders(httpReq, ro)

	// 会话级请求钩子（可修改请求头）
	sp.runOnRequestHooks(httpReq)

	// 发送请求
	var httpRes *http.Response
	httpRes, err = client.Do(httpReq)

	// HTTP/3 尝试失败（QUIC 被 UDP 阻断等）→ 自动回退 HTTP/2 或 HTTP/1.1 重试一次
	if err != nil && h3Used && isSurfMode(sp) {
		roFallback := roCopy
		roFallback.http3 = false
		if c, e := buildSurfClient(sp, &roFallback); e == nil {
			debugf(sp, "http3 request failed (%v), fallback to http/2 or http/1.1", err)
			httpRes, err = c.Do(httpReq.Clone(httpReq.Context()))
		}
	}

	// 指纹模式 + 代理失败时回退标准传输层重试一次（提升代理兼容性）
	if err != nil && isSurfMode(sp) && (sp.proxyURL != "" || sp.proxyAuto || len(sp.proxyPool) > 0) {
		debugf(sp, "surf request failed (%v), fallback to std transport", err)
		fbClient := buildClient(sp, ro)
		// 剔除指纹模式的魔法头（如 "Header-Order:"），标准传输层不支持
		reqClone := httpReq.Clone(httpReq.Context())
		for k := range reqClone.Header {
			if strings.ContainsAny(k, ":\r\n\t ") && !isStandardHeaderName(k) {
				reqClone.Header.Del(k)
			}
		}
		if len(body) > 0 {
			reqClone.Body = io.NopCloser(bytes.NewReader(body))
		}
		httpRes, err = fbClient.Do(reqClone)
	}

	if stopWriteMonitor != nil {
		stopWriteMonitor()
	}

	if err != nil {
		// 流式请求体发送失败后不可复用：关闭以解除管道写协程阻塞（如 UploadFile 的 io.PipeWriter）
		if pr != nil {
			_ = pr.Close()
		}
		res.err = err
		res.resBytes = []byte(err.Error())
		return
	}
	// 服务器提前拒绝上传（如 413/5xx）：请求体未发完，同样关闭解除阻塞
	if pr != nil && httpRes.StatusCode >= 400 {
		_ = pr.Close()
	}
	// 上传完成：触发最终进度回调（确保 100% 通知）
	if pr != nil {
		pr.finish()
	}

	// 记录服务器 Alt-Svc 宣告（下次请求自动尝试 HTTP/3 升级）
	sp.recordAltSvcFromResponse(httpRes)

	// 流式模式：不消费响应体，交给调用方通过 res.BodyReader() 读取、res.Close() 关闭
	if ro.streamBody {
		reader := decompressReader(httpRes)
		if ro.onDownloadProgress != nil {
			// 注意：sendOnce 返回后 ctx 即取消，此处进度读取器不绑定 ctx
			reader = newProgressReader(reader, expectedTotal(httpRes), nil, func(done, t int64) {
				ro.onDownloadProgress(done, t)
			})
		}
		res.resHeader = httpRes.Header
		res.reqHeader = httpRes.Request.Header
		res.reqPostData = truncatePostData(body)
		res.resCookies = httpRes.Cookies()
		res.resUrl = httpRes.Request.URL.String()
		res.statusCode = httpRes.StatusCode
		// 进度包装后的 reader 未实现 Close，统一用底层 Body 关闭
		res.bodyStream = readCloserOf(reader, httpRes.Body)
		res.bodyCloser = httpRes.Body
		res.cancelFn = cancel // Close 时同时释放请求上下文
		if ro.onResponse != nil {
			ro.onResponse(httpRes)
		}
		sp.runOnResponseHooks(httpRes)
		return
	}

	defer func() {
		io.Copy(io.Discard, httpRes.Body)
		httpRes.Body.Close()
	}()

	// 响应头回调
	if ro.onResponse != nil {
		ro.onResponse(httpRes)
	}
	sp.runOnResponseHooks(httpRes)

	// 记录响应元数据
	res.resHeader = httpRes.Header
	res.reqHeader = httpRes.Request.Header
	res.reqPostData = truncatePostData(body)
	res.resCookies = httpRes.Cookies()
	res.resUrl = httpRes.Request.URL.String()
	res.statusCode = httpRes.StatusCode

	// 进度回调：收到响应头即触发一次
	if ro.onDownloadProgress != nil {
		ro.onDownloadProgress(0, expectedTotal(httpRes))
	}

	// 读取响应体：解压 → 进度/分块回调 → 缓存
	res.resBytes, res.err = readResponseBody(httpRes, ro, ctx, cancel)
}

// writeIdleMonitor 写空闲监控：超过 idle 时长上传无进展则取消请求。
func writeIdleMonitor(ctx context.Context, cancel context.CancelCauseFunc, idle time.Duration, counter *atomic.Int64) func() {
	stopCh := make(chan struct{})
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		last := counter.Load()
		lastChange := time.Now()
		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				cur := counter.Load()
				if cur != last {
					last = cur
					lastChange = time.Now()
					continue
				}
				if time.Since(lastChange) >= idle {
					cancel(fmt.Errorf("write idle timeout: no progress for %s", idle))
					return
				}
			}
		}
	}()
	return func() { close(stopCh) }
}

// readResponseBody 读取并解压响应体，触发下载进度与内容分块回调。
func readResponseBody(httpRes *http.Response, ro *requestOptions, ctx context.Context, cancel context.CancelCauseFunc) ([]byte, error) {
	// 解压包装
	reader := decompressReader(httpRes)

	// 下载进度包装
	dlCounter := &atomic.Int64{}
	total := expectedTotal(httpRes)
	var pr *progressReader
	if ro.onDownloadProgress != nil {
		pr = newProgressReader(reader, total, ctx, func(done, t int64) {
			ro.onDownloadProgress(done, t)
		})
		reader = pr
	}

	// 读空闲监控
	stopIdle := readIdleMonitor(ctx, cancel, ro.readIdleTimeout, func() int64 {
		if pr != nil {
			return pr.count.Load()
		}
		return dlCounter.Load()
	})
	defer stopIdle()

	buf := make([]byte, 32*1024)
	var collected []byte
	if ro.cacheFullResponse {
		collected = make([]byte, 0)
	}
	var pending []byte // OnContent 分块累积
	for {
		if ctx.Err() != nil {
			return collected, ctx.Err()
		}
		n, err := reader.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			dlCounter.Add(int64(n))
			// 响应体大小上限保护（防异常服务器撑爆内存）
			if ro.maxResponseSize > 0 && dlCounter.Load() > ro.maxResponseSize {
				return collected, fmt.Errorf("响应体超过 OptMaxResponseSize 上限 %d 字节，已中断", ro.maxResponseSize)
			}
			if ro.cacheFullResponse {
				collected = append(collected, chunk...)
			}
			if ro.onContent != nil {
				pending = append(pending, chunk...)
				// 二进制按块、文本尽量按行回调
				if !isTextContentType(httpRes.Header.Get("Content-Type")) || bytes.Contains(chunk, []byte("\n")) {
					data := make([]byte, len(pending))
					copy(data, pending)
					pending = pending[:0]
					ro.onContent(data)
				}
			}
		}
		if err == io.EOF {
			if ro.onContent != nil && len(pending) > 0 {
				data := make([]byte, len(pending))
				copy(data, pending)
				ro.onContent(data)
			}
			if ro.onDownloadProgress != nil {
				ro.onDownloadProgress(dlCounter.Load(), total)
			}
			return collected, nil
		}
		if err != nil {
			return collected, err
		}
	}
}

// expectedTotal 从响应头获取总字节数（未知为 -1）。
func expectedTotal(httpRes *http.Response) int64 {
	if httpRes.ContentLength > 0 {
		return httpRes.ContentLength
	}
	return -1
}

// readCloserOf 将读取器与底层 Close 组合为 ReadCloser。
type combinedReadCloser struct {
	io.Reader
	closer io.Closer
}

func (c combinedReadCloser) Close() error { return c.closer.Close() }

func readCloserOf(r io.Reader, closer io.Closer) io.ReadCloser {
	return combinedReadCloser{Reader: r, closer: closer}
}

// isTextContentType 判断是否文本类响应（用于 OnContent 分块策略）。
func isTextContentType(contentType string) bool {
	ct := strings.ToLower(contentType)
	return strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "xml") || strings.Contains(ct, "html")
}

// isStandardHeaderName 判断是否标准头名称（用于回退时剔除指纹魔法头）。
func isStandardHeaderName(name string) bool {
	return !strings.Contains(name, "Header-Order") && !strings.Contains(name, "PHeader-Order")
}

// truncatePostData 截断请求体用于记录（超 12KB 不记录）。
func truncatePostData(body []byte) string {
	if len(body) <= 12*1024 {
		return string(body)
	}
	return ""
}
