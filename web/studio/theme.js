/* ============================================================================
   saku studio · 主题引擎
   ----------------------------------------------------------------------------
   两个正交的维度：
     data-theme = light | dark      —— 一键切换，从按钮那一角扫过整屏
     data-skin  = glass  | pixel    —— 完全不同的视觉风格（不是换玻璃参数）

   切换一律走 sweep()：一圈波前从点击点铺满屏幕，波前越过 34% 时才换令牌组。
   ========================================================================== */
(function () {
  "use strict";

  const SKINS = [
    {
      id: "glass",
      name: "毛玻璃",
      blurb: "浅蓝磨砂",
      available: true,
      thumb: "linear-gradient(150deg, #dcecff, #b9d6f4 58%, #e6f1ff)",
      sweepLight: "linear-gradient(150deg, #dbe9f8 0%, #faf4e8 44%, #d3e6fb 74%, #e7f1fd 100%)",
      sweepDark: "linear-gradient(150deg, #0d1a2e 0%, #17304c 46%, #091427 100%)",
    },
    {
      id: "pixel",
      name: "像素",
      blurb: "8-bit 实心块",
      available: true,
      thumb:
        "repeating-linear-gradient(0deg, #16283d 0 4px, #1d3348 4px 8px), linear-gradient(90deg, #2e7dd8 0 33%, #2bb8c9 33% 66%, #ef9f42 66%)",
      sweepLight:
        "repeating-linear-gradient(45deg, #f7e8cf 0 12px, #fff6e6 12px 24px)",
      sweepDark: "repeating-linear-gradient(45deg, #1a120b 0 12px, #2a1d13 12px 24px)",
    },
    { id: "paper", name: "纸张", blurb: "印刷质感", available: false },
  ];

  const STORE = {
    skin: "saku.studio.skin",
    theme: "saku.studio.theme",
    rail: "saku.studio.rail",
    railWidth: "saku.studio.railWidth",
    drawerWidth: "saku.studio.drawerWidth",
    shelfCollapsed: "saku.studio.shelfCollapsed",
  };

  const state = { skin: "glass", theme: "light", rail: "expanded", railWidth: 248, drawerWidth: 300, shelfCollapsed: false };
  const listeners = new Set();
  const root = document.documentElement;
  const reduced = () => window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  function read(key, fallback) {
    try {
      const v = localStorage.getItem(key);
      return v == null ? fallback : v;
    } catch (_) {
      return fallback;
    }
  }

  function write(key, value) {
    try {
      localStorage.setItem(key, value);
    } catch (_) {
      /* 隐私模式忽略 */
    }
  }

  function emit(reason) {
    listeners.forEach((fn) => {
      try {
        fn(state, reason);
      } catch (err) {
        console.error("[theme]", err);
      }
    });
  }

  function skin(id) {
    return SKINS.find((s) => s.id === id) || SKINS[0];
  }

  /* ------------------------------------------------------------------ 应用 */

  function applySkin(id) {
    const s = skin(id);
    root.setAttribute("data-skin", s.id);
    state.skin = s.id;
    write(STORE.skin, s.id);
    return s;
  }

  function applyTheme(mode) {
    const next = mode === "dark" ? "dark" : "light";
    root.setAttribute("data-theme", next);
    state.theme = next;
    write(STORE.theme, next);
    return next;
  }

  /* ------------------------------------------------------------- 角到角扫幕 */

  function sweep(origin, opts) {
    const conf = opts || {};
    let x = window.innerWidth / 2;
    let y = window.innerHeight / 2;
    if (origin && typeof origin === "object" && "x" in origin) {
      x = origin.x;
      y = origin.y;
    } else if (origin && origin.getBoundingClientRect) {
      const r = origin.getBoundingClientRect();
      x = r.left + r.width / 2;
      y = r.top + r.height / 2;
    }
    x = Math.min(Math.max(x, 36), window.innerWidth - 36);
    y = Math.min(Math.max(y, 36), window.innerHeight - 36);

    if (reduced()) {
      if (typeof conf.onCover === "function") conf.onCover();
      return Promise.resolve();
    }

    const layer = document.createElement("div");
    layer.className = "sweep";
    layer.style.setProperty("--sx", x + "px");
    layer.style.setProperty("--sy", y + "px");
    if (conf.background) layer.style.setProperty("--sweep-bg", conf.background);

    // 只有一层波前：它在内容后面铺开，不需要额外的描边层，否则会像一层雾
    const wave = document.createElement("div");
    wave.className = "wave";
    layer.appendChild(wave);
    document.body.appendChild(layer);

    void layer.offsetWidth;
    layer.classList.add("is-running");

    const raw = getComputedStyle(root).getPropertyValue("--t-sweep").trim() || "1040ms";
    const duration = raw.endsWith("ms") ? parseFloat(raw) : parseFloat(raw) * 1000;



    let fired = false;
    const cover = () => {
      if (fired || typeof conf.onCover !== "function") return;
      fired = true;
      conf.onCover();
    };
    const swap = setTimeout(cover, Math.round(duration * 0.45));

    return new Promise((resolve) => {
      setTimeout(() => {
        clearTimeout(swap);
        cover();
        layer.remove();
        resolve();
      }, duration + 60);
    });
  }

  function ripple(x, y, size) {
    if (reduced()) return;
    const el = document.createElement("div");
    el.className = "ripple";
    const s = size || 130;
    el.style.width = s + "px";
    el.style.height = s + "px";
    el.style.left = x - s / 2 + "px";
    el.style.top = y - s / 2 + "px";
    document.body.appendChild(el);
    setTimeout(() => el.remove(), 560);
  }

  function viewTransition(mutate) {
    if (typeof document.startViewTransition === "function" && !reduced()) {
      const t = document.startViewTransition(mutate);
      return t.finished || Promise.resolve();
    }
    return Promise.resolve(mutate());
  }

  /* --------------------------------------------------------------- 侧栏 */

  function applyRail(mode) {
    state.rail = mode === "collapsed" ? "collapsed" : "expanded";
    const app = document.getElementById("app");
    if (app) app.setAttribute("data-rail", state.rail);
    write(STORE.rail, state.rail);
    emit("rail");
  }

  function applyRailWidth(px, persist) {
    const n = Math.round(Number(px));
    if (!Number.isFinite(n) || n <= 0) return state.railWidth;
    state.railWidth = n;
    root.style.setProperty("--rail-w", n + "px");
    if (persist !== false) write(STORE.railWidth, String(n));
    return n;
  }

  function applyDrawerWidth(px, persist) {
    const n = Math.round(Number(px));
    if (!Number.isFinite(n) || n <= 0) return state.drawerWidth;
    state.drawerWidth = n;
    root.style.setProperty("--drawer-w", n + "px");
    if (persist !== false) write(STORE.drawerWidth, String(n));
    return n;
  }

  function applyShelfCollapsed(collapsed, persist) {
    state.shelfCollapsed = !!collapsed;
    if (persist !== false) write(STORE.shelfCollapsed, state.shelfCollapsed ? "1" : "0");
    return state.shelfCollapsed;
  }

  /* --------------------------------------------------------------- 切换 */

  /** 浅色 ↔ 深色：波前颜色取目标主题的底。 */
  function setTheme(mode, origin) {
    const next = mode === "dark" ? "dark" : "light";
    if (next === state.theme) return Promise.resolve(false);
    const s = skin(state.skin);
    const bg = next === "dark" ? s.sweepDark : s.sweepLight;
    return sweep(origin, {
      background: bg,
      onCover: () => applyTheme(next),
    }).then(() => {
      emit("theme");
      return true;
    });
  }

  function toggleTheme(origin) {
    return setTheme(state.theme === "dark" ? "light" : "dark", origin);
  }

  /** 换风格：同样一圈扫幕，但底色取新皮肤在当前主题下的底。 */
  function changeSkin(id, origin) {
    const target = skin(id);
    if (!target.available || target.id === state.skin) return Promise.resolve(false);
    const bg = state.theme === "dark" ? target.sweepDark : target.sweepLight;
    return sweep(origin, {
      background: bg,
      onCover: () => applySkin(target.id),
    }).then(() => {
      emit("skin");
      return true;
    });
  }

  function subscribe(fn) {
    listeners.add(fn);
    return () => listeners.delete(fn);
  }

  function init() {
    applySkin(read(STORE.skin, "glass"));
    applyTheme(read(STORE.theme, "light"));
    const rail = read(STORE.rail, "expanded");
    const app = document.getElementById("app");
    if (app) app.setAttribute("data-rail", rail);
    state.rail = rail;
    const rw = parseInt(read(STORE.railWidth, "248"), 10);
    if (Number.isFinite(rw) && rw >= 180) applyRailWidth(rw, false);
    const dw = parseInt(read(STORE.drawerWidth, "300"), 10);
    if (Number.isFinite(dw) && dw >= 260) applyDrawerWidth(dw, false);
    state.shelfCollapsed = read(STORE.shelfCollapsed, "0") === "1";
  }

  window.Saku = window.Saku || {};
  window.Saku.theme = {
    SKINS,
    state,
    init,
    skin,
    applySkin,
    applyTheme,
    setTheme,
    toggleTheme,
    changeSkin,
    sweep,
    ripple,
    viewTransition,
    applyRail,
    applyRailWidth,
    applyDrawerWidth,
    applyShelfCollapsed,
    subscribe,
    reduced,
  };
})();
