// Package httpx 是适配器共用的 HTTP 小工具：没有业务语义，只负责发请求、
// 解 gzip、拼 query、解析 JSONP。
package httpx

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// NewClient 返回适配器共用的 HTTP 客户端。
func NewClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
	}
}

// Request 描述一次上游调用。
type Request struct {
	Method  string
	URL     string
	Query   url.Values
	Form    url.Values
	Body    []byte
	Headers map[string]string
}

// Do 执行请求并返回响应体（gzip 透明解压）。
//
// 4xx 视为正常响应（平台常用 4xx 携带错误 JSON，例如网易云 -462 风控），
// 只有 5xx 与传输错误才算失败。
func Do(ctx context.Context, client *http.Client, spec Request) ([]byte, error) {
	target := spec.URL
	if len(spec.Query) > 0 {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + spec.Query.Encode()
	}

	var body io.Reader
	contentType := ""
	switch {
	case len(spec.Form) > 0:
		body = strings.NewReader(spec.Form.Encode())
		contentType = "application/x-www-form-urlencoded"
	case len(spec.Body) > 0:
		body = bytes.NewReader(spec.Body)
		contentType = "application/json"
	}
	if spec.Method == "" {
		spec.Method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, spec.Method, target, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Accept-Encoding", "gzip")
	for k, v := range spec.Headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", spec.Method, stripQuery(target), err)
	}
	defer resp.Body.Close()

	var reader io.Reader = resp.Body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		gz, gzErr := gzip.NewReader(resp.Body)
		if gzErr != nil {
			return nil, gzErr
		}
		defer gz.Close()
		reader = gz
	}
	payload, err := io.ReadAll(io.LimitReader(reader, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 500 {
		return payload, fmt.Errorf("%s %s: HTTP %d", spec.Method, stripQuery(target), resp.StatusCode)
	}
	return payload, nil
}

// DoHeaders 与 Do 相同，但额外返回响应头（Set-Cookie 等）。
func DoHeaders(ctx context.Context, client *http.Client, spec Request) ([]byte, http.Header, error) {
	target := spec.URL
	if len(spec.Query) > 0 {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + spec.Query.Encode()
	}
	var body io.Reader
	contentType := ""
	switch {
	case len(spec.Form) > 0:
		body = strings.NewReader(spec.Form.Encode())
		contentType = "application/x-www-form-urlencoded"
	case len(spec.Body) > 0:
		body = bytes.NewReader(spec.Body)
		contentType = "application/json"
	}
	if spec.Method == "" {
		spec.Method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, spec.Method, target, body)
	if err != nil {
		return nil, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Accept-Encoding", "gzip")
	for k, v := range spec.Headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%s %s: %w", spec.Method, stripQuery(target), err)
	}
	defer resp.Body.Close()
	var reader io.Reader = resp.Body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		gz, gzErr := gzip.NewReader(resp.Body)
		if gzErr != nil {
			return nil, resp.Header, gzErr
		}
		defer gz.Close()
		reader = gz
	}
	payload, readErr := io.ReadAll(io.LimitReader(reader, 32<<20))
	if readErr != nil {
		return nil, resp.Header, readErr
	}
	if resp.StatusCode >= 500 {
		return payload, resp.Header, fmt.Errorf("%s %s: HTTP %d", spec.Method, stripQuery(target), resp.StatusCode)
	}
	return payload, resp.Header, nil
}

// JSON 解析响应体，兼容 JSONP（callback(...)）与前后空白。
func JSON(payload []byte, target any) error {
	text := strings.TrimSpace(string(payload))
	if start := strings.IndexByte(text, '('); start > 0 && strings.HasSuffix(text, ")") {
		text = text[start+1 : len(text)-1]
	}
	if err := json.Unmarshal([]byte(text), target); err != nil {
		preview := text
		if len(preview) > 180 {
			preview = preview[:180] + "…"
		}
		return fmt.Errorf("解析上游 JSON 失败: %w (body=%s)", err, preview)
	}
	return nil
}

// MarshalNoEscape 等价于 PHP 的 JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES。
func MarshalNoEscape(v any) ([]byte, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimRight(buf.String(), "\n")), nil
}

// RandomHex 返回 n 字节的随机十六进制串（设备号/请求号）。
func RandomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		for i := range buf {
			buf[i] = byte(i*31 + 7)
		}
	}
	const digits = "0123456789abcdef"
	out := make([]byte, n*2)
	for i, b := range buf {
		out[i*2] = digits[b>>4]
		out[i*2+1] = digits[b&0x0f]
	}
	return string(out)
}

func stripQuery(target string) string {
	if i := strings.IndexByte(target, '?'); i >= 0 {
		return target[:i]
	}
	return target
}
