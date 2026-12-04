package handler

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/middleware"
	"github.com/heihei783/saku_music/internal/transport/response"
)

// 媒体（音频）代理：/api/v1/audio?url=<上游播放地址>
//
// 为什么不让 <audio> 直接指向上游：
//   - 部分平台（QQ 音乐等）对媒体地址校验 Referer；
//   - 上游偶尔返回 http:// 地址，https 页面会被当混合内容拦掉；
//   - 播放地址带时效签名，经网关转发可以统一补头、统一日志。
//
// 支持 Range，所以拖动进度条、边下边播都正常。

// mediaClient 专供音视频代理：不能设 Client.Timeout（会截断长音频），
// 但握手和响应头必须有上限，否则慢上游会一直占着 goroutine 与连接。
var mediaClient = &http.Client{
	Transport: &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   8,
		TLSHandshakeTimeout:   8 * time.Second,
	},
}

func (h *Handler) HandleAudio(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少 url 参数"))
		return
	}
	target, err := url.Parse(raw)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") {
		response.Error(w, r, domain.ErrBadRequest("url 不是合法地址"))
		return
	}
	if !imageHostAllowed(target.Hostname()) {
		response.Error(w, r, domain.ErrBadRequest("不在媒体白名单内的域名：%s", target.Hostname()))
		return
	}

	ctx := r.Context()
	req, err := http.NewRequestWithContext(ctx, r.Method, target.String(), nil)
	if err != nil {
		response.Error(w, r, domain.ErrBadRequest("构造媒体请求失败"))
		return
	}
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) saku_music/0.1")
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}

	// 长音频不能设 Client.Timeout（会截断），但握手与响应头必须有上限，
	// 否则慢上游会一直占着 goroutine 与连接。
	client := mediaClient
	resp, err := client.Do(req)
	if err != nil {
		response.Error(w, r, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "拉取媒体失败：%v", err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		response.Error(w, r, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError,
			"上游媒体返回 %d", resp.StatusCode))
		return
	}

	copyHeader := func(name string) {
		if v := resp.Header.Get(name); v != "" {
			w.Header().Set(name, v)
		}
	}
	copyHeader("Content-Type")
	copyHeader("Content-Length")
	copyHeader("Content-Range")
	copyHeader("Accept-Ranges")
	copyHeader("ETag")
	if w.Header().Get("Accept-Ranges") == "" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	w.Header().Set("Cache-Control", "no-store")

	status := resp.StatusCode
	if status != http.StatusPartialContent {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, resp.Body)
}

func sanitizeDownloadName(name string) string {
	name = strings.TrimSpace(name)
	replacer := strings.NewReplacer(
		"/", "_", "\\", "_", ":", "_", "*", "_",
		"?", "_", "\"", "_", "<", "_", ">", "_", "|", "_",
	)
	name = replacer.Replace(name)
	name = strings.Trim(name, ". ")
	if name == "" {
		return "track"
	}
	return name
}

func audioExtFor(contentType, rawURL string) string {
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "flac"):
		return ".flac"
	case strings.Contains(ct, "mp4") || strings.Contains(ct, "aac") || strings.Contains(ct, "m4a"):
		return ".m4a"
	case strings.Contains(ct, "ogg"):
		return ".ogg"
	case strings.Contains(ct, "wav"):
		return ".wav"
	}
	if u, err := url.Parse(rawURL); err == nil {
		ext := strings.ToLower(filepath.Ext(u.Path))
		switch ext {
		case ".flac", ".m4a", ".mp3", ".ogg", ".wav", ".aac":
			return ext
		}
	}
	return ".mp3"
}

func (h *Handler) fetchTrackAudio(r *http.Request, provider, id string, br int) (*http.Response, string, error) {
	platform, ok := domain.ParsePlatform(provider)
	if !ok {
		return nil, "", domain.ErrBadRequest("不支持的平台：%s", provider)
	}
	if strings.TrimSpace(id) == "" {
		return nil, "", domain.ErrBadRequest("缺少曲目 id")
	}
	if h.Catalog == nil {
		return nil, "", domain.NewError(http.StatusServiceUnavailable, domain.CodeInternal, "曲库服务未初始化")
	}
	if br <= 0 {
		br = 320
	}

	sess := middleware.SessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}
	opt := domain.CatalogOptions{
		BR:     br,
		Cookie: cookie,
	}
	if sess != nil && h.Sessions != nil {
		sessionID := sess.ID
		opt.OnCookie = func(values []string) {
			if merged := cookiesFromSetCookie(values); merged != "" {
				h.Sessions.MergeCookie(sessionID, string(platform), merged)
			}
		}
	}

	result, err := h.Catalog.Fetch(r.Context(), platform, domain.CatalogURL, id, opt)
	if err != nil {
		return nil, "", response.CatalogError(err)
	}
	if result.Media == nil || strings.TrimSpace(result.Media.URL) == "" {
		return nil, "", domain.NewError(http.StatusNotFound, domain.CodeNotFound, "该曲目暂无可下载音源（可能需要 VIP 或版权受限）")
	}
	rawURL := result.Media.URL
	if strings.HasPrefix(rawURL, "//") {
		rawURL = "https:" + rawURL
	}
	target, err := url.Parse(rawURL)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") {
		return nil, "", domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "音源地址无效")
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, "", domain.ErrBadRequest("构造下载请求失败")
	}
	req.Header.Set("Referer", imageRefererForHost(target.Hostname()))
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) saku_music/0.1")

	resp, err := mediaClient.Do(req)
	if err != nil {
		return nil, "", domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "下载音频失败：%v", err)
	}
	if resp.StatusCode >= 400 {
		resp.Body.Close()
		return nil, "", domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "上游音频返回 %d", resp.StatusCode)
	}
	return resp, rawURL, nil
}

// HandleDownload 支持两种模式：
// - GET /api/v1/download?provider=&id=&br=&title=&artist= : 浏览器附件下载
// - POST /api/v1/download { provider, id, br, title, artist, dir } : 直接保存到本地指定目录
func (h *Handler) HandleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			Provider string `json:"provider"`
			ID       string `json:"id"`
			BR       int    `json:"br"`
			Title    string `json:"title"`
			Artist   string `json:"artist"`
			Dir      string `json:"dir"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			response.Error(w, r, domain.ErrBadRequest("请求体不是合法 JSON"))
			return
		}
		dir := filepath.Clean(strings.TrimSpace(body.Dir))
		if dir == "" || dir == "." {
			response.Error(w, r, domain.ErrBadRequest("请先在设置中填写下载目录"))
			return
		}
		resp, rawURL, err := h.fetchTrackAudio(r, body.Provider, body.ID, body.BR)
		if err != nil {
			response.Error(w, r, err)
			return
		}
		defer resp.Body.Close()

		base := sanitizeDownloadName(body.Title)
		if artist := sanitizeDownloadName(body.Artist); artist != "" && artist != "track" {
			base = artist + " - " + base
		}
		filename := base + audioExtFor(resp.Header.Get("Content-Type"), rawURL)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			response.Error(w, r, domain.NewError(http.StatusBadRequest, domain.CodeBadRequest, "无法创建下载目录：%v", err))
			return
		}
		fullPath := filepath.Join(dir, filename)
		f, err := os.Create(fullPath)
		if err != nil {
			response.Error(w, r, domain.NewError(http.StatusInternalServerError, domain.CodeInternal, "写入文件失败：%v", err))
			return
		}
		n, copyErr := io.Copy(f, resp.Body)
		closeErr := f.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(fullPath)
			response.Error(w, r, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "保存音频失败"))
			return
		}
		response.JSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"filename": filename,
			"path":     fullPath,
			"size":     n,
		})
		return
	}

	q := r.URL.Query()
	br, _ := strconv.Atoi(strings.TrimSpace(q.Get("br")))
	resp, rawURL, err := h.fetchTrackAudio(r, q.Get("provider"), q.Get("id"), br)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	defer resp.Body.Close()

	base := sanitizeDownloadName(q.Get("title"))
	if artist := sanitizeDownloadName(q.Get("artist")); artist != "" && artist != "track" {
		base = artist + " - " + base
	}
	filename := base + audioExtFor(resp.Header.Get("Content-Type"), rawURL)
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		w.Header().Set("Content-Length", cl)
	}
	w.Header().Set("Content-Disposition", `attachment; filename="track`+audioExtFor(resp.Header.Get("Content-Type"), rawURL)+`"; filename*=UTF-8''`+url.PathEscape(filename))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, resp.Body)
}
