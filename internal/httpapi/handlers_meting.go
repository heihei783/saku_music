package httpapi

import (
	"encoding/json"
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
//	GET /meting?server=kuwo&type=pic&id=<rid>&size=500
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

	opt := catalog.Options{
		Page:  atoiDefault(query.Get("page"), 1),
		Limit: atoiDefault(query.Get("limit"), 30),
		BR:    atoiDefault(query.Get("br"), 320),
		Size:  atoiDefault(query.Get("size"), 400),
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
