# saku studio · 前端实现说明

`GET /studio/` 是这一版的主界面。它只渲染网关真实返回的数据：**未登录就是空页面 + 四个平台的登录入口**，没有任何占位歌曲或假歌单。

```
web/studio.html          外壳（结构 + 内联 saku 樱花黑胶图标 + 语义）
web/studio/app.css       样式表（令牌 / 深浅色 / 毛玻璃与像素风格 / 骨架屏 / 动效）
web/studio/api.js        数据层：只调 docs/api.md 里的接口 + localStorage SWR 缓存
web/studio/auth.js       登录：扫码（SSE）/ 短信验证码 / 粘贴 cookie / 账号密码
web/studio/theme.js      主题引擎：深浅色开关 + 风格切换 + 扫幕 + 侧栏完全收起/展开
web/studio/app.js        应用层：状态 / 渲染 / 发现页 / 收藏 / 歌词 / 下载 / 播放器
web/index.html           轻量控制台
scripts/webui-preview.mjs 零依赖静态预览（只测样式，不含接口）
```

零构建、零 CDN：静态资源由 `web/embed.go`（`embed.FS`）提供，断网可用。

---

## 1. 设计取舍与核心交互

- **可完全收起侧边栏**：点击收起按钮或按 `[` 时，左侧栏完全隐藏（`0px`），顶栏自动露出展开按钮。
- **紧凑可折叠头部**：歌单、专辑、艺术家详情页头部支持点击右上角折叠按钮收起为单行操作条，避免遮挡曲目列表。
- **深浅色开关与双皮肤**：顶栏右上角提供滑动开关切换浅色/深色模式，并支持「毛玻璃」与「像素」两套皮肤（带径向扫幕过渡）。
- **VIP 标识与失败原因**：曲目行展示 `VIP` / `付费` 徽标；无法播放时直接在播放器副标题与 toast 中展示具体原因（如需要 VIP 或版权受限）。
- **点击唱片看歌词**：点击底部播放器左下角唱片封面 `#np-art`、右侧歌词按钮或按 `L` 键均可切换同步歌词视图。
- **歌曲下载与目录设置**：支持单曲行与播放器右侧一键下载；设置弹窗支持配置本地绝对下载目录（`POST /api/v1/download` 直接落盘）或留空走浏览器附件下载。
- **酷狗概念版自动领 VIP**：酷狗登录成功时以及每日首次启动检测到酷狗已登录时，自动触发 `POST /api/v1/auth/kugou/vip/checkin`。

---

## 2. 登录（按 docs/api.md 第 4 章）

每个平台能怎么登，由 `GET /api/v1/providers` 的 `auth` 字段和 `/capabilities` 决定，前端不猜：

| 平台 | 扫码 | 手机验证码 | Cookie | 界面行为 |
| --- | --- | --- | --- | --- |
| netease | ✅ | ✅ | ✅ | 三个页签：扫码（真实二维码图）/ 手机号（`/sms/send` → `/sms/login`，带 60s 倒计时）/ Cookie |
| tencent | ✅ | ❌ | ✅ | 扫码；三条通道 **手机 QQ / 微信 / QQ音乐**（`POST /qr?channel=qq\|wechat\|qqmusic`），状态行写明"请用 xx 扫码"；二维码 120s 倒计时，过期自动换一张 |
| kugou | ✅ | ✅ | ✅ | 扫码；后端只给 `qrUrl` 时用 `/api/v1/qr?text=` 现场渲染二维码；手机号同样走 `/sms/*` |

能力不写死：打开登录弹层时会再打一次 `/api/v1/auth/{p}/capabilities`，与后端当前声明不一致就重渲染页签（后端补上 `sms` 后页签自动出现，靠的就是这条）。

流程：

1. `POST /api/v1/auth/{p}/qr` → 拿 `key` + `qrImage`/`qrUrl`；
2. `GET /api/v1/auth/{p}/qr/stream?key=` 建 SSE，监听 `open / status / login / expired / failed / error / timeout`（`failed` 是用户拒绝，别只等 `expired`）；
3. 同时起 2.5s 轮询 `/qr/check` 作为兜底（SSE 被代理打断时仍能登进来）；
4. 成功后 `GET /api/v1/auth/{p}/status` 复核，再拉个人库并重绘。

退出走 `POST /api/v1/auth/{p}/logout`，界面回到未登录空态。

### 登录成功后的界面变化

扫码/短信成功那一刻，`onDone(provider, account)` 会：

1. 先把返回的 profile 写进 `api.state.accounts`，并把该平台标成 `loggedIn = true`；
2. 再拉一次 `/providers` 与个人库；
3. **直接把舞台切到该平台页**——所以肉眼能看到「已登录 / 昵称 + VIP / 退出」和平台圆点变绿，而不是停在原来的列表上。

判断"已登录"不再依赖 profile：只要 `/providers` 里 `loggedIn=true`（会话里有该平台 cookie）或 `/status` 返回 `loggedIn`（含 `degraded`），就按已登录渲染。QQ / 酷狗取不到昵称时显示「已登录」，个人库 501 时显示「个人库未接入」，不会退回登录卡（酷我没有个人库，就是这条路径）。

### QQ 扫码为什么容易"看起来坏了"

QQ 的扫码不走网关自己那套 ptlogin，而是**依赖独立的 `qq-music-api` sidecar**（ts-node 进程）。这套链路本身没问题，但有三个坑，前端/网关都兜住了：

1. **冷启动要几十秒**：期间 3200 端口直接拒连。现在遇到这种情况返回 `503 unavailable` +「QQ 登录服务还在启动」，前端每 2.5s 自动重试（最多 6 次），网关同时后台 `Ensure()` 把 sidecar 拉起来（`sidecarFor` 会把 `tencent` 映射到 sidecar 名 `qq`）。
2. **sidecar 被外部杀掉后不会自己回来**：现在 QR 创建失败时会触发一次后台拉起；实测杀掉 3200 后 3 秒内恢复，二维码重新可出（300×300）。
3. **QQ 的二维码只有 2 分钟寿命**，而且不同入口要用不同 App 扫：手机 QQ / 微信 / QQ音乐 三个通道的二维码不同。界面因此给了三个通道页签 + "请用 xx 扫码"提示 + `剩余 1:5x` 倒计时，过期自动换一张（只自动换一次，避免无限打接口）。

另外所有请求默认 15s 超时：网关卡住时按钮不会一直转圈，而是给出"请求超时，请重试"并进入重试逻辑。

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

失败分支按 `error.code` 处理：`unauthorized` 提示重新登录、`not_supported`（酷我这类没有个人库的平台 501）显示「个人库未接入」、`risk_control` 直接把 message 里的验证链接给用户、`network` 显示「网关未连接 + 重试」。

播放地址为空（QQ / 酷狗未登录时是 `{url:""}`）不静默失败，提示「该平台需要登录后才能播放」。

聚合视图仅在**有两个以上账号**时才出现：同一首歌按 `title|第一作者` 合并成一行，右侧圆盘叠标出来源；可以按平台筛选，也可以关掉合并看原始条目。

### 入口语义与播放队列

| 点哪里 | 看到什么 | 播放队列 |
| --- | --- | --- |
| 侧栏某个平台（已登录） | 该平台自己的「收藏的歌单」（卡片，点开进歌单）+「我喜欢的音乐」列表 | 只有这个平台的行，随机也只在这个平台里转 |
| 侧栏某个平台（**未**登录） | 这个平台的登录卡：平台名 + 它自己支持的登录方式（QQ 只有扫码 / Cookie，酷狗有扫码 / 手机号 / Cookie），点哪个就带着那个方式打开弹层 | — |
| 侧栏「全部」 | **全平台的歌单**（卡片左下角标出平台）+ **全平台喜欢的歌**合并去重（可按平台筛选、可关合并） | 全平台的行，随机 = 跨平台随机 |
| 打开某个歌单 | 该歌单的曲目（卡片带的是哪个平台就取哪个平台） | 这个歌单 |

播放器三种模式（点播放器右侧那个按钮循环）：**顺序 / 随机 / 单曲循环**，选择存在 `localStorage`。单曲循环只作用于「播完自动续」，手动上一首 / 下一首仍然按队列走。

**跨平台打通**：合并行本身带着多个平台的来源（`sources`），播放时按顺序挨个取 `/meting?type=url`，谁先给地址就用谁——网易云这首没版权 / 没登录，会自动落到 QQ 的那一份。即使在单平台视图里，同一首歌在别的平台也有收藏时，同样会作为备选来源参与回退。

### 歌词

- 播放器右侧「歌词」按钮（或按 `L`）把舞台切成歌词视图：顶部返回列表 + 当前曲目，下面是逐行歌词。
- 数据走 `GET /meting?server=…&type=lyric&id=…` → `{ lyric, tlyric }`，都是 LRC 文本；前端解析 `[mm:ss.xx]`（一行多时间戳会拆开，制作人员行会过滤掉），翻译按时间最近（±1.2s）贴到原文行下面。
- 当前行按 `timeupdate` 二分查找高亮，并自动滚到视口中间；手动滚动后 4 秒内不再抢滚动。
- 点任意一行 = seek 到这一行的时间（未播放时会顺便开播）。没有歌词时显示「暂无歌词」+ 歌名/歌手，不空白。

### 播放队列

播放器右侧「队列」按钮打开浮出面板：序号 / 标题 / 歌手 / 平台圆盘，当前曲目高亮；点一行切歌，悬停出现「×」移出，右上角「清空」。队列内容跟着当前这一屏走（见上表），切歌或换视图时面板会自动刷新。

### 搜索（四种类型）

输入框敲字后（300ms 防抖，回车立即搜）进入搜索视图，顶部四个页签：**单曲 / 专辑 / 艺术家 / 歌单**，对应 `/api/v1/search?type=song|album|artist|playlist`。

- 单曲：仍是原来的行列表，点行播放；
- 专辑 / 艺术家 / 歌单：卡片网格（艺术家是圆形头像）。专辑与艺术家点进去 = 用它的名字再搜一次单曲（这两个类型后端没有详情接口）；歌单点进去直接开 `/api/v1/playlists/{id}?provider=` 的详情页；
- 三家都支持四种类型（2026-12 起）：

- **网易云** `/api/v1/search?type=album|artist|playlist`（api-enhanced）；
- **QQ 音乐** sidecar `/search?type=album|singer|playlist`，`limit` 上限 20（超过会被上游当参数错误）；
- **酷狗** sidecar `/search?type=album|author|special`，歌单结果用 `gid`（`global_collection_id`）当 id，`specialid` 只用于主题歌单。

只有真的不支持时才回 `501 not_supported`，前端会自动退回「单曲」页签并提示一句。


---

## 4. 动效

- **深浅色**：顶栏右侧一个按钮，`data-theme = light | dark`，只换令牌（面板底色、文字、描边、阴影），玻璃结构不变。
- **切换动画（在内容后面跑，颜色连续变化）**：`theme.sweep()` 插入的那层波前 `z-index: 1`，界面是 `z-index: 2`——新颜色在面板**背后**从点击的那个角推过去，文字、列表、按钮始终在最上面。颜色令牌（`--ink* / --line* / --panel / --accent / --glass-*`）用 `@property` 注册成 `<color>`，因此可以被 `transition` 插值：波前走到 45% 时开始换令牌，260ms 内平滑过渡完，所以既没有"扫完突然一帧变色"，也不是整屏硬切。只有一层波前，没有描边层（叠加后像一层雾）。
  半径必须百分比对百分比（`circle(0 → 155%)` 不可插值，会瞬移），缓动用 `cubic-bezier(.4,0,.2,1)`；时长只认 `--t-sweep`，JS 读同一个令牌。
- **风格（不是换玻璃参数）**：`data-skin = glass | pixel`。
  - `glass`：浅蓝毛玻璃，圆角 + 模糊 + 柔光；
  - `pixel`：直角、2px 实线描边、硬投影 4px 偏移、等宽字、点阵底纹、悬停反色，图片 `image-rendering: pixelated`。浅色是**暖橙米黄**（奶油纸 + 棕色描边 + 琥珀强调），深色是焦糖夜色；空状态上有一颗用 box-shadow 拼出来的像素爱心，登录按钮、进度条、开关都换成暖色方块；
  - 两个维度正交，所以有四种组合（毛玻璃浅/深、像素浅/深）；皮肤注册表里还能看到 `paper` 的虚线占位。
- **视图切换**：`document.startViewTransition` 可用就用，否则 `.fade-swap` 淡入上移 6px。
- **播放器唱片**：左下角是一张黑胶（封面图 + 中心轴心 + 唱片纹）。播放时才转（`animation-play-state` 切换，14s 一圈，暂停即停），外圈三道错开的音波环（2.6s 一圈，`scale 1 → 1.95` 同时淡出）加一层呼吸光晕；静止时只有唱片本身。像素风格下换成方形唱片 + 方块光环，转速 6s、光晕改暖橙。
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
| 切歌等待 | 下一首的地址提前解析好，进 `urlCache`（4 分钟 TTL） | 播放成功后顺手 `prefetchNext()`，切歌命中缓存就是瞬切；地址只缓存不预加载音频 |
| 封面取色 | 一次 8×8 降采样，结果进 `tintCache` | `--art` / `--art-glow` 喂给唱片光晕和歌词高亮，换歌才重算 |

---

## 6. 已验证

- `/studio/` 200；`/studio/studio/*.js|css` 200，`Content-Type` 正确。
- 未登录：`.track` 0、`.pl-item` 0，舞台只有「未登录」+ 四平台按钮。
- 网易云扫码：真实二维码图出现，SSE 连上，hint「等待扫码」；QQ 同理；酷狗走 `qrUrl` 链接；三家都能扫码。
- 假 cookie 提交：显示后端 `cookie 无效：未登录`。
- headless Edge 1600×1000 / 430×900 无横向溢出，控制台无 error。

截图：`docs/screenshots/studio-*.png`。

---

## 7. 已知缺口

- 网易云账号密码登录：后端 `/capabilities` 目前报 `password:false`，界面按能力隐藏该页签；后端打开开关后自动出现。
- 跨平台"换源播放"（同一首歌切到另一个平台取流）未做。
- 收藏/取消收藏没有归一化写接口，行内只保留队列按钮。
- 播放进度、音量是本地状态，不落盘。
- 队列是只读 + 移除 + 清空，**拖拽排序还没做**；歌词只做原文 + 翻译两行，逐字（卡拉 OK）时间轴没做。
- 搜索还只有 `type=song`，专辑 / 艺术家 / 歌单分栏没接。


## 8. 个人库（QQ / 酷狗）

两个 sidecar 的接口形状和网易云完全不同，这一块是单独适配的：

| 能力 | QQ 音乐（qq-music-api） | 酷狗（KuGouMusicApi） |
| --- | --- | --- |
| 我的歌单 | `GET /user/playlist` → `playlist[]`，自建用 `tid / dirName / dirPicUrl / songNum / nick`，收藏用 `dissid / dissname / logo / song_cnt` | `GET /user/playlist` → `data.info[]`（`global_collection_id / specialname / name / cover / song_count`） |
| 我喜欢的音乐 | `GET /user/liked-songs` → 顶层 `songs[]`（`mid / name / singer / album / interval`） | **没有独立接口**：它是用户歌单里的内置歌单，先列歌单按名字找「我喜欢」，再读 `/playlist/track/all` |
| 歌单曲目 | 自己的歌单：`GET /user/playlist-detail?tid=` → `songs[]`；公开歌单（搜索出来的）用 `GET /getSongListDetail/:disstid`（`/user/playlist/tracks` 是 **POST 写接口**，读它只会得到 `Method Not Allowed`） | `GET /playlist/track/all?id=<global_collection_id>` → `data.songs[]`（`hash / name / timelen / albuminfo / singerinfo`，`singerinfo` 可能是对象或数组） |
| 未登录 | `401 {code:401}` → 网关转成 `401 unauthorized` | 同上（上游 502 时按 `upstream_error` 透出） |

QQ 的字段曾经按老格式（`dissid/dissname/logo/song_cnt`）解析，而 sidecar 实际透出的是上游的 `tid/dirName/...`，结果歌单列表渲染成「空名字 + 0 首」——现在两套字段都兼容（`internal/qqapi/qqapi.go` 的 `PlaylistItem`）。
## 9. 现在是三家（酷我暂不露出）

产品定位改成 **网易云音乐 / QQ 音乐 / 酷狗音乐** 三家。酷我只有 cookie 登录、没有个人库，界面直接不显示：

- `api.js` 里一个常量 `HIDDEN_PROVIDERS = ["kuwo"]`，`loadProviders()` 过滤掉它——侧边栏、登录选平台、全部聚合、个人库加载都跟着只剩三家；后端仍照常注册酷我，想加回来删掉那一行即可。
- 三家匿名可用的能力已实测：`/api/v1/search?provider=tencent|kugou`（单曲）、`/meting?type=lyric`、`/meting?type=pic`；`type=url` 要登录（QQ 报「需要登录 QQ 音乐」，酷狗报「匿名请求会被风控」）。
- 个人库：网易云（`music.LibraryProvider`）、QQ（`qqapi`）、酷狗（`kugouapi`）三条路径都在，前端只认 `/me/liked`、`/me/playlists`、`/playlists/{id}` 三个端点。
### QQ 登录态的持久化

QQ sidecar 默认把登录会话放在**内存**里（`auth-session.ready { kind: 'memory' }`），进程一重启就失效——表现就是每次重启网关都要重新扫码。它自带加密落盘的会话仓库，但要同时给两个环境变量才启用：

| 变量 | 我们注入的值 |
| --- | --- |
| `QQ_AUTH_SESSION_PATH` | `<dataDir>/qq-auth-session.enc` |
| `QQ_SESSION_SECRET` | `<dataDir>/qq-session.key` 里的 32 字节随机密钥（首次启动生成，权限 0600，之后一直复用） |

网关启动时会 `loadOrCreateSecret()` 读/建密钥，再通过 `upstream.Options.Env` 传给子进程；sidecar 启动日志出现 `kind: 'file'` 就说明生效了。会话里存的是 `{token, credential, device, expiresAt}`，所以之前发出去的 `qqmusic_session` token 在重启后仍然有效，不需要重新扫码。

退出登录时网关会顺手调 sidecar 的 `/logout`——否则只清本地 cookie，重启后 sidecar 又会从加密文件里把会话恢复回来。