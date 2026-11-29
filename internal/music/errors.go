package music

import (
	"errors"
	"fmt"
	"net/http"
)

// Stable machine-readable error codes. Clients (app, agent) branch on these,
// not on human text.
const (
	CodeBadRequest          = "bad_request"
	CodeNotFound            = "not_found"
	CodeUnauthorized        = "unauthorized"
	CodeNotSupported        = "not_supported"
	CodeProviderNotFound    = "provider_not_found"
	CodeUpstreamUnavailable = "upstream_unavailable"
	CodeUpstreamError       = "upstream_error"
	CodeTimeout             = "timeout"
	CodeInternal            = "internal"
	// CodeRiskControl 表示上游平台的风控拦截（网易云 -460/-462 等），
	// 通常需要登录或完成一次人机验证后重试。
	CodeRiskControl = "risk_control"
)

// Error is the gateway's transport-agnostic error. HTTPStatus maps it onto the
// public API without leaking upstream status codes verbatim.
type Error struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Provider string `json:"provider,omitempty"`
	HTTP     int    `json:"-"`
	Cause    error  `json:"-"`
}

func (e *Error) Error() string {
	if e.Provider != "" {
		return fmt.Sprintf("%s/%s: %s", e.Provider, e.Code, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

// NewError builds a provider-scoped error with an HTTP status guess.
func NewError(httpStatus int, code, format string, args ...any) *Error {
	return &Error{HTTP: httpStatus, Code: code, Message: fmt.Sprintf(format, args...)}
}

// WrapError attaches a cause.
func WrapError(httpStatus int, code string, cause error, format string, args ...any) *Error {
	return &Error{HTTP: httpStatus, Code: code, Message: fmt.Sprintf(format, args...), Cause: cause}
}

// WithProvider stamps the provider id.
func (e *Error) WithProvider(provider string) *Error {
	if e == nil {
		return nil
	}
	clone := *e
	clone.Provider = provider
	return &clone
}

// StatusOf extracts an HTTP status for an arbitrary error.
func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) && e.HTTP != 0 {
		return e.HTTP
	}
	return http.StatusInternalServerError
}

// CodeOf extracts the machine code for an arbitrary error.
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) && e.Code != "" {
		return e.Code
	}
	return CodeInternal
}

// MessageOf extracts the human message for an arbitrary error.
func MessageOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Message
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// Common constructors.

// ErrBadRequest reports an invalid client input.
func ErrBadRequest(format string, args ...any) *Error {
	return NewError(http.StatusBadRequest, CodeBadRequest, format, args...)
}

// ErrUnauthorized reports a missing/expired login.
func ErrUnauthorized(format string, args ...any) *Error {
	return NewError(http.StatusUnauthorized, CodeUnauthorized, format, args...)
}

// ErrNotSupported reports an operation a provider does not implement.
func ErrNotSupported(format string, args ...any) *Error {
	return NewError(http.StatusNotImplemented, CodeNotSupported, format, args...)
}
