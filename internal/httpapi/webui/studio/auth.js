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

  function hint(text, tone) {
    const node = $("#login-hint");
    if (!node) return;
    node.textContent = text || "";
    node.dataset.tone = tone || "";
  }

  function stopAll() {
    if (state.stop) {
      state.stop();
      state.stop = null;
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

    const layer = $("#layer-login");
    if (!layer) return;
    $("#login-title").textContent = (p && p.name) || providerId;
    hint("");
    layer.classList.add("is-open");

    const caps = (p && p.auth) || {};
    renderMethods(caps);
    const first = caps.qr ? "qr" : caps.cookie ? "cookie" : caps.password ? "password" : "";
    if (!first) {
      $("#login-body").innerHTML = "";
      hint("该平台没有可用的登录方式", "bad");
      return;
    }
    selectMethod(first, caps);
  }

  function renderMethods(caps) {
    const host = $("#login-methods");
    if (!host) return;
    host.innerHTML = "";
    const list = [];
    if (caps.qr) list.push(["qr", "扫码"]);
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
    else if (method === "cookie") renderCookie();
    else if (method === "password") renderPassword();
  }

  /* ------------------------------------------------------------------ 扫码 */

  async function startQR() {
    const body = $("#login-body");
    body.innerHTML = "";
    body.appendChild(el("div", "qr-loading", "…"));
    hint("正在生成二维码");

    let qr;
    try {
      qr = await api.beginQR(state.providerId);
    } catch (err) {
      body.innerHTML = "";
      hint(err.message, "bad");
      if (err.code === "not_supported") {
        // 平台不支持扫码：退到 cookie
        const p = api.provider(state.providerId);
        selectMethod(p && p.auth && p.auth.cookie ? "cookie" : "password", (p && p.auth) || {});
      }
      return;
    }

    body.innerHTML = "";
    if (qr.qrImage) {
      const img = el("img");
      img.alt = "登录二维码";
      img.src = qr.qrImage;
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

    const refresh = el("button", "btn btn-ghost btn-sm", "换一张");
    refresh.type = "button";
    refresh.addEventListener("click", () => startQR());
    body.appendChild(refresh);

    hint(HINTS.waiting);
    watchQR(qr.key);
  }

  function watchQR(key) {
    if (!key) return;
    let settled = false;
    const done = (account) => {
      if (settled) return;
      settled = true;
      stopAll();
      if (account) {
        hint(HINTS.success, "ok");
        if (state.onDone) state.onDone(state.providerId, account);
        close();
      }
    };

    let sseAlive = false;
    const started = Date.now();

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
          if (res.status === "success") done(res.account || res.profile);
          else if (HINTS[res.status]) hint(HINTS[res.status]);
        } catch (_) {
          /* 轮询失败静默重试 */
        }
      }, 2500);
    }

    state.stop = api.streamQR(state.providerId, key, (event, payload) => {
      if (event === "sse-open") {
        sseAlive = true;
        return;
      }
      if (event === "sse-error") {
        startPolling();
        return;
      }
      sseAlive = true;
      if (event === "status") hint(HINTS[payload.status] || payload.status || "");
      else if (event === "login") done(payload.account || payload.profile);
      else if (event === "expired") hint(HINTS.expired, "warn");
      else if (event === "failed") hint(HINTS.failed, "bad");
      else if (event === "timeout") hint("等待超时", "warn");
      else if (event === "error") hint(payload.message || "登录流异常", "bad");
    });

    // SSE 一直没动静（被代理吞掉）才退化成轮询
    setTimeout(() => {
      if (!sseAlive) startPolling();
    }, 6000);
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
