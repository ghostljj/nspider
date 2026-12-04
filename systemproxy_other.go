//go:build !windows

package nspider

// SetSystemProxy 读取 Windows 系统代理——仅 Windows 平台支持。
// 非 Windows 平台调用返回错误；请改用 SetProxy / SetProxyAuto。
func (sp *Spider) SetSystemProxy() error {
	return errSystemProxyNotSupported
}

var errSystemProxyNotSupported = &persistError{"SetSystemProxy 仅支持 Windows 平台，请使用 SetProxy 或 SetProxyAuto"}
