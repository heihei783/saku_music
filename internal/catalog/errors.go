package catalog

import (
	"errors"
	"fmt"
	"net/http"
)

// Code 是稳定的错误码，供 HTTP 层映射状态码与前端分支。
type Code string

const (
	CodeBadRequest  Code = "bad_request"
	CodeUnsupported Code = "unsupported"
	CodeRisk        Code = "risk_control"
	CodeUpstream    Code = "upstream_error"
	CodeNotFound    Code = "not_found"
)

// Error 是领域错误。
type Error struct {
	Code     Code
	Message  string
	Platform Platform
	// Link 是风控验证地址等可操作信息。
	Link  string
	cause error
}

func (e *Error) Error() string {
	prefix := string(e.Platform)
	if prefix != "" {
		prefix += "/"
	}
	return prefix + string(e.Code) + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.cause }

// HTTPStatus 把领域错误映射成 HTTP 状态码（表示层也可以自己决定）。
func (e *Error) HTTPStatus() int {
	switch e.Code {
	case CodeBadRequest:
		return http.StatusBadRequest
	case CodeUnsupported:
		return http.StatusNotImplemented
	case CodeRisk:
		return http.StatusTooManyRequests
	case CodeNotFound:
		return http.StatusNotFound
	default:
		return http.StatusBadGateway
	}
}

// NewError 构造领域错误。
func NewError(code Code, platform Platform, format string, args ...any) *Error {
	return &Error{Code: code, Platform: platform, Message: fmt.Sprintf(format, args...)}
}

// Wrap 构造带 cause 的领域错误。
func Wrap(code Code, platform Platform, cause error, format string, args ...any) *Error {
	return &Error{Code: code, Platform: platform, Message: fmt.Sprintf(format, args...), cause: cause}
}

// Unsupported 表示平台不支持某类查询。
func Unsupported(platform Platform, kind Kind) *Error {
	return &Error{
		Code:     CodeUnsupported,
		Platform: platform,
		Message:  fmt.Sprintf("%s 不支持 %s", platform, kind),
	}
}

// AsError 提取领域错误。
func AsError(err error) (*Error, bool) {
	var target *Error
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// IsRisk 判断是否为风控错误。
func IsRisk(err error) bool {
	e, ok := AsError(err)
	return ok && e.Code == CodeRisk
}
