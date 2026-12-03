# 四平台账号接入

目标：**用一个网关登录网易云 / QQ 音乐 / 酷狗，并拿到归一化的账号资料**。
本文记录调研到的开源项目、最终选型、接口契约与实测结果。

## 1. 调研：四家的开源 API 项目

| 平台 | 项目 | 语言 | 登录能力 | 账号资料 | 结论 |
| --- | --- | --- | --- | --- | --- |
| 网易云 | [NeteaseCloudMusicApiEnhanced/api-enhanced](https://github.com/NeteaseCloudMusicApiEnhanced/api-enhanced) | Node | 扫码 / 账密 / 手机验证码 | `/login/status` 给 `profile`（昵称、头像、VIP） | **采用**（已在项目里作为 sidecar） |
| 网易云 | [guohuiyuan/music-lib](https://github.com/guohuiyuan/music-lib) | Go | `netease.CreateQRLogin` / `CheckQRLogin` | 仅 VIP 判定 | 作为无 sidecar 时的扫码兜底 |
| QQ 音乐 | [guohuiyuan/music-lib](https://github.com/guohuiyuan/music-lib) | Go | QQ / 微信扫码（`CreateQRLogin` / `CreateWXQRLogin`） | 需自己调 `music.UserInfo.userInfo` | **采用**（扫码） |
| QQ 音乐 | [yakult-green-tea/qq-music-api](https://github.com/yakult-green-tea/qq-music-api) | Node | `/login/qr/key|create|check`、`/login/status` | 有 | 备选（需要额外 sidecar） |
| QQ 音乐 | [Rain120/qq-music-api](https://github.com/Rain120/qq-music-api) | Node | 明确"暂无登录模块" | 无 | 不采用 |
| 酷狗 | [MakcRe/KuGouMusicApi](https://github.com/MakcRe/KuGouMusicApi) | Node | 账号密码 / 手机验证码 / 扫码 / token 刷新，160+ 接口 | `/user/detail`、`/user/vip/detail` | 备选（完整但需 sidecar） |
| 酷狗 | [lfhy/kugou-music-api](https://github.com/lfhy/kugou-music-api)、[rushingrain/kugou-music-api](https://pkg.go.dev/github.com/rushingrain/kugou-music-api) | Go | 对齐上面的 Node 版 | 有 | 备选 |
| 酷狗 | [guohuiyuan/music-lib](https://github.com/guohuiyuan/music-lib) | Go | `kugou.CreateQRLogin` / `CheckQRLogin`（内置设备签名） | 需自己调 user detail | **采用**（扫码） |

选型原则：

1. **能纯 Go 就不加 Node 进程**。QQ / 酷狗的扫码用 `music-lib`（Go），签名与设备参数库内已处理。
2. **网易云保留 api-enhanced**：它的二维码带图片、`/login/status` 资料最全，且项目已经用它做个人库；不重复实现。

## 2. 分层

```
httpapi ──▶ auth ◀── auth/netease（sidecar 扫码 + 状态）
                     auth/qq      （music-lib ptlogin + musicu 资料）
                     auth/kugou   （music-lib 扫码 + user/detail）
                     ```

`auth` 与 `catalog` 平级、互不依赖：一个管"你是谁"，一个管"有什么歌"。cookie 与资料由 `session` 落盘，`auth` 不碰存储。

## 3. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/v1/auth/{platform}/capabilities` | 该平台支持的登录方式：`{qr, cookie, password}` |
| POST | `/api/v1/auth/{platform}/qr` | 生成二维码：`{provider, key, qrUrl, qrImage, expiresIn}` |
| GET | `/api/v1/auth/{platform}/qr/check?key=` | 轮询：`{provider,status,profile,account}` |
| GET | `/api/v1/auth/{platform}/qr/stream?key=` | SSE：`open / status / login / expired / failed / error / timeout` |
| POST | `/api/v1/auth/{platform}/cookie` | `{ "cookie": "k=v; k2=v2" }`，校验并保存 |
| GET | `/api/v1/auth/{platform}/status` | `{provider, loggedIn, account, profile}`；未登录返回 200 + `loggedIn:false` |
| POST | `/api/v1/auth/{platform}/logout` | 清除该平台 cookie 与资料 |

`platform`：`netease` / `tencent` / `kugou`。

账号资料（`profile` / `account`）：

```json
{
  "provider": "kugou",
  "userId": "1234567",
  "nickname": "听歌的人",
  "avatarUrl": "http://imge.kugou.com/…",
  "vip": true,
  "vipLabel": "酷狗 VIP"
}
```

cookie 存在会话里（`saku_sid` / `X-Session-Id`），按平台分开存，互不覆盖；登录成功立即落盘（`.data/sessions.json`）。

## 4. 实测记录（本机真实请求）

```
GET  /api/v1/auth/netease/capabilities  -> {"qr":true,"cookie":true}
GET  /api/v1/auth/tencent/capabilities  -> {"qr":true,"cookie":true}
GET  /api/v1/auth/kugou/capabilities    -> {"qr":true,"cookie":true}

POST /api/v1/auth/netease/qr  -> key + qrUrl + qrImage(api-enhanced 生成的真实二维码)
POST /api/v1/auth/tencent/qr  -> key(820B ptlogin 串) + qrImage(606B data URL)
POST /api/v1/auth/kugou/qr    -> key + qrUrl(h5.kugou.com 扫码页)
POST /api/v1/auth/kugou/cookie  {"cookie":"token=fake; userid=1"}
  -> 401 unauthorized：cookie 无效：未登录   ← 假 cookie 会被真实拒绝

GET  /api/v1/auth/kugou/qr/stream?key=…
  -> event: open / event: status {"status":"waiting","message":"status=1"}
```

结论：四家的**登录入口**都通；账号资料在拿到有效 cookie 后由各平台接口返回（netease 走 sidecar 的 `/login/status`，qq 走 `musicu`，kugou 走 `user/detail`）。真实昵称/头像需要扫码或有效 cookie 才能看到，仓库不做录制。

## 4.5 手机号登录

| 平台 | 状态 | 实现 |
| --- | --- | --- |
| 网易云 | ✅ 已接 | api-enhanced 的 `/captcha/sent` + `/login/cellphone`，成功后再用 cookie 调 `/login/status` 取资料 |
| QQ 音乐 | ❌ | `ptlogin` 手机登录要设备指纹与加密参数；扫码（含微信）已覆盖 |
| 酷狗 | ✅ 已接（sidecar） | 走 [MakcRe/KuGouMusicApi](https://github.com/MakcRe/KuGouMusicApi)：`/captcha/sent` + `/login/cellphone` + `/user/detail`；纯 Go 回退只有扫码 | 底层是 `login.user.kugou.com/v7/send_mobile_code` + `loginserviceretry.kugou.com/v7/login_by_verifycode`，请求体要 AES(mobile+code) + RSA(pk) + `signParamsKey` + android 签名，等于移植整套客户端加密栈 |

结论：**三家都能扫码**（网易云 / QQ / 酷狗），手机号目前是网易云 + 酷狗。上游 sidecar 的部署与接口映射见 [upstream.md](upstream.md)，
由网关转发；纯 Go 复刻需要移植它们的 crypto（AES / RSA / signParamsKey）。

## 4.6 两个必须知道的坑（都是实测踩出来的）

**1. api-enhanced 对所有 200 响应缓存 2 分钟**

`server.js` 里有一行 `app.use(cache('2 minutes', (_, res) => res.statusCode === 200))`。
于是：

* `/login/qr/check` 第一次返回 801 后，2 分钟内的轮询全部命中缓存 → 手机确认了，网关看到的还是 801（"扫码没反应"）；
* `/login/status` 被缓存 → 登录成功但界面仍显示未登录；
* `/captcha/sent`、`/login/cellphone` 被缓存 → 重发验证码不生效、重试登录拿到旧结果。

实测证据（看 sidecar 日志里打到上游的次数）：

```
不带 _t 连打 3 次 /login/qr/check → 命中上游 0 次
带   _t 连打 3 次 /login/qr/check → 命中上游 3 次
```

所以网关对**每一个**发往 sidecar 的认证请求都加 `_t=<纳秒时间戳>` 强制穿透缓存。
KuGouMusicApi 同样挂了 apicache，酷狗那条链路也加了。

**2. 匿名会话（NMTID）必须跨请求保持**

api-enhanced 每次请求若不带 cookie，会用新的匿名 NMTID 去和网易云对话：

* `/login/qr/key` 的 unikey 是按 NMTID 缓存的 → 反复生成会拿到同一个已经消费过的 key；
* 短信发码与验证码校验不在同一会话 → 网易云回「验证码错误」。

网关的做法：每个登录流程一个独立会话罐（`qr:<unikey>`、`sms:<mobile>`，TTL 10 分钟），
只清自己那一个。这样"换一张""开第二个标签页""先扫码再发短信"不会互相冲掉。
`MUSIC_U` / `MUSIC_A` / `__csrf` 这些登录态 cookie 不写进匿名罐，避免串号。

**3. 探活别打业务接口**

`/healthz` 会对每个 sidecar 调 `Status()`；如果把酷狗的探针设成 `/login/qr/key`，
每次探活都会在酷狗那边生成一张二维码。现在改用 `/` 这类幂等入口。

## 4.7 出问题怎么查

所有认证接口都支持 `?debug=1`，会把上游原始响应塞进 `debug` 字段：

```bash
curl -X POST "http://127.0.0.1:8080/api/v1/auth/netease/qr" -o qr.json
curl "http://127.0.0.1:8080/api/v1/auth/netease/qr/check?key=$(jq -r .key qr.json)&debug=1"
curl -X POST "http://127.0.0.1:8080/api/v1/auth/netease/sms/login?debug=1" \
     -H "Content-Type: application/json" -d '{"mobile":"1","code":"000000"}'
```

## 4.8 登录态如何影响播放

`/meting` 与 `/api/v1/search` 都会把会话里该平台的 cookie 放进 `catalog.Options.Cookie`：

```
httpapi(会话) → catalog.Options.Cookie → adapter(把 Cookie 拼进上游请求)
```

网易云的播放地址优先走 sidecar 的 `/song/url/v1`（它带 eapi 签名与设备指纹，比匿名 eapi
更不容易被风控），失败才回退纯 eapi。所以：

- 未登录：普通歌曲能拿到 128k 试听地址；
- 已登录：带 `MUSIC_U` 请求，会员/版权曲目才有地址；
- 两者都拿不到 → 平台层面的版权/会员限制，网关无能为力。

## 4.9 QQ 二维码为什么要放大

QQ ptlogin 的 `ptqrshow` 只返回 **111×111** 的 PNG；前端展示区是 164px，
直接拉伸会糊到扫不出来。网关侧按整数倍做最近邻放大（3×→333×333）再下发，
CSS 也改成 `max-width:224px` + `image-rendering: pixelated`，不再二次拉伸。

## 4.10 QQ 为什么要 sidecar

QQ 扫码分三段：`ptlogin2/getqrcode` → 扫码确认 → `check_sig` 换 `p_skey` →
`graph.qq.com` OAuth 换 `code` → `musicu.fcg` 的 `QQConnectLogin.LoginServer.QQLogin` 换 `qm_keyst`。

music-lib 实现了这套，但 QQ 改版后第 3、4 段经常失败：手机确认了，`ptuiCB` 也回了
`code=0`，但 `p_skey` 或 OAuth `code` 拿不到，最终 `qm_keyst` 换不出来 —— 表现就是
"扫码后一直登录不上"。

所以 QQ 走独立 sidecar（[`@yakult-green-tea/qq-music-api`](https://github.com/yakult-green-tea/qq-music-api)）：

```
deploy/qq/             # 源码 + 依赖（npm install --ignore-scripts）
端口 3200             # ts-node 直跑 src/app.ts（upstream 支持 Args）
GET /login/qr/key     → {"data":{"unikey":"…"}}
GET /login/qr/create  → {"data":{"qrimg":"data:image/png;base64,…"}}   # 150×150，网关放大到 300
GET /login/qr/check   → 800/801/802/803，803 时 data.cookie 就是 qm_keyst
GET /login/status     → {"data":{"nickname","avatarUrl","uin","isVip","vipLevel"}}
```

sidecar 不可用时自动回退 music-lib（只有二维码，确认后大概率仍失败），
并打一条 warn 日志说明原因。

## 5. 限制

* *** **QQ**：扫码成功后 cookie 里必须有 `uin` + `qm_keyst`；`musicu` 的 `userInfo` 缺 uin 会当未登录。
* **酷狗**：`user/detail` 失败时降级为"只回 userid"，不阻断登录判定。
* **网易云**：账号资料依赖 api-enhanced；不启动 sidecar 时只能从 cookie 里解析 `MUSIC_U`，没有昵称。
* 扫码登录一律**不自动续期**：cookie 过期后需要重新扫。

## 6. 加一个平台

1. 在 `internal/auth/<platform>` 实现 `auth.Provider`（四个方法）。
2. `cmd/saku/main.go` 里 `auth.NewService(...)` 加一行。
3. 前端平台下拉加一项（`/capabilities` 会自动决定显示二维码还是 cookie 输入框）。

服务、路由、SSE、会话、错误映射都不需要改。
