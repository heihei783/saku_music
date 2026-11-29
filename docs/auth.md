# 四平台账号接入

目标：**用一个网关登录网易云 / QQ 音乐 / 酷狗 / 酷我，并拿到归一化的账号资料**。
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
| 酷我 | [qyhqiu/kuwoMusicApi](https://github.com/qyhqiu/kuwoMusicApi) | Node（egg） | 接口层 | 有 | 未采用（项目基于 Node 8 + egg，增量收益低） |
| 酷我 | [guohuiyuan/music-lib](https://github.com/guohuiyuan/music-lib) | Go | **无扫码**（表格里 kuwo 扫码为 ❌） | 个人歌单也不支持 | 只用于 cookie 登录后的资料查询 |

选型原则：

1. **能纯 Go 就不加 Node 进程**。QQ / 酷狗的扫码用 `music-lib`（Go），签名与设备参数库内已处理。
2. **网易云保留 api-enhanced**：它的二维码带图片、`/login/status` 资料最全，且项目已经用它做个人库；不重复实现。
3. **酷我没有公开扫码**，只提供 cookie 登录，并明确在能力声明里写 `qr:false`，不伪装。

## 2. 分层

```
httpapi ──▶ auth ◀── auth/netease（sidecar 扫码 + 状态）
                     auth/qq      （music-lib ptlogin + musicu 资料）
                     auth/kugou   （music-lib 扫码 + user/detail）
                     auth/kuwo    （cookie + api/www/user/info）
```

`auth` 与 `catalog` 平级、互不依赖：一个管"你是谁"，一个管"有什么歌"。cookie 与资料由 `session` 落盘，`auth` 不碰存储。

## 3. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/v1/auth/{platform}/capabilities` | 该平台支持的登录方式：`{qr, cookie, password}` |
| POST | `/api/v1/auth/{platform}/qr` | 生成二维码：`{provider, key, qrUrl, qrImage, expiresIn}` |
| GET | `/api/v1/auth/{platform}/qr/check?key=` | 轮询：`{provider,status,profile,account}` |
| GET | `/api/v1/auth/{platform}/qr/stream?key=` | SSE：`open / status / login / expired / failed / error / timeout` |
| POST | `/api/v1/auth/{platform}/cookie` | `{ "cookie": "k=v; k2=v2" }`，校验并保存（酷我只走这条） |
| GET | `/api/v1/auth/{platform}/status` | `{provider, loggedIn, account, profile}`；未登录返回 200 + `loggedIn:false` |
| POST | `/api/v1/auth/{platform}/logout` | 清除该平台 cookie 与资料 |

`platform`：`netease` / `tencent` / `kugou` / `kuwo`。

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
GET  /api/v1/auth/kuwo/capabilities     -> {"qr":false,"cookie":true}

POST /api/v1/auth/netease/qr  -> key + qrUrl + qrImage(api-enhanced 生成的真实二维码)
POST /api/v1/auth/tencent/qr  -> key(820B ptlogin 串) + qrImage(606B data URL)
POST /api/v1/auth/kugou/qr    -> key + qrUrl(h5.kugou.com 扫码页)
POST /api/v1/auth/kuwo/qr     -> 501 not_supported（酷我无扫码）

POST /api/v1/auth/kuwo/cookie  {"cookie":"kw_token=fake; userid=1"}
  -> 401 unauthorized：cookie 无效：未登录   ← 假 cookie 会被真实拒绝

GET  /api/v1/auth/kugou/qr/stream?key=…
  -> event: open / event: status {"status":"waiting","message":"status=1"}
```

结论：四家的**登录入口**都通；账号资料在拿到有效 cookie 后由各平台接口返回（netease 走 sidecar 的 `/login/status`，qq 走 `musicu`，kugou 走 `user/detail`，kuwo 走 `api/www/user/info`）。真实昵称/头像需要扫码或有效 cookie 才能看到，仓库不做录制。

## 5. 限制

* **酷我**：无扫码，只能 cookie；`api/www/user/info` 需要 `kw_token`（cookie 里带）。
* **QQ**：扫码成功后 cookie 里必须有 `uin` + `qm_keyst`；`musicu` 的 `userInfo` 缺 uin 会当未登录。
* **酷狗**：`user/detail` 失败时降级为"只回 userid"，不阻断登录判定。
* **网易云**：账号资料依赖 api-enhanced；不启动 sidecar 时只能从 cookie 里解析 `MUSIC_U`，没有昵称。
* 扫码登录一律**不自动续期**：cookie 过期后需要重新扫。

## 6. 加一个平台

1. 在 `internal/auth/<platform>` 实现 `auth.Provider`（四个方法）。
2. `cmd/saku/main.go` 里 `auth.NewService(...)` 加一行。
3. 前端平台下拉加一项（`/capabilities` 会自动决定显示二维码还是 cookie 输入框）。

服务、路由、SSE、会话、错误映射都不需要改。
