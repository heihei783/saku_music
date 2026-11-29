# 分层与依赖规则

这个项目刻意分成四层，依赖方向单向向下，跨层不允许反向引用。

```
cmd/saku                     装配（唯一知道"有哪些平台"的地方）
   │
   ├─▶ internal/httpapi      传输层：HTTP/JSON/SSE、参数校验、错误信封
   │        │
   │        └─▶ internal/meting     表示层：Meting 协议的 DTO 编解码
   │        │
   │        └─▶ internal/catalog    领域层：模型 + 端口 + 应用服务
   │                 ▲
   ├─▶ internal/adapter/*           基础设施层：各平台实现（只依赖 catalog + httpx）
   │
   └─▶ internal/music/netease       账号域：api-enhanced 的登录/个人库（另一条用例）
```

## 1. 各层职责

| 层 | 包 | 只做这些事 | 禁止 |
| --- | --- | --- | --- |
| 传输 | `internal/httpapi` | 解析请求、调应用服务、序列化、错误→HTTP 映射 | 平台分支、上游 HTTP、缓存策略 |
| 表示 | `internal/meting` | 领域模型 ↔ Meting JSON | 网络请求、业务判断 |
| 领域 | `internal/catalog` | `Item/Media/Lyrics` 模型、`Adapter` 端口、能力检查、缓存、错误码 | import 任何 adapter / http / meting |
| 基础设施 | `internal/adapter/{netease,tencent,kugou,kuwo}` | 平台协议、签名、字段归一化 | import httpapi / meting / 彼此 |
| 共用 | `internal/httpx` | 发请求、gzip、JSONP/JSON | 业务语义 |

依赖检查（可直接 grep）：

```bash
grep -rn "internal/httpapi" internal/adapter internal/catalog   # 应为空
grep -rn "internal/adapter" internal/catalog internal/httpapi   # 应为空
grep -rn "internal/meting"  internal/catalog                    # 应为空
```

## 2. 端口与实现

```go
// internal/catalog/model.go
type Adapter interface {
    Platform() Platform
    Capabilities() Capabilities
    Search(ctx context.Context, keyword string, opt Options) (Result, error)
    Fetch(ctx context.Context, kind Kind, id string, opt Options) (Result, error)
}
```

* 只有两个方法：新增查询类型不会逼所有平台改接口，平台在 `Capabilities` 里声明支持与否。
* 服务层用 `Capabilities` 做准入判断，平台不需要自己检查"我支不支持"。
* 平台特定的错误（网易云 `-462` 风控、`not_supported`）由适配器返回 typed `catalog.Error`，HTTP 层统一映射为 429/501。

## 3. 装配

`cmd/saku/main.go` 是唯一知道平台清单的地方：

```go
catalogService := catalog.NewService(
    neteaseadapter.New(httpClient),
    tencentadapter.New(httpClient),
    kuguoadapter.New(httpClient),
    kuwoadapter.New(httpClient),
).WithLogger(log)

api := httpapi.New(cfg, registry, store, sidecars, catalogService, log)
```

新增平台 = 写一个 `adapter/<name>` + 在这里加一行，其余代码（服务、handler、DTO、前端平台下拉）不需要改。

## 4. 两条业务线，一套错误

* **账号域**（`internal/music/netease` + api-enhanced sidecar）：登录、我喜欢的音乐、订阅歌单。它是长期登录态，和 Meting 的匿名查询是两种用例，所以保留独立入口 `/api/v1/*`。
* **查询域**（`catalog` + adapters）：四平台检索/播放/歌词/封面。入口 `/meting`、`/api.php`。

两者共用 `internal/httpapi` 的错误信封与会话存储，但互不 import。

## 5. 加东西时先问

1. 这是平台协议细节吗？→ `adapter/<platform>`。
2. 这是"所有平台都要遵守的规则"吗？→ `catalog/service.go`。
3. 这是"对外长什么样"吗？→ `meting`（或新的表示包）。
4. 这是 HTTP 层面的事吗？→ `httpapi`。
5. 不是以上任何一种 → 大概率不该存在。
