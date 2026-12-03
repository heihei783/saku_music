package httpapi

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/music"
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

func (s *Server) handleAudio(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		writeError(w, r, music.ErrBadRequest("缺少 url 参数"))
		return
	}
	target, err := url.Parse(raw)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") {
		writeError(w, r, music.ErrBadRequest("url 不是合法地址"))
		return
	}
	if !imageHostAllowed(target.Hostname()) {
		writeError(w, r, music.ErrBadRequest("不在媒体白名单内的域名：%s", target.Hostname()))
		return
	}

	ctx := r.Context()
	req, err := http.NewRequestWithContext(ctx, r.Method, target.String(), nil)
	if err != nil {
		writeError(w, r, music.ErrBadRequest("构造媒体请求失败"))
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
		writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "拉取媒体失败：%v", err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError,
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
