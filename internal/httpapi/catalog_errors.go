package httpapi

import (
	"net/http"

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/music"
)

// catalogError 把领域错误翻译成统一的 HTTP 错误信封。
//
// 这是唯一一处 domain → HTTP 的映射；catalog 不需要知道 HTTP，httpapi 也
// 不需要知道具体平台。
func catalogError(err error) error {
	if err == nil {
		return nil
	}
	domainErr, ok := catalog.AsError(err)
	if !ok {
		return music.WrapError(http.StatusBadGateway, music.CodeUpstreamError, err, "%s", err.Error())
	}
	code := music.CodeUpstreamError
	switch domainErr.Code {
	case catalog.CodeBadRequest:
		code = music.CodeBadRequest
	case catalog.CodeUnsupported:
		code = music.CodeNotSupported
	case catalog.CodeRisk:
		code = music.CodeRiskControl
	case catalog.CodeNotFound:
		code = music.CodeNotFound
	}
	message := domainErr.Message
	if domainErr.Link != "" {
		message += "（" + domainErr.Link + "）"
	}
	converted := music.NewError(domainErr.HTTPStatus(), code, "%s", message)
	if domainErr.Platform != "" {
		converted = converted.WithProvider(string(domainErr.Platform))
	}
	return converted
}
