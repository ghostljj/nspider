package nspider

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// MachineConfig 机器指纹差异化配置（持久化到 JSON，可重现）。
type MachineConfig struct {
	Seed           string `json:"seed"`            // 随机种子（确定性生成全部特征）
	FullVersion    string `json:"full_version"`    // Chrome 完整版本号（如 158.0.6261.94）
	ScreenWidth    int    `json:"screen_width"`    // 屏幕分辨率宽
	ScreenHeight   int    `json:"screen_height"`   // 屏幕分辨率高
	AcceptEncoding string `json:"accept_encoding"` // 压缩编码组合
	DNT            bool   `json:"dnt"`             // Do Not Track
	AcceptLanguage string `json:"accept_language"` // 首选语言
	UA             string `json:"ua"`              // 应用后的完整 UA
}

// Chrome 158 家族的 6 个候选完整版本号（build 差异化）。
var chromeFullVersions = []string{
	"158.0.6261.57",
	"158.0.6261.94",
	"158.0.6261.113",
	"158.0.6261.129",
	"158.0.6261.158",
	"158.0.6261.192",
}

// 8 种常见屏幕分辨率。
var screenResolutions = [][2]int{
	{1920, 1080}, {2560, 1440}, {1366, 768}, {1440, 900},
	{1600, 900}, {3840, 2160}, {1280, 720}, {1280, 800},
}

// 3 种压缩编码组合。
var encodingSets = []string{
	"gzip, deflate, br",
	"gzip, deflate, br, zstd",
	"gzip, deflate",
}

// 4 种语言组合。
var languageSets = []string{
	"zh-CN,zh;q=0.9",
	"zh-CN,zh;q=0.9,en;q=0.8",
	"en-US,en;q=0.9",
	"zh-TW,zh;q=0.9,en-US;q=0.8,en;q=0.7",
}

// loadOrCreateMachineConfig 加载或首次生成机器配置（确定性）。
func loadOrCreateMachineConfig(configPath string) (*MachineConfig, error) {
	if data, err := os.ReadFile(configPath); err == nil {
		var cfg MachineConfig
		if json.Unmarshal(data, &cfg) == nil && cfg.Seed != "" {
			// 兼容旧配置：补齐可能缺失的字段
			if cfg.UA == "" {
				applyDerivedFields(&cfg)
			}
			return &cfg, nil
		}
	}

	// 首次运行：生成随机种子并确定性派生全部特征
	seedBytes := make([]byte, 16)
	if _, err := rand.Read(seedBytes); err != nil {
		return nil, fmt.Errorf("生成种子失败: %w", err)
	}
	cfg := &MachineConfig{Seed: hex.EncodeToString(seedBytes)}
	applyDerivedFields(cfg)

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		return nil, fmt.Errorf("写入配置失败: %w", err)
	}
	return cfg, nil
}

// applyDerivedFields 由种子确定性派生全部差异化特征。
func applyDerivedFields(cfg *MachineConfig) {
	cfg.FullVersion = chromeFullVersions[pick(cfg.Seed, "version", len(chromeFullVersions))]
	res := screenResolutions[pick(cfg.Seed, "screen", len(screenResolutions))]
	cfg.ScreenWidth, cfg.ScreenHeight = res[0], res[1]
	cfg.AcceptEncoding = encodingSets[pick(cfg.Seed, "encoding", len(encodingSets))]
	cfg.DNT = pick(cfg.Seed, "dnt", 3) == 0 // 约 1/3 机器启用
	cfg.AcceptLanguage = languageSets[pick(cfg.Seed, "language", len(languageSets))]
	cfg.UA = replaceChromeVersion(uaChrome(OSWindows), cfg.FullVersion)
}

// pick 由种子+标签确定性选择 [0, n)。
func pick(seed, label string, n int) int {
	h := sha256.Sum256([]byte(seed + ":" + label))
	return (int(h[0])<<8 | int(h[1])) % n
}

// headers 返回机器差异化的请求头集合。
func (cfg *MachineConfig) headers() map[string]string {
	h := map[string]string{
		"Accept-Encoding": cfg.AcceptEncoding,
		"Accept-Language": cfg.AcceptLanguage,
	}
	if cfg.DNT {
		h["DNT"] = "1"
	}
	if cfg.ScreenWidth > 0 {
		h["Sec-CH-Viewport-Width"] = fmt.Sprint(cfg.ScreenWidth)
		h["Sec-CH-Viewport-Height"] = fmt.Sprint(cfg.ScreenHeight)
	}
	return h
}

// replaceChromeVersion 将 UA 中 Chrome/ 主版本后的完整版本号替换为 newVersion。
func replaceChromeVersion(ua, newVersion string) string {
	const token = "Chrome/"
	start := strings.Index(ua, token)
	if start < 0 {
		return ua
	}
	start += len(token)
	end := strings.Index(ua[start:], " ")
	if end < 0 {
		end = len(ua) - start
	}
	return ua[:start] + newVersion + ua[start+end:]
}

// applyMachineFingerprintHeaders 将机器差异化特征应用到请求（用户显式设置的头优先）。
func (sp *Spider) applyMachineFingerprintHeaders(httpReq *http.Request, ro *requestOptions) {
	if sp.machineFP == nil {
		return
	}
	_, userSetUA := ro.headers["User-Agent"]
	if !userSetUA && !ro.explicitUA {
		httpReq.Header.Set("User-Agent", sp.machineFP.UA)
	}
	for k, v := range sp.machineFP.headers() {
		if _, explicit := ro.headers[k]; !explicit {
			httpReq.Header.Set(k, v)
		}
	}
}
