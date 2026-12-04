# saku_music

多平台聚合音乐网关与 Web 播放器：**用一套归一化接口同时接入网易云音乐、QQ 音乐、酷狗音乐**，内置零构建的 `saku studio` 前端，支持跨平台收藏聚合、发现页、同步歌词、音质切换、本地下载与酷狗概念版每日 VIP 自动领取。

---

## 架构

前后端已彻底解耦：前端位于顶层 `web/`（通过 `web/embed.go` 内嵌），后端 `internal/` 采用五层单向依赖架构：

```
Web (web/) / App / Agent
       │  HTTP + JSON / SSE
       ▼
┌──────────────────────────────────────────────────────────┐
│  saku 网关 (Go)                                          │
│                                                          │
│  internal/transport   接入层：router / middleware /      │
│                       response / handler（含 Meting）    │
│  internal/service     业务编排层：music / catalog / auth  │
│  internal/domain      领域模型与端口接口（无外部依赖）    │
│  internal/platform    平台内聚实现：netease / qq / kugou │
│  internal/infra       基础设施：config / httpx / session │
│                       / upstream (sidecar 托管)          │
└───────────────────────┬──────────────────────────────────┘
                        │  Node sidecar（由网关自动托管）
                        ▼
        netease (:3000) / kugou (:3001, lite) / qq (:3200)
```

三个接口面刻意分开：

* **Meting 兼容层** `/meting?server=netease|tencent|kugou&type=…` —— 从 [ELDment/meting](https://github.com/ELDment/meting) 的 PHP 实现移植成 Go，三家平台共用一套曲目字段。分层与依赖规则见 [docs/architecture.md](docs/architecture.md)，协议细节见 [docs/meting.md](docs/meting.md)。
* 上游三个开源项目怎么对接、Go 负责什么：[docs/upstream.md](docs/upstream.md)。
* 登录态怎么存、怎么带、为什么不上 JWT：[docs/session.md](docs/session.md)。`/healthz` 不再制造会话，CORS 走白名单，会话文件损坏会自动备份重启。

* **归一化层** `/api/v1/*` —— 登录、我喜欢的音乐、订阅歌单、SSE 登录推送。四平台账号统一走 `/api/v1/auth/{platform}/*`，详见 [docs/auth.md](docs/auth.md)。
* **原始转发层** `/api/<provider>/*` —— 网易云 459 条接口全部可用，不必等适配器补齐。

## 快速开始与使用教程

### 1. 环境准备

- Go ≥ 1.24
- Node.js ≥ 18

### 2. 安装上游依赖（首次运行）

```bash
cd deploy/netease && npm install && cd ../..
cd deploy/kugou   && npm install && cd ../..
cd deploy/qq      && npm install --ignore-scripts && cd ../..
```

### 3. 启动网关

```bash
go run ./cmd/saku
```

启动后网关会自动拉起各平台 sidecar，并在约 150ms 后自动使用系统默认浏览器打开 **http://127.0.0.1:8080/studio/**（可通过 SAKU_AUTO_OPEN=false 关闭自动拉起）。

> **提示**：浏览器 Cookie（saku_sid）与本地缓存按**浏览器 + 主机名**隔离保存。http://127.0.0.1:8080 与 http://localhost:8080 的登录态互不共享，建议始终固定使用同一浏览器和同一地址访问。

### 4. 使用指南（saku studio）

1. **登录平台账号**
   - 点击左下角账号区或右上角头像打开「账号与登录」弹窗，支持：
     - **网易云音乐**：二维码扫码 / 手机号验证码 / Cookie
     - **QQ 音乐**：手机 QQ、微信、QQ 音乐三通道扫码 / Cookie
     - **酷狗音乐**：二维码扫码 / 手机号验证码 / Cookie（sidecar 默认以 platform=lite 概念版模式启动）
   - 登录状态会防抖落盘至会话文件（默认 %AppData%\saku\sessions.json 或 ~/.config/saku/sessions.json），重启网关不掉登录。
2. **酷狗每日 VIP 自动领取**
   - 登录酷狗账号后，前端会自动调用 POST /api/v1/auth/kugou/vip/checkin 领取今日酷狗概念版 VIP 并尝试升级畅听 VIP（之后每天首次打开也会自动检测领取，也可在账号弹窗手动点击「领每日 VIP」）。
   - 若此前在非 lite 模式下登录过酷狗，更新后请退出酷狗并重新扫码登录一次，使概念版 VIP 生效。
3. **浏览、搜索与聚合**
   - 左侧栏可在「全部收藏」（跨平台合并去重）、「发现」（每日推荐/推荐歌单/排行榜）与单平台个人库之间切换；点击左上角收起按钮（或按 [）可完全隐藏侧边栏。
   - 歌单/专辑/歌手详情页头部支持点击右上角折叠按钮收起，节省浏览空间。
   - 曲目列表会标注 VIP / 付费 徽标；无法播放时会直接提示具体原因（如需要 VIP 或版权受限）。
4. **播放、歌词与音质**
   - 底部播放器支持切换音质（128k / 320k / FLAC 无损）、顺序/随机/单曲循环、播放队列管理。
   - **查看歌词**：点击底部播放器左下角**唱片封面**、右侧歌词按钮或按 L 键即可打开/关闭同步歌词（支持译文与点击任意歌词跳转）。
   - **快捷操作**：顶栏右上角提供浅色/深色切换开关、毛玻璃/像素风格切换与设置入口。
5. **歌曲下载与本地保存路径**
   - 点击单曲右侧的下载按钮或播放器右下角下载按钮即可下载当前音质的音频。
   - 点击右上角「设置」→「下载目录」：
     - **留空**：走浏览器默认下载；
     - **填写本地绝对路径**（如 E:\Music）：后端会直接将音频保存至该本地目录（自动按 歌手 - 歌名.ext 命名）。

### 5. 命令行调试与连接外部 Sidecar

```bash
# 搜索（归一化）
curl "http://127.0.0.1:8080/api/v1/search?q=七里香&type=song&limit=5"

# 扫码登录
curl -X POST "http://127.0.0.1:8080/api/v1/auth/netease/qr"
curl "http://127.0.0.1:8080/api/v1/auth/netease/qr/check?key=<key>"

# 连接已经在运行的外部 api-enhanced
SAKU_NETEASE_BASE_URL=http://127.0.0.1:3000 SAKU_NETEASE_AUTOSTART=false go run ./cmd/saku
```

## HTTP 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/` | 自动跳转至 `/studio/` |
| GET | `/studio/` | **saku studio** 主界面：可完全收起侧边栏、跨平台收藏聚合、发现页、同步歌词、下载、深浅色开关与毛玻璃/像素风格 |
| GET | `/console` | 轻量调试控制台（扫码登录 + 搜索 + 播放） |
| GET | `/healthz` | 网关与上游健康状态 |
| GET | `/api/v1/providers` | 提供方列表与能力 |
| GET | `/api/v1/search` | 归一化搜索，`q`、`type=song\|album\|artist\|playlist`、`limit`、`offset`、`provider` |
| POST | `/api/v1/auth/{provider}/qr` | 生成扫码登录二维码（含 data URL） |
| GET | `/api/v1/auth/{provider}/qr/check?key=` | 轮询扫码状态：`waiting/scanned/success/expired/refused` |
| GET | `/api/v1/auth/{provider}/qr/stream?key=` | **SSE 实时登录推送**：`open/status/login/expired/error/timeout` |
| GET | `/api/v1/auth/{provider}/capabilities` | 该平台支持的登录方式 `{qr, cookie, password, sms}` |
| POST | `/api/v1/auth/{provider}/cookie` | cookie 登录，body `{"cookie":"…"}` |
| POST | `/api/v1/auth/{provider}/login` | 手机号或邮箱 + 密码登录 |
| POST | `/api/v1/auth/{provider}/sms/send` | 发送短信验证码 |
| POST | `/api/v1/auth/{provider}/sms/login` | 短信验证码登录 |
| POST | `/api/v1/auth/kugou/vip/checkin` | 酷狗概念版每日领 VIP 并尝试升级畅听 VIP |
| GET | `/api/v1/auth/{provider}/status` | 登录态与账号信息（含 VIP 状态） |
| POST | `/api/v1/auth/{provider}/logout` | 退出登录（清除该平台 cookie） |
| GET | `/api/v1/me/liked` | **我喜欢的音乐**，`limit`、`offset` 对 id 列表分页 |
| POST | `/api/v1/me/like` | 收藏 / 取消收藏曲目 |
| GET | `/api/v1/me/playlists` | **我创建 / 订阅的歌单** |
| GET | `/api/v1/playlists/{id}` | 歌单详情与曲目，`limit`、`offset` |
| GET | `/api/v1/albums/{id}` | 专辑详情与曲目 |
| GET | `/api/v1/artists/{id}` | 歌手详情与热门曲目 |
| GET | `/api/v1/discover` | 发现页（每日推荐 + 推荐歌单 + 排行榜） |
| GET | `/api/v1/image?url=&w=` | 封面/头像代理（补 Referer、`w` 走 CDN 缩放） |
| GET | `/api/v1/audio?url=` | 音频代理（支持 Range，可拖动进度条） |
| GET / POST | `/api/v1/download` | 歌曲下载：`GET` 浏览器附件下载；`POST` 带 `dir` 直接保存至本地目录 |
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
cmd/saku/                组合根：配置 → 会话 → sidecar → 平台与服务装配 → HTTP
web/                     前端静态资源（通过 web/embed.go 嵌入二进制）
├── studio.html          saku studio 入口页
├── studio/              app.css / api.js / auth.js / theme.js / app.js
└── index.html           轻量控制台
internal/
├── transport/           接入层：HTTP 路由、中间件、响应信封、模块控制器与 Meting 协议适配
├── service/             业务编排层：music（曲库/个人库/发现）、catalog（能力/缓存）、auth（登录状态机）
├── domain/              领域模型与端口接口：music.go / catalog.go / auth.go（无外部依赖）
├── platform/            平台内聚实现：netease / qq / kugou（adapter / auth / client / backend）
└── infra/               基础设施：config / httpx / session / upstream（sidecar 托管）
deploy/
├── netease/             网易云 api-enhanced 启动器
├── kugou/               酷狗 KuGouMusicApi 启动器（默认 platform=lite）
└── qq/                  QQ 音乐 qq-music-api 启动器
scripts/                 预览脚本（webui-preview.mjs）与路由生成脚本
docs/                    架构、API、认证、前端与平台接入文档
```

## 常用配置

全部通过 `SAKU_` 前缀环境变量或项目根目录 `.env` 配置，见 [.env.example](.env.example)。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `SAKU_ADDR` | `127.0.0.1:8080` | 网关监听地址 |
| `SAKU_AUTO_OPEN` | `true` | 启动后是否自动在系统默认浏览器打开 `/studio/` |
| `SAKU_DATA_DIR` | 见下 | 会话落盘目录（已有 `./.data/sessions.json` 则沿用，否则用系统配置目录 `…/saku`） |
| `SAKU_SESSION_TTL` | `720h` | 会话空闲过期时间 |
| `SAKU_LOG_LEVEL` | `info` | `debug/info/warn/error` |
| `SAKU_LOG_FILE` | 空 | 追加写日志文件 |
| `SAKU_NETEASE_PORT` | `3000` | 网易云 sidecar 监听端口 |
| `SAKU_KUGOU_PORT` | `3001` | 酷狗 sidecar 监听端口（默认注入 `platform=lite`） |
| `SAKU_QQ_PORT` | `3200` | QQ 音乐 sidecar 端口 |
| — | `<dataDir>/qq-auth-session.enc` | QQ 登录会话的加密落盘文件（自动生成） |
| — | `<dataDir>/qq-session.key` | QQ 会话加密密钥（首次启动生成，0600，勿删） |
| `SAKU_NETEASE_AUTOSTART` | `true` | 是否由网关拉起网易云 sidecar |
| `SAKU_NETEASE_BASE_URL` | `http://127.0.0.1:3000` | 网易云上游地址 |
| `SAKU_NETEASE_REAL_IP` | 空 | 海外部署时伪装中国 IP |

## 接入下一个音乐平台

1. 在 `internal/platform/<平台>/` 内实现 `domain.Provider`、`domain.CatalogAdapter`、`domain.AuthProvider` 等接口。
2. 平台若需要 HTTP 上游服务，在 `cmd/saku/main.go` 通过 `internal/infra/upstream.Sidecar` 托管。
3. 在 `cmd/saku/main.go` 将新平台装配进 `domain.Registry`、`service.CatalogService` 与 `service.AuthService`。
4. 传输层（`/api/v1/*`、`/meting`、`/api/<新平台>/*`）自动生效，无需改动。

## 已知边界

* 归一化搜索覆盖 **单曲 / 专辑 / 歌手 / 歌单**；其它类型（MV、电台、用户）请走原始转发，例如 `/api/netease/search?keywords=x&type=1004`。
* 图片/音频代理按**域名白名单**放行；接入新平台时把 CDN 域名加到 `internal/transport/handler/image.go` 的 `imageHostAllowlist`。
* 手机号密码登录可能触发网易云风控（`code=-462`），此时请优先使用扫码登录。
* 同一出口 IP 频繁匿名搜索同样可能触发风控（返回 `429 risk_control` 并附带验证链接），登录后重试通常可恢复。
* 无头浏览器会把标签页标记为 hidden，Chromium 会推迟媒体加载；音频代理可用 `curl -r 0-1023` 验证 `206 Partial Content`。

## License

MIT，见 [LICENSE](LICENSE)。上游 [api-enhanced](https://github.com/NeteaseCloudMusicApiEnhanced/api-enhanced) 亦为 MIT。
