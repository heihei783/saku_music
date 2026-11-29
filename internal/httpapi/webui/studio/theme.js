/* ============================================================================
   saku studio · 主题引擎
   ----------------------------------------------------------------------------
   三件事：
     1. 皮肤注册表（目前只有 frost，浅蓝毛玻璃；其余是占位，不假装能用）
     2. 切换时的"角到角扫幕"：从你点下的那个点长出一片新皮肤，铺满整屏
     3. 敏感主题强度：写 --sens，驱动极光色温 + 敏感封面遮罩

   所有动效都以 prefers-reduced-motion 为界，减弱动效时只换颜色不铺幕。
   ========================================================================== */
(function () {
  "use strict";

  const SKINS = [
    {
      id: "frost",
      name: "浅蓝毛玻璃",
      blurb: "默认皮肤 · 流动极光 + 磨砂玻璃",
      available: true,
      sweep: "linear-gradient(150deg, #e3f1ff 0%, #ffffff 42%, #dcecff 72%, #eaf4ff 100%)",
      swatch: "linear-gradient(145deg, #cfe7fb, #a8c9ee 55%, #dce9ff)",
    },
    { id: "sand", name: "暖砂玻璃", blurb: "规划中 · 材质已定，令牌未接", available: false },
    { id: "ink", name: "墨灰玻璃", blurb: "规划中 · 夜间低照度", available: false },
    { id: "aurora", name: "极光高饱和", blurb: "规划中 · 与敏感主题联动", available: false },
  ];

  const STORE = {
    skin: "saku.studio.skin",
    sens: "saku.studio.sens",
    rail: "saku.studio.rail",
  };

  const state = {
    skin: "frost",
    sens: 0, // 0..1
    rail: "expanded", // expanded | collapsed
  };

  const listeners = new Set();
  const root = document.documentElement;
  const reduced = () =>
    window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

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
      /* 隐私模式忽略即可 */
    }
  }

  function emit(reason) {
    listeners.forEach((fn) => {
      try {
        fn(state, reason);
      } catch (err) {
        console.error("[theme] listener failed", err);
      }
    });
  }

  /* ------------------------------------------------------------ 皮肤应用 */

  function skin(id) {
    return SKINS.find((s) => s.id === id) || SKINS[0];
  }

  function applySkin(id) {
    const s = skin(id);
    root.setAttribute("data-skin", s.id);
    state.skin = s.id;
    write(STORE.skin, s.id);
    return s;
  }

  /* --------------------------------------------------------- 敏感主题强度 */

  function sensLevel(v) {
    if (v <= 0.001) return 0;
    if (v < 0.4) return 1;
    if (v < 0.75) return 2;
    return 3;
  }

  function applySensitivity(v, opts) {
    const value = Math.max(0, Math.min(1, Number(v) || 0));
    state.sens = value;
    root.style.setProperty("--sens", value.toFixed(3));
    root.setAttribute("data-sens", String(sensLevel(value)));
    if (!opts || opts.persist !== false) write(STORE.sens, String(value));
    emit("sens");
    return value;
  }

  /* ------------------------------------------------------- 角到角扫幕 */

  /** 以某个元素（或坐标）为圆心铺开一层新皮肤。返回 Promise，扫完 resolve。 */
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
    // 波心必须落在屏内：抽屉还在滑入时点击，按钮中心可能在屏幕外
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

    const wave = document.createElement("div");
    wave.className = "wave";
    const rim = document.createElement("div");
    rim.className = "rim";
    layer.appendChild(wave);
    layer.appendChild(rim);
    document.body.appendChild(layer);

    void layer.offsetWidth;
    layer.classList.add("is-running");

    // 时长只认 CSS 令牌，免得 JS 的收尾定时器和动画各说各话
    const raw = getComputedStyle(root).getPropertyValue("--t-sweep").trim() || "880ms";
    const duration = raw.endsWith("ms") ? parseFloat(raw) : parseFloat(raw) * 1000;
    // 波前压过屏幕中心时再换令牌，颜色像是被这层幕"带"过来的
    const swap = setTimeout(() => {
      if (typeof conf.onCover === "function") conf.onCover();
    }, Math.round(duration * 0.34));

    return new Promise((resolve) => {
      setTimeout(() => {
        clearTimeout(swap);
        if (typeof conf.onCover === "function" && !conf.coverFired) conf.onCover();
        layer.remove();
        resolve();
      }, duration + 60);
    });
  }

  /* --------------------------------------------------------------- 涟漪 */

  function ripple(x, y, size) {
    if (reduced()) return;
    const el = document.createElement("div");
    el.className = "ripple";
    const s = size || 140;
    el.style.width = s + "px";
    el.style.height = s + "px";
    el.style.left = x - s / 2 + "px";
    el.style.top = y - s / 2 + "px";
    document.body.appendChild(el);
    setTimeout(() => el.remove(), 660);
  }

  /* ------------------------------------------------- 视图切换（有则用之） */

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

  /* --------------------------------------------------------------- 初始化 */

  function init() {
    applySkin(read(STORE.skin, "frost"));
    applySensitivity(read(STORE.sens, "0"), { persist: false });
    const rail = read(STORE.rail, "expanded");
    const app = document.getElementById("app");
    if (app) app.setAttribute("data-rail", rail);
    state.rail = rail;
  }

  /** 换肤：扫幕 + 令牌切换 + 广播 */
  function changeSkin(id, origin) {
    const target = skin(id);
    if (!target.available || target.id === state.skin) {
      return Promise.resolve(false);
    }
    let fired = false;
    return sweep(origin, {
      background: target.sweep,
      onCover: () => {
        if (fired) return;
        fired = true;
        applySkin(target.id);
      },
    }).then(() => {
      emit("skin");
      return true;
    });
  }

  /** 敏感主题：同样用扫幕表达"强度被推上去了"，但用暖色波前 */
  function changeSensitivity(value, origin) {
    const v = Math.max(0, Math.min(1, Number(value) || 0));
    if (Math.abs(v - state.sens) < 0.005) {
      return Promise.resolve(v);
    }
    let fired = false;
    const warm =
      v > state.sens
        ? "radial-gradient(circle at 30% 20%, #fff3e2 0%, #ffe0bd 45%, #eaf4ff 100%)"
        : "radial-gradient(circle at 30% 20%, #eaf6ff 0%, #dcecff 55%, #ffffff 100%)";
    return sweep(origin, {
      background: warm,
      onCover: () => {
        if (fired) return;
        fired = true;
        applySensitivity(v);
      },
    }).then(() => v);
  }

  function subscribe(fn) {
    listeners.add(fn);
    return () => listeners.delete(fn);
  }

  window.Saku = window.Saku || {};
  window.Saku.theme = {
    SKINS,
    state,
    init,
    skin,
    applySkin,
    applySensitivity,
    changeSkin,
    changeSensitivity,
    sensLevel,
    sweep,
    ripple,
    viewTransition,
    applyRail,
    subscribe,
    reduced,
  };
})();
