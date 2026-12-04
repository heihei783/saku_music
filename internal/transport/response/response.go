// Package response provides unified JSON / Error envelope helpers for the HTTP transport layer.
package response

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
)

type ctxKey int

const ctxKeyRequestID ctxKey = iota

// WithRequestID attaches requestID to ctx.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKeyRequestID, id)
}

// RequestIDFrom extracts the request id stored by middleware.
func RequestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok {
		return v
	}
	return ""
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Provider  string `json:"provider,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}

// JSON writes a JSON payload with UTF-8 content type.
func JSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

// Error writes the unified API error envelope.
func Error(w http.ResponseWriter, r *http.Request, err error) {
	status := domain.StatusOf(err)
	body := errorBody{
		Code:      domain.CodeOf(err),
		Message:   domain.MessageOf(err),
		RequestID: RequestIDFrom(r.Context()),
	}
	var me *domain.Error
	if errors.As(err, &me) {
		body.Provider = me.Provider
		if me.HTTP != 0 {
			status = me.HTTP
		}
	}
	if status == 0 {
		status = http.StatusInternalServerError
	}
	JSON(w, status, errorEnvelope{Error: body})
}

// CatalogError translates a domain.CatalogError into a transport-agnostic *domain.Error.
func CatalogError(err error) error {
	if err == nil {
		return nil
	}
	domainErr, ok := domain.AsCatalogError(err)
	if !ok {
		return domain.WrapError(http.StatusBadGateway, domain.CodeUpstreamError, err, "%s", err.Error())
	}
	code := domain.CodeUpstreamError
	switch domainErr.Code {
	case domain.CatalogBadRequest:
		code = domain.CodeBadRequest
	case domain.CatalogUnsupported:
		code = domain.CodeNotSupported
	case domain.CatalogRisk:
		code = domain.CodeRiskControl
	case domain.CatalogNotFound:
		code = domain.CodeNotFound
	}
	message := domainErr.Message
	if domainErr.Link != "" {
		message += "（" + domainErr.Link + "）"
	}
	converted := domain.NewError(domainErr.HTTPStatus(), code, "%s", message)
	if domainErr.Platform != "" {
		converted = converted.WithProvider(string(domainErr.Platform))
	}
	return converted
}

// AuthError translates a domain.AuthError into a transport-agnostic *domain.Error.
func AuthError(err error) error {
	if err == nil {
		return nil
	}
	var domainErr *domain.AuthError
	if errors.As(err, &domainErr) {
		code := domain.CodeUpstreamError
		status := http.StatusBadGateway
		switch domainErr.Code {
		case "bad_request", "unknown_platform":
			code, status = domain.CodeBadRequest, http.StatusBadRequest
		case "unauthorized":
			code, status = domain.CodeUnauthorized, http.StatusUnauthorized
		case "unsupported":
			code, status = domain.CodeNotSupported, http.StatusNotImplemented
		case "internal":
			code, status = domain.CodeInternal, http.StatusInternalServerError
		case "unavailable":
			code, status = domain.CodeUpstreamError, http.StatusServiceUnavailable
		case "need_verify":
			code, status = domain.CodeBadRequest, http.StatusBadRequest
		}
		converted := domain.NewError(status, code, "%s", domainErr.Message)
		return converted.WithProvider(string(domainErr.Platform))
	}
	return domain.WrapError(http.StatusBadGateway, domain.CodeUpstreamError, err, "%s", err.Error())
}

// DecodeJSON reads a bounded JSON request body.
func DecodeJSON(r *http.Request, limit int64, target any) error {
	if r.Body == nil {
		return domain.ErrBadRequest("请求体为空")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return domain.ErrBadRequest("请求体为空")
		}
		return domain.ErrBadRequest("请求体不是合法 JSON：%v", err)
	}
	return nil
}

// QueryInt parses an integer query parameter with bounds clamping.
func QueryInt(r *http.Request, key string, def, min, max int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, domain.ErrBadRequest("参数 %s 必须是整数：%q", key, raw)
	}
	if n < min {
		n = min
	}
	if max > 0 && n > max {
		n = max
	}
	return n, nil
}

// RandomID generates a hex random string of bytesLen*2 chars.
func RandomID(bytesLen int) string {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("fallback%016x", len(buf))
	}
	return hex.EncodeToString(buf)
}
