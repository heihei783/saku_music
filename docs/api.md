# 后端 API（前端对接文档）

给 `web/index.html`、`web/studio/*` 以及后续 App 用。所有示例都是本机真实响应。

- 基址：`http://127.0.0.1:8080`（可用 `SAKU_ADDR` 覆盖）
- 编码：UTF-8；请求/响应都是 `application/json`（SSE、图片、音频除外）
- 无鉴权头：会话靠 cookie，见下

## 0. 三条接口面

| 前缀 | 用途 | 谁在用 |
| --- | --- | --- |
| `/api/v1/*` | 归一化层：平台列表、登录、个人库、搜索、代理 | studio 主界面 |
| `/meting`、`/api.php` | Meting 协议：四平台的 search/song/album/artist/playlist/url/lyric/pic | 播放、歌词、封面兜底 |
| `/api/{provider}/{route}` | 原始转发：网易云 api-enhanced 的 459 条路由 | 调试、冷门能力 |

前端优先用前两条；第三条只在前两条没覆盖时用。

## 1. 会话

| 方式 | 说明 |
| --- | --- |
| `saku_sid` cookie | 默认。首次请求由网关 `Set-Cookie` 下发，`HttpOnly; SameSite=Lax; Max-Age=30d` |
| `X-Session-Id` 请求头 | 非浏览器客户端（curl / App）显式指定 |
| `Authorization: Bearer <sid>` | 同上，Bearer 形式 |

响应头会回 `X-Session-Id` 和 `X-Request-Id`，前端把它们记进日志即可定位问题。

```js
// 浏览器：同源请求自动带 cookie
await fetch("/api/v1/providers", { credentials: "same-origin" });

// App / Node：显式带会话
await fetch(base + "/api/v1/me/liked", { headers: { "X-Session-Id": sid } });
```

跨域：网关回显 `Origin` 并允许凭据（`Access-Control-Allow-Credentials: true`），
预检 `OPTIONS` 直接 204。

## 2. 错误信封

非 2xx 一律是同一形状：

```json
{
  "error": {
    "code": "not_supported",
    "message": "kuwo 的个人音乐库尚未接入（当前支持网易云 / QQ 音乐 / 酷狗）",
    "provider": "kugou",
    "requestId": "ebfed1c43e7c7d21"
  }
}
```

| code | HTTP | 触发场景 |
| --- | --- | --- |
| `bad_request` | 400 | 缺参数、参数非法 |
| `unauthorized` | 401 | 未登录、cookie 失效 |
| `not_found` | 404 | 路径/资源不存在 |
| `provider_not_found` | 404 | 未知平台 id |
| `not_supported` | 501 | 平台不支持该能力（如某平台没有专辑/个人库） |
| `risk_control` | 429 | 平台风控（网易云 `-462`），`message` 里带验证链接 |
| `need_verify` | 400 | 平台要求人机/安全验证（网易云短信登录返回 `sca`），应引导用户改用扫码 |
| `upstream_error` | 502 | 上游报错 |
| `upstream_unavailable` | 503 | sidecar/上游不可达 |
| `timeout` | 504 | 上游超时 |
| `internal` | 500 | 网关自身错误 |

前端建议：读 `error.code` 分支，`error.message` 直接展示（已中文化），
`risk_control` 额外给"去验证"按钮（链接在 message 里）。

## 3. 平台与能力

### GET /api/v1/providers

前端渲染平台卡片、决定能不能搜索/登录，都靠这一个接口。

```json
{
  "providers": [
    {
      "id": "netease",
      "name": "网易云音乐",
      "homepage": "https://music.163.com",
      "upstream": "NeteaseCloudMusicApiEnhanced/api-enhanced 4.41.1 (http://127.0.0.1:3000)",
      "registered": true,
      "healthy": true,
      "types": ["search","song","album","artist","playlist","url","lyric","pic"],
      "auth": { "qr": true, "cookie": true, "password": false },
      "loggedIn": false,
      "capabilities": ["qr_login","password_login","search","raw"],
      "rawRoutes": 459
    },
  ]
}
```

字段语义：

- `registered`：曲库适配器已装配（false 表示"规划中"，前端可置灰）
- `healthy`：最近一次探测结果（`/healthz` 同源数据）
- `types`：`/meting` 支持哪些 `type`
- `auth`：支持哪种登录；`qr:false` 时前端应显示 cookie 输入而不是二维码
- `loggedIn`：当前会话是否已保存该平台 cookie

## 4. 账号

`{provider}` ∈ `netease | tencent | kugou`。三家共用同一组路径。

### GET /api/v1/auth/{provider}/capabilities

```json
{ "provider": "kugou", "capabilities": { "qr": true, "cookie": true, "password": false } }
```

### POST /api/v1/auth/{provider}/qr

生成二维码。**必须是 POST**（GET 会落到原始转发层）。

网易云（带图片）：

```json
{
  "provider": "netease",
  "key": "bf4b95ad-74eb-4194-9673-e09c48b751ba",
  "qrUrl": "https://music.163.com/login?codekey=bf4b95ad-…",
  "qrImage": "data:image/png;base64,iVBORw0KG…",
  "expiresIn": 300
}
```

QQ 音乐（带图片，key 是 ptlogin 的签名串，前端原样回传）：

```json
{ "provider": "tencent", "key": "login_sig=…&qrsig=…&session=…", "qrImage": "data:image/png;base64,…", "expiresIn": 300 }
```

酷狗（只有扫码页）：

```json
{ "provider": "kugou", "key": "86a55051c6ace0987e8d9b31813395c21001", "qrUrl": "https://h5.kugou.com/apps/loginQRCode/html/index.html?qrcode=86a5…", "expiresIn": 300 }
```


```json
{ "error": { "code": "not_supported", "message": "```

前端渲染规则：

- 有 `qrImage` → 直接 `<img src=qrImage>`
- 只有 `qrUrl` → 给"打开扫码页"链接（新标签打开后手机扫那个页面里的码）

### GET /api/v1/auth/{provider}/qr/check?key=

无 SSE 时的轮询。成功时会写会话：

```json
{
  "provider": "netease",
  "status": "success",
  "profile": { "platform": "netease", "userId": "123", "nickname": "…", "avatarUrl": "…", "vip": true, "vipLabel": "黑胶VIP" },
  "account": { "provider": "netease", "userId": "123", "nickname": "…", "avatarUrl": "…", "vipType": 1, "vipLabel": "黑胶VIP" }
}
```

`status` 取值：`waiting | scanned | success | expired | failed`。

### GET /api/v1/auth/{provider}/qr/stream?key=

SSE，事件名与 payload：

| event | data |
| --- | --- |
| `open` | `{"provider":"kugou","key":"…"}` |
| `status` | `{"platform":"kugou","status":"waiting","message":"status=1"}` |
| `login` | `{"provider":"…","status":"success","profile":{…},"account":{…}}` |
| `expired` | `{"message":"二维码已过期"}` |
| `failed` | `{"message":"登录失败/用户拒绝"}` |
| `error` | `{"message":"…"}` |
| `timeout` | `{"message":"二维码监听超时，请重新生成"}` |

服务端每 15s 发一次 `: ping`，最长监听 5 分钟，终态后自动结束。

```js
const es = new EventSource(`/api/v1/auth/${p}/qr/stream?key=${encodeURIComponent(qr.key)}`);
es.addEventListener("status", (e) => setHint(JSON.parse(e.data).status));
es.addEventListener("login", (e) => { applyAccount(JSON.parse(e.data).account); es.close(); });
es.addEventListener("expired", () => es.close());
```

### POST /api/v1/auth/{provider}/cookie

QQ / 酷狗也支持这条，用于"粘贴浏览器 cookie"。

```http
POST /api/v1/auth/kugou/cookie
Content-Type: application/json

{ "cookie": "kw_token=…; userid=…" }
```

成功：

```json
{ "provider": "kugou", "status": "success", "profile": { "platform": "kugou", "userId": "…", "nickname": "…" } }
```

失败（假 cookie 的真实响应）：

```json
{ "error": { "code": "unauthorized", "message": "cookie 无效：未登录", "provider": "kugou" } }
```

### GET /api/v1/auth/{provider}/status

未登录也返回 **200**：

```json
{ "loggedIn": false, "provider": "netease" }
```

已登录：

```json
{
  "provider": "netease",
  "loggedIn": true,
  "account": { "provider": "netease", "userId": "123", "nickname": "…", "avatarUrl": "…", "vipType": 1, "vipLabel": "黑胶VIP" },
  "profile": { "platform": "netease", "userId": "123", "nickname": "…", "vip": true, "vipLabel": "黑胶VIP" }
}
```

上游抖动时不会把已登录判成未登录：带上 `degraded:true`，并用会话里缓存的账号资料回包。

```json
{ "provider": "netease", "loggedIn": true, "degraded": true, "account": { "provider": "netease", "nickname": "…" } }
```

> `capabilities` 反映的是**运行时**可用性：sidecar 没起来时 `sms` 会是 `false`，
> 前端据此隐藏"手机号"页签，而不是给一个必然 502 的入口。

### POST /api/v1/auth/{provider}/sms/send

发送手机验证码（仅 `auth.sms=true` 的平台，目前是网易云）。

```http
POST /api/v1/auth/netease/sms/send
Content-Type: application/json

{ "mobile": "13800001111", "countryCode": "86" }
```

```json
{ "provider": "netease", "sent": true, "mobile": "138****1111", "hint": "验证码已发送，5 分钟内有效" }
```

未实现的平台返回 501，不会假装发送：

```json
{ "error": { "code": "not_supported", "message": "kugou 暂不支持手机号登录", "provider": "kugou" } }
```

### POST /api/v1/auth/{provider}/sms/login

```http
POST /api/v1/auth/netease/sms/login
Content-Type: application/json

{ "mobile": "13800001111", "code": "123456", "countryCode": "86" }
```

成功与扫码同构，并写入会话：

```json
{
  "provider": "netease",
  "status": "success",
  "profile": { "platform": "netease", "userId": "123", "nickname": "…" },
  "account": { "provider": "netease", "userId": "123", "nickname": "…" }
}
```

### POST /api/v1/auth/{provider}/logout

```json
{ "ok": true, "provider": "netease" }
```

### POST /api/v1/auth/{provider}/login（仅网易云）

走 api-enhanced 的账号密码登录。

```http
POST /api/v1/auth/netease/login
Content-Type: application/json

{ "phone": "138…", "password": "明文或 md5 二选一", "md5Password": "", "countryCode": "86" }
```

成功写会话并返回 `{ cookie?, account }`；其它平台返回 501。

## 5. 个人音乐库（网易云 / QQ 音乐 / 酷狗）

三家未接入时返回 `501 not_supported`（不是 404），前端可直接显示"未接入"。

### GET /api/v1/me/liked?provider=netease&limit=200&offset=0

```json
{
  "provider": "netease",
  "total": 523,
  "limit": 200,
  "offset": 0,
  "hasMore": true,
  "fetchedAt": "2026-11-29T20:37:02+08:00",
  "tracks": [
    {
      "provider": "netease",
      "id": "347230",
      "title": "海阔天空",
      "artists": [{ "id": "6452", "name": "Beyond" }],
      "album": { "id": "34720827", "name": "乐与怒", "coverUrl": "http://p1.music.126.net/…jpg" },
      "durationMs": 326000,
      "fee": 0,
      "playable": true
    }
  ]
}
```

未登录：

```json
{ "error": { "code": "unauthorized", "message": "尚未登录 netease", "provider": "netease" } }
```

### GET /api/v1/me/playlists?provider=netease

```json
{
  "provider": "netease",
  "playlists": [
    { "id": "24381616", "name": "我喜欢的音乐", "trackCount": 523, "creator": "…", "specialType": 5, "subscribed": false, "coverUrl": "http://p1.music.126.net/…jpg" }
  ]
}
```

### GET /api/v1/playlists/{id}?provider=netease&limit=200&offset=0

公开歌单未登录也能读；私人歌单需要登录。

```json
{
  "provider": "netease",
  "playlist": { "id": "24381616", "name": "…", "trackCount": 1273, "coverUrl": "…" },
  "total": 1273,
  "limit": 200,
  "offset": 0,
  "hasMore": true,
  "fetchedAt": "2026-11-29T20:37:02+08:00",
  "tracks": [ /* Track[] */ ]
}
```

## 6. 搜索

### GET /api/v1/search

| 参数 | 必填 | 说明 |
| --- | --- | --- |
| `q` | 是 | 关键词（别名 `keywords`） |
| `type` | 否 | `song`（默认）/ `album` / `artist` / `playlist`。**非 song 仅网易云支持** |
| `provider` | 否 | 默认 `netease` |
| `limit` | 否 | 1–100，默认 30 |
| `offset` | 否 | 默认 0（目前只有网易云真正分页） |

网易云走 api-enhanced（支持四类 + 登录态）；其余三家走 Meting 适配器（只有单曲）：

```json
{
  "provider": "kugou",
  "query": "Hello",
  "kind": "song",
  "total": 1,
  "limit": 1,
  "offset": 0,
  "hasMore": false,
  "tracks": [
    {
      "provider": "kugou",
      "id": "6686351",
      "title": "Hello",
      "artists": [{ "id": "", "name": "Adele" }],
      "album": { "id": "", "name": "25", "coverUrl": "https://img1.      "durationMs": 295000,
      "fee": 0,
      "playable": true
    }
  ],
  "fetchedAt": "2026-11-29T20:43:46+08:00"
}
```

不支持的类型：

```json
{ "error": { "code": "not_supported", "message": "kugou 的归一化搜索目前只支持单曲（type=song）" } }
```

## 7. 播放 / 歌词 / 封面（Meting）

### GET /meting（别名 `/api.php`）

| 参数 | 说明 |
| --- | --- |
| `server` | `netease` / `tencent` / `kugou`，默认 netease |
| `type` | `search` / `song` / `album` / `artist` / `playlist` / `url` / `lyric` / `pic` |
| `id` | 搜索时是关键词，其余是曲目/专辑/歌单 id |
| `limit` / `page` | 搜索分页 |
| `br` | `type=url` 的音质上限（kbps，默认 320） |
| `size` | `type=pic` 的边长（默认 400） |
| `format` | `false` 时原样返回上游响应 |

曲目数组（`search` / `song` / `album` / `artist` / `playlist`）：

```json
[
  {
    "id": "6686351",
    "name": "Hello",
    "artist": ["Adele"],
    "album": "25",
    "pic_id": "6686351",
    "url_id": "6686351",
    "lyric_id": "6686351",
    "source": "kugou",
    "pic": "https://img1.  }
]
```

- `url_id` 是取播放地址要用的 id（一般等于 `id`）
- `lyric_id` 是取歌词要用的 id
- `pic` 是可直接用的封面（拿不到时没有该字段，可再用 `type=pic`）

播放地址：

```json
{ "url": "https://kw-bj.```

拿不到时按 Meting 约定返回空：

```json
{ "url": "", "size": 0, "br": -1 }
```

> QQ 音乐、酷狗的播放地址现在需要账号（vkey 校验登录），未登录就是这个空值。前端应提示"该平台需要登录后才能播放"。

歌词：

```json
{ "lyric": "[00:00.00]Hello - Adele\n[00:03.29]…", "tlyric": "" }
```

封面：

```json
{ "url": "https://img1.```

> `type=pic` 结果网关侧缓存 10 分钟，列表页逐行取封面不会打爆上游。

**登录态自动带入**：`/meting` 会读取当前会话里该平台的 cookie 并传给曲库层，
所以登录后 `type=url` 能拿到会员/版权曲目的地址；网易云会优先走 api-enhanced 的
`/song/url/v1`（带签名与设备指纹），只有它失败时才回退纯 eapi。

**音质档位**：按 `br` 从高到低依次尝试（`lossless → hires → exhigh → higher → standard`），
高权限账号拿高码率，匿名/低权限账号自动降到 `standard` 保证有地址。

**试听检测**：上游返回 `freeTrialInfo` 说明只有 30 秒片段。网关会先用轮换出来的
新 cookie 重试一轮；仍然只有试听时返回明确错误，而不是把试听地址当正常结果：

```json
{ "error": { "code": "not_supported", "message": "只拿到 30 秒试听：当前账号没有该曲目的播放权限（需要会员，或版权受限）", "provider": "netease" } }
```

**cookie 轮换回写**：`/meting` 与 `/api/v1/search` 会把上游 `Set-Cookie` 合并回会话
（`MUSIC_A` 这类授权令牌会被网易云定期轮换，丢掉就会"明明有 VIP 也只能试听"）。

## 8. 静态资源代理

### GET /api/v1/qr?text=…&size=

把任意文本渲染成二维码 PNG（`size` 96–640，默认 260）。酷狗这类平台只给扫码页 URL，
前端用 `qrImage || "/api/v1/qr?text=" + encodeURIComponent(qrUrl)` 就能在页面里直接扫。

```bash
curl -o qr.png "http://127.0.0.1:8080/api/v1/qr?text=https%3A%2F%2Fh5.kugou.com%2Fapps%2FloginQRCode%2Fhtml%2Findex.html%3Fqrcode%3Dabc&size=240"
```

### GET /api/v1/image?url=…&w=

只放行白名单域名（`music.126.net`、`music.163.com`、`gtimg.cn`、`qpic.cn`、`qqmusic.qq.com`、`kugou.com`、`
响应头：`Content-Type: image/webp|image/jpeg…`、`Cache-Control: public, max-age=86400, immutable`。

```js
const src = "/api/v1/image?url=" + encodeURIComponent(track.album.coverUrl) + "&w=300";
```

### GET /api/v1/audio?url=…（支持 Range）

透传 `Range`，返回 206 与 `Content-Range`，可直接喂给 `<audio>`：

```js
audio.src = "/api/v1/audio?url=" + encodeURIComponent(media.url);
```

白名单同上（音频域名含 `music.126.net`、`qqmusic.qq.com`、`kugou.com`、`
## 9. 原始转发（调试/冷门）

### GET /api/{provider}/{route}?…

```bash
curl "http://127.0.0.1:8080/api/netease/lyric?id=347230"
curl "http://127.0.0.1:8080/api/netease/song/url/v1?id=347230&level=exhigh"
```

网关自动注入会话里的该平台 cookie，并把上游轮换的 cookie 写回会话。

### GET /api/{provider}/_routes

```json
{ "provider": "netease", "count": 459, "routes": ["/album", "/artist/albums", "…"] }
```

## 10. TypeScript 类型

```ts
type Platform = "netease" | "tencent" | "kugou";
type SearchKind = "song" | "album" | "artist" | "playlist";
type MetingType = "search" | "song" | "album" | "artist" | "playlist" | "url" | "lyric" | "pic";

interface ApiError { code: string; message: string; provider?: string; requestId?: string }

interface Artist { id: string; name: string }
interface AlbumRef { id: string; name: string; coverUrl: string }

interface Track {
  provider: Platform;
  id: string;
  title: string;
  artists: Artist[];
  album: AlbumRef;
  durationMs: number;
  fee: number;
  playable: boolean;
}

interface SearchResult {
  provider: Platform; query: string; kind: SearchKind;
  total: number; limit: number; offset: number; hasMore: boolean;
  tracks: Track[]; fetchedAt: string;
}

interface TrackPage {
  provider: Platform; total: number; limit: number; offset: number;
  hasMore: boolean; tracks: Track[]; fetchedAt: string;
}

interface PlaylistRef {
  id: string; name: string; trackCount: number; creator: string;
  specialType: number; subscribed: boolean; coverUrl: string;
}

interface PlaylistDetail extends TrackPage { playlist: PlaylistRef }

interface Profile {
  platform: Platform; userId: string; nickname: string;
  avatarUrl?: string; vip?: boolean; vipLabel?: string;
}

interface Challenge {
  provider: Platform; key: string; qrUrl?: string; qrImage?: string; expiresIn: number;
}

interface MetingTrack {
  id: string; name: string; artist: string[]; album: string;
  pic_id: string; url_id: string; lyric_id: string;
  source: Platform; pic?: string;
}

interface MetingMedia { url: string; size: number; br: number }
interface MetingLyric { lyric: string; tlyric: string }
```

## 11. studio 调用对照表

| 界面动作 | 请求 |
| --- | --- |
| 启动探测 | `GET /healthz` |
| 平台卡片 | `GET /api/v1/providers` |
| 平台登录态 | `GET /api/v1/auth/{p}/status` |
| 点"扫码登录" | `POST /api/v1/auth/{p}/qr` → `GET /api/v1/auth/{p}/qr/stream?key=` |
| 粘贴 cookie | `POST /api/v1/auth/{p}/cookie` |
| 退出 | `POST /api/v1/auth/{p}/logout` |
| 收藏列表 | `GET /api/v1/me/liked?provider=…&limit=200&offset=0` |
| 我的歌单 | `GET /api/v1/me/playlists?provider=…` |
| 打开歌单 | `GET /api/v1/playlists/{id}?provider=…` |
| 搜索框 | `GET /api/v1/search?q=…&type=song&limit=30&provider=…` |
| 点击播放 | `GET /meting?server={p}&type=url&id={url_id}&br=320` → `/api/v1/audio?url=…` |
| 歌词 | `GET /meting?server={p}&type=lyric&id={lyric_id}` |
| 封面 | `GET /api/v1/image?url=…&w=300`（或直接用 `meting` 里的 `pic`） |

## 12. 联调 checklist

```bash
B=http://127.0.0.1:8080

curl -s "$B/healthz"
curl -s "$B/api/v1/providers"
curl -s "$B/api/v1/auth/kugou/capabilities"
curl -s -X POST "$B/api/v1/auth/netease/qr"
curl -s "$B/api/v1/auth/netease/status"
curl -s "$B/api/v1/search?q=Hello&type=song&limit=3&provider=tencent"
curl -s "$B/meting?server=curl -s "$B/meting?server=curl -s -o /dev/null -w '%{http_code}\n' "$B/api/v1/image?url=https%3A%2F%2Fy.gtimg.cn%2Fmusic%2Fphoto_new%2FT002R300x300M000001NyJN30PQxbX.jpg"
```



## 12.5 登录方式矩阵（实测 `/capabilities`）

| 平台 | qr | sms | cookie | 说明 |
| --- | --- | --- | --- | --- |
| netease | ✅ | ✅ | ✅ | 扫码走 api-enhanced；短信走 `/captcha/sent` + `/login/cellphone` |
| tencent | ✅（QQ / 微信） | ❌ | ✅ | ptlogin 扫码；二维码图由网关渲染 |
| kugou | ✅ | ✅ | ✅ | 走 KuGouMusicApi sidecar：扫码 / 短信 / 用户资料 |


## 13. 已知限制（前端要兜住）

1. **网易云风控**：本机 IP 可能返回 `429 risk_control`，`message` 带 `https://st.music.163.com/encrypt-pages`。前端给"去验证"按钮，验证后重试。
2. **QQ/酷狗播放地址**：未登录返回 `{url:"",br:-1}`；需先扫码登录并等 cookie 里有 `uin+qm_keyst` / `token+userid`。
3. **个人库**：网易云、QQ 音乐、酷狗已接入；酷我只有 cookie 登录、没有个人库，`501` 时前端显示"未接入"。
5. **搜索类型**：非网易云只有 `type=song`；`album/artist/playlist` 会 `501`。
6. **时长**：上游没给的曲目 `durationMs=0`，前端显示 `--:--` 而不是 `00:00`。
7. **SSE**：事件里没有 `refused`，用户拒绝扫码落到 `failed`；别只监听 `expired`。


---

## 9. 补充接口（发现、详情、收藏、酷狗 VIP 签到、下载）

- `GET /api/v1/discover?provider={netease|tencent|kugou}`：获取每日推荐、推荐歌单与排行榜。
- `POST /api/v1/me/like`：请求体 `{"provider":"netease","id":"...","like":true}`，收藏或取消收藏曲目。
- `GET /api/v1/albums/{id}?provider={p}`：专辑详情与曲目列表。
- `GET /api/v1/artists/{id}?provider={p}`：歌手详情与热门曲目。
- `POST /api/v1/auth/kugou/vip/checkin`：领取酷狗概念版每日 VIP（`/youth/day/vip`）并尝试升级畅听 VIP（`/youth/day/vip/upgrade`）；上游返回 `error_code=131001` 时表示今日已领取（返回 `ok: true`）。
- `GET /api/v1/download?provider={p}&id={id}&br={128|320|999}&title=...&artist=...`：解析音频地址并以 `Content-Disposition: attachment` 流式下载。
- `POST /api/v1/download`：请求体 `{"provider":"...","id":"...","br":320,"title":"...","artist":"...","dir":"E:\\Music"}`，直接将音频保存至指定本地目录并返回 `{"ok":true,"filename":"...","path":"...","size":123456}`。
