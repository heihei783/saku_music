# 上游接入：三个开源项目怎么用、Go 负责什么

当前只支持 **网易云 / QQ 音乐 / 酷狗**（酷我已移除）。三个上游都是 Node 项目，Go 侧不重写它们，只做**统一网关**。

## 1. 为什么不用 Go 重写上游

| 上游 | 规模 | 关键难点 | 结论 |
| --- | --- | --- | --- |
| [api-enhanced](https://github.com/NeteaseCloudMusicApiEnhanced/api-enhanced) | **459 条路由**（`/api/netease/_routes` 实测） | weapi/eapi 双加密、`-462` 风控、二维码/短信的设备会话 | 不重写 |
| [KuGouMusicApi](https://github.com/MakcRe/KuGouMusicApi) | `module/` 下约 200 个模块 | Android 签名栈：AES + RSA + `signParamsKey` + device register | 不重写 |
| [qq-music-api](https://github.com/yakult-green-tea/qq-music-api) | **120 条路由**（`src/routes/manifest.ts`） | ptlogin → `check_sig` → graph OAuth → musicu 换 `qm_keyst`；三通道二维码 | 不重写 |

这三个项目的共同特点：**加密参数随上游改版频繁变化**。用 Go 复刻等于把它们的维护工作搬进本仓库，而且每次上游改版都要重新逆向一遍。

Go 侧已经自己实现的部分（仅公开接口，作为 sidecar 不可用时的兜底）：

- 网易云 eapi 签名（`md5("nobody"+path+"use"+body+"md5forencrypt")` + AES-128-ECB）；
- 酷狗 `trackercdn` 的 `md5(hash+"kgcloudv2")`；
- QQ `musicu.fcg` 的 JSON 请求。

这些够"能搜到、能拿到公开曲目地址"，但**登录态相关的接口一律走 sidecar**。

## 2. 部署形态

```
网关（Go，:8080）
 ├── api-enhanced      :3000   deploy/netease   node app.js
 ├── KuGouMusicApi     :3100   deploy/kugou     node app.js
 └── qq-music-api      :3200   deploy/qq        node -r ts-node/register/transpile-only src/app.ts
```

- 网关启动时按 `SAKU_*_AUTOSTART` 拉起（`internal/upstream`：端口探测 → `exec` → 健康检查 → `Stop` 时 `taskkill /T`）；
- **只有探测成功才把 baseURL 交给登录/曲库层**，否则降级（`capabilities` 里 `sms:false`），不会给用户一个必然 502 的入口；
- 三家各自独立，任何一家挂掉不影响其余两家。

首次部署：

```bash
cd deploy/netease && npm install && cd ../..
cd deploy/kugou   && npm install && cd ../..
cd deploy/qq      && npm install --ignore-scripts && cd ../..
```

## 3. 已实现的接口映射

### 3.1 网易云（api-enhanced）

| 本项目接口 | 调用上游路由 | 参数 | 解析/映射 |
| --- | --- | --- | --- |
| `POST /api/v1/auth/netease/qr` | `/login/qr/key` → `/login/qr/create` | `type=3`；`key`,`qrimg=true`,`platform=web` | `data.unikey`、`data.qrimg` |
| `GET /api/v1/auth/netease/qr/check` | `/login/qr/check` | `key` | `code` 800/801/802/803 → expired/waiting/scanned/success |
| `POST /api/v1/auth/netease/sms/send` | `/captcha/sent` | `phone`,`ctcode` | `code==200` 才算成功 |
| `POST /api/v1/auth/netease/sms/login` | `/login/cellphone` | `phone`,`captcha`,`countrycode` | `code==200` + `cookie` |
| `GET /api/v1/auth/netease/status` | `/login/status` | `cookie` | `data.code==301` → 未登录；`data.profile` → 账号 |
| `GET /api/v1/search?provider=netease` | `/cloudsearch/pc`（经 `internal/music/netease`） | `s`,`type`,`limit`,`offset` | `result.songs/albums/...` |
| `GET /meting?server=netease&type=url` | `/song/url/v1` | `id`,`level`（lossless→hires→exhigh→standard→不传） | `data[0].url/size/br`，`freeTrialInfo` 非空判试听 |
| `ANY /api/netease/{route}` | 同名路由原样转发 | 原样透传（`cookie` 由会话注入） | 459 条 |

> 关键坑：api-enhanced 对 **所有 200 响应做了 2 分钟 apicache**，每个请求必须带 `_t=<单调递增>`；
> 扫码/发码还需要保持同一个匿名会话（NMTID），否则会拿到旧 key 或"验证码错误"。

### 3.2 QQ 音乐（qq-music-api）

| 本项目接口 | 调用上游路由 | 参数 | 解析/映射 |
| --- | --- | --- | --- |
| `POST /api/v1/auth/tencent/qr?channel=qq\|wechat\|qqmusic` | `/login/qr/key` → `/login/qr/create` | `channel`,`key` | `data.unikey`、`data.qrimg`（150px，网关放大 2×） |
| `GET /api/v1/auth/tencent/qr/check` | `/login/qr/check` | `key` | 800/801/802/803；803 的 `data.cookie` |
| `GET /api/v1/auth/tencent/status` | `/login/status` | `cookie` | `data.nickname/avatarUrl/uin/isVip/vipLevel` |
| `GET /meting?server=tencent&type=search` | `/search` | `keyword`,`page`,`limit` | `items[]` → `catalog.Item` |
| `GET /meting?server=tencent&type=song` | `/getSongInfo/{songmid}` | 路径参数 | `response.songinfo.data.track_info` |
| `GET /meting?server=tencent&type=lyric` | `/getLyric` | **query `songmid`**（不是路径） | `response.lyric.lyric` |
| `GET /meting?server=tencent&type=album` | `/getAlbumInfo` | query `albummid` | `response.data.list[]`（字段是 `songmid/songname/albumname`） |
| `GET /meting?server=tencent&type=playlist` | `/getSongListDetail` | `disstid` | `response.cdlist[0].songlist[]` |
| `GET /meting?server=tencent&type=url` | `/getMusicPlay/{songmid}` | 路径参数 + cookie | `data.playUrl[mid].url` |
| `GET /api/v1/me/liked?provider=tencent` | `/user/liked-songs` | `limit`,`offset` + cookie | `songs[]`,`total`,`more` |
| `GET /api/v1/me/playlists?provider=tencent` | `/user/playlist` | cookie | `playlist[]`（`dissid/dissname/logo/song_cnt`） |
| `GET /api/v1/playlists/{id}?provider=tencent` | `/user/playlist/tracks` | `dissid`,`limit`,`offset` + cookie | `songs[]` |

> QQ 的二维码**与扫码 App 绑定**：`channel=qq` 只能手机 QQ 扫，`wechat` 只能微信，`qqmusic` 只能 QQ音乐 App。
> 拿错通道扫会直接返回 `800 二维码已失效`。

### 3.3 酷狗（KuGouMusicApi）

| 本项目接口 | 调用上游路由 | 参数 | 解析/映射 |
| --- | --- | --- | --- |
| `POST /api/v1/auth/kugou/qr` | `/login/qr/key` | — | `data.qrcode`、`data.qrcode_img` |
| `GET /api/v1/auth/kugou/qr/check` | `/login/qr/check` | `key` | `data.status` 0/1/2/4；4 时 `Set-Cookie` 的 `token/userid` |
| `POST /api/v1/auth/kugou/sms/send` | `/captcha/sent` | `mobile` | `status==1` 才算成功（参数错误时上游回 502 + 中文原因） |
| `POST /api/v1/auth/kugou/sms/login` | `/login/cellphone` | `mobile`,`code` | `status==1` + `Set-Cookie` |
| `GET /api/v1/auth/kugou/status` | `/user/detail` | `userid` + cookie | `data.nickname/pic/vip_type`；`error_code=20018` 判未登录 |

| `GET /meting?server=kugou&type=search` | `/search` | `keywords`,`type=song`,`page`,`pagesize` | `data.lists[]{SongName,FileHash,HQFileHash,AlbumID,AlbumName,SingerName,Duration,Image}` |
| `GET /meting?server=kugou&type=lyric` | `/search/lyric` → `/lyric` | `hash`；然后 `id`,`accesskey`,`decode=1`,`fmt=lrc` | `candidates[0]` → `content`（base64） |
| `GET /meting?server=kugou&type=url` | `/song/url` | `hash`,`album_audio_id` + cookie | `url`（字符串或数组）；匿名回 `20028 本次请求需要验证` |
| `GET /meting?server=kugou&type=album` | `/album/songs` | `id`,`page`,`pagesize` | `data.songs[]{base,audio_info,album_info}` |
| `GET /api/v1/me/playlists?provider=kugou` | `/user/playlist` | `page`,`pagesize` + cookie | `data.info[]{global_collection_id,specialname,cover,song_count}` |

> 酷狗的播放地址**匿名会被风控**（`20028 本次请求需要验证`），必须登录；
> 曲库的搜索/歌词/专辑匿名可用。`internal/kugouapi` 与 `internal/qqapi` 是同一套做法。

## 4. 登录能力矩阵（三平台）

| 平台 | 扫码 | 短信 | Cookie | 资料来源 | sidecar 不可用时 |
| --- | --- | --- | --- | --- | --- |
| 网易云 | ✅ `/login/qr/*` | ✅ `/captcha/sent` + `/login/cellphone` | ✅ | `/login/status` | 仅扫码（music-lib 纯 Go） |
| QQ | ✅ 三通道 | ❌ | ✅ | `/login/status` | 仅扫码（music-lib，确认后大概率换不出票） |
| 酷狗 | ✅ | ✅ | ✅ | `/user/detail` | 仅扫码 + cookie |

## 5. 验证命令

```bash
# 三家 sidecar 是否在跑
curl -s http://127.0.0.1:8080/healthz | jq '.sidecars'

# 平台与能力
curl -s http://127.0.0.1:8080/api/v1/providers | jq '.providers[] | {id, healthy, auth, loggedIn}'

# 网易云：459 条原始路由
curl -s http://127.0.0.1:8080/api/netease/_routes | jq '.count'

# QQ：搜索 / 歌词 / 专辑 / 歌单（匿名可用）
curl -s "http://127.0.0.1:8080/meting?server=tencent&type=search&id=七里香&limit=1" | jq '.[0]'
curl -s "http://127.0.0.1:8080/meting?server=tencent&type=lyric&id=0039MnYb0qxYhV" | jq -r '.lyric' | head -3
curl -s "http://127.0.0.1:8080/meting?server=tencent&type=album&id=000MkMni19ClKG" | jq 'length'
curl -s "http://127.0.0.1:8080/meting?server=tencent&type=playlist&id=7386691608" | jq 'length'

# QQ：登录后才有（需要 saku_sid）
curl -s -b "saku_sid=<sid>" "http://127.0.0.1:8080/api/v1/me/liked?provider=tencent&limit=5" | jq '.total'
curl -s -b "saku_sid=<sid>" "http://127.0.0.1:8080/api/v1/me/playlists?provider=tencent" | jq '.playlists | length'
```

## 6. 新增一个平台要改哪里

1. `internal/auth/<platform>`：实现 `auth.Provider`（QR/Cookie/可选 SMS）；有 sidecar 就在构造时传 baseURL；
2. `internal/adapter/<platform>`：实现 `catalog.Adapter`（search/song/album/artist/playlist/url/lyric/pic）；
3. `internal/<platform>api`（可选）：sidecar 客户端，放"真实响应 → 领域类型"的归一化；
4. `cmd/saku/main.go`：装配 sidecar + provider + adapter；
5. `internal/catalog/model.go`：在 `Platforms()` 与 `ParsePlatform` 里登记；
6. `internal/httpapi/handlers_providers.go`：加展示名。

酷我的移除就是这套的反向操作（删两个包 + 三处登记）。
