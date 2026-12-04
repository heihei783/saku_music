package handler

import (
	"net/http"
	"strconv"
	"strings"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/response"
)

// handleQRImage 把任意文本渲染成二维码 PNG。
//
// 为什么需要它：酷狗这类平台只给"扫码页 URL"，不给二维码图片。
// 前端拿到 URL 后指向本接口，就能在页面里直接显示可扫的码，而不是
// 让用户点一个陌生链接。
//
//	GET /api/v1/qr?text=https://h5.kugou.com/apps/loginQRCode/html/index.html?qrcode=…
//	GET /api/v1/qr?text=…&size=260
func (h *Handler) HandleQRImage(w http.ResponseWriter, r *http.Request) {
	text := strings.TrimSpace(r.URL.Query().Get("text"))
	if text == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少 text 参数"))
		return
	}
	if len(text) > 2048 {
		response.Error(w, r, domain.ErrBadRequest("text 太长（上限 2048 字节）"))
		return
	}
	size := atoiDefault(r.URL.Query().Get("size"), 260)
	if size < 96 {
		size = 96
	}
	if size > 640 {
		size = 640
	}
	png, err := qrcode.Encode(text, qrcode.Medium, size)
	if err != nil {
		response.Error(w, r, domain.ErrBadRequest("无法生成二维码：%v", err))
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(png)))
	// 同一个 text+size 的码内容是稳定的，可以放心缓存。
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(png)
}
