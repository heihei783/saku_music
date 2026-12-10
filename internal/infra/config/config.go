// Package config loads the gateway configuration from the environment
// (optionally seeded from a .env file in the working directory).
//
// Every key is prefixed with SAKU_ so a single .env can host several services.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// EnvPrefix is prepended to every configuration key.
const EnvPrefix = "SAKU_"

// Config is the fully resolved runtime configuration.
type Config struct {
	// Addr is the listen address of the gateway, e.g. 127.0.0.1:18760.
	Addr string
	// DataDir holds persisted session state.
	DataDir string
	// SessionTTL bounds how long an idle browser/app session is kept.
	SessionTTL time.Duration
	// LogLevel is one of debug, info, warn, error.
	LogLevel string
	// LogFile, when set, receives a copy of every log line (append mode).
	LogFile string
	// MaxRawBody caps proxied raw-upstream request bodies.
	MaxRawBody int64
	// CookieSecure forces the Secure attribute on the session cookie (HTTPS 反代部署).
	CookieSecure bool
	// AllowedOrigins 是 CORS 白名单；为空时只允许本机回环地址。
	AllowedOrigins []string
	// AutoOpen 控制网关启动后是否自动在默认浏览器打开 saku studio（SAKU_AUTO_OPEN，默认 true）。
	AutoOpen bool
	// Netease configures the 网易云音乐 (api-enhanced) upstream.
	Netease NeteaseConfig
	// Kugou configures the 酷狗 sidecar (MakcRe/KuGouMusicApi).
	// RealIP 在酷狗侧不使用。
	Kugou NeteaseConfig
	// QQ configures the QQ 音乐 sidecar (@yakult-green-tea/qq-music-api).
	QQ NeteaseConfig
}

// NeteaseConfig describes how the gateway reaches NeteaseCloudMusicApiEnhanced.
type NeteaseConfig struct {
	// BaseURL is the HTTP root of the api-enhanced sidecar.
	BaseURL string
	// AutoStart spawns the sidecar when it is not already listening.
	AutoStart bool
	// Dir is the working directory that contains the launcher script.
	Dir string
	// Script is the launcher entrypoint inside Dir.
	Script string
	// NodeBin is the node interpreter used to spawn the sidecar.
	NodeBin string
	// Port is injected as PORT when the gateway spawns the sidecar.
	Port int
	// StartTimeout bounds how long startup waits for /health.
	StartTimeout time.Duration
	// RequestTimeout bounds a single upstream call.
	RequestTimeout time.Duration
	// RealIP, when set, is forwarded as realIP to every upstream call
	// (中国 IP 直连才能拿到完整搜索结果/免登录接口).
	RealIP string
}

// SessionStorePath is the JSON file backing the session store.
func (c Config) SessionStorePath() string {
	return filepath.Join(c.DataDir, "sessions.json")
}

// Load reads configuration from the environment. It creates DataDir when
// missing and validates anything that must be valid before the gateway boots.
func Load() (Config, error) {
	cfg := Config{
		Addr:           envString("ADDR", "127.0.0.1:18760"),
		DataDir:        resolveDataDir(),
		SessionTTL:     envDuration("SESSION_TTL", 30*24*time.Hour),
		LogLevel:       strings.ToLower(envString("LOG_LEVEL", "info")),
		LogFile:        envString("LOG_FILE", ""),
		MaxRawBody:     envBytes("MAX_RAW_BODY", 16<<20),
		CookieSecure:   envBool("COOKIE_SECURE", false),
		AllowedOrigins: splitList(envString("ALLOWED_ORIGINS", "")),
		AutoOpen:       envBool("AUTO_OPEN", true),
	}

	port := envInt("NETEASE_PORT", 18761)
	baseURL, baseSet := lookupString("NETEASE_BASE_URL")
	if baseURL == "" {
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
		baseSet = false
	}
	cfg.Netease = NeteaseConfig{
		BaseURL:        strings.TrimRight(baseURL, "/"),
		AutoStart:      envBool("NETEASE_AUTOSTART", !baseSet),
		Dir:            envString("NETEASE_DIR", filepath.Join("deploy", "netease")),
		Script:         envString("NETEASE_SCRIPT", "app.js"),
		NodeBin:        envString("NODE_BIN", "node"),
		Port:           port,
		StartTimeout:   envDuration("NETEASE_START_TIMEOUT", 45*time.Second),
		RequestTimeout: envDuration("NETEASE_REQUEST_TIMEOUT", 20*time.Second),
		RealIP:         envString("NETEASE_REAL_IP", ""),
	}

	// 酷狗 sidecar（MakcRe/KuGouMusicApi）：扫码、短信登录、用户信息都靠它。
	kugouPort := envInt("KUGOU_PORT", 18762)
	kugouBase, kugouSet := lookupString("KUGOU_BASE_URL")
	if kugouBase == "" {
		kugouBase = fmt.Sprintf("http://127.0.0.1:%d", kugouPort)
		kugouSet = false
	}
	cfg.Kugou = NeteaseConfig{
		BaseURL:        strings.TrimRight(kugouBase, "/"),
		AutoStart:      envBool("KUGOU_AUTOSTART", !kugouSet),
		Dir:            envString("KUGOU_DIR", filepath.Join("deploy", "kugou")),
		Script:         envString("KUGOU_SCRIPT", "app.js"),
		NodeBin:        envString("NODE_BIN", "node"),
		Port:           kugouPort,
		StartTimeout:   envDuration("KUGOU_START_TIMEOUT", 60*time.Second),
		RequestTimeout: envDuration("KUGOU_REQUEST_TIMEOUT", 20*time.Second),
	}

	// QQ 音乐 sidecar：扫码/资料都靠它（ts-node 直接跑 src/app.ts）。
	qqPort := envInt("QQ_PORT", 18763)
	qqBase, qqSet := lookupString("QQ_BASE_URL")
	if qqBase == "" {
		qqBase = fmt.Sprintf("http://127.0.0.1:%d", qqPort)
		qqSet = false
	}
	cfg.QQ = NeteaseConfig{
		BaseURL:        strings.TrimRight(qqBase, "/"),
		AutoStart:      envBool("QQ_AUTOSTART", !qqSet),
		Dir:            envString("QQ_DIR", filepath.Join("deploy", "qq")),
		Script:         envString("QQ_SCRIPT", "src/app.ts"),
		NodeBin:        envString("NODE_BIN", "node"),
		Port:           qqPort,
		StartTimeout:   envDuration("QQ_START_TIMEOUT", 90*time.Second),
		RequestTimeout: envDuration("QQ_REQUEST_TIMEOUT", 25*time.Second),
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return Config{}, fmt.Errorf("config: create data dir %q: %w", cfg.DataDir, err)
	}
	return cfg, nil
}

// Validate checks invariants that would otherwise fail later and less clearly.
func (c Config) Validate() error {
	if strings.TrimSpace(c.Addr) == "" {
		return errors.New("config: SAKU_ADDR must not be empty")
	}
	for name, sidecar := range map[string]NeteaseConfig{
		"SAKU_NETEASE_BASE_URL": c.Netease,
		"SAKU_KUGOU_BASE_URL":   c.Kugou,
		"SAKU_QQ_BASE_URL":      c.QQ,
	} {
		if strings.TrimSpace(sidecar.BaseURL) == "" {
			continue
		}
		u, err := url.Parse(sidecar.BaseURL)
		if err != nil {
			return fmt.Errorf("config: %s is not a URL: %w", name, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("config: %s must be http(s), got %q", name, u.Scheme)
		}
		if u.Host == "" {
			return fmt.Errorf("config: %s is missing a host: %q", name, sidecar.BaseURL)
		}
	}
	for name, port := range map[string]int{
		"SAKU_NETEASE_PORT": c.Netease.Port,
		"SAKU_KUGOU_PORT":   c.Kugou.Port,
		"SAKU_QQ_PORT":      c.QQ.Port,
	} {
		if port < 1 || port > 65535 {
			return fmt.Errorf("config: %s must be 1-65535, got %d", name, port)
		}
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("config: SAKU_LOG_LEVEL must be debug|info|warn|error, got %q", c.LogLevel)
	}
	if c.SessionTTL <= 0 {
		return errors.New("config: SAKU_SESSION_TTL must be positive")
	}
	return nil
}

// LoadDotEnv seeds the process environment from a KEY=VALUE file. Existing
// variables always win, so a shell export overrides the file.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, unquote(strings.TrimSpace(value)))
	}
	return scanner.Err()
}

func unquote(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

func lookupString(key string) (string, bool) {
	v, ok := os.LookupEnv(EnvPrefix + key)
	return strings.TrimSpace(v), ok
}

// splitList 把逗号分隔的配置项拆成切片（去空、去空格）。
func splitList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func envString(key, def string) string {
	if v, ok := lookupString(key); ok && v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v, ok := lookupString(key)
	if !ok || v == "" {
		return def
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "y", "on":
		return true
	case "0", "false", "no", "n", "off":
		return false
	default:
		return def
	}
}

func envInt(key string, def int) int {
	v, ok := lookupString(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envDuration(key string, def time.Duration) time.Duration {
	v, ok := lookupString(key)
	if !ok || v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

func envBytes(key string, def int64) int64 {
	v, ok := lookupString(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

// resolveDataDir 决定会话快照放在哪里。
//
//  1. 显式 SAKU_DATA_DIR 优先；
//  2. 当前目录已有历史 .data/sessions.json 就继续用它（升级不丢登录）；
//  3. 否则落到"每用户"的配置目录，换工作目录 / 换个终端启动也不会掉会话。
func resolveDataDir() string {
	if v := strings.TrimSpace(envString("DATA_DIR", "")); v != "" {
		return expandHome(v)
	}
	if _, err := os.Stat(filepath.Join(".data", "sessions.json")); err == nil {
		if abs, err := filepath.Abs(".data"); err == nil {
			return abs
		}
		return ".data"
	}
	if dir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(dir) != "" {
		return filepath.Join(dir, "saku")
	}
	if abs, err := filepath.Abs(".data"); err == nil {
		return abs
	}
	return ".data"
}

// expandHome 把 ~/xxx 展开成用户目录，其余原样返回。
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
