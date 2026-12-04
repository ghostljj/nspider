package nspider

import (
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"strconv"
)

// LoadCA 从字节加载 CA 证书池。
func LoadCA(caBytes []byte) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caBytes)
	return pool
}

// LoadCAFile 从文件加载 CA 证书池。
func LoadCAFile(caFile string) *x509.CertPool {
	data, err := os.ReadFile(caFile)
	if err != nil {
		panic("nspider: 读取 CA 文件失败: " + err.Error())
	}
	return LoadCA(data)
}

// isIPAddress 判断字符串是否为 IP 地址（支持带端口的 host:port 形式）。
func isIPAddress(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return net.ParseIP(host) != nil
}

// println 简单输出（PrintInfo 使用）。
func println(args ...interface{}) {
	s := ""
	for i, a := range args {
		if i > 0 {
			s += " "
		}
		if str, ok := a.(string); ok {
			s += str
		} else {
			s += fmt.Sprint(a)
		}
	}
	fmt.Println(s)
}

// itoa int 转字符串。
func itoa(n int) string { return strconv.Itoa(n) }
