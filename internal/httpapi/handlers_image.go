package httpapi

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/music"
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
	"qpic.cn",        // QQ 音乐头像
	"qqmusic.qq.com", // QQ 音乐音频 CDN
	"kugou.com",      // 酷狗（封面 imge.kugou.com / 音频 trackercdn.kugou.com）
	"kuwo.cn",        // 酷我（封面 img1.kuwo.cn / 音频 *.kuwo.cn）
}

// imageHostSuffixes 对应 imageHostAllowlist，用后缀匹配避免伪造域名。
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

func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		writeError(w, r, music.ErrBadRequest("缺少 url 参数"))
		return
	}
	target, err := url.Parse(raw)
	if err != nil {
		writeError(w, r, music.ErrBadRequest("url 不是合法地址"))
		return
	}
	if target.Scheme != "http" && target.Scheme != "https" {
		writeError(w, r, music.ErrBadRequest("只支持 http(s) 图片地址"))
		return
	}
	if !imageHostAllowed(target.Hostname()) {
		writeError(w, r, music.ErrBadRequest("不在图片白名单内的域名：%s", target.Hostname()))
		return
	}

	// 网易云 CDN 支持 ?param=<w>y<w> 做服务端缩放，头像列表用得上。
	if width, err := queryInt(r, "w", 0, 0, 2048); err == nil && width > 0 {
		q := target.Query()
		q.Set("param", strconv.Itoa(width)+"y"+strconv.Itoa(width))
		target.RawQuery = q.Encode()
	}

	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			if !imageHostAllowed(req.URL.Hostname()) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	if err != nil {
		writeError(w, r, music.ErrBadRequest("构造图片请求失败"))
		return
	}
	// 各平台通用的防盗链绕行头。
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) saku_music/0.1")
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "拉取图片失败：%v", err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError,
			"上游图片返回 %d", resp.StatusCode))
		return
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "image/jpeg"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
	if etag := resp.Header.Get("ETag"); etag != "" {
		w.Header().Set("ETag", etag)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 12<<20))
}
