/* ============================================================================
   saku studio · 登录
   ----------------------------------------------------------------------------
   按 docs/api.md 第 4 章实现：二维码（SSE 推送，失败退化为轮询）、粘贴 cookie、
   账号密码（仅网易云）。每个平台能怎么登，由 /capabilities 决定，前端不猜。
   ========================================================================== */
(function () {
  "use strict";

  const api = window.Saku.api;
  const $ = (sel) => document.querySelector(sel);

  const state = {
    providerId: "",
    cdTimer: null,
    expiresAt: 0,
    autoRefresh: 0,
    qrRetry: 0,
    qrLabel: "",
    stop: null, // 停掉 SSE / 轮询
    onDone: null,
    pollTimer: null,
  };

  const HINTS = {
    waiting: "等待扫码",
    scanned: "已扫码，请在手机上确认",
    success: "登录成功",
    expired: "二维码已过期",
    failed: "登录失败",
  };

  function el(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  // 后端偶尔会回很长的原始错误（含 URL / 英文），界面上只留一句人话；
  // 但中文原因（"手机号码不符合规范"、"验证码错误；…"）必须原样透出，否则用户
  // 永远看不到真实失败原因。
  function humanize(text) {
    if (!text) return "";
    const s = String(text).trim();
    const hasCJK = /[\u4e00-\u9fff]/.test(s);
    const looksLikeURL = /https?:\/\//i.test(s);
    if (s.length <= 120) return s;
    if (hasCJK && !looksLikeURL) return s.length <= 120 ? s : s.slice(0, 120) + "…";
    return "校验失败，请稍后重试（详情见后端日志）";
  }

  function hint(text, tone) {
    const node = $("#login-hint");
    if (!node) return;
    node.textContent = humanize(text);
    node.dataset.tone = tone || "";
  }

  // setStatus 同时更新底部提示和二维码下方的状态行：
  // 弹层底部的提示在窄屏上容易被忽略，"已扫码待确认"必须一眼能看到。
  function setStatus(text, tone) {
    if (text && text.indexOf("剩 ") < 0) state.qrLabel = text;
    hint(text, tone);
    const node = $("#qr-status");
    if (!node) return;
    node.textContent = humanize(text);
    node.dataset.tone = tone || "";
  }

  function stopAll() {
    if (state.stop) {
      state.stop();
      state.stop = null;
    }
    if (state.cdTimer) {
      clearInterval(state.cdTimer);
      state.cdTimer = null;
    }
    if (state.pollTimer) {
      clearInterval(state.pollTimer);
      state.pollTimer = null;
    }
  }

  function close() {
    stopAll();
    const layer = $("#layer-login");
    if (layer) layer.classList.remove("is-open");
  }

  function open(providerId, opts) {
    const p = api.provider(providerId);
    state.providerId = providerId;
    state.onDone = (opts && opts.onDone) || null;
    state.autoRefresh = 0;
    state.qrRetry = 0;
    state.qrLabel = "";
    state.expiresAt = 0;
    state.want = (opts && opts.method) || "";

    const layer = $("#layer-login");
    if (!layer) return;
    $("#login-title").textContent = (p && p.name) || providerId;
    hint("");
    layer.classList.add("is-open");

    const cached = (p && p.auth) || {};
    renderMethods(cached);
    const firstOf = (c) => (c.qr ? "qr" : c.sms ? "sms" : c.cookie ? "cookie" : c.password ? "password" : "");
    const wanted = state.want && cached[state.want] ? state.want : "";
    const first = wanted || firstOf(cached);
    if (!first) {
      $("#login-body").innerHTML = "";
      hint("该平台没有可用的登录方式", "bad");
      return;
    }
    selectMethod(first, cached);

    // 后端能力随时会变（比如刚补上短信登录），打开弹层时再确认一次
    api
      .capabilities(providerId)
      .then((fresh) => {
        if (!fresh || state.providerId !== providerId) return;
        const same = ["qr", "sms", "cookie", "password"].every((k) => !!fresh[k] === !!cached[k]);
        if (same) return;
        renderMethods(fresh);
        const kept = state.want && fresh[state.want] ? state.want : firstOf(fresh);
        if (kept) selectMethod(kept, fresh);
      })
      .catch(() => {});
  }

  function renderMethods(caps) {
    const host = $("#login-methods");
    if (!host) return;
    host.innerHTML = "";
    const list = [];
    if (caps.qr) list.push(["qr", "扫码"]);
    if (caps.sms) list.push(["sms", "手机号"]);
    if (caps.cookie) list.push(["cookie", "Cookie"]);
    if (caps.password) list.push(["password", "账号"]);
    if (list.length < 2) {
      host.hidden = true;
      host.dataset.caps = JSON.stringify(caps);
      return;
    }
    host.hidden = false;
    for (const [id, label] of list) {
      const btn = el("button", "chip");
      btn.type = "button";
      btn.dataset.method = id;
      btn.appendChild(el("span", null, label));
      btn.addEventListener("click", () => selectMethod(id, caps));
      host.appendChild(btn);
    }
  }

  function selectMethod(method, caps) {
    stopAll();
    const host = $("#login-methods");
    if (host && !host.hidden) {
      Array.from(host.children).forEach((b) => b.classList.toggle("is-active", b.dataset.method === method));
    }
    hint("");
    if (method === "qr") startQR();
    else if (method === "sms") renderSMS();
    else if (method === "cookie") renderCookie();
    else if (method === "password") renderPassword();
  }

  /* ------------------------------------------------------------------ 扫码 */

  // QQ 的二维码与"用哪个 App 扫"绑定：手机QQ / 微信 / QQ音乐 App 是三条通道。
  // 拿 qq 通道的码去微信扫，QQ 会直接判"二维码已失效"（800），看起来就像"扫码过期"。
  const QR_CHANNELS = {
    tencent: [
      { id: "qq", label: "手机 QQ", note: "请用手机 QQ 扫码" },
      { id: "wechat", label: "微信", note: "请用微信扫码" },
      { id: "qqmusic", label: "QQ音乐", note: "请用 QQ音乐 App 扫码" },
    ],
  };

  function currentChannel(providerId) {
    const list = QR_CHANNELS[providerId];
    if (!list) return "";
    if (!state.channel || !list.some((c) => c.id === state.channel)) return list[0].id;
    return state.channel;
  }

  /** 把"请用 xx 扫码"这类通道提示接到状态前面，别被后来的"等待扫码"盖掉。 */
  function withNote(text) {
    const note = channelNote(state.providerId);
    if (!note || !text || text.indexOf("请用") >= 0) return text;
    return note + " · " + text;
  }

  function channelNote(providerId) {
    const list = QR_CHANNELS[providerId];
    if (!list) return "";
    const hit = list.find((c) => c.id === currentChannel(providerId));
    return hit ? hit.note : "";
  }

  function fmtLeft(ms) {
    const s = Math.max(0, Math.round(ms / 1000));
    return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
  }

  function startCountdown(expiresIn) {
    if (state.cdTimer) {
      clearInterval(state.cdTimer);
      state.cdTimer = null;
    }
    const total = Math.max(30, Number(expiresIn) || 120);
    state.expiresAt = Date.now() + total * 1000;
    const tick = () => {
      const left = state.expiresAt - Date.now();
      if (left <= 0) {
        if (state.cdTimer) {
          clearInterval(state.cdTimer);
          state.cdTimer = null;
        }
        onQRExpired();
        return;
      }
      setStatus((state.qrLabel || HINTS.waiting) + " · 剩 " + fmtLeft(left));
    };
    tick();
    state.cdTimer = setInterval(tick, 1000);
  }

  // 过期只自动换一次，换过还过期就把"换一张"交给用户，避免无限打接口
  function onQRExpired() {
    if (state.autoRefresh < 1) {
      state.autoRefresh += 1;
      setStatus("二维码过期，已自动换一张", "warn");
      startQR();
      return;
    }
    setStatus("二维码过期，点「换一张」", "warn");
    stopAll();
  }

  async function startQR() {
    // 换一张 / 自动换一张都要先把旧的 SSE、轮询、倒计时停掉，
    // 否则旧 key 的 expired 事件会把新二维码的状态盖掉。
    stopAll();
    const body = $("#login-body");
    body.innerHTML = "";
    body.appendChild(el("div", "qr-loading", "…"));
    hint("正在生成二维码");

    let qr;
    try {
      qr = await api.beginQR(state.providerId, currentChannel(state.providerId));
    } catch (err) {
      body.innerHTML = "";
      // QQ sidecar 冷启动（ts-node 编译）时要几十秒：这类失败自动重试几次
      const retryable = ["unavailable", "upstream", "upstream_error", "timeout", "network"].includes(err.code);
      if (retryable && state.qrRetry < 6) {
        state.qrRetry += 1;
        hint("登录服务启动中，自动重试（" + state.qrRetry + "/6）…", "warn");
        body.appendChild(el("div", "qr-loading", "…"));
        setTimeout(() => startQR(), 2500);
        return;
      }
      hint(err.message, "bad");
      if (err.code === "not_supported") {
        // 平台不支持扫码：退到 cookie
        const p = api.provider(state.providerId);
        selectMethod(p && p.auth && p.auth.cookie ? "cookie" : "password", (p && p.auth) || {});
      }
      return;
    }

    body.innerHTML = "";
    const qrSrc = qr.qrImage || (qr.qrUrl ? api.qrImg(qr.qrUrl, 240) : "");
    if (qrSrc) {
      const img = el("img");
      img.alt = "登录二维码";
      img.src = qrSrc;
      body.appendChild(img);
    } else if (qr.qrUrl) {
      const a = el("a", "qr-link", "打开扫码页");
      a.href = qr.qrUrl;
      a.target = "_blank";
      a.rel = "noreferrer";
      body.appendChild(a);
      body.appendChild(el("p", "qr-note", "手机扫码后回来等待"));
    } else {
      body.appendChild(el("p", "qr-note", "二维码：" + (qr.key || "")));
    }

    const channels = QR_CHANNELS[state.providerId];
    if (channels) {
      const picker = el("div", "qr-channels");
      channels.forEach((ch) => {
        const b = el("button", "chip", ch.label);
        b.type = "button";
        b.dataset.channel = ch.id;
        b.classList.toggle("is-active", ch.id === currentChannel(state.providerId));
        b.addEventListener("click", () => {
          state.channel = ch.id;
          startQR();
        });
        picker.appendChild(b);
      });
      body.appendChild(picker);
    }

    const statusLine = el("p", "qr-status");
    statusLine.id = "qr-status";
    statusLine.textContent = humanize(HINTS.waiting);
    body.appendChild(statusLine);

    const refresh = el("button", "btn btn-ghost btn-sm", "换一张");
    refresh.type = "button";
    refresh.addEventListener("click", () => startQR());
    body.appendChild(refresh);

    setStatus(withNote(HINTS.waiting));
    startCountdown(qr.expiresIn);
    watchQR(qr.key);
  }

  function watchQR(key) {
    if (!key) return;
    let settled = false;
    const done = (account) => {
      if (settled) return;
      const who = account || { platform: state.providerId };
      settled = true;
      stopAll();
      setStatus(HINTS.success, "ok");
      // onDone 里会刷新平台列表；它抛错也绝不能把弹层留在"等待扫码"上。
      try {
        if (state.onDone) state.onDone(state.providerId, who);
      } catch (_) {
        /* 刷新失败不影响登录结果 */
      } finally {
        close();
      }
    };

    let sseAlive = false;
    const started = Date.now();

    let lastPollStatus = "";
    function startPolling() {
      if (state.pollTimer || settled) return;
      state.pollTimer = setInterval(async () => {
        if (settled) return;
        if (Date.now() - started > 5 * 60 * 1000) {
          clearInterval(state.pollTimer);
          hint("等待超时", "warn");
          return;
        }
        try {
          const res = await api.checkQR(state.providerId, key);
          if (res.status === "success") {
            done(res.account || res.profile || { platform: state.providerId });
          } else if (res.status === "expired") {
            // 必须先判过期：expired 也在 HINTS 里，否则会被上面的分支吃掉
            onQRExpired();
          } else if (res.status === "failed") {
            setStatus(HINTS.failed, "bad");
            stopAll();
          } else if (HINTS[res.status] && res.status !== lastPollStatus) {
            lastPollStatus = res.status;
            setStatus(withNote(HINTS[res.status]));
          }
        } catch (_) {
          /* 轮询失败静默重试 */
        }
      }, 3000);
    }

    // 双保险：即使 SSE 事件丢失（代理/浏览器吞事件），3s 一次的轮询也能把
    // "已扫码待确认"和"登录成功"补上。done() 是幂等的，重复触发无副作用。
    startPolling();

    state.stop = api.streamQR(state.providerId, key, (event, payload) => {
      if (event === "sse-open") {
        sseAlive = true;
        return;
      }
      if (event === "sse-error") {
        // EventSource 会自己重连；先断开再轮询，避免两条通道同时打 /qr/check。
        stopAll();
        startPolling();
        return;
      }
      sseAlive = true;
      if (event === "status") setStatus(withNote(HINTS[payload.status] || payload.status || ""));
      else if (event === "login") done(payload.account || payload.profile || { platform: state.providerId });
      else if (event === "expired") { onQRExpired(); }
      else if (event === "failed") { setStatus(HINTS.failed, "bad"); stopAll(); }
      else if (event === "timeout") { setStatus("等待超时，请重新生成", "warn"); stopAll(); }
      else if (event === "error") {
        // 上游偶发错误不该把整条流程打死：SSE 断开后靠轮询继续等结果
        setStatus(payload.message || "登录流异常，改用轮询", "warn");
        if (state.stop) {
          state.stop();
          state.stop = null;
        }
        startPolling();
      }
    });

    // SSE 一直没动静（被代理吞掉）才退化成轮询
    setTimeout(() => {
      if (!sseAlive) startPolling();
    }, 6000);
  }

  /* ------------------------------------------------------------------ 短信 */

  function renderSMS() {
    const body = $("#login-body");
    body.innerHTML = "";
    const wrap = el("div", "sms-form");

    const area = el("div", "sms-row");
    const cc = el("input");
    cc.type = "text";
    cc.value = "86";
    cc.placeholder = "区号";
    cc.className = "sms-cc";
    const mobile = el("input");
    mobile.type = "tel";
    mobile.placeholder = "手机号";
    mobile.autocomplete = "tel";
    mobile.className = "sms-mobile";
    area.appendChild(cc);
    area.appendChild(mobile);

    const row2 = el("div", "sms-row");
    const code = el("input");
    code.type = "text";
    code.placeholder = "验证码";
    code.autocomplete = "one-time-code";
    code.className = "sms-code";
    const sendBtn = el("button", "btn btn-sm", "发送验证码");
    sendBtn.type = "button";
    row2.appendChild(code);
    row2.appendChild(sendBtn);

    const submit = el("button", "btn btn-primary btn-sm", "登录");
    submit.type = "button";

    wrap.appendChild(area);
    wrap.appendChild(row2);
    wrap.appendChild(submit);
    body.appendChild(wrap);

    let countdown = 0;
    let timer = null;
    const tick = () => {
      if (countdown <= 0) {
        sendBtn.disabled = false;
        sendBtn.textContent = "发送验证码";
        if (timer) { clearInterval(timer); timer = null; }
        return;
      }
      sendBtn.disabled = true;
      sendBtn.textContent = countdown + "s 后重发";
      countdown -= 1;
    };

    sendBtn.addEventListener("click", async () => {
      const m = mobile.value.trim();
      if (!m) { hint("先填手机号", "warn"); return; }
      sendBtn.disabled = true;
      hint("正在发送");
      try {
        const res = await api.sendSMS(state.providerId, m, cc.value.trim() || "86");
        const where = res && res.mobile ? "验证码已发送到 " + res.mobile : "验证码已发送";
        hint((res && res.hint) || where, "ok");
        countdown = 60;
        tick();
        timer = setInterval(tick, 1000);
      } catch (err) {
        hint(err.message, "bad");
        sendBtn.disabled = false;
      }
    });

    submit.addEventListener("click", async () => {
      const m = mobile.value.trim();
      const c = code.value.trim();
      if (!m || !c) { hint("手机号和验证码都要填", "warn"); return; }
      submit.disabled = true;
      hint("登录中");
      try {
        const res = await api.loginWithSMS(state.providerId, m, c, cc.value.trim() || "86");
        hint(HINTS.success, "ok");
        if (state.onDone) state.onDone(state.providerId, res.account || res.profile || {});
        close();
      } catch (err) {
        hint(err.message, "bad");
      } finally {
        submit.disabled = false;
      }
    });
  }

  /* ---------------------------------------------------------------- cookie */

  function renderCookie() {
    const body = $("#login-body");
    body.innerHTML = "";
    const wrap = el("div", "cookie-form");
    const area = el("textarea");
    area.placeholder = "粘贴浏览器里该平台的 cookie";
    area.rows = 4;
    const submit = el("button", "btn btn-primary btn-sm", "登录");
    submit.type = "button";
    submit.addEventListener("click", async () => {
      const value = area.value.trim();
      if (!value) {
        hint("先把 cookie 粘进来", "warn");
        return;
      }
      submit.disabled = true;
      hint("校验中");
      try {
        const res = await api.loginWithCookie(state.providerId, value);
        hint(HINTS.success, "ok");
        if (state.onDone) state.onDone(state.providerId, res.account || res.profile);
        close();
      } catch (err) {
        hint(err.message, "bad");
      } finally {
        submit.disabled = false;
      }
    });
    wrap.appendChild(area);
    wrap.appendChild(submit);
    body.appendChild(wrap);
  }

  /* ---------------------------------------------------------------- 账号 */

  function renderPassword() {
    const body = $("#login-body");
    body.innerHTML = "";
    const form = el("div", "pw-form");

    const phone = el("input");
    phone.type = "tel";
    phone.placeholder = "手机号或邮箱";

    const pass = el("input");
    pass.type = "password";
    pass.placeholder = "密码";

    const submit = el("button", "btn btn-primary btn-sm", "登录");
    submit.type = "button";
    submit.addEventListener("click", async () => {
      const account = phone.value.trim();
      if (!account || !pass.value) {
        hint("手机号 / 密码都要填", "warn");
        return;
      }
      submit.disabled = true;
      hint("登录中");
      const credential = { password: pass.value, countryCode: "86" };
      if (account.includes("@")) credential.email = account;
      else credential.phone = account;
      try {
        const res = await api.loginWithPassword(state.providerId, credential);
        hint(HINTS.success, "ok");
        if (state.onDone) state.onDone(state.providerId, res.account || res.profile);
        close();
      } catch (err) {
        hint(err.message, "bad");
      } finally {
        submit.disabled = false;
      }
    });

    form.appendChild(phone);
    form.appendChild(pass);
    form.appendChild(submit);
    body.appendChild(form);
  }

  window.Saku = window.Saku || {};
  window.Saku.auth = { open, close };
})();
