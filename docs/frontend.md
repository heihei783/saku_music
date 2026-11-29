# saku studio · 前端实现说明

`GET /studio/` 是这一版的主界面。它只渲染网关真实返回的数据：**未登录就是空页面 + 四个平台的登录入口**，没有任何占位歌曲或假歌单。

```
internal/httpapi/webui/studio.html      外壳（结构 + 语义）
internal/httpapi/webui/studio/app.css   样式表（令牌 / 毛玻璃 / 列表 / 播放器 / 弹层 / 动效）
internal/httpapi/webui/studio/api.js    数据层：只调 docs/api.md 里的接口
internal/httpapi/webui/studio/auth.js   登录：扫码（SSE）/ 粘贴 cookie / 账号密码
internal/httpapi/webui/studio/theme.js  主题引擎：换肤扫幕 + 敏感主题 + 侧栏状态
internal/httpapi/webui/studio/app.js    应用层：状态 / 渲染 / 事件 / 播放器
scripts/webui-preview.mjs               零依赖静态预览（只测样式，不含接口）
```

零构建、零 CDN：静态资源由 Go 的 `embed.FS` 提供，断网可用。

---

## 1. 设计取舍

- **安静优先**：不写产品文案。页面只有标题、数量、列表本身；没有 hero、没有统计卡、没有平台能力标签。
- **空态即空态**：未登录时舞台是空的，只在中间放一行「未登录」和四个平台按钮，点谁登谁。
- **颜色少**：冰蓝 `#2e7dd8` / 冰青 `#2bb8c9` 两个强调色，暖橙只用于敏感主题与状态提示。
- **玻璃薄**：`backdrop-filter` 只出现在侧栏、顶栏、舞台、播放器四个大面（模糊 16px），弹层出现时才多一个；不再让每块玻璃都模糊。
- **无表头、无序号、无专辑列**：一行 = 封面 + 标题/歌手 + 来源圆点 + 时长，操作按钮只在悬停时出现。

---

## 2. 登录（按 docs/api.md 第 4 章）

每个平台能怎么登，由 `GET /api/v1/providers` 的 `auth` 字段和 `/capabilities` 决定，前端不猜：

| 平台 | 扫码 | Cookie | 账号密码 | 界面行为 |
| --- | --- | --- | --- | --- |
| netease | ✅ | ✅ | ❌（当前后端声明 false） | 两个页签：扫码（真实二维码图）/ Cookie |
| tencent | ✅ | ✅ | ❌ | 扫码（`qrImage`，ptlogin 签名串原样回传） |
| kugou | ✅ | ✅ | ❌ | 只有 `qrUrl` → 显示「打开扫码页」链接，不显示破图 |
| kuwo | ❌ | ✅ | ❌ | 不出现扫码页签，直接给 cookie 输入框；假 cookie 会显示后端 401 的中文 message |

流程：

1. `POST /api/v1/auth/{p}/qr` → 拿 `key` + `qrImage`/`qrUrl`；
2. `GET /api/v1/auth/{p}/qr/stream?key=` 建 SSE，监听 `open / status / login / expired / failed / error / timeout`（`failed` 是用户拒绝，别只等 `expired`）；
3. 同时起 2.5s 轮询 `/qr/check` 作为兜底（SSE 被代理打断时仍能登进来）；
4. 成功后 `GET /api/v1/auth/{p}/status` 复核，再拉个人库并重绘。

退出走 `POST /api/v1/auth/{p}/logout`，界面回到未登录空态。

---

## 3. 数据链路

| 界面动作 | 请求 |
| --- | --- |
| 启动 | `GET /healthz` → `GET /api/v1/providers` |
| 收藏 | `GET /api/v1/me/liked?provider=…&limit=200&offset=0` |
| 我的歌单 | `GET /api/v1/me/playlists?provider=…` |
| 打开歌单 | `GET /api/v1/playlists/{id}?provider=…&limit=200&offset=0` |
| 搜索 | `GET /api/v1/search?q=…&type=song&limit=30&provider=…` |
| 播放 | `GET /meting?server={p}&type=url&id=…&br=320` → `/api/v1/audio?url=…` |
| 封面 | `/api/v1/image?url=…&w=120` |

失败分支按 `error.code` 处理：`unauthorized` 提示重新登录、`not_supported`（其它平台个人库 501）显示「个人库未接入」、`risk_control` 直接把 message 里的验证链接给用户、`network` 显示「网关未连接 + 重试」。

播放地址为空（QQ / 酷狗未登录时是 `{url:""}`）不静默失败，提示「该平台需要登录后才能播放」。

聚合视图仅在**有两个以上账号**时才出现：同一首歌按 `title|第一作者` 合并成一行，右侧圆盘叠标出来源；可以按平台筛选，也可以关掉合并看原始条目。

---

## 4. 动效

- **换肤**：`theme.sweep()` 从点击点插入一层波前，`clip-path: circle(0% → 155%)` 铺满整屏，波前越过 34% 时切 `data-skin` 令牌组。半径必须百分比对百分比（`circle(0 → 155%)` 不可插值，会瞬移），缓动用 `cubic-bezier(.4,0,.2,1)`；时长只认 `--t-sweep`，JS 读同一个令牌。
- **敏感主题**：一个旋钮写 `--sens`，驱动极光加温、玻璃对比、敏感封面磨砂。预设按钮走同一套扫幕（升温暖色 / 降温冷色）。
- **视图切换**：`document.startViewTransition` 可用就用，否则 `.fade-swap` 淡入上移 6px。
- `prefers-reduced-motion` 下全部瞬时。

---

## 5. 性能预算（实测）

| 项 | 数值 | 做法 |
| --- | --- | --- |
| 极光模糊 | **0 层 `filter: blur()`** | 四个大光斑各带 44px 高斯模糊时，背景每帧都要重新模糊，是卡顿主因；改成 `radial-gradient(closest-side, …)` 自带柔边（独立测量：帧间隔 p50 −50%、hover 首帧上色 −61%） |
| 全局 pointermove 开销 | 300 次派发 **0.8 ms** | 删掉「指针坐标写 CSS 变量喂玻璃高光」的监听：写 `:root` 会让整份文档样式失效，实测 **2.9 ms/次**、300 次 = 877 ms |
| 可见 backdrop-filter | **4 个**（侧栏 / 顶栏 / 舞台 / 播放器） | 舞台占视口 66%，单独降到 `blur(10px)`；弹层只在 `.is-open` 时才挂 `blur(6px)`（隐藏态不再持有全屏模糊） |
| 悬停过渡 | **90 ms**，只动 background / color / border-color / transform | 全表 28 条过渡里没有一条碰 box-shadow / backdrop-filter / width |
| layout 过渡 | 仅侧栏宽度 1 条，**160 ms** | 其余全部是 paint/合成级属性 |
| 常驻动画 | **3 个**（极光 blob，transform-only，`will-change: transform`） | 颗粒层去掉 `mix-blend-mode`；`.canvas` 加 `contain: paint layout style` 隔离影响域 |
| 列表渲染 | 200 行一次插入 | 无虚拟滚动；更大数据量再补 |

---

## 6. 已验证

- `/studio/` 200；`/studio/studio/*.js|css` 200，`Content-Type` 正确。
- 未登录：`.track` 0、`.pl-item` 0，舞台只有「未登录」+ 四平台按钮。
- 网易云扫码：真实二维码图出现，SSE 连上，hint「等待扫码」；QQ 同理；酷狗走 `qrUrl` 链接；酷我只给 cookie 输入。
- 假 cookie 提交：显示后端 `cookie 无效：未登录`。
- headless Edge 1600×1000 / 430×900 无横向溢出，控制台无 error。

截图：`docs/screenshots/studio-*.png`。

---

## 7. 已知缺口

- 网易云账号密码登录：后端 `/capabilities` 目前报 `password:false`，界面按能力隐藏该页签；后端打开开关后自动出现。
- 跨平台"换源播放"（同一首歌切到另一个平台取流）未做。
- 收藏/取消收藏没有归一化写接口，行内只保留队列按钮。
- 播放进度、音量是本地状态，不落盘。
