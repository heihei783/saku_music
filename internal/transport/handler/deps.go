// Package handler implements the HTTP endpoint controllers for the transport layer.
package handler

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/config"
	"github.com/heihei783/saku_music/internal/infra/session"
	"github.com/heihei783/saku_music/internal/infra/upstream"
	"github.com/heihei783/saku_music/internal/service"
	"github.com/heihei783/saku_music/internal/transport/response"
)

// Deps holds all dependencies injected into the HTTP handlers.
type Deps struct {
	Cfg      config.Config
	Reg      *domain.Registry
	Sessions *session.Store
	Sidecars []*upstream.Sidecar
	Catalog  *service.CatalogService
	Auth     *service.AuthService
	Music    *service.MusicService
	WebUI    fs.FS
	Log      *slog.Logger
	Started  time.Time
}

// Handler groups all HTTP endpoint methods.
type Handler struct {
	Deps
}

// New constructs a Handler from Deps.
func New(deps Deps) *Handler {
	if deps.Log == nil {
		deps.Log = slog.Default()
	}
	if deps.Started.IsZero() {
		deps.Started = time.Now()
	}
	return &Handler{Deps: deps}
}

func (h *Handler) healthOf(ctx context.Context, p domain.Provider) (bool, string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := p.Health(ctx); err != nil {
		return false, domain.MessageOf(err)
	}
	return true, ""
}

// kickSidecar 后台唤醒挂掉或冷启动的 sidecar（非阻塞）。
func (h *Handler) kickSidecar(platform string) {
	name := platform
	if platform == string(domain.Tencent) {
		name = "qq"
	}
	for _, sc := range h.Sidecars {
		if sc.Name() == name {
			go func(s *upstream.Sidecar) {
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				defer cancel()
				_ = s.Ensure(ctx)
			}(sc)
			return
		}
	}
}

func (h *Handler) HandleIndex(w http.ResponseWriter, r *http.Request) {
	if h.WebUI == nil {
		response.Error(w, r, domain.NewError(http.StatusNotFound, domain.CodeNotFound, "前端静态资源未挂载（API-only 模式）"))
		return
	}
	page, err := fs.ReadFile(h.WebUI, "index.html")
	if err != nil {
		response.Error(w, r, domain.NewError(http.StatusInternalServerError, domain.CodeInternal, "控制台页面缺失"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page)
}

func (h *Handler) HandleNotFound(w http.ResponseWriter, r *http.Request) {
	response.Error(w, r, domain.NewError(http.StatusNotFound, domain.CodeNotFound, "没有这个接口：%s %s", r.Method, r.URL.Path))
}

func (h *Handler) HandleStudio(w http.ResponseWriter, r *http.Request) {
	if h.WebUI == nil {
		response.Error(w, r, domain.NewError(http.StatusNotFound, domain.CodeNotFound, "前端静态资源未挂载（API-only 模式）"))
		return
	}
	page, err := fs.ReadFile(h.WebUI, "studio.html")
	if err != nil {
		response.Error(w, r, domain.NewError(http.StatusInternalServerError, domain.CodeInternal, "studio 页面缺失"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page)
}

func (h *Handler) HandleStudioAsset() http.Handler {
	if h.WebUI == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			response.Error(w, r, domain.NewError(http.StatusNotFound, domain.CodeNotFound, "前端静态资源未挂载"))
		})
	}
	files := http.FileServer(http.FS(h.WebUI))
	return http.StripPrefix("/studio/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		files.ServeHTTP(w, r)
	}))
}

func (h *Handler) HandleHealth(w http.ResponseWriter, r *http.Request) {
	type providerHealth struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Healthy bool   `json:"healthy"`
		Message string `json:"message,omitempty"`
	}
	all := h.Reg.All()
	items := make([]providerHealth, 0, len(all))
	allOK := true
	for _, p := range all {
		ok, msg := h.healthOf(r.Context(), p)
		if !ok {
			allOK = false
		}
		info := p.Info()
		items = append(items, providerHealth{ID: info.ID, Name: info.Name, Healthy: ok, Message: msg})
	}
	sidecarStatuses := make([]upstream.Status, 0, len(h.Sidecars))
	for _, sc := range h.Sidecars {
		st := sc.Status(r.Context())
		if !st.Healthy {
			allOK = false
		}
		sidecarStatuses = append(sidecarStatuses, st)
	}
	status := http.StatusOK
	statusText := "ok"
	if !allOK {
		status = http.StatusServiceUnavailable
		statusText = "degraded"
	}
	response.JSON(w, status, map[string]any{
		"status":    statusText,
		"ok":        allOK,
		"uptimeSec": int(time.Since(h.Started).Seconds()),
		"providers": items,
		"sidecars":  sidecarStatuses,
	})
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (h *Handler) providerFor(r *http.Request) (domain.Provider, string, error) {
	id := strings.TrimSpace(r.PathValue("provider"))
	if id == "" {
		return nil, "", domain.ErrBadRequest("缺少 provider")
	}
	p, err := h.Reg.MustGet(id)
	if err != nil {
		return nil, id, err
	}
	return p, id, nil
}

func (h *Handler) providerOrSingle(r *http.Request) (domain.Provider, string, error) {
	id := strings.TrimSpace(r.URL.Query().Get("provider"))
	if id != "" {
		p, err := h.Reg.MustGet(id)
		if err != nil {
			return nil, id, err
		}
		return p, id, nil
	}
	all := h.Reg.All()
	switch len(all) {
	case 0:
		return nil, "", domain.NewError(http.StatusServiceUnavailable, domain.CodeInternal, "尚未注册任何音乐提供方")
	case 1:
		p := all[0]
		return p, p.Info().ID, nil
	default:
		return nil, "", domain.ErrBadRequest("请通过 ?provider= 指定平台")
	}
}
