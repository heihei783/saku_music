/* ============================================================================
   saku studio · 数据层
   ----------------------------------------------------------------------------
   只对接网关真实接口（docs/api.md）。没有演示数据：未登录就是空页面。

   接口面：
     GET  /healthz                          网关是否在
     GET  /api/v1/providers                 平台 + 能力 + 登录态
     GET  /api/v1/auth/{p}/capabilities     登录方式（qr / cookie / password）
     POST /api/v1/auth/{p}/qr               生成二维码
     GET  /api/v1/auth/{p}/qr/stream?key=   SSE 登录进度
     GET  /api/v1/auth/{p}/qr/check?key=    轮询兜底
     POST /api/v1/auth/{p}/cookie           粘贴 cookie（酷我只走这条）
     POST /api/v1/auth/{p}/login            账密（网易云）
     GET  /api/v1/auth/{p}/status           登录态
     POST /api/v1/auth/{p}/logout           退出
     GET  /api/v1/me/liked?provider=        我喜欢的音乐
     GET  /api/v1/me/playlists?provider=    我的歌单
     GET  /api/v1/playlists/{id}?provider=  歌单详情
     GET  /api/v1/search?q=&type=&provider=
     GET  /meting?server=&type=url&id=      播放地址
     GET  /api/v1/image?url=&w=             封面代理
     GET  /api/v1/audio?url=                音频代理（支持 Range）
   ========================================================================== */
(function () {
  "use strict";

  const IDENTITY = {
    netease: { short: "网易云", mono: "NE", color: "#e5432e" },
    tencent: { short: "QQ", mono: "QQ", color: "#31c27c" },
    kugou: { short: "酷狗", mono: "KG", color: "#2d8cf0" },
    kuwo: { short: "酷我", mono: "KW", color: "#f5a623" },
  };

  const state = {
    online: false,
    error: "",
    providers: [],
    accounts: {}, // provider -> account/profile
    groups: {}, // provider -> {tracks, playlists}
    librarySupported: {}, // provider -> bool（未接入个人库时为 false）
  };

  class ApiError extends Error {
    constructor(message, code, provider, requestId) {
      super(message || "请求失败");
      this.code = code || "unknown";
      this.provider = provider || "";
      this.requestId = requestId || "";
    }
  }

  function identity(id) {
    return IDENTITY[id] || { short: id, mono: id.slice(0, 2).toUpperCase(), color: "#7a93d9" };
  }

  async function request(path, options) {
    const opts = options || {};
    const init = {
      credentials: "same-origin",
      headers: { Accept: "application/json" },
      method: opts.method || "GET",
    };
    if (opts.body !== undefined) {
      init.headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(opts.body);
    }
    if (opts.timeout) {
      const ctrl = new AbortController();
      init.signal = ctrl.signal;
      setTimeout(() => ctrl.abort(), opts.timeout);
    }

    let res;
    try {
      res = await fetch(path, init);
    } catch (err) {
      throw new ApiError("网关不可达", "network");
    }

    const text = await res.text();
    let data = null;
    try {
      data = text ? JSON.parse(text) : null;
    } catch (_) {
      data = null;
    }

    if (!res.ok) {
      const error = (data && data.error) || {};
      throw new ApiError(
        error.message || "HTTP " + res.status,
        error.code || "http_" + res.status,
        error.provider,
        error.requestId
      );
    }
    return data;
  }

  /* --------------------------------------------------------------- 归一化 */

  function artistNames(raw) {
    const list = raw.artists || raw.artist || [];
    const names = list.map((a) => (typeof a === "string" ? a : a && a.name)).filter(Boolean);
    return names.length ? names : ["未知艺术家"];
  }

  function normalizeTrack(raw, providerFallback) {
    const provider = raw.provider || providerFallback || "";
    const album = raw.album || {};
    return {
      provider,
      id: String(raw.id == null ? "" : raw.id),
      title: raw.title || raw.name || "未命名",
      artists: artistNames(raw),
      album: typeof album === "string" ? album : album.name || "",
      cover: (album && album.coverUrl) || raw.coverUrl || "",
      durationMs: Number(raw.durationMs || raw.duration || 0) || 0,
      fee: Number(raw.fee || 0),
      playable: raw.playable !== false,
    };
  }

  function mergeKey(track) {
    return (track.title + "|" + track.artists[0]).toLowerCase().replace(/\s+/g, "");
  }

  /** 同一首歌在多平台收藏时只留一行，来源全部保留。 */
  function mergeTracks(tracks) {
    const map = new Map();
    for (const t of tracks) {
      const key = mergeKey(t);
      let group = map.get(key);
      if (!group) {
        group = {
          key,
          title: t.title,
          artists: t.artists,
          album: t.album,
          cover: t.cover,
          durationMs: t.durationMs,
          fee: t.fee,
          sources: [],
        };
        map.set(key, group);
      }
      group.sources.push({ provider: t.provider, id: t.id });
      if (!group.cover && t.cover) group.cover = t.cover;
      if (!group.durationMs && t.durationMs) group.durationMs = t.durationMs;
    }
    return Array.from(map.values()).map((g) => Object.assign(g, { provider: g.sources[0].provider, id: g.sources[0].id }));
  }

  function img(url, width) {
    if (!url) return "";
    if (/^(data:|blob:)/.test(url)) return url;
    return "/api/v1/image?url=" + encodeURIComponent(url) + (width ? "&w=" + width : "");
  }

  /* ----------------------------------------------------------------- 平台 */

  async function detect() {
    try {
      await request("/healthz", { timeout: 2500 });
      state.online = true;
      state.error = "";
    } catch (err) {
      state.online = false;
      state.error = err.message || "网关不可达";
    }
    return state.online;
  }

  async function loadProviders() {
    const data = await request("/api/v1/providers");
    const live = (data && data.providers) || [];
    state.providers = live.map((p) =>
      Object.assign({}, identity(p.id), p, {
        auth: p.auth || { qr: false, cookie: false, password: false },
        types: p.types || [],
        capabilities: p.capabilities || [],
      })
    );

    await Promise.all(
      state.providers.map(async (p) => {
        if (!p.loggedIn) return;
        try {
          const status = await request("/api/v1/auth/" + encodeURIComponent(p.id) + "/status");
          if (status && status.loggedIn && (status.account || status.profile)) {
            state.accounts[p.id] = status.account || status.profile;
          } else {
            p.loggedIn = false;
          }
        } catch (_) {
          /* 单个平台探测失败不影响其它平台 */
        }
      })
    );

    return state.providers;
  }

  function provider(id) {
    return state.providers.find((p) => p.id === id) || null;
  }

  /* --------------------------------------------------------------- 个人库 */

  async function loadLibrary(providerId) {
    if (!state.accounts[providerId]) {
      state.groups[providerId] = { tracks: [], playlists: [] };
      return state.groups[providerId];
    }
    const q = "?provider=" + encodeURIComponent(providerId);

    const [liked, playlists] = await Promise.allSettled([
      request("/api/v1/me/liked" + q + "&limit=200&offset=0"),
      request("/api/v1/me/playlists" + q),
    ]);

    if (liked.status === "rejected" && liked.reason.code === "not_supported") {
      state.librarySupported[providerId] = false;
    } else {
      state.librarySupported[providerId] = liked.status === "fulfilled";
    }

    state.groups[providerId] = {
      tracks:
        liked.status === "fulfilled" && liked.value && liked.value.tracks
          ? liked.value.tracks.map((t) => normalizeTrack(t, providerId))
          : [],
      playlists:
        playlists.status === "fulfilled" && playlists.value && playlists.value.playlists
          ? playlists.value.playlists.map((p) => ({
              id: String(p.id),
              name: p.name,
              trackCount: p.trackCount || 0,
              creator: p.creator || "",
              specialType: p.specialType || 0,
              cover: p.coverUrl || "",
            }))
          : [],
    };
    return state.groups[providerId];
  }

  async function loadAllLibraries() {
    const ids = state.providers.filter((p) => p.loggedIn).map((p) => p.id);
    await Promise.all(ids.map((id) => loadLibrary(id).catch(() => null)));
  }

  async function loadPlaylist(providerId, playlistId) {
    const data = await request(
      "/api/v1/playlists/" +
        encodeURIComponent(playlistId) +
        "?provider=" +
        encodeURIComponent(providerId) +
        "&limit=200&offset=0"
    );
    return {
      meta: {
        id: String((data.playlist && data.playlist.id) || playlistId),
        name: (data.playlist && data.playlist.name) || "歌单",
        trackCount: data.total || (data.playlist && data.playlist.trackCount) || 0,
      },
      tracks: (data.tracks || []).map((t) => normalizeTrack(t, providerId)),
    };
  }

  async function search(query, providerId) {
    if (!query.trim()) return [];
    const p = providerId || "";
    const data = await request(
      "/api/v1/search?q=" +
        encodeURIComponent(query) +
        "&type=song&limit=30" +
        (p ? "&provider=" + encodeURIComponent(p) : "")
    );
    return ((data && data.tracks) || []).map((t) => normalizeTrack(t, p));
  }

  /* --------------------------------------------------------------- 登录 */

  async function capabilities(providerId) {
    const data = await request("/api/v1/auth/" + encodeURIComponent(providerId) + "/capabilities");
    return (data && data.capabilities) || { qr: false, cookie: false, password: false };
  }

  async function beginQR(providerId) {
    return request("/api/v1/auth/" + encodeURIComponent(providerId) + "/qr", { method: "POST" });
  }

  async function checkQR(providerId, key) {
    return request(
      "/api/v1/auth/" +
        encodeURIComponent(providerId) +
        "/qr/check?key=" +
        encodeURIComponent(key)
    );
  }

  /** SSE 登录进度；返回 stop()。onEvent(name, payload)。 */
  function streamQR(providerId, key, onEvent) {
    const url =
      "/api/v1/auth/" +
      encodeURIComponent(providerId) +
      "/qr/stream?key=" +
      encodeURIComponent(key);
    let es = null;
    try {
      es = new EventSource(url);
    } catch (_) {
      return () => {};
    }
    // EventSource 的 open 不是命名事件，用 onopen / onerror 上报
    es.onopen = () => onEvent("sse-open", {});
    es.onerror = () => onEvent("sse-error", {});
    ["status", "login", "expired", "failed", "error", "timeout"].forEach((name) => {
      es.addEventListener(name, (evt) => {
        let payload = {};
        try {
          payload = JSON.parse(evt.data || "{}");
        } catch (_) {
          payload = {};
        }
        onEvent(name, payload);
        if (["login", "expired", "failed", "error", "timeout"].includes(name)) es.close();
      });
    });
    return () => es.close();
  }

  async function loginWithCookie(providerId, cookie) {
    return request("/api/v1/auth/" + encodeURIComponent(providerId) + "/cookie", {
      method: "POST",
      body: { cookie: cookie },
      timeout: 20000,
    });
  }

  async function loginWithPassword(providerId, credential) {
    return request("/api/v1/auth/" + encodeURIComponent(providerId) + "/login", {
      method: "POST",
      body: credential,
      timeout: 20000,
    });
  }

  async function status(providerId) {
    return request("/api/v1/auth/" + encodeURIComponent(providerId) + "/status");
  }

  async function logout(providerId) {
    return request("/api/v1/auth/" + encodeURIComponent(providerId) + "/logout", { method: "POST" });
  }

  async function resolveAudio(providerId, trackId) {
    const data = await request(
      "/meting?server=" +
        encodeURIComponent(providerId) +
        "&type=url&id=" +
        encodeURIComponent(trackId) +
        "&br=320"
    );
    return (data && data.url) || "";
  }

  /* --------------------------------------------------------------- 聚合 */

  function aggregate() {
    const rows = [];
    const perProvider = {};
    for (const p of state.providers) {
      const g = state.groups[p.id];
      if (!g) continue;
      perProvider[p.id] = { count: g.tracks.length, loggedIn: !!state.accounts[p.id] };
      for (const t of g.tracks) rows.push(t);
    }
    const merged = mergeTracks(rows);
    return { tracks: merged, total: merged.length, perProvider };
  }

  window.Saku = window.Saku || {};
  window.Saku.api = {
    state,
    identity,
    detect,
    loadProviders,
    provider,
    loadLibrary,
    loadAllLibraries,
    loadPlaylist,
    search,
    capabilities,
    beginQR,
    checkQR,
    streamQR,
    loginWithCookie,
    loginWithPassword,
    status,
    logout,
    resolveAudio,
    img,
    normalizeTrack,
    mergeTracks,
    mergeKey,
    aggregate,
  };
})();
