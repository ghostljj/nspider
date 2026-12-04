package nspider

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enetx/surf"
)

// TestH3ModeSemantics H3 三态判定语义。
func TestH3ModeSemantics(t *testing.T) {
	sp := New()
	// 默认 Auto
	ro := newRequestOptions(sp)
	if ro.h3Mode != H3Auto || ro.http3 {
		t.Fatalf("默认应为 H3Auto 且不强制: mode=%d force=%v", ro.h3Mode, ro.http3)
	}
	// SetHTTP3(true) = Force（向后兼容）
	sp.SetHTTP3(true)
	ro = newRequestOptions(sp)
	if ro.h3Mode != H3Force || !ro.http3 {
		t.Fatalf("SetHTTP3(true) 应为 Force: mode=%d force=%v", ro.h3Mode, ro.http3)
	}
	// SetHTTP3(false) = Off（与 OptHTTP3(false) 对称；恢复 Auto 用 SetHTTP3Mode(H3Auto)）
	sp.SetHTTP3(false)
	ro = newRequestOptions(sp)
	if ro.h3Mode != H3Off {
		t.Fatalf("SetHTTP3(false) 应为 H3Off: mode=%d", ro.h3Mode)
	}
	// 恢复 Auto
	sp.SetHTTP3Mode(H3Auto)
	ro = newRequestOptions(sp)
	if ro.h3Mode != H3Auto || ro.http3 {
		t.Fatalf("SetHTTP3Mode(H3Auto) 未生效: mode=%d force=%v", ro.h3Mode, ro.http3)
	}
	// 显式 Off
	sp.SetHTTP3Mode(H3Off)
	ro = newRequestOptions(sp)
	if ro.h3Mode != H3Off || ro.http3 {
		t.Fatalf("H3Off 未生效: mode=%d force=%v", ro.h3Mode, ro.http3)
	}
	// 请求级覆盖
	ro = newRequestOptions(sp, OptHTTP3Mode(H3Force))
	if ro.h3Mode != H3Force || !ro.http3 {
		t.Fatalf("OptHTTP3Mode(H3Force) 未生效: mode=%d force=%v", ro.h3Mode, ro.http3)
	}
	ro = newRequestOptions(sp, OptHTTP3(false))
	if ro.h3Mode != H3Off {
		t.Fatalf("OptHTTP3(false) 应为 Off: mode=%d", ro.h3Mode)
	}
}

// TestAltSvcExpiry Alt-Svc ma= 有效期与过期清理。
func TestAltSvcExpiry(t *testing.T) {
	sp := New()

	// ma=3600 → 1 小时内有效
	sp.recordAltSvcFromResponse(&http.Response{
		Header:  http.Header{"Alt-Svc": []string{`h3=":443"; ma=3600`}},
		Request: &http.Request{URL: mustParseURL("https://a.example.com")},
	})
	if sp.altSvcGet("a.example.com") != ":443" {
		t.Fatal("有效期内应可查到")
	}

	// ma 超大值封顶 7 天（能查到即可，验证不 panic）
	sp.recordAltSvcFromResponse(&http.Response{
		Header:  http.Header{"Alt-Svc": []string{`h3=":443"; ma=999999999`}},
		Request: &http.Request{URL: mustParseURL("https://b.example.com")},
	})
	if sp.altSvcGet("b.example.com") != ":443" {
		t.Fatal("超大 ma 应封顶后仍有效")
	}

	// 手动构造已过期条目 → 查询返回空并清理
	sp.altSvcSet("c.example.com", ":443", time.Now().Add(-time.Second))
	if got := sp.altSvcGet("c.example.com"); got != "" {
		t.Fatalf("过期宣告应返回空: %q", got)
	}
	// 无有效期（会话级）→ 一直有效
	sp.altSvcSet("d.example.com", ":443", time.Time{})
	if sp.altSvcGet("d.example.com") != ":443" {
		t.Fatal("无有效期宣告应一直有效")
	}
}

// TestH3Hook H3 注入钩子（整装升级预留口）。
func TestH3Hook(t *testing.T) {
	sp := New()
	sp.SetFingerprint(BrowserChromeStable)

	var hookCalls atomic.Int32
	sp.SetHTTP3Hook(func(b *surf.Builder) *surf.Builder {
		hookCalls.Add(1)
		return b
	})

	sp.SetHTTP3(true)
	ro := newRequestOptions(sp)
	if !ro.http3 {
		t.Fatal("Force 模式未生效")
	}
	// 离线构建 Surf 客户端验证钩子链路完整（Build 不发起网络请求）
	c, err := buildSurfClient(sp, ro)
	if err != nil {
		t.Fatalf("带钩子构建 Surf 客户端失败: %v", err)
	}
	if c == nil {
		t.Fatal("客户端为 nil")
	}
	if hookCalls.Load() != 1 {
		t.Fatalf("H3 钩子未被调用: %d", hookCalls.Load())
	}
}
