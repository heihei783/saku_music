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
     POST /api/v1/auth/{p}/cookie           粘贴 cookie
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
    // 默认给一个上限：网关重启/网络抖动时 fetch 可能永远不返回，
    // 没有超时的话按钮会一直转圈（QQ sidecar 冷启动就是这么卡住的）。
    const timeoutMs = opts.timeout || 15000;
    const ctrl = new AbortController();
    init.signal = ctrl.signal;
    const timer = setTimeout(() => ctrl.abort(), timeoutMs);

    let res;
    try {
      res = await fetch(path, init);
    } catch (err) {
      const aborted = err && (err.name === "AbortError" || err.code === 20);
      throw new ApiError(aborted ? "请求超时，请重试" : "网关不可达", aborted ? "timeout" : "network");
    } finally {
      clearTimeout(timer);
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
    const artistObjs = Array.isArray(raw.artists)
      ? raw.artists.filter((a) => a && typeof a === "object" && a.name).map((a) => ({ id: String(a.id || ""), name: a.name }))
      : [];
    return {
      provider,
      id: String(raw.id == null ? "" : raw.id),
      title: raw.title || raw.name || "未命名",
      artists: artistNames(raw),
      artistObjs,
      album: typeof album === "string" ? album : album.name || "",
      albumId: typeof album === "object" && album.id ? String(album.id) : "",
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
          playable: t.playable !== false,
          sources: [],
        };
        map.set(key, group);
      }
      group.sources.push({ provider: t.provider, id: t.id });
      if (!group.cover && t.cover) group.cover = t.cover;
      if (!group.durationMs && t.durationMs) group.durationMs = t.durationMs;
      if (t.playable !== false && !group.playable) group.playable = true;
      if (t.fee === 0 || t.fee === 8) group.fee = t.fee;
    }
    return Array.from(map.values()).map((g) => Object.assign(g, { provider: g.sources[0].provider, id: g.sources[0].id }));
  }

  // 平台只给"扫码页 URL"时，用它现场渲染一张可扫的二维码图片。
  function qrImg(text, size) {
    if (!text) return "";
    return "/api/v1/qr?text=" + encodeURIComponent(text) + "&size=" + (size || 240);
  }

  function img(url, width) {
    if (!url) return "";
    let clean = String(url).trim();
    if (/^(data:|blob:)/.test(clean)) return clean;
    if (clean.startsWith("//")) clean = "https:" + clean;
    if (clean.includes("{size}")) clean = clean.replace(/\{size\}/g, String(width || 400));
    return "/api/v1/image?url=" + encodeURIComponent(clean) + (width ? "&w=" + width : "");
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

  // 现在是三家产品（网易云 / QQ 音乐 / 酷狗音乐）。酷我只有 cookie 登录、
  // 没有个人库，先不在界面里露出；后端仍然保留它，想加回来删掉这一行即可。
  const HIDDEN_PROVIDERS = ["kuwo"];

  async function loadProviders() {
    const data = await request("/api/v1/providers");
    const live = ((data && data.providers) || []).filter((p) => !HIDDEN_PROVIDERS.includes(p.id));
    state.providers = live.map((p) =>
      Object.assign({}, identity(p.id), p, {
        auth: p.auth || { qr: false, cookie: false, password: false },
        types: p.types || [],
        capabilities: p.capabilities || [],
      })
    );

    await Promise.all(
      state.providers.map(async (p) => {
        if (!p.loggedIn) {
          delete state.accounts[p.id];
          delete state.groups[p.id];
          delete state.librarySupported[p.id];
          return;
        }
        try {
          const status = await request("/api/v1/auth/" + encodeURIComponent(p.id) + "/status");
          if (status && status.loggedIn) {
            // degraded（sidecar 刚重启/上游抖动）时也算已登录，只是暂时没有昵称
            const account = status.account || status.profile;
            if (account) state.accounts[p.id] = account;
            p.loggedIn = true;
          } else if (status && status.degraded) {
            p.loggedIn = true;
          } else {
            p.loggedIn = false;
            delete state.accounts[p.id];
            delete state.groups[p.id];
            delete state.librarySupported[p.id];
          }
        } catch (_) {
          /* 单个平台探测失败不影响其它平台 */
        }
      })
    );
    saveCache();

    return state.providers;
  }

  const CACHE_KEY = "saku.studio.cache.v1";

  function hydrateCache() {
    try {
      const raw = localStorage.getItem(CACHE_KEY);
      if (!raw) return false;
      const data = JSON.parse(raw);
      if (Array.isArray(data.providers) && data.providers.length) state.providers = data.providers;
      if (data.accounts && typeof data.accounts === "object") state.accounts = data.accounts;
      if (data.groups && typeof data.groups === "object") state.groups = data.groups;
      if (data.librarySupported && typeof data.librarySupported === "object") {
        state.librarySupported = data.librarySupported;
      }
      if (state.providers.length) state.online = true;
      return state.providers.length > 0;
    } catch (_) {
      return false;
    }
  }

  function saveCache() {
    try {
      const slimGroups = {};
      for (const [k, g] of Object.entries(state.groups || {})) {
        slimGroups[k] = {
          tracks: (g.tracks || []).slice(0, 200),
          playlists: (g.playlists || []).slice(0, 50),
        };
      }
      localStorage.setItem(
        CACHE_KEY,
        JSON.stringify({
          at: Date.now(),
          providers: state.providers,
          accounts: state.accounts,
          groups: slimGroups,
          librarySupported: state.librarySupported,
        })
      );
    } catch (_) {
      /* 忽略配额错误 */
    }
  }

  function clearCache() {
    try {
      localStorage.removeItem(CACHE_KEY);
    } catch (_) {}
  }

  async function checkinKugouVIP() {
    return request("/api/v1/auth/kugou/vip/checkin", { method: "POST", timeout: 20000 });
  }

  function provider(id) {
    return state.providers.find((p) => p.id === id) || null;
  }

  /* --------------------------------------------------------------- 个人库 */

  async function loadLibrary(providerId) {
    // 有 cookie 就算登录（profile 可能暂时取不到）：否则 QQ 这种拿不到昵称的平台
    // 会一直显示"没有收藏"，分不清是没登录还是库里本来就是空的。
    const prov = provider(providerId);
    const signedIn = (prov && prov.loggedIn) || !!state.accounts[providerId];
    if (!signedIn) {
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

  async function loadPlaylist(providerId, playlistId, offset, limit) {
    const off = Number(offset || 0);
    const lim = Number(limit || 200);
    const data = await request(
      "/api/v1/playlists/" +
        encodeURIComponent(playlistId) +
        "?provider=" +
        encodeURIComponent(providerId) +
        "&limit=" +
        lim +
        "&offset=" +
        off
    );
    return {
      meta: {
        id: String((data.playlist && data.playlist.id) || playlistId),
        name: (data.playlist && data.playlist.name) || "歌单",
        cover: (data.playlist && data.playlist.coverUrl) || "",
        creator: (data.playlist && data.playlist.creator) || "",
        description: (data.playlist && data.playlist.description) || "",
        trackCount: data.total || (data.playlist && data.playlist.trackCount) || 0,
      },
      hasMore: !!data.hasMore,
      tracks: (data.tracks || []).map((t) => normalizeTrack(t, providerId)),
    };
  }

  async function loadAlbum(providerId, albumId) {
    const data = await request(
      "/api/v1/albums/" + encodeURIComponent(albumId) + "?provider=" + encodeURIComponent(providerId) + "&limit=200"
    );
    return {
      tracks: (data.tracks || []).map((t) => normalizeTrack(t, providerId)),
      total: data.total || 0,
    };
  }

  async function loadArtist(providerId, artistId) {
    const data = await request(
      "/api/v1/artists/" + encodeURIComponent(artistId) + "?provider=" + encodeURIComponent(providerId) + "&limit=100"
    );
    return {
      tracks: (data.tracks || []).map((t) => normalizeTrack(t, providerId)),
      total: data.total || 0,
    };
  }

  async function loadDiscover(providerId) {
    const p = providerId || "netease";
    const data = await request("/api/v1/discover?provider=" + encodeURIComponent(p), { timeout: 20000 });
    return {
      provider: data.provider || p,
      dailyTracks: (data.dailyTracks || []).map((t) => normalizeTrack(t, p)),
      playlists: (data.playlists || []).map((pl) => ({
        id: String(pl.id),
        name: pl.name,
        cover: pl.coverUrl || "",
        trackCount: pl.trackCount || 0,
        creator: pl.creator || "",
        provider: p,
      })),
      toplists: (data.toplists || []).map((pl) => ({
        id: String(pl.id),
        name: pl.name,
        cover: pl.coverUrl || "",
        trackCount: pl.trackCount || 0,
        description: pl.description || "",
        provider: p,
      })),
    };
  }

  async function likeTrack(providerId, trackId, liked, title) {
    return request("/api/v1/me/like?provider=" + encodeURIComponent(providerId), {
      method: "POST",
      body: { id: String(trackId), liked: !!liked, title: title || "" },
    });
  }

  function isLiked(providerId, trackId) {
    const g = state.groups[providerId];
    if (!g || !g.tracks) return false;
    const target = String(trackId).toLowerCase();
    return g.tracks.some((t) => String(t.id).toLowerCase() === target);
  }

  /** kind: song | album | artist | playlist。非单曲类型只有网易云支持，其它平台会 501。 */
  async function search(query, providerId, kind) {
    const q = query.trim();
    const type = kind || "song";
    if (!q) return { kind: type, tracks: [], albums: [], artists: [], playlists: [] };
    const p = providerId || "";
    const data = await request(
      "/api/v1/search?q=" +
        encodeURIComponent(q) +
        "&type=" +
        encodeURIComponent(type) +
        "&limit=30" +
        (p ? "&provider=" + encodeURIComponent(p) : "")
    );
    return {
      kind: type,
      tracks: ((data && data.tracks) || []).map((t) => normalizeTrack(t, p)),
      albums: (data && data.albums) || [],
      artists: (data && data.artists) || [],
      playlists: (data && data.playlists) || [],
    };
  }

  /* --------------------------------------------------------------- 登录 */

  async function capabilities(providerId) {
    const data = await request("/api/v1/auth/" + encodeURIComponent(providerId) + "/capabilities");
    return (data && data.capabilities) || { qr: false, cookie: false, password: false, sms: false };
  }

  async function beginQR(providerId, channel) {
    const suffix = channel ? "?channel=" + encodeURIComponent(channel) : "";
    return request("/api/v1/auth/" + encodeURIComponent(providerId) + "/qr" + suffix, {
      method: "POST",
      timeout: 15000,
    });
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

  async function sendSMS(providerId, mobile, countryCode) {
    return request("/api/v1/auth/" + encodeURIComponent(providerId) + "/sms/send", {
      method: "POST",
      body: { mobile: mobile, countryCode: countryCode || "" },
      timeout: 20000,
    });
  }

  async function loginWithSMS(providerId, mobile, code, countryCode) {
    return request("/api/v1/auth/" + encodeURIComponent(providerId) + "/sms/login", {
      method: "POST",
      body: { mobile: mobile, code: code, countryCode: countryCode || "" },
      timeout: 25000,
    });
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

  async function resolveAudio(providerId, trackId, br) {
    const data = await request(
      "/meting?server=" +
        encodeURIComponent(providerId) +
        "&type=url&id=" +
        encodeURIComponent(trackId) +
        "&br=" +
        (br || 320)
    );
    return {
      url: (data && data.url) || "",
      message: (data && data.message) || "",
    };
  }

  /** 歌词：/meting?type=lyric 返回 { lyric, tlyric }（都是 LRC 文本）。 */
  async function lyrics(providerId, trackId) {
    const data = await request(
      "/meting?server=" +
        encodeURIComponent(providerId) +
        "&type=lyric&id=" +
        encodeURIComponent(trackId)
    );
    return {
      lrc: (data && data.lyric) || "",
      tlyric: (data && data.tlyric) || "",
    };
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
    loadAlbum,
    loadArtist,
    loadDiscover,
    likeTrack,
    isLiked,
    search,
    capabilities,
    qrImg,
    beginQR,
    checkQR,
    streamQR,
    sendSMS,
    loginWithSMS,
    loginWithCookie,
    loginWithPassword,
    status,
    logout,
    resolveAudio,
    lyrics,
    img,
    normalizeTrack,
    mergeTracks,
    mergeKey,
    aggregate,
    hydrateCache,
    saveCache,
    clearCache,
    checkinKugouVIP,
  };
})();
