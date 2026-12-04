// Package upstream supervises the vendor API sidecars the gateway depends on.
//
// The NetEase integration runs NeteaseCloudMusicApiEnhanced/api-enhanced as a
// Node.js child process; the Go gateway owns its lifecycle so `saku` is a
// single command to start. The same supervisor will host future vendor
// services (QQ 音乐、Spotify …) with a different options block.
package upstream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
)

// Options configures one supervised sidecar.
type Options struct {
	// Name is a short component label used in logs and status output.
	Name string
	// Dir is the working directory of the Node.js project.
	Dir string
	// Script is the entrypoint file inside Dir.
	Script string
	// Args 是插在 Script 之前的解释器参数，例如 ts-node 的
	// ["-r","ts-node/register/transpile-only"]。
	Args []string
	// NodeBin is the interpreter (node / node.exe / pnpm / bun).
	NodeBin string
	// Port is injected as PORT when the process is spawned.
	Port int
	// BaseURL is the HTTP root the gateway calls.
	BaseURL string
	// AutoStart spawns the process when it is not already answering.
	AutoStart bool
	// HealthPath is probed to decide readiness ("/" for api-enhanced).
	HealthPath string
	// StartTimeout bounds the readiness wait after spawning.
	StartTimeout time.Duration
	// Env holds extra environment variables for the child process.
	Env map[string]string
	// Log receives child stdout/stderr and lifecycle events.
	Log *slog.Logger
}

// Status is a snapshot for /healthz and /api/v1/providers.
type Status struct {
	Name      string `json:"name"`
	BaseURL   string `json:"baseUrl"`
	Managed   bool   `json:"managed"`
	Healthy   bool   `json:"healthy"`
	PID       int    `json:"pid,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

// Sidecar owns at most one child process.
type Sidecar struct {
	opts Options
	log  *slog.Logger

	mu      sync.Mutex
	cmd     *exec.Cmd
	exited  chan struct{}
	lastErr error
}

// New validates options and returns a supervisor. It does not start anything.
func New(opts Options) (*Sidecar, error) {
	if opts.Name == "" {
		return nil, errors.New("upstream: sidecar name is required")
	}
	if opts.BaseURL == "" {
		return nil, fmt.Errorf("upstream %s: base url is required", opts.Name)
	}
	if _, err := url.Parse(opts.BaseURL); err != nil {
		return nil, fmt.Errorf("upstream %s: invalid base url: %w", opts.Name, err)
	}
	if opts.HealthPath == "" {
		opts.HealthPath = "/"
	}
	if opts.StartTimeout <= 0 {
		opts.StartTimeout = 45 * time.Second
	}
	if opts.NodeBin == "" {
		opts.NodeBin = "node"
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	return &Sidecar{opts: opts, log: opts.Log.With("sidecar", opts.Name)}, nil
}

// Name returns the component label.
func (s *Sidecar) Name() string { return s.opts.Name }

// BaseURL returns the configured HTTP root.
func (s *Sidecar) BaseURL() string { return s.opts.BaseURL }

// Healthy probes the sidecar with a short timeout.
func (s *Sidecar) Healthy(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	target := strings.TrimRight(s.opts.BaseURL, "/") + s.opts.HealthPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode < 500
}

// Status reports the current supervision state.
func (s *Sidecar) Status(ctx context.Context) Status {
	s.mu.Lock()
	managed := s.cmd != nil && s.cmd.Process != nil
	pid := 0
	if managed {
		pid = s.cmd.Process.Pid
	}
	lastErr := s.lastErr
	s.mu.Unlock()

	st := Status{
		Name:    s.opts.Name,
		BaseURL: s.opts.BaseURL,
		Managed: managed,
		Healthy: s.Healthy(ctx),
		PID:     pid,
	}
	if lastErr != nil {
		st.LastError = lastErr.Error()
	}
	return st
}

// Ensure makes the sidecar reachable, spawning it when needed and allowed.
func (s *Sidecar) Ensure(ctx context.Context) error {
	if s.Healthy(ctx) {
		s.log.Debug("sidecar already reachable", "base", s.opts.BaseURL)
		return nil
	}
	if !s.opts.AutoStart {
		return domain.NewError(http.StatusServiceUnavailable, domain.CodeUpstreamUnavailable,
			"%s 上游不可达（%s）。请手动启动，或设置 SAKU_%s_AUTOSTART=true", s.opts.Name, s.opts.BaseURL, strings.ToUpper(s.opts.Name))
	}
	if host := hostOf(s.opts.BaseURL); !isLoopback(host) {
		return domain.NewError(http.StatusServiceUnavailable, domain.CodeUpstreamUnavailable,
			"%s 上游 %s 不是本机地址，无法由网关拉起，请自行启动", s.opts.Name, s.opts.BaseURL)
	}
	if err := s.Start(ctx); err != nil {
		return err
	}
	return s.WaitReady(ctx)
}

// Start spawns the child process. It is a no-op when the process is running.
func (s *Sidecar) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.cmd != nil && s.cmd.Process != nil && s.exited != nil {
		select {
		case <-s.exited:
			s.cmd = nil
		default:
			s.mu.Unlock()
			return nil // already running
		}
	}
	s.mu.Unlock()

	dir, err := filepath.Abs(s.opts.Dir)
	if err != nil {
		return domain.WrapError(http.StatusInternalServerError, domain.CodeInternal, err, "解析 sidecar 目录失败")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return domain.NewError(http.StatusServiceUnavailable, domain.CodeUpstreamUnavailable,
			"%s sidecar 目录不存在：%s", s.opts.Name, dir)
	}
	scriptPath := filepath.Join(dir, s.opts.Script)
	if _, err := os.Stat(scriptPath); err != nil {
		return domain.NewError(http.StatusServiceUnavailable, domain.CodeUpstreamUnavailable,
			"%s sidecar 入口不存在：%s（先执行 npm install）", s.opts.Name, scriptPath)
	}

	args := make([]string, 0, len(s.opts.Args)+1)
	args = append(args, s.opts.Args...)
	args = append(args, s.opts.Script)
	cmd := exec.Command(s.opts.NodeBin, args...)
	cmd.Dir = dir
	cmd.Env = s.childEnv()

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return domain.WrapError(http.StatusInternalServerError, domain.CodeInternal, err, "无法接管 sidecar stdout")
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return domain.WrapError(http.StatusInternalServerError, domain.CodeInternal, err, "无法接管 sidecar stderr")
	}

	s.log.Info("starting sidecar", "cmd", s.opts.NodeBin+" "+s.opts.Script, "dir", dir, "port", s.opts.Port)
	if err := cmd.Start(); err != nil {
		return domain.WrapError(http.StatusServiceUnavailable, domain.CodeUpstreamUnavailable, err,
			"启动 %s sidecar 失败（检查 node 是否可用）", s.opts.Name)
	}

	exited := make(chan struct{})
	s.mu.Lock()
	s.cmd = cmd
	s.exited = exited
	s.lastErr = nil
	s.mu.Unlock()

	go func() {
		s.stream("stdout", stdout)
	}()
	go func() {
		s.stream("stderr", stderr)
	}()
	go func() {
		err := cmd.Wait()
		s.mu.Lock()
		s.lastErr = err
		if s.cmd == cmd {
			s.cmd = nil
		}
		s.mu.Unlock()
		close(exited)
		if err != nil {
			s.log.Warn("sidecar exited", "err", err)
		} else {
			s.log.Info("sidecar exited")
		}
	}()

	return nil
}

// WaitReady polls until the sidecar answers or the deadline expires.
func (s *Sidecar) WaitReady(ctx context.Context) error {
	deadline := time.Now().Add(s.opts.StartTimeout)
	for {
		if s.Healthy(ctx) {
			s.log.Info("sidecar ready", "base", s.opts.BaseURL)
			return nil
		}
		if time.Now().After(deadline) {
			return domain.NewError(http.StatusServiceUnavailable, domain.CodeUpstreamUnavailable,
				"%s sidecar 在 %s 内未就绪（%s）", s.opts.Name, s.opts.StartTimeout, s.opts.BaseURL)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

// Stop terminates the child process (and its tree on Windows).
func (s *Sidecar) Stop() {
	s.mu.Lock()
	cmd := s.cmd
	exited := s.exited
	if cmd == nil || cmd.Process == nil {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	s.log.Info("stopping sidecar", "pid", cmd.Process.Pid)
	killTree(cmd.Process)
	if exited != nil {
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			s.log.Warn("sidecar did not exit in time")
		}
	}

	s.mu.Lock()
	if s.cmd == cmd {
		s.cmd = nil
	}
	s.mu.Unlock()
}

func (s *Sidecar) childEnv() []string {
	env := os.Environ()
	overrides := map[string]string{
		"PORT":     strconv.Itoa(s.opts.Port),
		"HOST":     "127.0.0.1",
		"NODE_ENV": "production",
	}
	for k, v := range s.opts.Env {
		overrides[k] = v
	}
	// Drop the same keys from the inherited environment so overrides win.
	filtered := env[:0]
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if _, ok := overrides[key]; ok {
			continue
		}
		filtered = append(filtered, kv)
	}
	for k, v := range overrides {
		filtered = append(filtered, k+"="+v)
	}
	return filtered
}

func (s *Sidecar) stream(stream string, r io.ReadCloser) {
	defer r.Close()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if stream == "stderr" {
			s.log.Warn("sidecar stderr", "line", line)
			continue
		}
		s.log.Info("sidecar", "line", line)
	}
}

func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func isLoopback(host string) bool {
	if host == "localhost" || host == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func killTree(p *os.Process) {
	if p == nil {
		return
	}
	if goruntime.GOOS == "windows" {
		// node may spawn workers; /T kills the tree.
		_ = exec.Command("taskkill", "/PID", strconv.Itoa(p.Pid), "/T", "/F").Run()
		return
	}
	_ = p.Kill()
}
