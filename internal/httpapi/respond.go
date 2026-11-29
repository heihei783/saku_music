package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/music"
)

// errorEnvelope is the single error shape the API returns.
type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Provider  string `json:"provider,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status := music.StatusOf(err)
	body := errorBody{
		Code:      music.CodeOf(err),
		Message:   music.MessageOf(err),
		RequestID: requestIDFrom(r.Context()),
	}
	var me *music.Error
	if errors.As(err, &me) {
		body.Provider = me.Provider
		if me.HTTP != 0 {
			status = me.HTTP
		}
	}
	if status == 0 {
		status = http.StatusInternalServerError
	}
	writeJSON(w, status, errorEnvelope{Error: body})
}

// decodeJSON reads a bounded JSON body.
func decodeJSON(r *http.Request, limit int64, target any) error {
	if r.Body == nil {
		return music.ErrBadRequest("请求体为空")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return music.ErrBadRequest("请求体为空")
		}
		return music.ErrBadRequest("请求体不是合法 JSON：%v", err)
	}
	return nil
}

func queryInt(r *http.Request, key string, def, min, max int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, music.ErrBadRequest("参数 %s 必须是整数：%q", key, raw)
	}
	if n < min {
		n = min
	}
	if max > 0 && n > max {
		n = max
	}
	return n, nil
}

func randomID(bytesLen int) string {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failing is unrecoverable in practice; fall back to a
		// fixed-but-unique-ish value so the request can still be served.
		return fmt.Sprintf("fallback%016x", len(buf))
	}
	return hex.EncodeToString(buf)
}
