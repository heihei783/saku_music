# 网易云音乐接入说明

本文记录 `saku` 网关与 [NeteaseCloudMusicApiEnhanced/api-enhanced](https://github.com/NeteaseCloudMusicApiEnhanced/api-enhanced) 的对接细节：上游长什么样、网关转成什么样、出问题怎么查。

* 上游版本：`@neteasecloudmusicapienhanced/api` **4.41.1**
* 上游路由数：**459**（`module/*.js` 一个文件一条路由）
* 网关适配器：`internal/music/netease/`

---

## 1. 上游形态

api-enhanced 是一个 Express 服务，把每个 `module/xxx_yyy.js` 挂成一条路由：

| 模块文件 | 路由 |
| --- | --- |
| `module/search.js` | `/search` |
| `module/cloudsearch.js` | `/cloudsearch` |
| `module/song_url_v1.js` | `/song/url/v1` |
| `module/playlist_detail.js` | `/playlist/detail` |
| `module/login_qr_key.js` | `/login/qr/key` |

即：文件名里的 `_` 变 `/`。三个例外在 `server.js` 的 `special` 表里，保留下划线：

```
daily_signin.js → /daily_signin
fm_trash.js     → /fm_trash
personal_fm.js  → /personal_fm
```

约定：

* 所有路由同时接受 GET / POST（`app.all`），参数从 query + body + multipart 合并。
* 返回体是网易云原始 JSON，HTTP 状态码来自模块。
* 登录凭据通过 `Cookie` 请求头或 `?cookie=` 传入；响应里的 `Set-Cookie` 会带回新的凭据。
* 需要 `generateConfig()` 预热的接口（`xeapi`/`eapi` 系列，例如 `/song/url/v1`）在缺少匿名 token 或 xeapi 公钥时会 404 并打印 `xeapi public key is missing`。

## 2. 网关做了什么

### 2.1 进程托管

`internal/upstream.Sidecar` 负责：

1. 启动前探测 `GET <base>/`，已经在跑就直接复用（外部模式）；
2. 否则用 `node app.js` 拉起子进程，注入 `PORT` / `HOST=127.0.0.1` / `NODE_ENV=production`；
3. 轮询 `/` 直到就绪（默认 45s 上限），失败只告警，不阻塞网关启动；
4. 子进程 stdout/stderr 逐行转发到网关日志（`msg=sidecar`）；
5. 网关退出时（Windows 用 `taskkill /T /F`）回收整个进程树。

`deploy/netease/app.js` 是启动器，注意它**必须先跑 `generateConfig()`**：

```js
await generateConfig()   // 匿名 token(MUSIC_A)、随机中国 IP、xeapi 公钥、neapi key
await serveNcmApi({ port, host, checkVersion: false })
```

跳过这步会让 `/song/url/v1` 之类接口稳定 404 —— 这是最容易踩的坑。

### 2.2 会话与 cookie

网易云的登录态是一串 cookie（`MUSIC_U`、`__csrf`、`MUSIC_A`…）。网关把它收进自己的会话里：

```
客户端 ──(saku_sid / X-Session-Id)──▶ 网关 ──(Cookie: MUSIC_U=…)──▶ api-enhanced
```

* 会话键：cookie `saku_sid`、请求头 `X-Session-Id`、`Authorization: Bearer <sid>`，三选一。
* 存储：`internal/session.Store`，内存表 + `.data/sessions.json` 原子落盘（30s 一次 + 退出时）。
* 回写：每次上游响应都合并 `Set-Cookie`；与原值不同则更新会话。
* 退出：`POST /api/v1/auth/netease/logout` 只清该平台的 cookie，不动其它平台。

### 2.3 原始转发

```
ANY /api/netease/<上游路由>
```

* 注入会话 cookie（客户端传的 `?cookie=` 会被丢弃，避免出现第二个凭据来源）；
* 透传 query / body / Content-Type，返回原样状态码与响应体；
* 路径只允许 `[A-Za-z0-9._~/-]`，拒绝 `..`；
* `GET /api/netease/_routes` 返回 459 条路由清单（由 `scripts/gen-netease-routes.ps1` 生成 `catalog.go`）。

### 2.4 静态资源代理

封面和头像来自 `p*.music.126.net`，直连有三个坑：防盗链、`http://` 混合内容、以及不同平台域名不同。统一走网关：

```
GET /api/v1/image?url=<原图>&w=<边长>   → 补 Referer/UA，w 转成 CDN 的 ?param=WxW
GET /api/v1/audio?url=<播放地址>        → 透传 Range，返回 206，可拖动进度条
```

白名单按域名后缀匹配：`music.126.net`、`music.163.com`、`gtimg.cn`、`qpic.cn`、`kugou.com`；字面 IP 直接拒绝，避免被当成内网探针或开放代理。

### 2.5 会话落盘

`.data/sessions.json` 是唯一状态。写入是防抖的：任何 `SetCookie` / `SetAccount` / 清除操作都会在约 300ms 后原子落盘（临时文件 + rename），另外每 30s 兜底一次、退出时再存一次。

也就是说：**扫码成功 → 300ms 内已经写盘**，此时重启网关，用同一个 `saku_sid` 或 `X-Session-Id` 仍然处于登录态（`login/status` 会返回 `loggedIn: true`）。

## 3. 登录时序

### 3.1 扫码（推荐）

```
客户端                      网关                                api-enhanced
  │  POST /api/v1/auth/netease/qr                                 │
  │───────────────────────────▶│  GET /login/qr/key               │
  │                            │─────────────────────────────────▶│ → unikey
  │                            │  GET /login/qr/create?key=&qrimg=true
  │                            │─────────────────────────────────▶│ → qrurl + qrimg(data URL)
  │◀── {key, qrUrl, qrImage} ──│                                  │
  │  （换端扫码，客户端每 2s 轮询）                                  │
  │  GET .../qr/check?key=     │  GET /login/qr/check?key=        │
  │───────────────────────────▶│─────────────────────────────────▶│ → code 801/802/803
  │◀── {status:"waiting"} ─────│                                  │
  │◀── {status:"success",      │  body.cookie + Set-Cookie        │
  │     account:{…}} ──────────│  写入会话；再查 /login/status 补全账号 │
```

状态映射：`800→expired`、`801→waiting`、`802→scanned`、`803→success`，其余 `unknown`。

### 3.2 手机号 / 邮箱 + 密码

```
POST /api/v1/auth/netease/login
{"phone":"138…","password":"…"}        // 或 {"email":"…"}，也支持 md5Password
```

上游走 `/login/cellphone` 或 `/login/email`。可能返回 `code=-462`（风控，需要行为验证码）→ 网关转成 `401 unauthorized`，并建议改用扫码。真实产品里二维码是主路径，账密只作备用。

### 3.3 实时推送（SSE）

`GET /api/v1/auth/netease/qr/stream?key=<key>` 把"轮询"搬到服务端：

| 事件 | 触发 |
| --- | --- |
| `open` | 连接建立，开始监听（带 key/provider） |
| `status` | 状态变化：`waiting`(801) / `scanned`(802) |
| `login` | 803 成功，带 `account`；此时 cookie 已写入会话并落盘 |
| `expired` / `refused` | 800 / 用户拒绝 |
| `error` | 上游错误，`code` 为网关错误码（风控 → `risk_control`） |
| `timeout` | 5 分钟仍未完成 |

要点：

* 服务端每 2s 调一次 `/login/qr/check`，每 15s 发一个 `: ping` 注释帧保活；
* 只有状态变化才推 `status`，避免刷屏；
* 网络抖动（非风控/未授权）不会中断流，继续重试；
* 登录成功会立即 `Save()` 会话，因此"扫码完马上关页面/重启"也不会丢登录态。

控制台优先用 SSE，`EventSource` 不可用或连接失败时自动降级到 2.5s 轮询。

## 4. 搜索字段映射

网易云有两套搜索接口，字段完全不同，适配器同时兼容：

| 归一化字段 | `/cloudsearch`（首选） | `/search`（兜底） |
| --- | --- | --- |
| `id` | `songs[].id` | 同 |
| `title` | `name` | 同 |
| `artists[]` | `ar[].id/name` | `artists[].id/name` |
| `album` | `al.id/name/picUrl` | `album.id/name/picUrl` |
| `durationMs` | `dt` | `duration` |
| `aliases` | `alia` | `alias` |
| `mv` | `mv` | `mvid` |
| `fee/playable` | `fee`（0/8 视为免登录可播） | 同 |

类型码：`song=1`、`album=10`、`artist=100`、`playlist=1000`、`mv=1004`、`lyric=1006`、`user=1002`、`radio=1009`、`video=1014`。

归一化只覆盖前四类；其余请走 `/api/netease/search?type=…`。`/cloudsearch` 返回 404 时自动回退 `/search`（测试覆盖：`TestSearchFallsBackToLegacyRoute`）。

### 4.1 个人音乐库

| 归一化接口 | 上游 | 说明 |
| --- | --- | --- |
| `GET /api/v1/me/liked?limit=&offset=` | `/likelist?uid=` → `/song/detail?ids=` | 先拿 id 列表（最近喜欢在前），按 `offset/limit` 切片，再每 500 首一批取详情 |
| `GET /api/v1/me/playlists` | `/user/playlist?uid=&limit=1000` | 我创建 + 我收藏；`specialType=5` 是"我喜欢的音乐"，`subscribed=true` 是收藏 |
| `GET /api/v1/playlists/{id}?limit=&offset=` | `/playlist/detail?id=` | 返回歌单元信息 + 曲目；上游一次性给出曲目，网关再做分页切片 |

`uid` 来自会话缓存的账号（登录时写入）；缓存缺失时用 cookie 调一次 `/login/status` 补全。未登录直接 `401 unauthorized`，不会把空列表当成"你没有歌"。

歌单详情里上游同时存在 `ar/al/dt`（新版）与 `artists/album/duration`（旧版）两种结构，`normalizeSong` 都兼容。

## 5. 错误码

网关把上游状态收敛成少量机器可读的 `error.code`（客户端按这个分支，不要匹配中文文案）：

| code | HTTP | 含义 |
| --- | --- | --- |
| `bad_request` | 400 | 参数不合法（缺关键词、类型不支持、路由含 `..` 等） |
| `unauthorized` | 401 | 未登录 / 登录失效（`/login/status` 返回 301） |
| `risk_control` | 429 | 网易云风控（`-460` 太频繁 / `-462` 需要人机验证），message 里带验证链接 |
| `provider_not_found` | 404 | 路径里的平台没注册 |
| `not_supported` | 501 | 该平台没有这个能力（如归一化搜索的非四类结果） |
| `upstream_unavailable` | 503 | 上游没起来 / 连不上 |
| `upstream_error` | 502 | 上游返回了非预期结构 |
| `timeout` | 504 | 上游超时 |

风控是真实存在的：同一个出口 IP 频繁匿名搜索 / 反复生成二维码，网易云会回 `code=-462` 并要求完成验证。此时网关返回

```json
{
  "error": {
    "code": "risk_control",
    "message": "网易云风控拦截（code=-462）：请完成验证操作；完成验证：https://st.music.163.com/encrypt-pages?…",
    "provider": "netease"
  }
}
```

处置：登录后调用（登录态请求配额高得多）、换一个出口 IP，或让客户端引导用户打开验证链接。注意 `realIP` 参数解决的是"海外 IP 拿到的结果不全"，不能绕过风控（实测传入中国 IP 依旧是 `-462`）。

## 6. 排障

| 现象 | 原因 / 处理 |
| --- | --- |
| `/healthz` 里 `healthy:false`，`upstream_unavailable` | 上游没起来：`cd deploy/netease && npm install`，或检查 `node` 是否在 PATH |
| `sidecar 目录不存在` / `入口不存在` | `SAKU_NETEASE_DIR` / `SAKU_NETEASE_SCRIPT` 指错 |
| 日志有 `xeapi public key is missing`，`/song/url/v1` 404 | 启动器跳过了 `generateConfig()`，见 2.1 |
| 搜索返回空/结果很少 | 海外网络：设置 `SAKU_NETEASE_REAL_IP=<中国 IP>`；或上游 `.env` 打开 `ENABLE_RANDOM_CN_IP=true` |
| 搜索/扫码返回 429 `risk_control`（-462） | 出口 IP 被风控：登录后再调、换 IP、或按 message 里的链接完成验证 |
| 登录后仍 `loggedIn:false` | cookie 没写进会话：确认客户端固定带同一个 `saku_sid`/`X-Session-Id`；会话默认 720h 过期 |
| `provider_not_found` | 路径里的平台名没注册，当前只有 `netease` |
| 原始转发 413 | 请求体超过 `SAKU_MAX_RAW_BODY`（默认 16MB），上传类接口需调大 |

日志里一次请求两行：`msg=http`（网关侧状态/耗时/requestId）和 `msg=sidecar`（上游 stdout/stderr），按 `req=` 串起来即可。

## 7. 升级上游

```bash
cd deploy/netease
npm outdated                       # 看有没有新版本
npm install @neteasecloudmusicapienhanced/api@latest
cd ../..

# 路由表可能变化，重新生成：
#   1) 取 module 列表（GitHub trees API 或 git ls-tree）
#   2) pwsh ./scripts/gen-netease-routes.ps1 -Version <新版本>
go test ./... && go build ./...
```

`internal/music/netease/provider.go` 顶部的 `upstreamVersion` 常量同步改成新版本，便于 `/api/v1/providers` 里看出对接的是哪一版。
