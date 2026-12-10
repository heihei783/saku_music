package netease

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
)

const (
	defaultUserAgent = "saku_music/0.1 (+https://github.com/heihei783/saku_music)"
	maxReplyBytes    = 32 << 20
)

// Client talks to a NeteaseCloudMusicApiEnhanced (api-enhanced) HTTP service.
//
// api-enhanced exposes one route per `module/*.js` file: `song_url_v1.js`
// becomes `/song/url/v1`, every method is accepted, and query/body parameters
// are merged by the upstream server.
type Client struct {
	base      *url.URL
	http      *http.Client
	realIP    string
	userAgent string
}

// Reply is the raw upstream answer plus the rotated credential cookie.
type Reply struct {
	Status      int
	ContentType string
	Body        []byte
	// Cookie is base-or-rotated cookie string; never empty when base was empty
	// and the upstream set a cookie.
	Cookie string
	URL    string
}

// NewClient validates baseURL and builds an HTTP client.
func NewClient(baseURL string, timeout time.Duration, realIP string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil {
		return nil, fmt.Errorf("netease: invalid upstream base url %q: %w", baseURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("netease: upstream base url must be http(s), got %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("netease: upstream base url has no host: %q", baseURL)
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &Client{
		base:      u,
		http:      &http.Client{Timeout: timeout},
		realIP:    strings.TrimSpace(realIP),
		userAgent: defaultUserAgent,
	}, nil
}

// BaseURL reports the upstream root.
func (c *Client) BaseURL() string { return c.base.String() }

// Call performs one upstream request.
//
// cookie is sent as the Cookie header so api-enhanced picks it up through its
// own cookie parser; the merged Set-Cookie result is returned in Reply.Cookie.
func (c *Client) Call(ctx context.Context, cookie, method, route string, query url.Values, body []byte, contentType string) (*Reply, error) {
	target := *c.base
	target.Path = strings.TrimRight(c.base.Path, "/") + "/" + strings.TrimLeft(route, "/")

	q := url.Values{}
	for k, vs := range query {
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	if c.realIP != "" && q.Get("realIP") == "" {
		q.Set("realIP", c.realIP)
	}
	target.RawQuery = q.Encode()

	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return nil, domain.WrapError(http.StatusBadRequest, domain.CodeBadRequest, err, "构造上游请求失败")
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("User-Agent", c.userAgent)
	if cleaned := CleanCookieString(cookie); cleaned != "" {
		req.Header.Set("Cookie", cleaned)
	}
	if len(body) > 0 {
		if contentType == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		status := http.StatusBadGateway
		code := domain.CodeUpstreamUnavailable
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			status = http.StatusGatewayTimeout
			code = domain.CodeTimeout
		}
		return nil, domain.WrapError(status, code, err,
			"无法连接网易云上游 %s（是否已启动 api-enhanced？）", c.base.String())
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes))
	if err != nil {
		return nil, domain.WrapError(http.StatusBadGateway, domain.CodeUpstreamError, err, "读取上游响应失败")
	}

	return &Reply{
		Status:      resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Body:        payload,
		Cookie:      mergeCookies(cookie, resp.Cookies()),
		URL:         target.String(),
	}, nil
}

// cookieBag keeps insertion order so the outgoing header is deterministic.
type cookieBag struct {
	order []string
	vals  map[string]string
}

var setCookieAttrs = map[string]bool{
	"max-age":  true,
	"expires":  true,
	"path":     true,
	"domain":   true,
	"samesite": true,
	"secure":   true,
	"httponly": true,
	"priority": true,
}

func isCookieAttr(name string) bool {
	return setCookieAttrs[strings.ToLower(name)]
}

// CleanCookieString strips Set-Cookie attributes (Path, Expires, Max-Age, etc.)
// and normalizes separators (including `;;`) into a standard `k=v; k2=v2` header.
func CleanCookieString(raw string) string {
	return parseCookieString(raw).String()
}

func parseCookieString(raw string) *cookieBag {
	bag := &cookieBag{vals: map[string]string{}}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" || isCookieAttr(name) {
			continue
		}
		bag.set(name, strings.TrimSpace(value))
	}
	return bag
}

func (b *cookieBag) set(name, value string) {
	if _, exists := b.vals[name]; !exists {
		b.order = append(b.order, name)
	}
	b.vals[name] = value
}

func (b *cookieBag) String() string {
	parts := make([]string, 0, len(b.order))
	for _, name := range b.order {
		parts = append(parts, name+"="+b.vals[name])
	}
	return strings.Join(parts, "; ")
}

// mergeCookies folds Set-Cookie headers into the existing cookie string.
func mergeCookies(base string, set []*http.Cookie) string {
	if len(set) == 0 {
		return base
	}
	bag := parseCookieString(base)
	for _, c := range set {
		if c == nil || c.Name == "" {
			continue
		}
		bag.set(c.Name, c.Value)
	}
	return bag.String()
}

// MergeCookieStrings merges b into a (b wins) and is exported for tests and
// for providers that receive a cookie from a response body instead of headers.
func MergeCookieStrings(a, b string) string {
	bag := parseCookieString(a)
	for _, part := range strings.Split(b, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" || isCookieAttr(name) {
			continue
		}
		bag.set(name, strings.TrimSpace(value))
	}
	return bag.String()
}

// HasCookie reports whether a cookie string carries a value for name.
func HasCookie(cookie, name string) bool {
	return parseCookieString(cookie).vals[name] != ""
}
