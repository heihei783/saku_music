/* ============================================================================
   saku studio · 应用层
   ----------------------------------------------------------------------------
   只渲染后端真实返回的数据。未登录 = 空页面 + 登录入口，没有任何占位歌曲。
   ========================================================================== */
(function () {
  "use strict";

  const api = window.Saku.api;
  const theme = window.Saku.theme;
  const auth = window.Saku.auth;

  const ICONS = {
    note: '<path d="M9 18V6l9-2v11"/><circle cx="7" cy="18" r="2.4"/><circle cx="16" cy="15" r="2.4"/>',
    layers: '<path d="M12 3l9 5-9 5-9-5 9-5z"/><path d="M3 13l9 5 9-5" opacity=".5"/>',
    spark: '<path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/>',
    play: '<path d="M8 5.5l11 6.5-11 6.5z" fill="currentColor" stroke="none"/>',
    pause: '<path d="M9 5h2.5v14H9zM14.5 5H17v14h-2.5z" fill="currentColor" stroke="none"/>',
    prev: '<path d="M18 6v12L9 12z" fill="currentColor" stroke="none"/><path d="M6 6v12"/>',
    next: '<path d="M6 6v12l9-6z" fill="currentColor" stroke="none"/><path d="M18 6v12"/>',
    queue: '<path d="M4 7h10M4 12h10M4 17h6"/><circle cx="17" cy="16" r="3"/><path d="M20 16V8l2 1"/>',
    logout: '<path d="M10 4H6a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h4"/><path d="M17 8l4 4-4 4"/><path d="M21 12H11"/>',
    login: '<path d="M14 4h4a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-4"/><path d="M10 8l4 4-4 4"/><path d="M14 12H4"/>',
    close: '<path d="M6 6l12 12M18 6L6 18"/>',
  };

  function icon(name, size) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.7");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    if (size) {
      svg.setAttribute("width", size);
      svg.setAttribute("height", size);
    }
    svg.innerHTML = ICONS[name] || "";
    return svg;
  }

  const $ = (sel, root) => (root || document).querySelector(sel);

  function el(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  const S = {
    view: "aggregate",
    provider: "",
    playlistId: null,
    playlistMeta: null,
    query: "",
    loading: false,
    rows: [],
    filter: "all",
    dedupe: true,
    playing: null,
    playingKey: null,
    queue: [],
    volume: 0.7,
  };

  let audio = null;
  let searchTimer = null;

  /* ------------------------------------------------------------------ 工具 */

  function fmtTime(ms) {
    if (!ms || ms < 0) return "--:--";
    const total = Math.round(ms / 1000);
    return Math.floor(total / 60) + ":" + String(total % 60).padStart(2, "0");
  }

  function toast(text) {
    const host = $("#toasts");
    if (!host) return;
    const box = el("div", "toast");
    box.appendChild(el("i", "dot"));
    box.appendChild(el("span", null, text));
    host.appendChild(box);
    setTimeout(() => {
      box.classList.add("is-out");
      setTimeout(() => box.remove(), 220);
    }, 2400);
  }

  function providerOf(id) {
    return api.provider(id) || Object.assign(api.identity(id), { id, auth: {}, loggedIn: false });
  }

  function loggedInProviders() {
    return api.state.providers.filter((p) => p.loggedIn);
  }

  function asRow(t) {
    return {
      key: t.key || api.mergeKey(t),
      title: t.title,
      artists: t.artists || [],
      album: t.album || "",
      cover: t.cover || "",
      durationMs: t.durationMs || 0,
      provider: t.provider,
      id: t.id,
      sources: t.sources || [{ provider: t.provider, id: t.id }],
    };
  }

  function artNode(row) {
    const box = el("div", "art");
    if (row.cover) {
      const im = el("img");
      im.alt = "";
      im.loading = "lazy";
      im.src = api.img(row.cover, 120);
      im.addEventListener(
        "error",
        () => {
          box.innerHTML = "";
          box.appendChild(el("div", "fb"));
        },
        { once: true }
      );
      box.appendChild(im);
    } else {
      box.appendChild(el("div", "fb"));
    }
    return box;
  }

  function discFor(providerId) {
    const p = providerOf(providerId);
    const d = el("i", "disc", p.mono || (p.short || "?").slice(0, 2));
    d.style.background = p.color;
    d.title = p.short || providerId;
    return d;
  }

  /* ----------------------------------------------------------------- 侧栏 */

  function renderRail() {
    const body = $("#rail-body");
    if (!body) return;
    const frag = document.createDocumentFragment();

    const agg = el("button", "agg");
    agg.type = "button";
    agg.dataset.action = "go-aggregate";
    agg.title = "全部收藏";
    const rings = el("div", "agg-rings");
    for (let i = 0; i < 4; i++) rings.appendChild(el("i"));
    rings.appendChild(el("span", "agg-core"));
    agg.appendChild(rings);
    const aggText = el("div", "agg-text");
    aggText.appendChild(el("b", null, "全部"));
    agg.appendChild(aggText);
    const total = api.aggregate().total;
    agg.appendChild(el("span", "agg-count", total ? String(total) : ""));
    if (S.view === "aggregate") agg.classList.add("is-active");
    frag.appendChild(agg);

    const platforms = el("div", "rail-group");
    for (const p of api.state.providers) {
      const nav = el("button", "nav" + (S.view === "platform" && S.provider === p.id ? " is-active" : ""));
      nav.type = "button";
      nav.dataset.action = "go-platform";
      nav.dataset.provider = p.id;
      nav.title = p.name;

      const ico = el("span", "ico");
      ico.appendChild(icon(p.id === "netease" ? "note" : p.id === "kuwo" ? "spark" : "layers"));
      nav.appendChild(ico);
      nav.appendChild(el("span", "label", p.short || p.name));

      const dot = el("i", "pdot");
      if (p.loggedIn) dot.classList.add("on");
      else if (p.registered && p.healthy !== false) dot.classList.add("idle");
      else dot.classList.add("off");
      nav.appendChild(dot);
      platforms.appendChild(nav);
    }
    frag.appendChild(platforms);

    const cache = api.state.groups[S.provider];
    const lists = (cache && cache.playlists) || [];
    if (lists.length) {
      const group = el("div", "rail-group");
      for (const pl of lists.slice(0, 8)) {
        const item = el("button", "pl-item" + (S.view === "playlist" && S.playlistId === pl.id ? " is-active" : ""));
        item.type = "button";
        item.dataset.action = "go-playlist";
        item.dataset.provider = S.provider;
        item.dataset.playlist = pl.id;
        item.title = pl.name;

        if (pl.cover) {
          const im = el("img");
          im.alt = "";
          im.src = api.img(pl.cover, 60);
          item.appendChild(im);
        } else {
          const thumb = el("div", "art");
          thumb.appendChild(el("div", "fb"));
          item.appendChild(thumb);
        }
        const meta = el("div", "meta");
        meta.appendChild(el("div", "t", pl.name));
        item.appendChild(meta);
        group.appendChild(item);
      }
      frag.appendChild(group);
    }

    body.innerHTML = "";
    body.appendChild(frag);

    const avatar = $("#avatar");
    if (avatar) {
      const account = api.state.accounts[S.provider] || Object.values(api.state.accounts)[0];
      const label = account && account.nickname ? account.nickname.trim().charAt(0) : "NE";
      avatar.textContent = label.toUpperCase();
      avatar.title = account && account.nickname ? account.nickname : "登录";
    }

    const dot = $("#health-dot");
    const text = $("#health-text");
    if (dot && text) {
      dot.className = "pdot " + (api.state.online ? "on" : "off");
      text.textContent = api.state.online ? "在线" : "离线";
    }
  }

  /* ----------------------------------------------------------------- 顶栏 */

  function renderTopbar() {
    const title = $("#title");
    const count = $("#count");
    const n = S.loading ? "—" : S.rows.length ? String(S.rows.length) : "";

    if (S.view === "aggregate") title.textContent = "全部";
    else if (S.view === "platform") title.textContent = providerOf(S.provider).short || S.provider;
    else if (S.view === "playlist") title.textContent = (S.playlistMeta && S.playlistMeta.name) || "歌单";
    else title.textContent = S.query;
    count.textContent = n;
  }

  /* ----------------------------------------------------------------- 舞台 */

  function emptyBlock(line, actionLabel, action) {
    const box = el("div", "empty");
    box.appendChild(el("p", null, line));
    if (actionLabel) {
      const btn = el("button", "btn btn-primary btn-sm");
      btn.type = "button";
      btn.appendChild(el("span", null, actionLabel));
      btn.addEventListener("click", action);
      box.appendChild(btn);
    }
    return box;
  }

  /** 未登录时的入口：四个平台，点谁登谁。 */
  function loginPicker() {
    const box = el("div", "empty login-picker");
    box.appendChild(el("p", null, "未登录"));
    const row = el("div", "picker-row");
    for (const p of api.state.providers) {
      if (!p.registered) continue;
      const btn = el("button", "btn btn-sm");
      btn.type = "button";
      btn.appendChild(discFor(p.id));
      btn.appendChild(el("span", null, p.short || p.name));
      btn.addEventListener("click", () => openLogin(p.id));
      row.appendChild(btn);
    }
    if (!row.children.length) {
      box.appendChild(el("p", "muted", api.state.online ? "没有可用平台" : "网关未连接"));
    } else {
      box.appendChild(row);
    }
    return box;
  }

  function trackRow(row, index) {
    const node = el("div", "track");
    node.dataset.key = row.key;
    node.dataset.provider = row.provider;
    node.dataset.id = row.id;
    if (row.key === S.playingKey) node.classList.add("is-playing");

    const main = el("div", "track-main");
    main.appendChild(artNode(row));

    const text = el("div", "track-text");
    text.appendChild(el("div", "track-title", row.title));
    text.appendChild(el("div", "track-sub", row.artists.join(" / ")));
    main.appendChild(text);
    node.appendChild(main);

    const stack = el("div", "pstack");
    row.sources.slice(0, 3).forEach((src) => stack.appendChild(discFor(src.provider)));
    node.appendChild(stack);

    node.appendChild(el("div", "dur", fmtTime(row.durationMs)));

    const queue = el("button", "mini-btn");
    queue.type = "button";
    queue.title = "加入队列";
    queue.dataset.action = "queue";
    queue.appendChild(icon("queue"));
    const foot = el("div", "track-foot");
    foot.appendChild(queue);
    node.appendChild(foot);

    node.addEventListener("click", (e) => {
      if (e.target.closest("[data-action='queue']")) {
        S.queue.push(row);
        toast("已加入队列");
        return;
      }
      if (e.target.closest(".mini-btn")) return;
      playRow(row);
    });

    return node;
  }

  function listView(rows) {
    const wrap = el("div", "list-wrap scroller");
    const list = el("div", "list");
    rows.forEach((row, i) => list.appendChild(trackRow(row, i)));
    wrap.appendChild(list);
    return wrap;
  }

  function skeleton(n) {
    const wrap = el("div", "list-wrap scroller");
    for (let i = 0; i < (n || 6); i++) wrap.appendChild(el("div", "skeleton"));
    return wrap;
  }

  /* ------------------------------------------------------------ 聚合视图 */

  function aggregateView() {
    const view = el("div", "view");
    const agg = api.aggregate();
    const accounts = loggedInProviders();

    if (S.loading) {
      view.appendChild(skeleton(6));
      S.rows = [];
      return view;
    }
    if (!accounts.length) {
      S.rows = [];
      view.appendChild(loginPicker());
      return view;
    }

    let rows = agg.tracks;
    if (S.filter !== "all") rows = rows.filter((r) => r.sources.some((s) => s.provider === S.filter));
    if (!S.dedupe) {
      rows = [];
      for (const p of accounts) {
        const g = api.state.groups[p.id];
        if (!g) continue;
        if (S.filter !== "all" && S.filter !== p.id) continue;
        rows.push(...g.tracks.map(asRow));
      }
    }
    S.rows = rows;

    if (accounts.length > 1) {
      const bar = el("div", "toolbar");
      const chips = el("div", "chips");
      const filters = [{ id: "all", label: "全部" }].concat(
        accounts.map((p) => ({
          id: p.id,
          label: p.short || p.id,
          n: (agg.perProvider[p.id] || {}).count || 0,
        }))
      );
      for (const f of filters) {
        const chip = el("button", "chip" + (S.filter === f.id ? " is-active" : ""));
        chip.type = "button";
        chip.dataset.action = "filter";
        chip.dataset.filter = f.id;
        chip.appendChild(el("span", null, f.label));
        if (f.n) chip.appendChild(el("span", "n", String(f.n)));
        chips.appendChild(chip);
      }
      bar.appendChild(chips);

      const dedupe = el("button", "seg");
      dedupe.type = "button";
      dedupe.dataset.action = "dedupe";
      dedupe.appendChild(el("span", null, "合并"));
      const sw = el("span", "switch");
      sw.setAttribute("role", "switch");
      sw.setAttribute("aria-checked", String(S.dedupe));
      dedupe.appendChild(sw);
      bar.appendChild(dedupe);
      view.appendChild(bar);
    }

    if (!rows.length) {
      view.appendChild(emptyBlock("没有收藏"));
      return view;
    }
    view.appendChild(listView(rows));
    return view;
  }

  /* ------------------------------------------------------------ 平台视图 */

  function platformView() {
    const view = el("div", "view");
    const p = providerOf(S.provider);
    const account = api.state.accounts[p.id];
    const cache = api.state.groups[p.id] || { tracks: [], playlists: [] };

    const bar = el("div", "toolbar");
    bar.appendChild(el("div", "grow"));
    if (p.auth && (p.auth.qr || p.auth.cookie || p.auth.password)) {
      const btn = el("button", "btn btn-sm " + (account ? "btn-ghost" : "btn-primary"));
      btn.type = "button";
      btn.appendChild(icon(account ? "logout" : "login"));
      btn.appendChild(el("span", null, account ? "退出" : "登录"));
      btn.addEventListener("click", () => (account ? doLogout(p.id) : openLogin(p.id)));
      bar.appendChild(btn);
    }
    view.appendChild(bar);

    if (!p.registered) {
      S.rows = [];
      view.appendChild(emptyBlock("未接入"));
      return view;
    }
    if (!account) {
      S.rows = [];
      view.appendChild(loginPicker());
      return view;
    }
    if (api.state.librarySupported[p.id] === false) {
      S.rows = [];
      view.appendChild(emptyBlock("个人库未接入"));
      return view;
    }
    if (S.loading) {
      view.appendChild(skeleton(6));
      return view;
    }
    S.rows = cache.tracks;
    if (!cache.tracks.length) {
      view.appendChild(emptyBlock("没有收藏"));
      return view;
    }
    view.appendChild(listView(cache.tracks.map(asRow)));
    return view;
  }

  /* ------------------------------------------------------------ 歌单视图 */

  function playlistView() {
    const view = el("div", "view");
    const rows = S.rows || [];
    if (S.loading) {
      view.appendChild(skeleton(6));
      return view;
    }
    if (!rows.length) {
      view.appendChild(emptyBlock("空歌单"));
      return view;
    }
    view.appendChild(listView(rows.map(asRow)));
    return view;
  }

  /* ------------------------------------------------------------ 搜索视图 */

  function searchView() {
    const view = el("div", "view");
    const rows = S.rows || [];
    if (S.loading) {
      view.appendChild(skeleton(6));
      return view;
    }
    if (!rows.length) {
      view.appendChild(emptyBlock("没有结果"));
      return view;
    }
    view.appendChild(listView(rows.map(asRow)));
    return view;
  }

  function renderView() {
    const host = $("#stage-inner");
    if (!host) return;
    host.innerHTML = "";
    let view;
    if (!api.state.online) {
      S.rows = [];
      view = el("div", "view");
      const box = el("div", "empty");
      box.appendChild(el("p", null, "网关未连接"));
      const retry = el("button", "btn btn-sm", "重试");
      retry.type = "button";
      retry.addEventListener("click", boot);
      box.appendChild(retry);
      view.appendChild(box);
      host.appendChild(view);
      renderTopbar();
      renderRail();
      return;
    }
    if (S.view === "platform") view = platformView();
    else if (S.view === "playlist") view = playlistView();
    else if (S.view === "search") view = searchView();
    else view = aggregateView();
    host.appendChild(view);
    renderTopbar();
    renderRail();
  }

  /* ------------------------------------------------------------- 播放器 */

  function renderPlayer() {
    const art = $("#np-art");
    const title = $("#np-title");
    const sub = $("#np-sub");
    const playBtn = $("#play");
    if (!art) return;

    art.innerHTML = "";
    if (!S.playing) {
      const idle = el("div", "art");
      idle.appendChild(el("div", "fb"));
      art.appendChild(idle);
      title.textContent = "未播放";
      sub.textContent = "";
      playBtn.innerHTML = "";
      playBtn.appendChild(icon("play"));
      updateProgress(0, 0);
      return;
    }
    art.appendChild(artNode(asRow(S.playing)));
    title.textContent = S.playing.title;
    sub.textContent = S.playing.artists.join(" / ");
    const playing = $("#player").classList.contains("is-playing");
    playBtn.innerHTML = "";
    playBtn.appendChild(icon(playing ? "pause" : "play"));
  }

  function updateProgress(ms, total) {
    const bar = $("#bar");
    if (bar) bar.style.setProperty("--p", total ? Math.min(100, (ms / total) * 100).toFixed(2) + "%" : "0%");
    const cur = $("#t-cur");
    const dur = $("#t-dur");
    if (cur) cur.textContent = fmtTime(ms);
    if (dur) dur.textContent = fmtTime(total);
  }

  function markPlaying() {
    document.querySelectorAll(".track").forEach((node) => {
      node.classList.toggle("is-playing", node.dataset.key === S.playingKey);
    });
  }

  async function playRow(row) {
    S.playing = row;
    S.playingKey = row.key;
    if (!S.queue.length) S.queue = S.rows.slice();
    markPlaying();
    const player = $("#player");
    player.classList.add("is-playing");
    renderPlayer();

    try {
      const sources = row.sources && row.sources.length ? row.sources : [{ provider: row.provider, id: row.id }];
      let url = "";
      for (const src of sources) {
        url = await api.resolveAudio(src.provider, src.id).catch(() => "");
        if (url) break;
      }
      if (!url) {
        player.classList.remove("is-playing");
        renderPlayer();
        toast(sources.map((s) => providerOf(s.provider).short).join(" / ") + " 需要登录后才能播放");
        return;
      }
      audio.src = "/api/v1/audio?url=" + encodeURIComponent(url);
      audio.volume = S.volume;
      await audio.play();
    } catch (err) {
      player.classList.remove("is-playing");
      renderPlayer();
      toast(err.code === "network" ? "网关不可达" : "播放失败");
    }
  }

  function togglePlay() {
    const player = $("#player");
    if (!S.playing) {
      if (S.rows.length) playRow(S.rows[0]);
      return;
    }
    if (audio.paused) audio.play().catch(() => {});
    else audio.pause();
  }

  function step(delta) {
    if (!S.queue.length) return;
    const index = S.queue.findIndex((t) => (t.key || api.mergeKey(t)) === S.playingKey);
    const next = S.queue[(index + delta + S.queue.length) % S.queue.length];
    if (next) playRow(asRow(next));
  }

  /* --------------------------------------------------------------- 导航 */

  async function go(target) {
    Object.assign(S, target);
    renderView();
    const wrap = $(".list-wrap");
    if (wrap) wrap.scrollTop = 0;
  }

  function goAggregate() {
    go({ view: "aggregate", playlistId: null, playlistMeta: null, query: "" });
  }

  async function goPlatform(id) {
    S.provider = id;
    if (!api.state.groups[id] && api.state.accounts[id]) {
      S.loading = true;
      go({ view: "platform" });
      await api.loadLibrary(id).catch(() => null);
      S.loading = false;
    }
    go({ view: "platform" });
  }

  async function goPlaylist(providerId, playlistId) {
    S.provider = providerId;
    S.playlistId = playlistId;
    S.playlistMeta = null;
    S.loading = true;
    go({ view: "playlist" });
    try {
      const res = await api.loadPlaylist(providerId, playlistId);
      if (S.view !== "playlist" || S.playlistId !== playlistId) return;
      S.playlistMeta = res.meta;
      S.rows = res.tracks.map(asRow);
    } catch (err) {
      S.rows = [];
      toast(err.message);
    } finally {
      S.loading = false;
      renderView();
    }
  }

  function runSearch(query) {
    S.query = query;
    S.loading = true;
    go({ view: "search" });
    const p = api.provider(S.provider) && api.provider(S.provider).registered ? S.provider : "";
    api
      .search(query, p)
      .then((tracks) => {
        if (S.view !== "search" || S.query !== query) return;
        S.rows = tracks.map(asRow);
      })
      .catch((err) => {
        S.rows = [];
        toast(err.message);
      })
      .finally(() => {
        S.loading = false;
        renderView();
      });
  }

  /* --------------------------------------------------------------- 登录 */

  function openLogin(providerId) {
    auth.open(providerId, {
      onDone: async (id) => {
        await refreshProvider(id);
        toast("已登录");
      },
    });
  }

  async function refreshProvider(id) {
    try {
      const providers = await api.loadProviders();
      const p = providers.find((x) => x.id === id);
      if (p && p.loggedIn) {
        S.provider = id;
        await api.loadLibrary(id).catch(() => null);
      }
    } catch (_) {
      /* 刷新失败就下次再说 */
    }
    renderView();
  }

  async function doLogout(id) {
    try {
      await api.logout(id);
      delete api.state.accounts[id];
      api.state.groups[id] = { tracks: [], playlists: [] };
      const p = api.provider(id);
      if (p) p.loggedIn = false;
      toast("已退出");
      goAggregate();
    } catch (err) {
      toast(err.message);
    }
  }

  /* --------------------------------------------------------------- 事件 */

  function closeLayers() {
    const app = $("#app");
    if (app && app.getAttribute("data-rail") === "mobile-open") app.setAttribute("data-rail", "collapsed");
    ["#layer-login", "#drawer-skin", "#drawer-sens"].forEach((sel) => {
      const node = $(sel);
      if (node) node.classList.remove("is-open");
    });
    $("#scrim").classList.remove("is-open");
    auth.close();
  }

  function openDrawer(sel) {
    closeLayers();
    $(sel).classList.add("is-open");
    $("#scrim").classList.add("is-open");
  }

  function bind() {
    $("#rail-toggle").addEventListener("click", (e) => {
      const app = $("#app");
      theme.applyRail(app.getAttribute("data-rail") === "collapsed" ? "expanded" : "collapsed");
      theme.ripple(e.clientX, e.clientY, 100);
    });
    const railOpen = $("#rail-open");
    if (railOpen) {
      railOpen.addEventListener("click", () => {
        const app = $("#app");
        const open = app.getAttribute("data-rail") !== "mobile-open";
        app.setAttribute("data-rail", open ? "mobile-open" : "collapsed");
        $("#scrim").classList.toggle("is-open", open);
      });
    }

    $("#avatar").addEventListener("click", () => {
      const logged = loggedInProviders()[0];
      if (logged) goPlatform(logged.id);
      else {
        const first = api.state.providers.find((p) => p.registered);
        if (first) openLogin(first.id);
      }
    });

    $("#sens-btn").addEventListener("click", () => {
      renderSens();
      openDrawer("#drawer-sens");
    });
    $("#skin-btn").addEventListener("click", () => {
      renderSkins();
      openDrawer("#drawer-skin");
    });

    const input = $("#search");
    input.addEventListener("input", () => {
      clearTimeout(searchTimer);
      const q = input.value.trim();
      if (!q) return;
      searchTimer = setTimeout(() => runSearch(q), 320);
    });
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        clearTimeout(searchTimer);
        runSearch(input.value.trim());
      }
    });

    $("#rail").addEventListener("click", (e) => {
      const node = e.target.closest("[data-action]");
      if (!node) return;
      const app = $("#app");
      if (app.getAttribute("data-rail") === "mobile-open") app.setAttribute("data-rail", "collapsed");
      if (node.dataset.action === "go-aggregate") goAggregate();
      else if (node.dataset.action === "go-platform") goPlatform(node.dataset.provider);
      else if (node.dataset.action === "go-playlist") goPlaylist(node.dataset.provider, node.dataset.playlist);
    });

    $("#stage").addEventListener("click", (e) => {
      const node = e.target.closest("[data-action]");
      if (!node) return;
      if (node.dataset.action === "filter") {
        S.filter = node.dataset.filter;
        renderView();
      } else if (node.dataset.action === "dedupe") {
        S.dedupe = !S.dedupe;
        renderView();
      }
    });

    $("#play").addEventListener("click", togglePlay);
    $("#next").addEventListener("click", () => step(1));
    $("#prev").addEventListener("click", () => step(-1));

    audio.addEventListener("timeupdate", () => {
      updateProgress(audio.currentTime * 1000, (audio.duration || 0) * 1000);
    });
    audio.addEventListener("play", () => {
      $("#player").classList.add("is-playing");
      renderPlayer();
    });
    audio.addEventListener("pause", () => {
      $("#player").classList.remove("is-playing");
      renderPlayer();
    });
    audio.addEventListener("ended", () => step(1));
    audio.addEventListener("error", () => {
      const code = audio.error && audio.error.code;
      const map = {
        1: "播放被中断",
        2: "网络错误，取不到音频",
        3: "音频解码失败",
        4: "该音源不可播（可能需要会员）",
      };
      toast(map[code] || "播放失败");
      $("#player").classList.remove("is-playing");
      renderPlayer();
    });

    const bar = $("#bar");
    bar.addEventListener("click", (e) => {
      if (!audio.duration) return;
      const rect = bar.getBoundingClientRect();
      audio.currentTime = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)) * audio.duration;
    });

    const vol = $("#vol");
    vol.addEventListener("input", () => {
      S.volume = Number(vol.value) / 100;
      audio.volume = S.volume;
      vol.style.setProperty("--v", vol.value + "%");
    });
    vol.style.setProperty("--v", "70%");

    $("#scrim").addEventListener("click", closeLayers);
    document.querySelectorAll("[data-close]").forEach((b) => b.addEventListener("click", closeLayers));

    $("#sens-slider").addEventListener("input", (e) => {
      theme.applySensitivity(Number(e.target.value) / 100);
      renderSens();
    });
    document.querySelectorAll(".preset").forEach((b) => {
      b.addEventListener("click", () => {
        theme.changeSensitivity(Number(b.dataset.value), b).then(() => renderSens());
      });
    });

    window.addEventListener("keydown", (e) => {
      if (e.key === "Escape") {
        closeLayers();
        return;
      }
      if (/^(INPUT|TEXTAREA)$/.test(document.activeElement.tagName)) return;
      if (e.key === " ") {
        e.preventDefault();
        togglePlay();
      } else if (e.key === "/") {
        e.preventDefault();
        input.focus();
      } else if (e.key === "[") {
        const app = $("#app");
        theme.applyRail(app.getAttribute("data-rail") === "collapsed" ? "expanded" : "collapsed");
      }
    });
  }

  /* --------------------------------------------------------------- 抽屉 */

  function renderSkins() {
    const grid = $("#skin-grid");
    grid.innerHTML = "";
    for (const s of theme.SKINS) {
      const card = el("button", "skin-card" + (s.id === theme.state.skin ? " is-active" : "") + (s.available ? "" : " is-soon"));
      card.type = "button";
      if (!s.available) card.disabled = true;
      const thumb = el("div", "skin-thumb");
      if (s.swatch) thumb.style.background = s.swatch;
      card.appendChild(thumb);
      card.appendChild(el("b", null, s.name));
      card.appendChild(el("span", "badge", s.available ? (s.id === theme.state.skin ? "使用中" : "可用") : "待接入"));
      card.addEventListener("click", () => {
        theme.changeSkin(s.id, card).then((changed) => {
          renderSkins();
          if (changed) setTimeout(closeLayers, 220);
        });
      });
      grid.appendChild(card);
    }
  }

  function renderSens() {
    const v = theme.state.sens;
    $("#sens-readout").textContent = Math.round(v * 100) + "%";
    $("#sens-slider").value = String(Math.round(v * 100));
    document.querySelectorAll(".preset").forEach((b) => {
      b.classList.toggle("is-active", Math.abs(Number(b.dataset.value) - v) < 0.02);
    });
    const btn = $("#sens-btn");
    btn.dataset.level = String(theme.sensLevel(v));
    btn.classList.toggle("is-on", v > 0.02);
    $("#sens-lv").textContent = ["关", "轻", "中", "浓"][theme.sensLevel(v)];
  }

  /* --------------------------------------------------------------- 启动 */

  async function boot() {
    theme.init();
    audio = $("#audio");
    if (!audio) return;
    bind();
    renderSens();
    renderPlayer();

    S.loading = true;
    renderView();

    const online = await api.detect();
    if (!online) {
      S.loading = false;
      renderView();
      return;
    }

    try {
      await api.loadProviders();
      await api.loadAllLibraries();
      const first = loggedInProviders()[0];
      if (first) S.provider = first.id;
    } catch (err) {
      toast(err.message);
    }

    S.loading = false;
    renderView();
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
