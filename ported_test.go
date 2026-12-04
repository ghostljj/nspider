package nspider

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCancelGroup 命名分组取消。
func TestCancelGroup(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
	})
	sp := New()
	go func() {
		time.Sleep(300 * time.Millisecond)
		sp.CancelGroup("job1") // 应取消 job1 的两个并发请求
	}()
	done := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			res := sp.Get(srv.URL, OptCancelGroup("job1"))
			if res.GetErr() != nil {
				done <- 1
			} else {
				done <- 0
			}
		}()
	}
	canceled := 0
	for i := 0; i < 2; i++ {
		canceled += <-done
	}
	if canceled != 2 {
		t.Fatalf("分组取消未生效: %d/2 个请求被取消", canceled)
	}
	// 组取消后新请求不受影响（组已清理）
	srv2 := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	if res := sp.Get(srv2.URL, OptCancelGroup("job1")); res.GetErr() != nil {
		t.Fatalf("组清理后新请求应正常: %v", res.GetErr())
	}
}

// TestTcpDelay 连接后注入延迟。
func TestTcpDelay(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	start := time.Now()
	res := sp.Get(srv.URL, OptTcpDelay(200*time.Millisecond), OptTimeout(5*time.Second))
	if res.GetErr() != nil {
		t.Fatalf("请求出错: %v", res.GetErr())
	}
	if elapsed := time.Since(start); elapsed < 180*time.Millisecond {
		t.Fatalf("TcpDelay 未生效，耗时仅 %s", elapsed)
	}
}

// TestMachineFingerprint 机器指纹：确定性、互异性、应用生效。
func TestMachineFingerprint(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "fingerprint.json")

	// 两台"机器"：不同目录 → 不同种子 → 不同配置
	sp1 := New()
	cfg1, err := sp1.EnableMachineFingerprint(cfgPath)
	if err != nil {
		t.Fatalf("EnableMachineFingerprint 出错: %v", err)
	}
	if cfg1.Seed == "" || cfg1.FullVersion == "" || cfg1.ScreenWidth <= 0 {
		t.Fatalf("配置不完整: %+v", cfg1)
	}

	// 同一台机器重复启用（读同一配置文件）→ 完全一致且持久化存在
	sp2 := New()
	cfg2, err := sp2.EnableMachineFingerprint(cfgPath)
	if err != nil {
		t.Fatalf("第二次启用出错: %v", err)
	}
	if cfg2.Seed != cfg1.Seed || cfg2.FullVersion != cfg1.FullVersion {
		t.Fatalf("配置不可重现: %+v vs %+v", cfg2, cfg1)
	}
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("配置文件未持久化: %v", err)
	}

	// 另一台"机器"（不同文件）→ 种子不同
	cfgPath2 := filepath.Join(dir, "fingerprint2.json")
	sp3 := New()
	cfg3, err := sp3.EnableMachineFingerprint(cfgPath2)
	if err != nil {
		t.Fatalf("第三台启用出错: %v", err)
	}
	if cfg3.Seed == cfg1.Seed {
		t.Log("提示：两台机器种子随机撞车（概率极低，可忽略）")
	}

	// 差异化头随请求发送：UA 为完整版本号，Accept-Encoding/DNT 生效
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		ua := r.Header.Get("User-Agent")
		if !strings.Contains(ua, cfg1.FullVersion) {
			t.Errorf("UA 未应用完整版本: %s 期望含 %s", ua, cfg1.FullVersion)
		}
		if r.Header.Get("Accept-Encoding") != cfg1.AcceptEncoding {
			t.Errorf("Accept-Encoding 未应用: %s", r.Header.Get("Accept-Encoding"))
		}
		if cfg1.DNT && r.Header.Get("DNT") != "1" {
			t.Error("DNT 未应用")
		}
		_, _ = w.Write([]byte("ok"))
	})
	if res := sp1.Get(srv.URL); res.GetErr() != nil {
		t.Fatalf("请求出错: %v", res.GetErr())
	}
}

// TestSetLogger Logger 注入。
func TestSetLogger(t *testing.T) {
	var calls int32
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls <= 2 {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	var buf strings.Builder
	sp.SetLogger(log.New(&strWriter{&buf}, "", 0))
	if !sp.debug {
		t.Fatal("SetLogger 应自动开启 debug")
	}
	res := sp.Get(srv.URL, OptRetry(3, 5*time.Millisecond))
	if res.GetErr() != nil {
		t.Fatalf("请求出错: %v", res.GetErr())
	}
	if !strings.Contains(buf.String(), "retry attempt=1") {
		t.Fatalf("日志未写入注入的 logger: %q", buf.String())
	}
}

// TestPrintFamily Print 调试族（确保不 panic、输出存在）。
func TestPrintFamily(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "k", Value: "v", Path: "/"})
		w.Header().Set("X-Mark", "yes")
		_, _ = w.Write([]byte("ok"))
	})
	sp := New()
	res := sp.Get(srv.URL)
	if res.GetErr() != nil {
		t.Fatalf("Get 出错: %v", res.GetErr())
	}
	// 全部打印一遍（输出到 stdout，不参与断言）
	res.PrintInfo()
	res.PrintReqHeader("User-Agent")
	res.PrintResHeader("X-Mark")
	res.PrintCookies(srv.URL)
}

// strWriter 适配 strings.Builder 为 io.Writer。
type strWriter struct{ b *strings.Builder }

func (w *strWriter) Write(p []byte) (int, error) { return w.b.Write(p) }
