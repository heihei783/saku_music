package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/heihei783/saku_music/internal/music"
	"net/http"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/meting"
)

// handleMeting 是 Meting 协议入口：只做参数解析、调用 catalog.Service、
// 把结果编成 Meting 的 JSON。平台/类型/缓存/风控都在下层。
//
//	GET /meting?server=netease&type=song&id=35847388
//	GET /meting?server=tencent&type=search&id=Hello&limit=10&page=1
//	GET /meting?server=kugou&type=url&id=<hash>&br=320
//	GET /meting?server=kugou&type=pic&id=<hash>&size=500
func (s *Server) handleMeting(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	serverName := strings.TrimSpace(query.Get("server"))
	if serverName == "" {
		serverName = string(catalog.Netease)
	}
	platform, ok := catalog.ParsePlatform(serverName)
	if !ok {
		writeError(w, r, catalogError(catalog.NewError(catalog.CodeBadRequest, "", "不支持的平台 %q", serverName)))
		return
	}

	kindName := strings.TrimSpace(query.Get("type"))
	if kindName == "" {
		kindName = string(catalog.KindSong)
	}
	kind, ok := catalog.ParseKind(kindName)
	if !ok {
		writeError(w, r, catalogError(catalog.NewError(catalog.CodeBadRequest, platform, "不支持的 type %q", kindName)))
		return
	}

	id := strings.TrimSpace(query.Get("id"))
	if id == "" {
		writeError(w, r, catalogError(catalog.NewError(catalog.CodeBadRequest, platform, "缺少 id 参数")))
		return
	}

	if s.catalog == nil {
		writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeInternal, "曲库服务未初始化"))
		return
	}

	// 会话里该平台的登录态要带进曲库层：播放地址、会员内容都靠它。
	sess := sessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}
	opt := catalog.Options{
		Page:   atoiDefault(query.Get("page"), 1),
		Limit:  atoiDefault(query.Get("limit"), 30),
		BR:     atoiDefault(query.Get("br"), 320),
		Size:   atoiDefault(query.Get("size"), 400),
		Cookie: cookie,
	}
	// 上游会轮换授权令牌（网易云的 MUSIC_A），丢掉就会"有 VIP 也只能试听"。
	if sess != nil {
		sessionID := sess.ID
		opt.OnCookie = func(values []string) {
			if merged := cookiesFromSetCookie(values); merged != "" {
				s.sessions.MergeCookie(sessionID, string(platform), merged)
			}
		}
	}
	wantRaw := isFalse(query.Get("format"))

	ctx := r.Context()
	var result catalog.Result
	var err error
	if kind == catalog.KindSearch {
		result, err = s.catalog.Search(ctx, platform, id, opt)
	} else {
		result, err = s.catalog.Fetch(ctx, platform, kind, id, opt)
	}
	if err != nil {
		// Meting 的客户端（APlayer/Meting PHP 系）把 5xx 当"接口坏了"，
		// 而把空结果当"这首放不了/列表为空"。所以：
		//   - url/lyric/pic 失败 → 200 + 空对象
		//   - search/列表类失败 → 200 + 空数组
		// 只有参数非法（400）与上游真错（502/429）才保留错误。
		if domainErr := (*catalog.Error)(nil); asCatalogError(err, &domainErr) &&
			(domainErr.Code == catalog.CodeUnsupported || domainErr.Code == catalog.CodeNotFound) {
			s.log.Debug("meting kind unavailable", "platform", platform, "type", kindName, "id", id, "reason", domainErr.Message)
			writeJSON(w, http.StatusOK, emptyMetingPayload(kind, domainErr.Message))
			return
		}
		if wantRaw && len(result.Raw) > 0 {
			writeRawPayload(w, result.Raw)
			return
		}
		writeError(w, r, catalogError(err))
		return
	}

	if wantRaw {
		if len(result.Raw) == 0 {
			writeError(w, r, catalogError(catalog.NewError(catalog.CodeUpstream, platform, "上游没有返回内容")))
			return
		}
		writeRawPayload(w, result.Raw)
		return
	}

	switch kind {
	case catalog.KindURL:
		writeJSON(w, http.StatusOK, meting.Media(result.Media))
	case catalog.KindLyric:
		writeJSON(w, http.StatusOK, meting.Lyrics(result.Lyrics))
	case catalog.KindPic:
		writeJSON(w, http.StatusOK, meting.Picture(result.Picture))
	default:
		writeJSON(w, http.StatusOK, meting.Tracks(result.Items))
	}
}

// emptyMetingPayload 给出 Meting 客户端能接受的空结果形状。
//
// url 额外带一个 message：Meting 客户端只读 url/size/br，会忽略未知字段，
// 但人排查时能直接看到"为什么没有地址"。
func emptyMetingPayload(kind catalog.Kind, reason string) any {
	switch kind {
	case catalog.KindURL:
		payload := map[string]any{"url": "", "size": 0, "br": -1}
		if reason != "" {
			payload["message"] = reason
		}
		return payload
	case catalog.KindLyric:
		return meting.Lyrics(nil)
	case catalog.KindPic:
		return meting.Picture(nil)
	default:
		return []meting.Track{}
	}
}

// asCatalogError 把 err 解成 *catalog.Error（支持包裹）。
func asCatalogError(err error, target **catalog.Error) bool {
	domainErr := &catalog.Error{}
	if errors.As(err, &domainErr) {
		*target = domainErr
		return true
	}
	return false
}

// cookiesFromSetCookie 把 Set-Cookie 头合并成 "k=v; k2=v2"。
func cookiesFromSetCookie(values []string) string {
	parts := make([]string, 0, len(values))
	for _, line := range values {
		pair, _, _ := strings.Cut(line, ";")
		if pair = strings.TrimSpace(pair); pair != "" {
			parts = append(parts, pair)
		}
	}
	return strings.Join(parts, "; ")
}

// writeRawPayload 原样透传上游响应。
func writeRawPayload(w http.ResponseWriter, raw []byte) {
	contentType := "application/json; charset=utf-8"
	if !json.Valid(raw) {
		contentType = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func isTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes", "on", "debug":
		return true
	default:
		return false
	}
}

func isFalse(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "false", "0", "no", "raw":
		return true
	default:
		return false
	}
}

func atoiDefault(v string, def int) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return n
}
