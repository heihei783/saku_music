# saku_music

多平台聚合的音乐软件后端：**用一套归一化接口同时接住网易云音乐（已接入）与后续的 QQ 音乐 / Spotify / 酷狗 等平台**，特色是让 agent 跨平台识别歌单、理解心情与经历，按你的口味放歌。

当前状态：网易云音乐已完整接通（459 条上游路由），扫码登录、账号密码登录、歌曲/专辑/歌手/歌单搜索、播放地址与歌词等能力可直接使用。

---

## 架构

```
App / Web / Agent
      │  HTTP + JSON
      ▼
┌─────────────────────────────────────────────────────┐
│  saku 网关  (Go, 本项目)                              │
│                                                     │
│  httpapi   传输：参数/序列化/错误信封                  │
│  meting    表示：Meting 协议 DTO                      │
│  catalog   领域：模型 + Adapter 端口 + 能力 + 缓存      │
│  adapter/* 基础设施：netease / tencent / kugou │
│  auth      账号域：四平台扫码 / cookie 登录 + 资料      │
│  /meting?server=…   四平台统一入口                     │
│  /api/v1/*          登录、个人库（账号域）              │
│  /api/<p>/*         网易云原始路由转发（459 条）        │
└───────────────────────┬─────────────────────────────┘
                        │  HTTP 127.0.0.1:3000（可选）
                        ▼
┌─────────────────────────────────────────────────────┐
│  api-enhanced  (Node sidecar, 由网关托管)             │
│  一条 URL 一个网易云接口，共 459 条；提供登录/个人库    │
└─────────────────────────────────────────────────────┘
```

三个接口面刻意分开：

* **Meting 兼容层** `/meting?server=netease|tencent|kugou&type=…` —— 从 [ELDment/meting](https://github.com/ELDment/meting) 的 PHP 实现移植成 Go，三家平台共用一套曲目字段。分层与依赖规则见 [docs/architecture.md](docs/architecture.md)，协议细节见 [docs/meting.md](docs/meting.md)。
* 上游三个开源项目怎么对接、Go 负责什么：[docs/upstream.md](docs/upstream.md)。
* 登录态怎么存、怎么带、为什么不上 JWT：[docs/session.md](docs/session.md)。`/healthz` 不再制造会话，CORS 走白名单，会话文件损坏会自动备份重启。`n`n* **归一化层** `/api/v1/*` —— 登录、我喜欢的音乐、订阅歌单、SSE 登录推送。四平台账号统一走 `/api/v1/auth/{platform}/*`，详见 [docs/auth.md](docs/auth.md)。
* **原始转发层** `/api/<provider>/*` —— 网易云 459 条接口全部可用，不必等适配器补齐。

## 快速开始

前置：Go ≥ 1.24、Node.js ≥ 18。

```bash
# 1. 安装上游依赖（只需一次）
cd deploy/netease && npm install && cd ../..
cd deploy/kugou  && npm install && cd ../..   # 酷狗扫码/短信/用户资料
cd deploy/qq     && npm install --ignore-scripts && cd ../..   # QQ 扫码/资料

# 2. 启动网关（会自动把 api-enhanced 作为子进程拉起）
go run ./cmd/saku

# 3. 浏览器打开控制台：扫码登录 + 搜索
#    http://127.0.0.1:8080/
```

启动日志里会看到上游就绪、网关监听地址，以及几条常用链接。

```bash
# 搜索（归一化）
curl "http://127.0.0.1:8080/api/v1/search?q=七里香&type=song&limit=5"

# 扫码登录
curl -X POST "http://127.0.0.1:8080/api/v1/auth/netease/qr"
curl "http://127.0.0.1:8080/api/v1/auth/netease/qr/check?key=<key>"

# 原始路由：歌词 / 播放地址 / 歌单详情
curl "http://127.0.0.1:8080/api/netease/lyric?id=347230"
curl "http://127.0.0.1:8080/api/netease/song/url/v1?id=347230&level=exhigh"
curl "http://127.0.0.1:8080/api/netease/playlist/detail?id=24381616"

# 上游路由总表
curl "http://127.0.0.1:8080/api/netease/_routes"
```

想让网关连一个已经在跑的 api-enhanced（例如 Docker / 远程机器）：

```bash
SAKU_NETEASE_BASE_URL=http://127.0.0.1:3000 SAKU_NETEASE_AUTOSTART=false go run ./cmd/saku
```

## HTTP 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/` | 内置控制台（扫码登录 + 我喜欢的音乐 + 订阅歌单 + 搜索 + 播放） |
| GET | `/studio/` | **saku studio** 主界面：可收起的边框、跨平台收藏聚合、深浅色切换与风格（毛玻璃 / 像素） |
| GET | `/healthz` | 网关与上游健康状态 |
| GET | `/api/v1/providers` | 提供方列表与能力 |
| GET | `/api/v1/search` | 归一化搜索，`q`、`type=song\|album\|artist\|playlist`、`limit`、`offset`、`provider` |
| POST | `/api/v1/auth/{provider}/qr` | 生成扫码登录二维码（含 data URL） |
| GET | `/api/v1/auth/{provider}/qr/check?key=` | 轮询扫码状态：`waiting/scanned/success/expired/refused` |
| GET | `/api/v1/auth/{provider}/qr/stream?key=` | **SSE 实时登录推送**：`open/status/login/expired/error/timeout` |
| GET | `/api/v1/auth/{provider}/capabilities` | 该平台支持的登录方式 `{qr, cookie, password}` |
| POST | `/api/v1/auth/{provider}/cookie` | cookie 登录，body `{"cookie":"…"}` |
| POST | `/api/v1/auth/{provider}/login` | 手机号或邮箱 + 密码登录 |
| GET | `/api/v1/auth/{provider}/status` | 登录态与账号信息 |
| POST | `/api/v1/auth/{provider}/logout` | 退出登录（清除该平台 cookie） |
| GET | `/api/v1/me/liked` | **我喜欢的音乐**，`limit`、`offset` 对 id 列表分页 |
| GET | `/api/v1/me/playlists` | **我创建 / 订阅的歌单** |
| GET | `/api/v1/playlists/{id}` | 歌单详情与曲目，`limit`、`offset` |
| GET | `/api/v1/image?url=&w=` | 封面/头像代理（补 Referer、`w` 走 CDN 缩放） |
| GET | `/api/v1/audio?url=` | 音频代理（支持 Range，可拖动进度条） |
| ANY | `/api/{provider}/{route...}` | 原始路由转发（自动注入登录 cookie） |
| GET | `/api/{provider}/_routes` | 该平台上游路由表 |
| GET | `/meting` | **Meting 兼容接口**：`server=netease\|tencent\|kugou`、`type=search\|song\|album\|artist\|playlist\|url\|lyric\|pic`、`format=false` 取原始响应 |
| GET | `/api.php` | `/meting` 的别名（可直接替换现有 Meting 部署） |

### 会话

网关给每个客户端发一个会话（cookie `saku_sid`，或请求头 `X-Session-Id` / `Authorization: Bearer <sid>`，三者等价，方便 App、小程序等非浏览器客户端）。**所有平台的登录 cookie 都存在这个会话里**，客户端永远不需要接触 `MUSIC_U` 之类的凭据；登录成功、cookie 轮换、退出登录都由网关自动处理，并落盘到 `.data/sessions.json`。

落盘是**防抖**的：会话一变就在 ~300ms 内写盘（而不是等 30 秒的定时器），所以"扫码登录完立刻重启网关"也不会掉登录态；重启后同一个 `saku_sid` 继续有效。登录成功与退出登录还会额外立刻 `Save()` 一次，避免"刚登录就被 kill"。

几个容易踩的坑（都已经兜住）：

- **数据目录不能跟着工作目录跑**：默认不再是裸的 `./.data`。已有 `./.data/sessions.json` 就继续用它（升级不丢），否则落到每用户配置目录（Windows `%AppData%\saku`，Linux `~/.config/saku`）。启动日志里 `sessions` 字段就是实际使用的绝对路径 —— 换目录启动时对一眼就知道。
- **sidecar 刚重启时 `/status` 会短暂失败**：这种"上游抖动"不再把已登录判成未登录，而是返回 `loggedIn: true` + `degraded: true`（cookie 在 = 登录态在），前端也不会因此把人踢回登录页。
- **退出登录同样立刻落盘**，否则重启后会把已经清掉的 cookie 又读回来。

```bash
# 非浏览器客户端：拿一次 sid，之后带在头上
curl -i -X POST "http://127.0.0.1:8080/api/v1/auth/netease/qr"
# → X-Session-Id: 5f0c…（同时 Set-Cookie: saku_sid=…）
curl -H "X-Session-Id: 5f0c…" "http://127.0.0.1:8080/api/v1/search?q=晴天"
```

### 归一化搜索结果

```json
{
  "provider": "netease",
  "query": "七里香",
  "kind": "song",
  "total": 307,
  "limit": 5,
  "offset": 0,
  "hasMore": true,
  "tracks": [
    {
      "provider": "netease",
      "id": "2647102754",
      "title": "七里香 (女声版)",
      "artists": [{ "id": "0", "name": "吉拉朵" }],
      "album": {
        "id": "253992304",
        "name": "吉拉朵的合集一",
        "coverUrl": "http://p3.music.126.net/…/109951170157396676.jpg"
      },
      "durationMs": 261903,
      "fee": 8,
      "playable": true
    }
  ],
  "fetchedAt": "2026-11-29T10:26:10Z"
}
```

`fee` 沿用各平台付费标记（网易云：0 免费、1 VIP、4 付费专辑、8 低音质免费），`playable` 是"免登录能否播"的提示。

### 登录后的音乐库

登录成功后，网关用会话里的 cookie 直接读用户库：

| 接口 | 上游 | 归一化 |
| --- | --- | --- |
| `GET /api/v1/me/liked` | `/likelist` + `/song/detail` 批量 | 对 id 列表分页，返回 `{total, tracks, hasMore}` |
| `GET /api/v1/me/playlists` | `/user/playlist` | 我创建 + 我收藏，带 `specialType=5`（我喜欢的音乐）、`subscribed` |
| `GET /api/v1/playlists/{id}` | `/playlist/detail` | 歌单元信息 + 曲目，支持 `limit/offset` |

```bash
curl -b cookies.txt "http://127.0.0.1:8080/api/v1/me/liked?limit=50"
curl -b cookies.txt "http://127.0.0.1:8080/api/v1/me/playlists"
curl -b cookies.txt "http://127.0.0.1:8080/api/v1/playlists/24381616?limit=100"
```

### 实时登录（SSE）

`GET /api/v1/auth/{provider}/qr/stream?key=…` 用 Server-Sent Events 推登录进度，服务端每 2 秒轮询上游、状态变化才推送，成功后立刻把 cookie 与会话落盘：

```
event: open     data: {"key":"…"}
event: status   data: {"status":"waiting","code":801}
event: status   data: {"status":"scanned","code":802}
event: login    data: {"status":"success","account":{"userId":"…","nickname":"…","avatarUrl":"…"}}
```

前端不需要掐点轮询，也不会因为一次网络抖动漏掉"已登录"；EventSource 不可用时控制台会自动降级为轮询。

### 静态资源代理

封面、头像、音频都走网关代理，解决三件事：上游防盗链（补 `Referer`）、`http://` 图片在 https 页面被当混合内容拦掉、以及跨平台图片域名不一致。

```
GET /api/v1/image?url=http%3A%2F%2Fp3.music.126.net%2F…jpg&w=96   # w 交给 CDN 缩放
GET /api/v1/audio?url=http%3A%2F%2Fm701.music.126.net%2F…mp3      # 支持 Range（206）
```

代理只放行白名单域名（网易云 / QQ 音乐 / 酷狗 CDN），拒绝字面 IP，避免变成开放代理。

### 控制台

![登录与搜索](docs/screenshots/console-search.png)

扫码登录、我喜欢的音乐、订阅歌单、搜索、封面、行内播放都在同一页；登录态变化通过 SSE 实时反映到页面。

## 前端界面（saku studio）

`http://127.0.0.1:8080/studio/` 是新做的主界面：左边是一条能收起/展开的边框（各平台入口 + 一个把三个平台收藏去重合并的「全部收藏」入口），右上角是**深浅色**开关和**风格**入口（毛玻璃 / 像素），底部是播放器。所有状态变化都有过渡；切深浅色或换风格时，新配色会从你点下的那个角、在界面**背后**铺开，内容始终在上面。

零构建、零 CDN，静态资源走 `embed.FS`。只想看界面、不想起网关：

```bash
node scripts/webui-preview.mjs    # http://127.0.0.1:4599（自动进入演示数据模式）
```

设计令牌、动效实现、聚合规则与已知缺口见 [docs/frontend.md](docs/frontend.md)。

## 目录结构

```
cmd/saku/                入口：配置 → 会话 → sidecar → provider → HTTP
internal/config/         环境变量 / .env 配置
internal/music/          平台无关契约：Provider 接口、归一化类型、错误码、注册表
internal/music/netease/  账号域：api-enhanced 客户端、登录、个人音乐库、路由目录
internal/catalog/        领域层：Item/Media/Lyrics 模型、Adapter 端口、能力检查、缓存
internal/adapter/        基础设施层：netease(eapi) / tencent / kugou 三个平台
internal/httpx/          适配器共用 HTTP 工具（gzip、JSONP、签名辅助）
internal/meting/         表示层：Meting 协议的 DTO 编解码
internal/auth/           账号域：四平台扫码 / cookie 登录、账号资料归一化
internal/auth/{netease,qq,kugou}  各平台登录实现
internal/session/        会话与各平台 cookie 存储（内存 + 防抖落盘，重启不丢）
internal/upstream/       sidecar 进程托管（拉起 / 健康检查 / 退出清理）
internal/httpapi/        HTTP 路由、中间件、归一化接口、SSE 登录、图片/音频代理、控制台
internal/httpapi/webui/  内嵌前端：index.html（旧控制台）+ studio.*（saku studio）
deploy/netease/          上游启动器（依赖 api-enhanced 的 npm 包）
scripts/                 路由目录生成脚本
docs/netease.md          网易云接入细节（字段映射、登录时序、排障）
docs/screenshots/        控制台截图
```

## 常用配置

全部通过 `SAKU_` 前缀环境变量或项目根目录 `.env` 配置，见 [.env.example](.env.example)。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `SAKU_ADDR` | `127.0.0.1:8080` | 网关监听地址 |
| `SAKU_DATA_DIR` | 见下 | 会话落盘目录（默认：已有 `./.data/sessions.json` 就继续用它，否则用系统配置目录 `…/saku`；启动日志会打出绝对路径） |
| `SAKU_SESSION_TTL` | `720h` | 会话空闲过期时间 |
| `SAKU_LOG_LEVEL` | `info` | `debug/info/warn/error` |
| `SAKU_LOG_FILE` | 空 | 追加写日志文件 |
| `SAKU_NETEASE_PORT` | `3000` | 上游监听端口 |
| `SAKU_QQ_PORT` | `3200` | QQ 音乐 sidecar 端口 |
| — | `<dataDir>/qq-auth-session.enc` | QQ 登录会话的加密落盘文件（自动生成） |
| — | `<dataDir>/qq-session.key` | 上面那个文件的加密密钥（首次启动生成，0600，勿删） |
| `SAKU_NETEASE_AUTOSTART` | `true` | 是否由网关拉起 sidecar |
| `SAKU_NETEASE_BASE_URL` | `http://127.0.0.1:3000` | 上游地址 |
| `SAKU_NETEASE_REAL_IP` | 空 | 海外部署时伪装中国 IP |

## 接入下一个音乐平台

1. 在 `internal/music/<平台>/` 里实现 `music.Provider`（`Info`、`Health`、三个登录方法、`Search`、`Raw`）。
   可选接口：`music.PasswordAuthenticator`（账密登录）、`music.RouteLister`（暴露路由表）。
2. 平台若需要 HTTP 上游服务，用 `internal/upstream.Sidecar` 托管，和网易云一样配置端口与启动脚本。
3. 在 `cmd/saku/main.go` 里 `registry.Add(...)`。
4. 归一化层无需改动：`/api/v1/search?provider=<新平台>`、`/api/<新平台>/<route>`、`/api/v1/auth/<新平台>/*` 立刻可用。

## 已知边界

* 归一化搜索目前覆盖 **单曲 / 专辑 / 歌手 / 歌单**；其它类型（MV、歌词、电台、用户）请走原始转发，例如 `/api/netease/search?keywords=x&type=1004`。
* 播放地址、歌词等**按需走原始转发**，这样上游新增能力不用等网关升级。
* 图片/音频代理按**域名白名单**放行；接入新平台时把它的 CDN 域名加到 `internal/httpapi/handlers_image.go` 的 `imageHostAllowlist`。
* 手机号密码登录可能触发网易云风控（`code=-462`，需要行为验证码），此时请用扫码登录；扫码是首选路径。
* 同一出口 IP 频繁匿名搜索同样会被风控。网关会返回 `429 risk_control` 并在 message 里给出验证链接；登录后重试、或换出口 IP 通常就能恢复（`SAKU_NETEASE_REAL_IP` 解决的是"海外拿不到完整结果"，不绕过风控）。
* Meting 层各平台能力并不齐：QQ/酷狗的播放地址现在需要账号，网易云的搜索类接口受出口 IP 风控影响。详见 [docs/meting.md](docs/meting.md)；前端对接接口见 [docs/api.md](docs/api.md)。
* 无头浏览器会把标签页标记为 hidden，Chromium 会推迟媒体加载，音频无法在无头环境里验证播放；音频代理本身用 `curl -r 0-1023` 验证为 `206 Partial Content`。
* 上游需要 `generateConfig()` 才能用 xeapi 类接口（`/song/url/v1` 等）；`deploy/netease/app.js` 已处理，不要自己改成裸 `serveNcmApi`。

## License

MIT，见 [LICENSE](LICENSE)。上游 [api-enhanced](https://github.com/NeteaseCloudMusicApiEnhanced/api-enhanced) 亦为 MIT。
