package nspider

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
)

// uploadMultipartFile multipart 文件上传实现：
// 使用固定 boundary 先预写一遍精确计算请求体总长度，
// 再经管道流式写出并包裹上传进度读取器（以 Content-Length 发送，兼容绝大多数服务器）。
func uploadMultipartFile(sp *Spider, strUrl, fieldName, filePath string, extraFields map[string]string, ro *requestOptions) *Response {
	file, err := os.Open(filePath)
	if err != nil {
		res := newResponse(sp)
		res.err = fmt.Errorf("打开上传文件失败: %w", err)
		res.resBytes = []byte(res.err.Error())
		return res
	}
	defer file.Close()

	fi, err := file.Stat()
	if err != nil {
		res := newResponse(sp)
		res.err = fmt.Errorf("读取文件信息失败: %w", err)
		res.resBytes = []byte(res.err.Error())
		return res
	}
	fileSize := fi.Size()
	fileName := filepath.Base(filePath)

	// 固定 boundary，保证预写与真实请求长度一致
	boundary, err := randomBoundary()
	if err != nil {
		res := newResponse(sp)
		res.err = fmt.Errorf("生成 boundary 失败: %w", err)
		res.resBytes = []byte(res.err.Error())
		return res
	}

	// 预写计算精确的请求体总长度
	total := multipartTotalLength(boundary, fieldName, fileName, fileSize, extraFields)

	// 真实请求体：管道 + 后台写出
	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	if err := writer.SetBoundary(boundary); err != nil {
		_ = pw.Close()
		res := newResponse(sp)
		res.err = err
		res.resBytes = []byte(err.Error())
		return res
	}
	go func() {
		var uploadErr error
		defer func() {
			if uploadErr != nil {
				_ = pw.CloseWithError(uploadErr)
			} else {
				_ = pw.Close()
			}
		}()
		for k, v := range extraFields {
			if err := writer.WriteField(k, v); err != nil {
				uploadErr = err
				return
			}
		}
		part, err := writer.CreateFormFile(fieldName, fileName)
		if err != nil {
			uploadErr = err
			return
		}
		if _, err = io.Copy(part, file); err != nil {
			uploadErr = err
			return
		}
		if err = writer.Close(); err != nil {
			uploadErr = err
		}
	}()

	// Content-Type 由 multipart writer 决定；进度回调由 send 核心的 progressReader 触发
	ro.headers["Content-Type"] = writer.FormDataContentType()
	return sp.send("POST", strUrl, nil, pr, total, ro)
}

// multipartTotalLength 以相同 boundary 预写 multipart 内容到计数器，得到精确总字节数。
func multipartTotalLength(boundary, fieldName, fileName string, fileSize int64, extraFields map[string]string) int64 {
	counter := &countingWriter{}
	w := multipart.NewWriter(counter)
	_ = w.SetBoundary(boundary)
	for k, v := range extraFields {
		_ = w.WriteField(k, v)
	}
	part, _ := w.CreateFormFile(fieldName, fileName)
	_, _ = copyN(part, zeroReader{}, fileSize)
	_ = w.Close()
	return counter.n
}

// randomBoundary 生成随机 multipart boundary。
func randomBoundary() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// zeroReader 恒定返回零字节的读取器（用于预写占位文件内容）。
type zeroReader struct{}

// Read 实现 io.Reader。
func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

// countingWriter 计数写入器。
type countingWriter struct {
	n int64
}

// Write 实现 io.Writer。
func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// copyN 便捷包装。
func copyN(dst io.Writer, src io.Reader, n int64) (int64, error) {
	return io.Copy(dst, io.LimitReader(src, n))
}
