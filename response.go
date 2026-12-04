package nspider

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
)

// Response 响应对象：包含请求/响应元数据与响应体。
type Response struct {
	Encode string // 内容编码："Auto" 自动检测；或手动指定如 "utf-8"、"gbk"、"gb18030"

	reqUrl      string         // 请求 URL
	reqPostData string         // 请求体（超 12KB 不记录）
	reqHeader   http.Header    // 实际发送的请求头
	resHeader   http.Header    // 响应头
	resCookies  []*http.Cookie // 本次响应 Set-Cookie
	resBytes    []byte         // 响应体
	resUrl      string         // 重定向后的最终 URL
	statusCode  int            // 状态码
	err         error          // 错误（nil 表示成功）
	sp          *Spider        // 所属会话

	bodyStream io.ReadCloser           // 流式响应体（OptStreamBody 模式下有效）
	bodyCloser io.ReadCloser           // 底层响应体（Close 用）
	cancelFn   context.CancelCauseFunc // 流式模式的请求上下文取消函数（Close 时调用）
	closed     bool                    // 流式响应体是否已关闭
}

// GetErr 返回错误信息（nil 表示成功）。
func (res *Response) GetErr() error { return res.err }

// GetStatusCode 返回响应状态码。
func (res *Response) GetStatusCode() int { return res.statusCode }

// GetBytes 返回原始响应体字节。
func (res *Response) GetBytes() []byte { return res.resBytes }

// GetResHeader 返回响应头。
func (res *Response) GetResHeader() http.Header { return res.resHeader }

// GetReqHeader 返回实际发送的请求头（可用于确认真实 UA）。
func (res *Response) GetReqHeader() http.Header { return res.reqHeader }

// GetResCookies 返回本次响应的 Set-Cookie 列表。
func (res *Response) GetResCookies() []*http.Cookie { return res.resCookies }

// GetReqUrl 返回请求 URL。
func (res *Response) GetReqUrl() string { return res.reqUrl }

// GetResUrl 返回重定向后的最终 URL。
func (res *Response) GetResUrl() string { return res.resUrl }

// GetReqPostData 返回请求体内容（超 12KB 返回空串）。
func (res *Response) GetReqPostData() string { return res.reqPostData }

// BodyReader 返回流式响应体读取器（需配合 OptStreamBody(true) 使用）。
//
// 仅在流式模式下有效：返回解压后的读取器，读取完毕必须调用 Close()；
// 普通模式下返回 nil（响应体已缓存，用 GetBytes/GetContent 获取）。
// 此模式下 GetBytes/GetContent 返回空，下载进度回调仍可用。
func (res *Response) BodyReader() io.ReadCloser {
	if res.bodyStream == nil || res.closed {
		return nil
	}
	return res.bodyStream
}

// Close 关闭流式响应体（OptStreamBody 模式下调用后 BodyReader 不再可用）。
// 同时释放请求上下文与连接资源，务必在读取完毕后调用。
func (res *Response) Close() error {
	if res.closed {
		return nil
	}
	res.closed = true
	if res.cancelFn != nil {
		res.cancelFn(nil)
	}
	if res.bodyCloser == nil {
		return nil
	}
	return res.bodyCloser.Close()
}

// GetContent 获取响应体文本（自动/手动编码转换）。
//
// Encode="Auto" 时：优先响应头 charset，其次按内容自动检测（支持 GBK/GB18030/Big5 等）；
// 也可手动指定 res.Encode = "gbk" 后再调用。
func (res *Response) GetContent() string {
	body := res.resBytes
	if body == nil {
		return ""
	}
	// 去除 BOM
	for _, bom := range [][]byte{
		{0xef, 0xbb, 0xbf}, // UTF-8
		{0xff, 0xfe},       // UTF-16 LE
		{0xfe, 0xff},       // UTF-16 BE
	} {
		if bytes.HasPrefix(body, bom) {
			body = bytes.TrimPrefix(body, bom)
			break
		}
	}

	// 图片等二进制内容直接返回原样字符串
	contentType := ""
	if res.resHeader != nil {
		contentType = res.resHeader.Get("Content-Type")
	}
	if strings.Contains(strings.ToLower(contentType), "image/") {
		return string(body)
	}

	// 编码确定
	enc := res.resolveEncoding(body, contentType)
	if enc == nil {
		return string(body)
	}
	decoded, err := io.ReadAll(enc.NewDecoder().Reader(bytes.NewReader(body)))
	if err != nil {
		return string(body)
	}
	return string(decoded)
}

// resolveEncoding 确定响应体编码（手动指定 > 响应头 > 自动检测）。
func (res *Response) resolveEncoding(body []byte, contentType string) encoding.Encoding {
	// 手动指定
	if res.Encode != "" && !strings.EqualFold(res.Encode, "auto") {
		if e, _ := charset.Lookup(res.Encode); e != nil {
			return e
		}
	}
	// 响应头 charset
	if p := strings.Index(strings.ToLower(contentType), "charset="); p >= 0 {
		cs := contentType[p+len("charset="):]
		if q := strings.IndexAny(cs, "; \t"); q >= 0 {
			cs = cs[:q]
		}
		cs = strings.Trim(cs, "\"'")
		if cs != "" {
			if e, _ := charset.Lookup(cs); e != nil {
				return e
			}
		}
	}
	// 自动检测
	e, _, _ := charset.DetermineEncoding(body, contentType)
	return e
}
