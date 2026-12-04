package handler

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/response"
)

// 图片代理：/api/v1/image?url=<原图>&w=<边长>
//
// 网易云（以及多数平台）的封面/头像有 Referer 防盗链，且大量是 http:// 地址，
// 在 https 页面里会被当成混合内容拦掉。统一走网关代理可以一次解决：
//
//   - 补上平台要求的 Referer / UA；
//   - 由网关按 https 提供，避免混合内容；
//   - 只允许白名单 CDN 域名，避免变成开放代理（顺带挡掉内网地址）。

var imageHostAllowlist = []string{
	"music.126.net",  // 网易云图片 CDN：p1/p2/p3/p4.music.126.net
	"music.163.com",  // 网易云主站静态图
	"gtimg.cn",       // QQ 音乐图片 CDN：y.gtimg.cn
	"qpic.cn",        // QQ 音乐头像/歌单封面
	"qlogo.cn",       // QQ / 微信头像（thirdqq.qlogo.cn / wx.qlogo.cn）
	"qq.com",         // QQ 音乐主站静态图
	"qqmusic.qq.com", // QQ 音乐 CDN
	"kugou.com",      // 酷狗（imge.kugou.com / imgessl.kugou.com / singerimg.kugou.com）
}

var imageHTTPClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
	},
}

func isNeteaseImageHost(host string) bool {
	host = strings.ToLower(host)
	return host == "music.126.net" || strings.HasSuffix(host, ".music.126.net") ||
		host == "music.163.com" || strings.HasSuffix(host, ".music.163.com")
}

func imageRefererForHost(host string) string {
	host = strings.ToLower(host)
	switch {
	case strings.Contains(host, "gtimg.cn") || strings.Contains(host, "qpic.cn") ||
		strings.Contains(host, "qlogo.cn") || strings.Contains(host, "qq.com"):
		return "https://y.qq.com/"
	case strings.Contains(host, "kugou.com"):
		return "https://www.kugou.com/"
	default:
		return "https://music.163.com/"
	}
}

// imageHostAllowed 用后缀匹配避免伪造域名（evil-gtimg.cn 会被拒绝）。
func imageHostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return false
	}
	// 字面 IP 一律拒绝，防止被当成内网探针。
	if net.ParseIP(host) != nil {
		return false
	}
	for _, suffix := range imageHostAllowlist {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

const maxImageBytes = 12 << 20

// handleImage 代理封面/头像。
func (h *Handler) HandleImage(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少 url 参数"))
		return
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	// w 给了就必须合法：静默忽略会让调用方以为缩略图生效了。
	width := 0
	if v := strings.TrimSpace(r.URL.Query().Get("w")); v != "" {
		parsed, convErr := strconv.Atoi(v)
		if convErr != nil || parsed < 1 || parsed > 2048 {
			response.Error(w, r, domain.ErrBadRequest("w 必须是 1-2048 的整数"))
			return
		}
		width = parsed
	}
	if strings.Contains(raw, "{size}") {
		sz := 400
		if width > 0 {
			sz = width
		}
		raw = strings.ReplaceAll(raw, "{size}", strconv.Itoa(sz))
	}
	target, err := url.Parse(raw)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") {
		response.Error(w, r, domain.ErrBadRequest("url 不是合法地址"))
		return
	}
	host := target.Hostname()
	if !imageHostAllowed(host) {
		response.Error(w, r, domain.ErrBadRequest("不在图片白名单内的域名：%s", host))
		return
	}
	if width > 0 && isNeteaseImageHost(host) {
		// 仅网易云支持 ?param=WxH；QQ/酷狗带签名参数时附加 param 会导致 400/403。
		query := target.Query()
		if query.Get("param") == "" {
			query.Set("param", strconv.Itoa(width)+"x"+strconv.Itoa(width))
			target.RawQuery = query.Encode()
		}
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	if err != nil {
		response.Error(w, r, domain.ErrBadRequest("构造图片请求失败"))
		return
	}
	req.Header.Set("Referer", imageRefererForHost(host))
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36")

	resp, err := imageHTTPClient.Do(req)
	if err != nil {
		response.Error(w, r, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "拉取图片失败：%v", err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		response.Error(w, r, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError,
			"上游图片返回 %d", resp.StatusCode))
		return
	}

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxImageBytes))
}
