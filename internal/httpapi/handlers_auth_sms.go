package httpapi

import (
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/music"
)

type smsSendRequest struct {
	Mobile      string `json:"mobile"`
	CountryCode string `json:"countryCode"`
}

type smsLoginRequest struct {
	Mobile      string `json:"mobile"`
	Code        string `json:"code"`
	CountryCode string `json:"countryCode"`
}

// handleSMSSend 发送手机验证码。
//
//	POST /api/v1/auth/{provider}/sms/send  {"mobile":"138…","countryCode":"86"}
func (s *Server) handleSMSSend(w http.ResponseWriter, r *http.Request) {
	platform, _, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var body smsSendRequest
	if err := decodeJSON(r, 16<<10, &body); err != nil {
		writeError(w, r, err)
		return
	}
	mobile := strings.TrimSpace(body.Mobile)
	if mobile == "" {
		writeError(w, r, music.ErrBadRequest("缺少手机号"))
		return
	}
	if err := s.auth.SendCode(r.Context(), platform, mobile, strings.TrimSpace(body.CountryCode)); err != nil {
		writeError(w, r, authError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": string(platform),
		"sent":     true,
		"mobile":   maskMobile(mobile),
		"hint":     "验证码已发送，5 分钟内有效",
	})
}

// handleSMSLogin 用手机号 + 验证码登录，成功后写会话。
//
//	POST /api/v1/auth/{provider}/sms/login  {"mobile":"138…","code":"123456"}
func (s *Server) handleSMSLogin(w http.ResponseWriter, r *http.Request) {
	platform, _, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var body smsLoginRequest
	if err := decodeJSON(r, 16<<10, &body); err != nil {
		writeError(w, r, err)
		return
	}
	mobile, code := strings.TrimSpace(body.Mobile), strings.TrimSpace(body.Code)
	if mobile == "" || code == "" {
		writeError(w, r, music.ErrBadRequest("缺少手机号或验证码"))
		return
	}
	result, err := s.auth.LoginBySMS(r.Context(), platform, mobile, code, strings.TrimSpace(body.CountryCode))
	if err != nil {
		writeError(w, r, authError(err))
		return
	}
	s.fillProfile(r.Context(), platform, result, result.Cookie)
	sess := sessionFrom(r.Context())
	s.persistLogin(sess, platform, result)

	payload := map[string]any{
		"provider": string(platform),
		"status":   result.Status,
		"profile":  result.Profile,
	}
	if result.Profile != nil {
		payload["account"] = toMusicAccount(result.Profile)
	}
	if isTrue(r.URL.Query().Get("debug")) {
		payload["debug"] = string(result.Raw)
	}
	writeJSON(w, http.StatusOK, payload)
}

// maskMobile 只回显首尾，日志与响应里都不落完整号码。
func maskMobile(mobile string) string {
	if len(mobile) < 7 {
		return "***"
	}
	return mobile[:3] + "****" + mobile[len(mobile)-4:]
}
