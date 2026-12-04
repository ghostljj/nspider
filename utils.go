package nspider

import (
	"crypto/x509"
	"net"
	"os"
)

// LoadCA 从字节加载 CA 证书池。
func LoadCA(caBytes []byte) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caBytes)
	return pool
}

// LoadCAFile 从文件加载 CA 证书池。读取失败返回错误（不再 panic）。
func LoadCAFile(caFile string) (*x509.CertPool, error) {
	data, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	return LoadCA(data), nil
}

// isIPAddress 判断字符串是否为 IP 地址（支持带端口的 host:port 形式）。
func isIPAddress(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return net.ParseIP(host) != nil
}
