# 登录态：本地保存与携带

一句话：**登录态 = 不透明会话 id（`saku_sid`）+ 服务端 `.data/sessions.json`**，没有 JWT，也不需要 JWT。

## 1. 存什么，存在哪

```
.data/sessions.json        # 0600，原子替换（tmp.<rev> → rename）
{
  "version": 1,
  "sessions": [
    {
      "id": "b93556fc12f894251a57f32b2db97055",   // 32 hex = 16 字节 crypto/rand
      "cookies": { "netease": "MUSIC_U=…; __csrf=…", "kugou": "token=…; userid=…" },
      "accounts": { "netease": { "nickname": "…", "avatarUrl": "…", "vipLabel": "…" } },
      "createdAt": "…", "updatedAt": "…"
    }
  ]
}
```

- 平台 cookie **按 provider 分开存**，互不覆盖；`accounts` 只是展示用缓存。
- 文件里没有密码、没有平台 token 的派生密钥，只有平台自己下发的 cookie 串。

## 2. 什么时候落盘

| 场景 | 行为 |
| --- | --- |
| 登录成功（扫码 / 短信 / cookie） | 立即标记变更，**300ms 防抖**后写盘 |
| 上游轮换 cookie（原始转发） | 写回会话，同样 300ms 防抖 |
| 定时 | 每 30s 一次 `Sweep + Save` |
| 进程退出 | `Run(ctx)` 的 `ctx.Done` 与 `main` 各保存一次 |
| 崩溃 / `kill -9` | 最多丢 300ms 的变更 |
| 写盘失败 | **不清 dirty**，下一轮继续重试；保留 `revision` 判断写盘期间是否有新变更 |
| 并发写 | `saveMu` 串行化，tmp 文件名带 revision，避免互相踩 |

## 3. 启动时怎么恢复

- 正常文件：直接加载，丢弃超过 TTL（默认 30 天）的会话。
- **文件损坏**：重命名为 `sessions.json.corrupt-<ts>`，打 ERROR 日志，**以空 store 启动**（不再让网关起不来）。
- **版本更高**：重命名为 `sessions.json.v<N>-<ts>`，空启动，避免按旧结构静默丢字段。
- 只读访问也会续期：超过半个 TTL 没动过的会话，`Get` 时 touch 一次（限制写放大）。

## 4. 浏览器怎么带

```
Set-Cookie: saku_sid=<32hex>; Path=/; HttpOnly; SameSite=Lax; Max-Age=2592000[; Secure]
```

- `HttpOnly`：JS 读不到，XSS 拿不走会话。
- `SameSite=Lax`：SSE、`<audio>`、`<img>` 都是同源请求，不受影响。
- `Secure`：`SAKU_COOKIE_SECURE=true`，或请求是 HTTPS / `X-Forwarded-Proto: https` 时自动加。
- **响应头 `X-Session-Id` 只回显给 API 客户端**（显式带了该头 / `Authorization: Bearer` / 非浏览器 UA）。浏览器请求不再回显，否则 `HttpOnly` 形同虚设。

## 5. 非浏览器客户端

```bash
curl -X POST http://127.0.0.1:8080/api/v1/auth/netease/qr -H "X-Session-Id: <sid>"
curl http://127.0.0.1:8080/api/v1/auth/netease/status -H "Authorization: Bearer <sid>"
```

sid 是 128-bit 随机串，服务端校验 `^[a-f0-9]{32}$`。

## 6. CORS

- 默认只放行本机回环来源（`http(s)://127.0.0.1[:port]`、`localhost`、`::1`）。
- 其它来源用 `SAKU_ALLOWED_ORIGINS=https://a.example,https://b.example` 显式加白。
- **不在白名单的 Origin 既没有 `Access-Control-Allow-Origin`，也没有 `Allow-Credentials`**，跨站带凭据读响应这条路直接关闭。

## 7. 为什么不上 JWT

| 维度 | 本项目实际情况 | 结论 |
| --- | --- | --- |
| 前端 | 只有浏览器（studio / 旧控制台） | cookie 已经够；JWT 放 localStorage 会把 HttpOnly 的保护重新打开 |
| 无法自定义头的请求 | `EventSource`（SSE）、`<audio src>`、`<img src>` | 只能靠 cookie；JWT 走 cookie 就退化成一个"签名过的 sid"，服务端照样查库 |
| 会话内容 | 四家平台 cookie 串，动辄几百字节到几 KB | 塞进 JWT payload 体积爆炸；不塞就必须服务端存储，无状态优势消失 |
| 撤销 | 退出登录、cookie 失效、踢设备都要立刻生效 | 无状态 JWT 得维护黑名单，等于又回到有状态 |
| 规模 | 单机 / 家庭网关，无跨服务身份传递需求 | JWT 的核心卖点用不上 |

**如果将来要接 CLI / App / 第三方**，最小方案仍是双通道、仍不引入 JWT：

- 浏览器：`saku_sid` + HttpOnly cookie（现状）；
- CLI/App：`X-Session-Id`（现状）；
- 若确实需要"短期、可过期、防伪造"的令牌：`base64(sid|exp|scope) + "." + HMAC-SHA256`，服务端仍需查会话是否存在——它解决的是防伪造与过期，不是无状态。

## 8. 验收清单

```bash
B=http://127.0.0.1:8080

# 1) 会话 id 长度与熵
curl -si "$B/api/v1/providers" | grep -i x-session-id      # 32 hex

# 2) 浏览器 UA 不回显 sid
curl -si -A "Mozilla/5.0 Chrome/120" "$B/api/v1/providers" | grep -i x-session-id || echo "no echo (expected)"

# 3) 探活不制造会话
before=$(jq '.sessions|length' .data/sessions.json 2>/dev/null || echo 0)
for i in $(seq 10); do curl -s -o /dev/null "$B/healthz"; done
after=$(jq '.sessions|length' .data/sessions.json 2>/dev/null || echo 0)
echo "$before -> $after"        # 修复后应相等

# 4) 登录后 1s 内落盘（用任意平台的 cookie 登录接口）
sid=$(curl -si "$B/api/v1/providers" | awk -F': ' 'tolower($1)=="x-session-id"{print $2}' | tr -d '\r')
curl -s -X POST "$B/api/v1/auth/netease/cookie" -H "X-Session-Id: $sid" \
     -H 'Content-Type: application/json' -d '{"cookie":"MUSIC_U=acceptance"}'
sleep 1 && jq -r --arg s "$sid" '.sessions[]|select(.id==$s)|.cookies.netease' .data/sessions.json

# 5) 重启后登录态还在
#    重启网关后：
curl -s "$B/api/v1/auth/netease/status" -H "X-Session-Id: $sid" | jq '.loggedIn'

# 6) 损坏文件可恢复
echo '{' > .data/sessions.json && (重启网关)
ls .data/sessions.json.corrupt-*     # 应生成备份，且网关正常启动

# 7) 跨站来源拿不到凭据
curl -si -H "Origin: https://evil.example" "$B/api/v1/providers" | grep -i 'access-control' || echo "no CORS headers (expected)"
```

## 9. 相关配置

| 环境变量 | 默认 | 作用 |
| --- | --- | --- |
| `SAKU_DATA_DIR` | `.data` | 会话文件目录 |
| `SAKU_SESSION_TTL` | `720h` | 会话寿命（cookie `Max-Age` 同值） |
| `SAKU_COOKIE_SECURE` | `false` | 强制 cookie `Secure`（HTTPS 反代时打开） |
| `SAKU_ALLOWED_ORIGINS` | 空 | 额外 CORS 白名单，逗号分隔 |
