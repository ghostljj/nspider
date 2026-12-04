package nspider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// DownloadResult 下载结果。
type DownloadResult struct {
	StatusCode int    // HTTP 状态码（0 表示请求未成功发出）
	FilePath   string // 保存路径
	Saved      int64  // 累计落盘字节数（续传时含已有部分）
	Total      int64  // 服务器报告的总字节数（未知为 -1）
	Resumed    bool   // 是否发生了断点续传
	Err        error  // 错误（nil 表示成功）
}

// downloadFile 下载文件实现：流式写盘、进度回调、断点续传。
// 复用会话的代理/指纹/TLS/超时/重定向配置；响应体不驻留内存，直接写入磁盘。
func downloadFile(sp *Spider, strUrl, savePath string, ro *requestOptions) *DownloadResult {
	result := &DownloadResult{FilePath: savePath, Total: -1}

	// 目录不存在则创建
	if dir := filepath.Dir(savePath); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			result.Err = fmt.Errorf("创建目录失败: %w", err)
			return result
		}
	}

	// 断点续传：记录已有文件大小
	var resumeFrom int64
	if ro.resume {
		if fi, err := os.Stat(savePath); err == nil {
			resumeFrom = fi.Size()
		}
	}

	// 会话级限速与并发控制
	waitCtx := ro.ctx
	if waitCtx == nil {
		waitCtx = context.Background()
	}
	release, aerr := sp.acquire(waitCtx)
	if aerr != nil {
		result.Err = aerr
		return result
	}
	defer release()

	// 大文件兜底：整体超时偏小时改用读空闲超时控制（5 分钟无数据视为失败）
	if ro.overallTimeout > 0 && ro.overallTimeout < 5*time.Minute && ro.readIdleTimeout == 0 {
		ro.readIdleTimeout = 5 * time.Minute
	}

	// 组装客户端（指纹模式优先，失败回退标准模式）
	var client *http.Client
	if isSurfMode(sp) {
		if c, err := buildSurfClient(sp, ro); err == nil {
			client = c
		} else {
			debugf(sp, "surf build failed: %v, fallback to std transport", err)
		}
	}
	if client == nil {
		client = buildClient(sp, ro)
	}
	client.Jar = sp.cookieJar

	// 上下文：外部 ctx / 分组 ctx / 会话 ctx → 派生可取消 ctx（与 send.go 一致）
	parent := ro.ctx
	if parent == nil {
		parent = sp.baseCtx
	}
	if ro.cancelGroup != "" {
		parent = sp.joinGroup(ro.cancelGroup, parent)
		defer sp.leaveGroup(ro.cancelGroup)
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)

	req, err := http.NewRequestWithContext(ctx, "GET", strUrl, nil)
	if err != nil {
		result.Err = err
		return result
	}
	// 请求头：UA / Referer / 自定义（含 Range）
	if !isSurfMode(sp) && ro.userAgent != "" {
		req.Header.Set("User-Agent", ro.userAgent)
	}
	if ro.referer != "" {
		req.Header.Set("Referer", ro.referer)
	}
	if ro.resume && resumeFrom > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(resumeFrom, 10)+"-")
	}
	for k, v := range ro.headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}

	// 发送（带重试：网络错误或 5xx/429；尊重 Retry-After，与 send.go 一致）
	var httpRes *http.Response
	var retryDelay time.Duration
	maxTry := 1 + ro.retryMax
	for attempt := 0; attempt < maxTry; attempt++ {
		if attempt > 0 {
			debugf(sp, "download retry attempt=%d url=%s delay=%s", attempt, strUrl, retryDelay)
			time.Sleep(retryDelay)
		}
		httpRes, err = client.Do(req)
		if err == nil && httpRes.StatusCode < 500 {
			break
		}
		// 计算下次重试间隔：尊重 Retry-After 头（上限 5 分钟）
		retryDelay = ro.retryWait
		if err == nil && httpRes != nil && ro.honorRetryAfter {
			if ra := httpRes.Header.Get("Retry-After"); ra != "" {
				if d := parseRetryAfter(ra, time.Now()); d > retryDelay && d <= 5*time.Minute {
					retryDelay = d
				}
			}
		}
		if httpRes != nil {
			httpRes.Body.Close()
			httpRes = nil
		}
		if attempt == maxTry-1 {
			break
		}
	}
	if err != nil {
		result.Err = err
		return result
	}
	defer func() {
		io.Copy(io.Discard, httpRes.Body)
		httpRes.Body.Close()
	}()

	result.StatusCode = httpRes.StatusCode
	if ro.onResponse != nil {
		ro.onResponse(httpRes)
	}
	sp.runOnResponseHooks(httpRes)
	if httpRes.StatusCode >= 400 {
		result.Err = fmt.Errorf("下载失败: HTTP %d", httpRes.StatusCode)
		return result
	}

	// 断点续传判定：服务器不支持 Range 时返回 200 全量内容 → 重新开始
	appendMode := resumeFrom > 0 && httpRes.StatusCode == http.StatusPartialContent
	if resumeFrom > 0 && httpRes.StatusCode == http.StatusOK {
		appendMode = false
		result.Resumed = false
		resumeFrom = 0
	} else if appendMode {
		result.Resumed = true
	}

	// 总大小
	if httpRes.StatusCode == http.StatusPartialContent {
		if total, ok := parseContentRangeTotal(httpRes.Header.Get("Content-Range")); ok {
			result.Total = total
		}
	} else if httpRes.ContentLength > 0 {
		result.Total = httpRes.ContentLength + resumeFrom
	}

	// 打开保存文件
	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if appendMode {
		flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(savePath, flag, 0o644)
	if err != nil {
		result.Err = fmt.Errorf("打开文件失败: %w", err)
		return result
	}
	defer f.Close()

	// 解压（指纹模式下部分服务器返回 gzip/br 压缩内容）
	reader := decompressReader(httpRes)

	// 下载进度 + 读空闲监控
	dlCounter := &atomicCounter{}
	if ro.onDownloadProgress != nil {
		ro.onDownloadProgress(resumeFrom, result.Total)
	}
	reader = &countingReader{
		r: reader,
		cb: func(n int64) {
			dlCounter.Add(n)
			if ro.onDownloadProgress != nil {
				ro.onDownloadProgress(resumeFrom+n, result.Total)
			}
		},
	}
	// 响应体大小上限保护（OptMaxResponseSize 设置时生效）
	if ro.maxResponseSize > 0 {
		// 注意：续传时上限按"本次应得字节数"计算
		allowance := ro.maxResponseSize
		if appendMode {
			allowance = ro.maxResponseSize - resumeFrom
			if allowance <= 0 {
				allowance = 0
			}
		}
		if allowance > 0 {
			reader = io.LimitReader(reader, allowance+1)
		}
	}
	stopIdle := readIdleMonitor(ctx, cancel, ro.readIdleTimeout, func() int64 { return dlCounter.Load() })
	defer stopIdle()

	written, err := io.Copy(f, reader)
	if err != nil {
		result.Err = fmt.Errorf("下载中断: %w", err)
		result.Saved = resumeFrom + written
		return result
	}
	if ro.maxResponseSize > 0 {
		limit := ro.maxResponseSize
		if appendMode {
			limit = ro.maxResponseSize - resumeFrom
		}
		if written > limit {
			result.Err = fmt.Errorf("响应体超过 OptMaxResponseSize 上限 %d 字节，已中断", ro.maxResponseSize)
			result.Saved = resumeFrom + written
			return result
		}
	}
	result.Saved = resumeFrom + written
	if ro.onDownloadProgress != nil {
		ro.onDownloadProgress(result.Saved, result.Total)
	}
	return result
}

// parseContentRangeTotal 解析 Content-Range: bytes 100-1999/2000 中的总大小。
func parseContentRangeTotal(cr string) (int64, bool) {
	idx := strings.LastIndex(cr, "/")
	if idx < 0 {
		return -1, false
	}
	total, err := strconv.ParseInt(cr[idx+1:], 10, 64)
	if err != nil || total < 0 {
		return -1, false
	}
	return total, true
}

// atomicCounter 原子计数器（供空闲监控使用）。
type atomicCounter struct {
	count atomic.Int64
}

// Add 增加计数。
func (c *atomicCounter) Add(n int64) { c.count.Add(n) }

// Load 读取计数。
func (c *atomicCounter) Load() int64 { return c.count.Load() }

// countingReader 带字节计数回调的读取器。
type countingReader struct {
	r  io.Reader
	cb func(n int64)
}

// Read 实现 io.Reader。
func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 && c.cb != nil {
		c.cb(int64(n))
	}
	return n, err
}
