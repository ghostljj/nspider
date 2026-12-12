package nspider

import (
	"encoding/base64"
	"io"
	"net/url"
)

// Get 发送 GET 请求。
func (sp *Spider) Get(strUrl string, opts ...Option) *Response {
	return sp.send("GET", strUrl, nil, nil, -1, newRequestOptions(sp, opts...))
}

// GetJson 发送 GET 请求并设置 Accept: application/json（偏好接收 JSON）。
// 只补默认值，不会替换调用方通过 OptHeader 传入的 sign、V-HUCode 等请求头。
func (sp *Spider) GetJson(strUrl string, opts ...Option) *Response {
	opts = append(opts, optHeaderDefault("Accept", "application/json, text/plain, */*"))
	return sp.send("GET", strUrl, nil, nil, -1, newRequestOptions(sp, opts...))
}

// Post 发送 POST 请求，body 为表单字符串（application/x-www-form-urlencoded）。
func (sp *Spider) Post(strUrl, strPostData string, opts ...Option) *Response {
	ro := newRequestOptions(sp, opts...)
	setHeader(ro.headers, "Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	return sp.send("POST", strUrl, []byte(strPostData), nil, -1, ro)
}

// PostForm 发送 POST 表单请求，自动进行 URL 编码。
func (sp *Spider) PostForm(strUrl string, form map[string]string, opts ...Option) *Response {
	values := url.Values{}
	for k, v := range form {
		values.Set(k, v)
	}
	return sp.Post(strUrl, values.Encode(), opts...)
}

// PostJson 发送 POST JSON 请求（自动设置 Content-Type）。
func (sp *Spider) PostJson(strUrl, strJsonData string, opts ...Option) *Response {
	ro := newRequestOptions(sp, opts...)
	setHeader(ro.headers, "Content-Type", "application/json;charset=UTF-8")
	setHeader(ro.headers, "Accept", "application/json, text/plain, */*")
	return sp.send("POST", strUrl, []byte(strJsonData), nil, -1, ro)
}

// PostBytes 发送 POST 字节请求体（如二进制数据），Content-Type 由调用方通过 OptHeader 指定。
func (sp *Spider) PostBytes(strUrl string, data []byte, opts ...Option) *Response {
	return sp.send("POST", strUrl, data, nil, -1, newRequestOptions(sp, opts...))
}

// Put 发送 PUT 请求（表单）。
func (sp *Spider) Put(strUrl, strPostData string, opts ...Option) *Response {
	ro := newRequestOptions(sp, opts...)
	setHeader(ro.headers, "Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	return sp.send("PUT", strUrl, []byte(strPostData), nil, -1, ro)
}

// PutJson 发送 PUT JSON 请求。
func (sp *Spider) PutJson(strUrl, strJsonData string, opts ...Option) *Response {
	ro := newRequestOptions(sp, opts...)
	setHeader(ro.headers, "Content-Type", "application/json;charset=UTF-8")
	setHeader(ro.headers, "Accept", "application/json, text/plain, */*")
	return sp.send("PUT", strUrl, []byte(strJsonData), nil, -1, ro)
}

// Patch 发送 PATCH 请求（表单）。
func (sp *Spider) Patch(strUrl, strPostData string, opts ...Option) *Response {
	ro := newRequestOptions(sp, opts...)
	setHeader(ro.headers, "Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	return sp.send("PATCH", strUrl, []byte(strPostData), nil, -1, ro)
}

// PatchJson 发送 PATCH JSON 请求。
func (sp *Spider) PatchJson(strUrl, strJsonData string, opts ...Option) *Response {
	ro := newRequestOptions(sp, opts...)
	setHeader(ro.headers, "Content-Type", "application/json;charset=UTF-8")
	setHeader(ro.headers, "Accept", "application/json, text/plain, */*")
	return sp.send("PATCH", strUrl, []byte(strJsonData), nil, -1, ro)
}

// Delete 发送 DELETE 请求。
func (sp *Spider) Delete(strUrl string, opts ...Option) *Response {
	return sp.send("DELETE", strUrl, nil, nil, -1, newRequestOptions(sp, opts...))
}

// DeleteJson 发送 DELETE 请求并携带 JSON 请求体。
func (sp *Spider) DeleteJson(strUrl, strJsonData string, opts ...Option) *Response {
	ro := newRequestOptions(sp, opts...)
	setHeader(ro.headers, "Content-Type", "application/json;charset=UTF-8")
	setHeader(ro.headers, "Accept", "application/json, text/plain, */*")
	return sp.send("DELETE", strUrl, []byte(strJsonData), nil, -1, ro)
}

// Head 发送 HEAD 请求（仅获取响应头，轻量探针）。
func (sp *Spider) Head(strUrl string, opts ...Option) *Response {
	return sp.send("HEAD", strUrl, nil, nil, -1, newRequestOptions(sp, opts...))
}

// Options 发送 OPTIONS 请求。
func (sp *Spider) Options(strUrl string, opts ...Option) *Response {
	return sp.send("OPTIONS", strUrl, nil, nil, -1, newRequestOptions(sp, opts...))
}

// Do 发送任意方法请求（method 大小写不敏感），data 为请求体（可空）。
func (sp *Spider) Do(method, strUrl, data string, opts ...Option) *Response {
	var body []byte
	if data != "" {
		body = []byte(data)
	}
	return sp.send(method, strUrl, body, nil, -1, newRequestOptions(sp, opts...))
}

// Send 流式发送请求：支持任意 io.Reader 作为请求体（大文件上传）。
// contentLength 为已知总长度（未知传 -1，将使用分块传输编码）。
func (sp *Spider) Send(method, strUrl string, bodyReader io.Reader, contentLength int64, opts ...Option) *Response {
	return sp.send(method, strUrl, nil, bodyReader, contentLength, newRequestOptions(sp, opts...))
}

// GetBase64Image 获取图片并返回 Base64 字符串。
func (sp *Spider) GetBase64Image(strUrl string, opts ...Option) (*Response, string) {
	res := sp.Get(strUrl, opts...)
	return res, base64.StdEncoding.EncodeToString(res.GetBytes())
}

// GetBase64ImageSrc 获取图片并返回可直接用于 img src 的 Data URI（data:image/...;base64,xxx）。
func (sp *Spider) GetBase64ImageSrc(strUrl string, opts ...Option) (*Response, string) {
	res, b64 := sp.GetBase64Image(strUrl, opts...)
	if res.GetErr() == nil {
		contentType := res.GetResHeader().Get("Content-Type")
		b64 = "data:" + contentType + ";base64," + b64
	}
	return res, b64
}

// DownloadFile 下载文件到本地，带下载进度回调（OptOnDownloadProgress）。
// 支持 OptResume(true) 断点续传：本地已有部分文件时从已下载字节处继续（服务器需支持 Range）。
// 返回 *DownloadResult 包含状态码、保存路径、字节数与错误。
func (sp *Spider) DownloadFile(strUrl, savePath string, opts ...Option) *DownloadResult {
	return downloadFile(sp, strUrl, savePath, newRequestOptions(sp, opts...))
}

// UploadFile 以 multipart/form-data 上传文件，带上传进度回调（OptOnUploadProgress）。
//
// fieldName 为表单文件字段名；extraFields 为附加普通表单字段（可 nil）。
// 内部精确计算请求体总长度并以 Content-Length 发送（兼容绝大多数服务器）。
func (sp *Spider) UploadFile(strUrl, fieldName, filePath string, extraFields map[string]string, opts ...Option) *Response {
	return uploadMultipartFile(sp, strUrl, fieldName, filePath, extraFields, newRequestOptions(sp, opts...))
}

// GetCookieJson 包级方法：将 "k=v;k2=v2" 格式 Cookie 转为可导入 Chrome EditThisCookie 插件的 JSON。
func GetCookieJson(strUrl, strCookie string) string { return cookieJson(strUrl, strCookie) }
