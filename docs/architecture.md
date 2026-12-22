# 分层与依赖规则

本项目采用前后端分离 + 后端五层单向依赖架构，跨层不允许反向引用。

```
web/                            前端（零构建静态资源，由 web/embed.go 嵌入）
cmd/saku/                       组合根（唯一知道"有哪些平台"并完成依赖注入的地方）
   │
   ├─▶ internal/transport/      接入层：router / middleware / response / handler（含 Meting 协议适配）
   │        │
   │        ▼
   ├─▶ internal/service/        业务编排层：music（曲库/个人库/发现）、catalog（能力/缓存）、auth（登录状态机）
   │        │
   │        ▼
   ├─▶ internal/domain/         领域模型与端口接口：music.go / catalog.go / auth.go（纯定义，无外部依赖）
   │        ▲
   ├─▶ internal/platform/*      平台内聚实现：netease / qq / kugou（adapter / auth / client / backend）
   │
   └─▶ internal/infra/*         基础设施：config / httpx / session / upstream（sidecar 托管）
```

## 1. 各层职责

| 层 | 包 | 只做这些事 | 禁止 |
| --- | --- | --- | --- |
| 前端 | `web/` | `saku studio` 页面、样式、交互、音频播放、本地缓存 | 直接直连上游第三方域名 |
| 接入 | `internal/transport` | 路由注册、会话/CORS/恢复中间件、参数校验、统一 JSON/Error 信封、Meting 适配 | 平台分支、上游 HTTP、缓存策略 |
| 业务 | `internal/service` | 跨平台聚合、曲库编排、能力准入与缓存、登录挑战/轮询状态机 | 依赖 HTTP 框架细节或具体平台协议 |
| 领域 | `internal/domain` | `Track / Playlist / SearchResult / Error`、`CatalogAdapter`、`AuthProvider` 接口 | import 任何 `transport` / `service` / `platform` / `infra` |
| 平台 | `internal/platform/{netease,qq,kugou}` | 平台协议、签名、Cookie 注入、字段归一化、VIP 签到 | import `transport` / `service` / 彼此 |
| 基础设施 | `internal/infra/{config,httpx,session,upstream}` | 配置加载、HTTP 工具、会话持久化、Node sidecar 进程托管 | 业务语义 |

## 2. 端口与装配

`cmd/saku/main.go` 是唯一知道平台清单与组装顺序的地方：

- 创建 `infra/session.Store` 与三个平台的 `upstream.Sidecar`（其中酷狗默认注入 `platform=lite`）。
- 创建 `netease`、`qq`、`kugou` 三个平台实现，注册到 `domain.Registry`，并注入 `service.CatalogService`、`service.AuthService`、`service.MusicService`。
- 将服务与 `web.FS` 注入 `transport.New(handler.Deps{...})`。

新增平台时只需：
1. 在 `internal/platform/<name>/` 实现 `domain.Provider`、`domain.CatalogAdapter`、`domain.AuthProvider` 等接口；
2. 在 `cmd/saku/main.go` 中完成装配与注册；
3. 接入层路由（`/api/v1/*`、`/meting`、`/api/<name>/*`）自动可用。

## 3. 已知实现偏离

- 当前 `internal/platform/{netease,qq,kugou}/backend.go` 会 import `internal/service`（因为 `PlatformBackend`、`ItemToTrack` 等暂定义在 `internal/service/music.go`），且 `internal/platform/qq/backend.go` 持有 `*service.CatalogService`。后续可将相关接口与映射函数下沉至 `internal/domain/` 以完全恢复单向依赖。

## 4. 加东西时先问

1. 这是平台协议/签名/字段映射细节吗？→ `internal/platform/<platform>/`
2. 这是跨平台通用的业务规则或缓存策略吗？→ `internal/service/`
3. 这是领域实体或端口接口吗？→ `internal/domain/`
4. 这是 HTTP 协议参数/响应信封/代理转发吗？→ `internal/transport/`
5. 这是配置、HTTP 客户端、会话存储或进程管理吗？→ `internal/infra/`
