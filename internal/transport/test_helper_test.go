package transport

import (
	"log/slog"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/config"
	"github.com/heihei783/saku_music/internal/infra/session"
	"github.com/heihei783/saku_music/internal/infra/upstream"
	"github.com/heihei783/saku_music/internal/platform/kugou"
	"github.com/heihei783/saku_music/internal/platform/netease"
	"github.com/heihei783/saku_music/internal/platform/qq"
	"github.com/heihei783/saku_music/internal/service"
	"github.com/heihei783/saku_music/internal/transport/handler"
	"github.com/heihei783/saku_music/web"
)

func newTestServer(cfg config.Config, reg *domain.Registry, store *session.Store, sidecars []*upstream.Sidecar, cat *service.CatalogService, authSvc *service.AuthService, log *slog.Logger) *Server {
	qqClient := qq.NewClient(cfg.QQ.BaseURL, cfg.QQ.RequestTimeout)
	kgClient := kugou.NewClient(cfg.Kugou.BaseURL, cfg.Kugou.RequestTimeout)
	musicSvc := service.NewMusicService(
		reg,
		cat,
		netease.NewBackend(reg),
		qq.NewBackend(qqClient, cat),
		kugou.NewBackend(kgClient),
	)
	return New(handler.Deps{
		Cfg:      cfg,
		Reg:      reg,
		Sessions: store,
		Sidecars: sidecars,
		Catalog:  cat,
		Auth:     authSvc,
		Music:    musicSvc,
		WebUI:    web.FS,
		Log:      log,
	})
}
