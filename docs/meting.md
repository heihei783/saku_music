# Meting 兼容层（四平台）

本项目把 [ELDment/meting](https://github.com/ELDment/meting) 的 PHP 实现移植成了 Go，作为统一的多平台音乐接口：

```
GET /meting?server=<平台>&type=<类型>&id=<参数>
GET /api.php?…        # 同义别名，方便直接替换现有 Meting 部署
```

支持平台：`netease`（网易云）、`tencent`（QQ 音乐）、`kugou`（酷狗）、`kuwo`（酷我）。

## 1. 接口契约

参数（与 PHP 版一致）：

| 参数 | 说明 |
| --- | --- |
| `server` | `netease` / `tencent` / `kugou` / `kuwo`，默认 `netease` |
| `type` | `search` / `song` / `album` / `artist` / `playlist` / `url` / `lyric` / `pic`，默认 `song` |
| `id` | 搜索时是关键词，其余是该平台的曲目/专辑/歌单 id |
| `limit` / `page` | 搜索分页（也用于 artist 的曲目条数） |
| `br` | `type=url` 的音质上限（kbps，默认 320） |
| `size` | `type=pic` 的边长（默认 400） |
| `format` | `false` 时原样返回上游响应；默认归一化 |

返回：

* `search` / `song` / `album` / `artist` / `playlist` → 曲目数组
* `url` → `{"url","size","br"}`（拿不到时 `br=-1`）
* `lyric` → `{"lyric","tlyric"}`
* `pic` → `{"url"}`
* 出错 → `{"error":{"code","message","provider"}}`

曲目字段与 Meting 完全一致，另外多给了一个 `pic`（能免费拿到封面时直接可用）：

```json
{
  "id": "35847388",
  "name": "Hello",
  "artist": ["Adele"],
  "album": "25",
  "pic_id": "109951163123456",
  "url_id": "35847388",
  "lyric_id": "35847388",
  "source": "netease",
  "pic": "https://p3.music.126.net/…/109951163123456.jpg?param=300y300"
}
```

## 2. 各平台实现要点

| 平台 | 搜索 | 详情 | 播放地址 | 歌词 | 封面 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| 网易云 | ✅ eapi | ✅ | ✅ | ✅ | ✅ | eapi 签名在 Go 里实现，无需 Node |
| QQ 音乐 | ✅ | ✅ | ⚠️ 需登录 | ✅ | ✅ | vkey 现在要求 `qqmusic_key` |
| 酷狗 | ✅ | ✅ | ⚠️ 需登录 | ✅ | ✅ | 签名接口需要登录 token |
| 酷我 | ✅ | ✅ | ✅ | ✅ | ✅ | 专辑/歌手/歌单接口需要 token，明确返回不支持 |

### 网易云：eapi

```text
body   = JSON（不转义 unicode/斜杠）
digest = md5("nobody" + path + "use" + body + "md5forencrypt")
msg    = path + "-36cd479b6b5-" + body + "-36cd479b6b5-" + digest
params = HEX(AES-128-ECB(msg, "e82ckenh8dichen8"))
```

注意签名用 `/api/...` 路径，实际请求 `/eapi/...`。文件：`internal/adapter/netease/netease.go`。

### QQ 音乐

* 搜索 `c.y.qq.com/soso/fcgi-bin/search_for_qq_cp`
* 详情/专辑/歌单 `c.y.qq.com/v8/fcg-bin/*`
* 歌手 `u.y.qq.com/cgi-bin/musicu.fcg`（`musichall.song_list_server.GetSingerSongList`）
* 播放 `vkey.GetVkeyServer.CgiGetVkey`（按 `size_*` 选档位）
* 歌词 `c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg`（base64 + HTML 实体）

### 酷狗

* 搜索/专辑/歌手/歌单 `mobilecdn.kugou.com/api/v3/*`
* 详情 `m.kugou.com/app/i/getSongInfo.php`
* 播放 `media.store.kugou.com/v1/get_res_privilege` + `trackercdn.kugou.com/i/v2`
* 歌词 `krcs.kugou.com/search` → `lyrics.kugou.com/download`
* 封面 `imgUrl` 里的 `{size}` 占位替换

### 酷我

Meting 的 PHP 版把 `kw_token` 写死在 Cookie 里，而酷我现在的 `www/api/www/*` 需要 `csrf` 头与 token 一致，无登录基本 403。移植时改成了实测可用的入口：

* 搜索 `www.kuwo.cn/search/searchMusicBykeyWord`（返回 `abslist`）
* 详情/歌词 `m.kuwo.cn/newh5/singles/songinfoandlrc`
* 播放 `antiserver.kuwo.cn/anti.s`
* 封面由 `songinfo.pic` / `web_albumpic_short` 改写尺寸段
* 老接口 `search.kuwo.cn/r.s` 返回 Python repr（单引号），有兼容解析

## 3. 与 PHP 版的差异

| 项 | PHP | Go |
| --- | --- | --- |
| 入口 | 类方法 `$api->search()` | HTTP `/meting?…` + `/api.php` |
| `format` | 构造时 `format(true/false)` | 请求参数 `format=false` |
| id 类型 | 数字或字符串混用 | 一律字符串 |
| 封面 | 只有 `pic_id` | 额外给 `pic`（可直接渲染） |
| 风控 | 返回空数组 | 识别 `-462`，返回 `429 risk_control` 并附验证链接 |
| 错误 | `$api->error/status` | `{"error":{...}}` + HTTP 状态码 |

## 4. 分层位置

| 关注点 | 位置 |
| --- | --- |
| 平台协议、签名、字段归一化 | `internal/adapter/<platform>` |
| 统一模型、能力声明、缓存、查询路由 | `internal/catalog` |
| Meting JSON 形状 | `internal/meting` |
| HTTP 参数与错误映射 | `internal/httpapi/handlers_meting.go` |
| 平台清单装配 | `cmd/saku/main.go` |

例如给酷我加"专辑"能力：在 `adapter/kuwo` 实现并按需在 `Capabilities` 打开开关，服务、handler、DTO 都不用动。详见 [architecture.md](architecture.md)。

## 5. 现状与限制

* 网易云：本机出口 IP 已被网易云要求人机验证（`-462`），`search/song/url/album/artist/playlist` 会返回 429，`lyric` 不受影响（实测可用）。登录后或换 IP 即恢复。
* QQ 音乐 / 酷狗：搜索、详情、歌词、封面可用；播放地址现在需要账号（`104009 invalidq` / `err_code 30020`），未登录时按 Meting 的约定返回 `{"url":"","size":0,"br":-1}`。
* 酷我：专辑/歌手/歌单接口需要 token，返回 `not_supported`，不伪装成空列表。
* 播放与封面在控制台里分别走 `/api/v1/audio`、`/api/v1/image` 代理（补 Referer、支持 Range、避免混合内容）。

## 6. 自测

```bash
curl "http://127.0.0.1:8080/meting?server=tencent&type=search&id=Hello"
curl "http://127.0.0.1:8080/meting?server=kugou&type=song&id=<hash>"
curl "http://127.0.0.1:8080/meting?server=kuwo&type=url&id=6686351"
curl "http://127.0.0.1:8080/meting?server=netease&type=lyric&id=347230"
curl "http://127.0.0.1:8080/meting?server=netease&type=search&id=Hello&format=false"
```

单测覆盖：eapi 加密确定性、四种平台的字段归一化、酷我旧响应解析、路由分发、`format=false`、风控 429、参数校验。
