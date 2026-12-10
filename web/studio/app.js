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
    note: '<path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/>',
    library: '<path d="m16 6 4 14"/><path d="M12 6v14"/><path d="M8 8v12"/><path d="M4 4v16"/>',
    layers: '<polygon points="12 2 2 7 12 12 22 7 12 2"/><polyline points="2 17 12 22 22 17"/><polyline points="2 12 12 17 22 12"/>',
    spark: '<path d="m12 3-1.912 5.813a2 2 0 0 1-1.275 1.275L3 12l5.813 1.912a2 2 0 0 1 1.275 1.275L12 21l1.912-5.813a2 2 0 0 1 1.275-1.275L21 12l-5.813-1.912a2 2 0 0 1-1.275-1.275L12 3Z"/>',
    play: '<polygon points="7 4 20 12 7 20 7 4" fill="currentColor" stroke="none"/>',
    pause: '<rect x="6" y="4" width="4" height="16" rx="1" fill="currentColor" stroke="none"/><rect x="14" y="4" width="4" height="16" rx="1" fill="currentColor" stroke="none"/>',
    prev: '<polygon points="19 20 9 12 19 4 19 20" fill="currentColor" stroke="none"/><line x1="5" y1="19" x2="5" y2="5"/>',
    next: '<polygon points="5 4 15 12 5 20 5 4" fill="currentColor" stroke="none"/><line x1="19" y1="5" x2="19" y2="19"/>',
    queue: '<path d="M21 15V6"/><path d="M18.5 18a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5Z"/><path d="M12 12H3"/><path d="M16 6H3"/><path d="M12 18H3"/>',
    logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><polyline points="16 17 21 12 16 7"/><line x1="21" y1="12" x2="9" y2="12"/>',
    login: '<path d="M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4"/><polyline points="10 17 15 12 10 7"/><line x1="15" y1="12" x2="3" y2="12"/>',
    close: '<line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/>',
    heart: '<path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z"/>',
    compass: '<circle cx="12" cy="12" r="10"/><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/>',
    shuffle: '<path d="M2 18h1.4c1.3 0 2.5-.6 3.3-1.7l6.1-8.6c.7-1.1 2-1.7 3.3-1.7H22"/><path d="m18 2 4 4-4 4"/><path d="M2 6h1.9c1.5 0 2.9.9 3.6 2.2"/><path d="M22 18h-5.9c-1.3 0-2.6-.7-3.3-1.8l-.5-.8"/><path d="m18 14 4 4-4 4"/>',
    list: '<line x1="8" y1="6" x2="21" y2="6"/><line x1="8" y1="12" x2="21" y2="12"/><line x1="8" y1="18" x2="21" y2="18"/><line x1="3" y1="6" x2="3.01" y2="6"/><line x1="3" y1="12" x2="3.01" y2="12"/><line x1="3" y1="18" x2="3.01" y2="18"/>',
    repeat: '<path d="m17 2 4 4-4 4"/><path d="M3 11v-1a4 4 0 0 1 4-4h14"/><path d="m7 22-4-4 4-4"/><path d="M21 13v1a4 4 0 0 1-4 4H3"/>',
    one: '<path d="m17 2 4 4-4 4"/><path d="M3 11v-1a4 4 0 0 1 4-4h14"/><path d="m7 22-4-4 4-4"/><path d="M21 13v1a4 4 0 0 1-4 4H3"/><path d="M11 10h1v4"/>',
    download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/>',
    chevronUp: '<polyline points="18 15 12 9 6 15"/>',
  };

  const BRAND_SVGS = {
    netease: '<path fill="currentColor" d="M13.046 9.388a3.919 3.919 0 0 0-.66.19c-.809.312-1.447.991-1.666 1.775a2.269 2.269 0 0 0-.074.81c.048.546.333 1.05.764 1.35a1.483 1.483 0 0 0 2.01-.286c.406-.531.355-1.183.24-1.636-.098-.387-.22-.816-.345-1.249a64.76 64.76 0 0 1-.269-.954zm-.82 10.07c-3.151-.837-5.467-3.69-5.467-7.085 0-4.053 3.327-7.34 7.428-7.34 3.73 0 6.828 2.766 7.37 6.368a8.31 8.31 0 0 0-1.849-.211c-1.399 0-2.695.45-3.754 1.213a6.5 6.5 0 0 0-2.42 2.793c-.352.924-.54 1.937-.54 2.983c0 .324.027.643.078.956-.282.115-.572.213-.866.295zM12 0C5.373 0 0 5.373 0 12s5.373 12 12 12 12-5.373 12-12S18.627 0 12 0Z"/>',
    tencent: '<path fill="currentColor" d="M12 0C5.373 0 0 5.373 0 12s5.373 12 12 12 12-5.373 12-12S18.627 0 12 0zm3.8 8.2v6.65a2.85 2.85 0 1 1-1.9-2.68V8.42l-4.2 1.15v5.98a2.85 2.85 0 1 1-1.9-2.68V7.65a1.1 1.1 0 0 1 .82-1.06l5.95-1.64A1.05 1.05 0 0 1 15.8 6v2.2z"/>',
    kugou: '<path fill="currentColor" d="M12 0C5.373 0 0 5.373 0 12s5.373 12 12 12 12-5.373 12-12S18.627 0 12 0zm-2.3 6.2c.66 0 1.2.54 1.2 1.2v3.72l3.84-4.2a1.2 1.2 0 0 1 1.77 1.62L13.1 12.2l3.56 4.18a1.2 1.2 0 0 1-1.83 1.56l-3.93-4.62v3.88a1.2 1.2 0 0 1-2.4 0V7.4c0-.66.54-1.2 1.2-1.2z"/>',
  };

  function brandSvg(providerId, size) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    if (size) {
      svg.setAttribute("width", size);
      svg.setAttribute("height", size);
    }
    svg.innerHTML = BRAND_SVGS[providerId] || ICONS.note;
    return svg;
  }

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
    collectionType: "playlist", // playlist | album | artist
    collectionHasMore: false,
    collectionOffset: 0,
    discoverProvider: "",
    discoverCache: {},
    query: "",
    searchKind: "song",
    searchProvider: "",
    results: { tracks: [], albums: [], artists: [], playlists: [] },
    loading: false,
    rows: [],
    filter: "all",
    dedupe: true,
    playing: null,
    playingKey: null,
    queue: [],
    mode: "list", // list | shuffle | one
    br: 320, // 128 | 320 | 999
    showLyric: false,
    lyric: { key: "", lines: [], active: -1, loading: false, error: "", lockUntil: 0 },
    volume: 0.7,
    heroCollapsed: false,
    downloadDir: (() => {
      try { return localStorage.getItem("saku.studio.downloadDir") || ""; } catch (_) { return ""; }
    })(),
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
      artistObjs: t.artistObjs || [],
      album: t.album || "",
      albumId: t.albumId || "",
      cover: t.cover || "",
      durationMs: t.durationMs || 0,
      fee: Number(t.fee || 0),
      playable: t.playable !== false,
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
    const d = el("i", "disc");
    d.style.color = p.color;
    d.title = p.short || providerId;
    if (BRAND_SVGS[providerId]) {
      d.classList.add("is-brand");
      d.appendChild(brandSvg(providerId));
    } else {
      d.style.background = p.color;
      d.style.color = "#fff";
      d.textContent = p.mono || (p.short || "?").slice(0, 2);
    }
    return d;
  }

  /* ----------------------------------------------------------------- 侧栏 */

  function renderRail() {
    const body = $("#rail-body");
    if (!body) return;
    const frag = document.createDocumentFragment();

    const agg = el("button", "nav" + (S.view === "aggregate" ? " is-active" : ""));
    agg.type = "button";
    agg.dataset.action = "go-aggregate";
    agg.title = "全部收藏";
    const aggIco = el("span", "ico");
    aggIco.appendChild(icon("library"));
    agg.appendChild(aggIco);
    agg.appendChild(el("span", "label", "全部收藏"));
    const total = api.aggregate().total;
    if (total) agg.appendChild(el("span", "nav-badge", String(total)));
    frag.appendChild(agg);

    const platforms = el("div", "rail-group");
    const discBtn = el("button", "nav" + (S.view === "discover" ? " is-active" : ""));
    discBtn.type = "button";
    discBtn.dataset.action = "go-discover";
    discBtn.title = "发现音乐";
    const discIco = el("span", "ico");
    discIco.appendChild(icon("compass"));
    discBtn.appendChild(discIco);
    discBtn.appendChild(el("span", "label", "发现"));
    platforms.appendChild(discBtn);

    for (const p of api.state.providers) {
      const nav = el("button", "nav" + (S.view === "platform" && S.provider === p.id ? " is-active" : ""));
      nav.type = "button";
      nav.dataset.action = "go-platform";
      nav.dataset.provider = p.id;
      nav.title = p.name;

      const ico = el("span", "ico");
      ico.style.color = p.color;
      ico.appendChild(brandSvg(p.id, 17));
      nav.appendChild(ico);
      nav.appendChild(el("span", "label", p.name || p.short));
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

        const makeThumbFallback = () => {
          const thumb = el("div", "art");
          thumb.appendChild(el("div", "fb"));
          return thumb;
        };
        if (pl.cover) {
          const im = el("img");
          im.alt = "";
          im.src = api.img(pl.cover, 60);
          im.addEventListener("error", () => {
            im.replaceWith(makeThumbFallback());
          }, { once: true });
          item.appendChild(im);
        } else {
          item.appendChild(makeThumbFallback());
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
      const anyVip = Object.values(api.state.accounts).some((a) => a && (a.vip || a.vipType > 0 || a.vipLabel));
      avatar.classList.toggle("is-vip", anyVip);
      if (account && account.avatarUrl) {
        avatar.innerHTML = "";
        const im = el("img");
        im.alt = account.nickname || "avatar";
        im.src = api.img(account.avatarUrl, 72);
        im.addEventListener("error", () => {
          avatar.textContent = (account.nickname || "ME").trim().charAt(0).toUpperCase();
        }, { once: true });
        avatar.appendChild(im);
      } else {
        const label = account && account.nickname ? account.nickname.trim().charAt(0) : "NE";
        avatar.textContent = label.toUpperCase();
      }
      avatar.title = account && account.nickname
        ? account.nickname + (account.vipLabel ? " · " + account.vipLabel : "")
        : "账号与会员";
    }

    const foot = $("#rail-foot");
    if (foot) {
      foot.innerHTML = "";
      const accounts = loggedInProviders();
      const acc = api.state.accounts[S.provider] || Object.values(api.state.accounts)[0];
      if (accounts.length) {
        if (acc && acc.avatarUrl) {
          const im = el("img", "rf-avatar");
          im.alt = "";
          im.src = api.img(acc.avatarUrl, 64);
          foot.appendChild(im);
        } else {
          foot.appendChild(discFor(accounts[0].id));
        }
        const rfText = el("div", "rf-text");
        rfText.appendChild(el("b", null, (acc && acc.nickname) || accounts[0].short));
        if (acc && acc.vipLabel) rfText.appendChild(el("small", null, acc.vipLabel));
        foot.appendChild(rfText);
      } else {
        foot.appendChild(el("span", "rf-empty-ico", "+"));
        const rfText = el("div", "rf-text");
        rfText.appendChild(el("b", null, "登录账号"));
        foot.appendChild(rfText);
      }
    }
  }

  /* ----------------------------------------------------------------- 顶栏 */

  function renderTopbar() {
    const title = $("#title");
    const count = $("#count");
    const n = S.loading ? "—" : S.rows.length ? String(S.rows.length) : "";

    if (S.view === "aggregate") title.textContent = "全部";
    else if (S.view === "discover") title.textContent = "发现";
    else if (S.view === "platform") title.textContent = providerOf(S.provider).short || S.provider;
    else if (S.view === "playlist") {
      const def = S.collectionType === "album" ? "专辑" : S.collectionType === "artist" ? "艺术家" : "歌单";
      title.textContent = (S.playlistMeta && S.playlistMeta.name) || def;
    } else title.textContent = S.query;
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
      btn.appendChild(el("span", null, p.name || p.short));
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
    const titleRow = el("div", "track-title-row");
    titleRow.appendChild(el("div", "track-title", row.title));
    if (row.fee === 1 || row.fee === 4 || row.playable === false) {
      titleRow.appendChild(el("span", "vip-badge" + (row.fee === 4 ? " is-paid" : ""), row.fee === 4 ? "付费" : "VIP"));
    }
    text.appendChild(titleRow);
    const sub = [row.artists.join(" / "), row.album].filter(Boolean).join(" · ");
    text.appendChild(el("div", "track-sub", sub));
    main.appendChild(text);
    node.appendChild(main);

    const stack = el("div", "pstack");
    row.sources.slice(0, 3).forEach((src) => stack.appendChild(discFor(src.provider)));
    node.appendChild(stack);

    node.appendChild(el("div", "dur", fmtTime(row.durationMs)));

    const liked = api.isLiked(row.provider, row.id);
    const heart = el("button", "mini-btn" + (liked ? " is-liked" : ""));
    heart.type = "button";
    heart.title = liked ? "取消收藏" : "收藏";
    heart.dataset.action = "like";
    heart.appendChild(icon("heart"));

    const queue = el("button", "mini-btn");
    queue.type = "button";
    queue.title = "加入队列";
    queue.dataset.action = "queue";
    queue.appendChild(icon("queue"));

    const dl = el("button", "mini-btn");
    dl.type = "button";
    dl.title = "下载";
    dl.dataset.action = "download";
    dl.appendChild(icon("download"));

    const foot = el("div", "track-foot");
    foot.appendChild(heart);
    foot.appendChild(dl);
    foot.appendChild(queue);
    node.appendChild(foot);

    node.addEventListener("click", (e) => {
      if (e.target.closest("[data-action='like']")) {
        toggleLike(row);
        return;
      }
      if (e.target.closest("[data-action='download']")) {
        downloadTrack(row);
        return;
      }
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
    // 队列跟着"当前这一屏"走：在全部里随机 = 跨平台随机，在某平台里随机 = 该平台内随机
    S.queue = rows.slice();
    const wrap = el("div", "list-wrap scroller");
    const head = el("div", "list-head");
    head.appendChild(el("span", null, "曲目"));
    head.appendChild(el("span", null, "平台"));
    head.appendChild(el("span", "r", "时长"));
    head.appendChild(el("span", null, ""));
    wrap.appendChild(head);
    const list = el("div", "list");
    rows.forEach((row, i) => list.appendChild(trackRow(row, i)));
    wrap.appendChild(list);
    return wrap;
  }

  /* 同一首歌在别的平台也有时，把它们也列为可播来源（跨平台打通） */
  function sourcesFor(row) {
    const list = (row.sources || [{ provider: row.provider, id: row.id }]).slice();
    const key = row.key || api.mergeKey(row);
    for (const p of api.state.providers) {
      const g = api.state.groups[p.id];
      if (!g) continue;
      for (const t of g.tracks) {
        if (api.mergeKey(t) !== key) continue;
        if (list.some((s) => s.provider === p.id && s.id === t.id)) continue;
        list.push({ provider: p.id, id: t.id });
      }
    }
    return list;
  }

  function skeleton(n) {
    const wrap = el("div", "list-wrap scroller");
    const widths = [
      ["42%", "26%"],
      ["55%", "32%"],
      ["36%", "22%"],
      ["48%", "28%"],
      ["52%", "24%"],
      ["38%", "30%"],
    ];
    const count = n || 6;
    for (let i = 0; i < count; i++) {
      const [w1, w2] = widths[i % widths.length];
      const row = el("div", "skel-row");
      row.appendChild(el("div", "skel-art skel-shimmer"));
      const lines = el("div", "skel-lines");
      const l1 = el("div", "skel-line is-title skel-shimmer");
      l1.style.width = w1;
      const l2 = el("div", "skel-line is-sub skel-shimmer");
      l2.style.width = w2;
      lines.appendChild(l1);
      lines.appendChild(l2);
      row.appendChild(lines);
      row.appendChild(el("div", "skel-dur skel-shimmer"));
      wrap.appendChild(row);
    }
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
      const banner = el("div", "connect-banner");
      const bText = el("div", "connect-text");
      bText.appendChild(el("b", null, "选择平台登录"));
      banner.appendChild(bText);
      const bRow = el("div", "picker-row");
      for (const p of api.state.providers) {
        if (!p.registered) continue;
        const btn = el("button", "btn btn-sm");
        btn.type = "button";
        btn.appendChild(discFor(p.id));
        btn.appendChild(el("span", null, p.name || p.short));
        btn.addEventListener("click", () => openLogin(p.id));
        bRow.appendChild(btn);
      }
      banner.appendChild(bRow);
      view.appendChild(banner);

      const disc = S.discoverCache[S.discoverProvider || "netease"] || Object.values(S.discoverCache)[0];
      if (disc && ((disc.playlists && disc.playlists.length) || (disc.toplists && disc.toplists.length))) {
        const wrap = el("div", "list-wrap scroller");
        if (disc.playlists && disc.playlists.length) {
          const sec = el("div", "section");
          sec.appendChild(el("h3", "section-title", "推荐歌单"));
          sec.appendChild(playlistStrip(disc.playlists, disc.provider || "netease"));
          wrap.appendChild(sec);
        }
        if (disc.toplists && disc.toplists.length) {
          const sec = el("div", "section");
          sec.appendChild(el("h3", "section-title", "热门排行榜"));
          sec.appendChild(playlistStrip(disc.toplists, disc.provider || "netease"));
          wrap.appendChild(sec);
        }
        view.appendChild(wrap);
      } else {
        view.appendChild(loginPicker());
      }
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

    // 全部 = 全平台的歌单 + 全平台的喜欢
    const lists = [];
    for (const p of accounts) {
      const g = api.state.groups[p.id];
      if (!g) continue;
      for (const pl of g.playlists) lists.push(Object.assign({}, pl, { provider: p.id }));
    }
    if (!rows.length && !lists.length) {
      view.appendChild(emptyBlock("没有收藏"));
      return view;
    }

    appendLibrarySplit(view, {
      shelfTitle: "全部歌单",
      lists,
      likedNode: rows.length ? listView(rows) : emptyBlock("没有收藏"),
    });
    return view;
  }

  function appendLibrarySplit(view, opts) {
    const lists = opts.lists || [];
    if (lists.length) {
      const collapsed = !!theme.state.shelfCollapsed;
      const shelf = el("div", "section shelf-pane" + (collapsed ? " is-collapsed" : ""));
      const head = el("div", "shelf-head");
      head.appendChild(el("h3", "section-title", opts.shelfTitle + "（" + lists.length + "）"));

      const toggle = document.createElement("button");
      toggle.type = "button";
      toggle.className = "shelf-toggle";
      toggle.setAttribute("aria-expanded", String(!collapsed));
      toggle.title = collapsed ? "展开歌单" : "收起歌单";
      const label = el("span", null, collapsed ? "展开" : "收起");
      const icon = document.createElementNS("http://www.w3.org/2000/svg", "svg");
      icon.setAttribute("viewBox", "0 0 24 24");
      icon.setAttribute("fill", "none");
      icon.setAttribute("stroke", "currentColor");
      icon.setAttribute("stroke-width", "2");
      icon.setAttribute("stroke-linecap", "round");
      icon.setAttribute("stroke-linejoin", "round");
      const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
      path.setAttribute("d", "M18 15l-6-6-6 6");
      icon.appendChild(path);
      toggle.appendChild(label);
      toggle.appendChild(icon);

      toggle.addEventListener("click", () => {
        const next = !shelf.classList.contains("is-collapsed");
        shelf.classList.toggle("is-collapsed", next);
        toggle.setAttribute("aria-expanded", String(!next));
        toggle.title = next ? "展开歌单" : "收起歌单";
        label.textContent = next ? "展开" : "收起";
        theme.applyShelfCollapsed(next, true);
      });

      head.appendChild(toggle);
      shelf.appendChild(head);
      shelf.appendChild(playlistStrip(lists, opts.providerId));
      view.appendChild(shelf);
    }

    const liked = el("div", "section section-grow list-pane");
    liked.appendChild(el("h3", "section-title", "我喜欢的音乐"));
    liked.appendChild(opts.likedNode);
    view.appendChild(liked);
  }

  /** 某个平台还没登录时，直接在它的页面里给这个平台的登录方式 */
  function platformLogin(p) {
    const box = el("div", "empty platform-login");
    const mark = el("div", "lg-mark");
    mark.appendChild(discFor(p.id));
    box.appendChild(mark);
    box.appendChild(el("p", null, "登录 " + (p.short || p.name)));

    const cap = p.auth || {};
    const methods = [
      ["qr", "扫码登录"],
      ["sms", "手机号登录"],
      ["password", "账号登录"],
      ["cookie", "Cookie 登录"],
    ].filter(([k]) => cap[k]);

    if (!methods.length) {
      box.appendChild(el("p", "muted", "该平台没有可用的登录方式"));
      return box;
    }

    const row = el("div", "picker-row");
    methods.forEach(([k, label], i) => {
      const btn = el("button", "btn btn-sm" + (i === 0 ? " btn-primary" : ""));
      btn.type = "button";
      btn.appendChild(el("span", null, label));
      btn.addEventListener("click", () => openLogin(p.id, k));
      row.appendChild(btn);
    });
    box.appendChild(row);
    return box;
  }

  /* --------------------------------------------------------- 歌单卡片 */


  /** 由歌单名算一个稳定的色相，用作缺封面时的字帖底色。 */
  function tileHue(name) {
    let hash = 0;
    for (let i = 0; i < name.length; i++) {
      hash = (hash * 31 + name.charCodeAt(i)) % 360;
    }
    return hash;
  }  function playlistStrip(lists, providerId) {
    const strip = el("div", "pl-strip");
    for (const pl of lists.slice(0, 12)) {
      const card = el("button", "pl-card");
      card.type = "button";
      card.title = pl.name;

      const cover = el("div", "pl-cover");
      // 有些歌单上游就是不给封面（比如 QQ 的「我喜欢」），别让它显示成一块空网格：
      // 用歌单名生成一张纯色字帖，看起来是"设计"，不是"加载失败"。
      const tile = (name) => {
        const node = el("div", "pl-tile");
        node.style.setProperty("--tile-h", String(tileHue(name || "")));
        node.appendChild(el("b", null, (name || "?").trim().slice(0, 2)));
        return node;
      };
      if (pl.cover) {
        const im = el("img");
        im.alt = "";
        im.loading = "lazy";
        im.src = api.img(pl.cover, 200);
        im.addEventListener(
          "error",
          () => {
            cover.innerHTML = "";
            cover.appendChild(tile(pl.name));
          },
          { once: true }
        );
        cover.appendChild(im);
      } else {
        cover.appendChild(tile(pl.name));
      }
      const owner = pl.provider || providerId;
      if (pl.provider) {
        const tag = el("span", "pl-owner");
        tag.appendChild(discFor(pl.provider));
        cover.appendChild(tag);
      }
      card.appendChild(cover);
      card.appendChild(el("b", null, pl.name));
      card.appendChild(el("small", null, (pl.trackCount || 0) + " 首"));
      card.addEventListener("click", () => goPlaylist(owner, pl.id));
      strip.appendChild(card);
    }
    return strip;
  }

  /* ------------------------------------------------------------ 平台视图 */

  function platformView() {
    const view = el("div", "view");
    const p = providerOf(S.provider);
    const account = api.state.accounts[p.id] || null;
    // 只要后端说这个会话在这个平台有 cookie，就算已登录——资料可能暂时取不到，
    // 但不能因此把 QQ / 酷狗重新显示成"未登录"。
    const signedIn = !!account || !!p.loggedIn;
    const cache = api.state.groups[p.id] || { tracks: [], playlists: [] };

    const bar = el("div", "toolbar");
    if (signedIn) {
      const who = el("span", "who");
      who.appendChild(el("b", null, (account && account.nickname) || "已登录"));
      if (account && account.vipLabel) who.appendChild(el("small", null, account.vipLabel));
      bar.appendChild(who);
    }
    bar.appendChild(el("div", "grow"));
    if (signedIn && p.id === "kugou") {
      const vipBtn = el("button", "btn btn-sm");
      vipBtn.type = "button";
      vipBtn.appendChild(el("span", null, "每日领 VIP"));
      vipBtn.addEventListener("click", () => doKugouVIPCheckin(vipBtn));
      bar.appendChild(vipBtn);
    }
    if (p.auth && (p.auth.qr || p.auth.cookie || p.auth.password || p.auth.sms)) {
      const btn = el("button", "btn btn-sm " + (signedIn ? "btn-ghost" : "btn-primary"));
      btn.type = "button";
      btn.appendChild(icon(signedIn ? "logout" : "login"));
      btn.appendChild(el("span", null, signedIn ? "退出" : "登录"));
      btn.addEventListener("click", () => (signedIn ? doLogout(p.id) : openLogin(p.id)));
      bar.appendChild(btn);
    }
    view.appendChild(bar);

    if (!p.registered) {
      S.rows = [];
      view.appendChild(emptyBlock("未接入"));
      return view;
    }
    if (!signedIn) {
      S.rows = [];
      view.appendChild(platformLogin(p));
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

    appendLibrarySplit(view, {
      shelfTitle: "收藏的歌单",
      lists: cache.playlists,
      providerId: p.id,
      likedNode: cache.tracks.length ? listView(cache.tracks.map(asRow)) : emptyBlock("没有收藏"),
    });
    return view;
  }

  /* ------------------------------------------------------------ 歌单 / 专辑 / 艺术家详情 */

  function collectionHero(meta, rows, kindLabel, round) {
    const hero = el("div", "collection-hero" + (S.heroCollapsed ? " is-collapsed" : ""));
    const coverSrc = (meta && meta.cover) || (rows[0] && rows[0].cover) || "";
    if (coverSrc) {
      const bg = el("img", "hero-backdrop");
      bg.alt = "";
      bg.src = api.img(coverSrc, 200);
      bg.addEventListener("error", () => bg.remove(), { once: true });
      hero.appendChild(bg);
    }
    const art = el("div", round ? "hero-art is-round" : "hero-art");
    if (coverSrc) {
      const im = el("img");
      im.alt = "";
      im.src = api.img(coverSrc, 300);
      im.addEventListener("error", () => {
        im.remove();
        art.appendChild(el("div", "fb"));
      }, { once: true });
      art.appendChild(im);
    } else {
      art.appendChild(el("div", "fb"));
    }
    hero.appendChild(art);

    const info = el("div", "hero-info");
    const badgeRow = el("div", "hero-badges");
    badgeRow.appendChild(el("span", "hero-badge", kindLabel));
    if (S.provider) badgeRow.appendChild(discFor(S.provider));
    info.appendChild(badgeRow);
    info.appendChild(el("h2", "hero-title", (meta && meta.name) || kindLabel));

    const subParts = [];
    if (meta && meta.creator) subParts.push(meta.creator);
    if (rows.length) subParts.push(rows.length + " 首");
    if (meta && meta.trackCount && meta.trackCount > rows.length) subParts.push("共 " + meta.trackCount + " 首");
    if (subParts.length) info.appendChild(el("p", "hero-sub", subParts.join(" · ")));

    if (rows.length) {
      const btns = el("div", "hero-actions");
      const playAll = el("button", "btn btn-sm btn-primary");
      playAll.type = "button";
      playAll.appendChild(icon("play"));
      playAll.appendChild(el("span", null, "播放全部"));
      playAll.addEventListener("click", () => {
        S.queue = rows.slice();
        playRow(asRow(rows[0]));
      });
      const shuf = el("button", "btn btn-sm");
      shuf.type = "button";
      shuf.appendChild(icon("shuffle"));
      shuf.appendChild(el("span", null, "随机"));
      shuf.addEventListener("click", () => {
        S.mode = "shuffle";
        renderMode();
        S.queue = rows.slice();
        const pick = rows[Math.floor(Math.random() * rows.length)];
        playRow(asRow(pick));
      });
      btns.appendChild(playAll);
      btns.appendChild(shuf);
      info.appendChild(btns);
    }
    hero.appendChild(info);

    const colBtn = el("button", "hero-collapse");
    colBtn.type = "button";
    colBtn.title = S.heroCollapsed ? "展开头部" : "收起头部";
    colBtn.setAttribute("aria-label", colBtn.title);
    colBtn.appendChild(icon("chevronUp"));
    colBtn.addEventListener("click", () => {
      S.heroCollapsed = !S.heroCollapsed;
      hero.classList.toggle("is-collapsed", S.heroCollapsed);
      colBtn.title = S.heroCollapsed ? "展开头部" : "收起头部";
    });
    hero.appendChild(colBtn);
    return hero;
  }

  function playlistView() {
    const view = el("div", "view");
    const rows = S.rows || [];
    if (S.loading) {
      view.appendChild(skeleton(6));
      return view;
    }
    const kindLabel = S.collectionType === "album" ? "专辑" : S.collectionType === "artist" ? "艺术家" : "歌单";
    view.appendChild(collectionHero(S.playlistMeta, rows, kindLabel, S.collectionType === "artist"));
    if (!rows.length) {
      view.appendChild(emptyBlock("暂无曲目"));
      return view;
    }
    const wrap = listView(rows.map(asRow));
    if (S.collectionType === "playlist" && S.collectionHasMore) {
      const more = el("div", "load-more");
      const btn = el("button", "btn btn-sm");
      btn.type = "button";
      btn.textContent = "加载更多";
      btn.addEventListener("click", loadMorePlaylist);
      more.appendChild(btn);
      wrap.appendChild(more);
    }
    view.appendChild(wrap);
    return view;
  }

  /* ------------------------------------------------------------ 发现视图 */

  function discoverView() {
    const view = el("div", "view");
    const providers = api.state.providers.filter((p) => p.registered);
    if (!S.discoverProvider && providers.length) {
      const logged = loggedInProviders()[0];
      S.discoverProvider = (logged && logged.id) || providers[0].id;
    }

    const bar = el("div", "toolbar");
    const chips = el("div", "chips");
    for (const p of providers) {
      const chip = el("button", "chip" + (S.discoverProvider === p.id ? " is-active" : ""));
      chip.type = "button";
      chip.dataset.action = "discover-provider";
      chip.dataset.provider = p.id;
      chip.appendChild(discFor(p.id));
      chip.appendChild(el("span", null, p.short || p.name));
      chips.appendChild(chip);
    }
    bar.appendChild(chips);
    view.appendChild(bar);

    if (S.loading) {
      view.appendChild(skeleton(6));
      return view;
    }

    const data = S.discoverCache[S.discoverProvider];
    if (!data) {
      view.appendChild(emptyBlock("正在获取推荐…"));
      return view;
    }

    const wrap = el("div", "list-wrap scroller");

    if (data.dailyTracks && data.dailyTracks.length) {
      const sec = el("div", "section");
      const head = el("div", "section-head");
      head.appendChild(el("h3", "section-title", "每日推荐"));
      const playAll = el("button", "btn btn-sm btn-ghost");
      playAll.type = "button";
      playAll.appendChild(icon("play"));
      playAll.appendChild(el("span", null, "播放全部"));
      playAll.addEventListener("click", () => {
        S.queue = data.dailyTracks.map(asRow);
        playRow(S.queue[0]);
      });
      head.appendChild(playAll);
      sec.appendChild(head);
      const list = el("div", "list");
      data.dailyTracks.slice(0, 15).forEach((t, i) => list.appendChild(trackRow(asRow(t), i)));
      sec.appendChild(list);
      wrap.appendChild(sec);
    }

    if (data.playlists && data.playlists.length) {
      const sec = el("div", "section");
      sec.appendChild(el("h3", "section-title", "推荐歌单"));
      sec.appendChild(playlistStrip(data.playlists, S.discoverProvider));
      wrap.appendChild(sec);
    }

    if (data.toplists && data.toplists.length) {
      const sec = el("div", "section");
      sec.appendChild(el("h3", "section-title", "排行榜"));
      sec.appendChild(playlistStrip(data.toplists, S.discoverProvider));
      wrap.appendChild(sec);
    }

    if (!data.dailyTracks.length && !data.playlists.length && !data.toplists.length) {
      wrap.appendChild(emptyBlock("暂无推荐内容（请确认对应平台服务已就绪）"));
    }

    view.appendChild(wrap);
    return view;
  }

  /* ------------------------------------------------------------ 搜索视图 */

/* 搜索结果：单曲 / 专辑 / 艺术家 / 歌单 四种形态 */
  const SEARCH_KINDS = [
    { id: "song", label: "单曲" },
    { id: "album", label: "专辑" },
    { id: "artist", label: "艺术家" },
    { id: "playlist", label: "歌单" },
  ];

  function searchKindLabel(kind) {
    const k = SEARCH_KINDS.find((x) => x.id === kind);
    return k ? k.label : kind;
  }

  function coverCard(opts) {
    const card = el("button", "card");
    card.type = "button";
    card.title = opts.title;

    const cover = el("div", opts.round ? "card-cover is-round" : "card-cover");
    if (opts.cover) {
      const im = el("img");
      im.alt = "";
      im.loading = "lazy";
      im.src = api.img(opts.cover, 240);
      im.addEventListener(
        "error",
        () => {
          cover.innerHTML = "";
          cover.appendChild(el("div", "fb"));
        },
        { once: true }
      );
      cover.appendChild(im);
    } else {
      cover.appendChild(el("div", "fb"));
    }
    card.appendChild(cover);

    const text = el("div", "card-text");
    text.appendChild(el("b", null, opts.title));
    if (opts.sub) text.appendChild(el("small", null, opts.sub));
    card.appendChild(text);

    card.addEventListener("click", opts.onClick);
    return card;
  }

  function searchGrid(kind) {
    const grid = el("div", kind === "artist" ? "card-grid is-artists" : "card-grid");
    const sp = S.searchProvider || S.provider || "netease";
    if (kind === "album") {
      for (const a of (S.results && S.results.albums) || []) {
        const sub = [(a.artists || []).map((x) => x.name).join(" / "), a.trackCount ? a.trackCount + " 首" : ""]
          .filter(Boolean)
          .join(" · ");
        grid.appendChild(
          coverCard({
            title: a.name,
            sub: sub,
            cover: a.coverUrl,
            onClick: () => (a.id ? goAlbum(sp, a.id, a) : searchAgain(a.name, "song")),
          })
        );
      }
    } else if (kind === "artist") {
      for (const a of (S.results && S.results.artists) || []) {
        grid.appendChild(
          coverCard({
            title: a.name,
            sub: a.albumSize ? a.albumSize + " 张专辑" : (a.aliases || []).join(" / "),
            cover: a.avatarUrl,
            round: true,
            onClick: () => (a.id ? goArtist(sp, a.id, a) : searchAgain(a.name, "song")),
          })
        );
      }
    } else if (kind === "playlist") {
      for (const p of (S.results && S.results.playlists) || []) {
        grid.appendChild(
          coverCard({
            title: p.name,
            sub: [p.creator, p.trackCount ? p.trackCount + " 首" : ""].filter(Boolean).join(" · "),
            cover: p.coverUrl,
            onClick: () => goPlaylist(sp, p.id),
          })
        );
      }
    }
    return grid;
  }

  function searchView() {
    const view = el("div", "view");

    const bar = el("div", "toolbar");
    const chips = el("div", "chips");
    for (const k of SEARCH_KINDS) {
      const chip = el("button", "chip" + (S.searchKind === k.id ? " is-active" : ""));
      chip.type = "button";
      chip.dataset.action = "search-kind";
      chip.dataset.kind = k.id;
      chip.appendChild(el("span", null, k.label));
      chips.appendChild(chip);
    }
    bar.appendChild(chips);

    const pChips = el("div", "chips");
    const activeP = S.searchProvider || S.provider || "netease";
    for (const p of api.state.providers.filter((x) => x.registered)) {
      const chip = el("button", "chip" + (activeP === p.id ? " is-active" : ""));
      chip.type = "button";
      chip.dataset.action = "search-provider";
      chip.dataset.provider = p.id;
      chip.appendChild(discFor(p.id));
      chip.appendChild(el("span", null, p.short || p.name));
      pChips.appendChild(chip);
    }
    bar.appendChild(pChips);
    view.appendChild(bar);

    if (S.loading) {
      view.appendChild(skeleton(6));
      return view;
    }

    if (S.searchKind === "song") {
      const rows = S.rows || [];
      if (!rows.length) {
        view.appendChild(emptyBlock("没有结果"));
        return view;
      }
      view.appendChild(listView(rows.map(asRow)));
      return view;
    }

    const grid = searchGrid(S.searchKind);
    if (!grid.children.length) {
      view.appendChild(emptyBlock("没有结果"));
      return view;
    }
    const wrap = el("div", "list-wrap scroller");
    wrap.appendChild(grid);
    view.appendChild(wrap);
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
    if (S.showLyric) view = lyricView();
    else if (S.view === "discover") view = discoverView();
    else if (S.view === "platform") view = platformView();
    else if (S.view === "playlist") view = playlistView();
    else if (S.view === "search") view = searchView();
    else view = aggregateView();
    host.appendChild(view);
    renderTopbar();
    renderRail();
  }

/* 歌词视图 + LRC 解析（插入到 app.js 的"播放器"区块之前） */
  /* --------------------------------------------------------------- 歌词 */

  /** LRC → [{ t(ms), text }]，一行多个时间戳会拆成多行，元信息标签直接丢。 */
  function parseLRC(text) {
    const out = [];
    if (!text) return out;
    const tag = /\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]/g;
    for (const raw of String(text).split(/\r?\n/)) {
      const stamps = [];
      let m;
      tag.lastIndex = 0;
      while ((m = tag.exec(raw))) {
        const min = Number(m[1]);
        const sec = Number(m[2]);
        const frac = m[3] ? Number(m[3].padEnd(3, "0").slice(0, 3)) : 0;
        stamps.push(min * 60000 + sec * 1000 + frac);
      }
      if (!stamps.length) continue;
      const body = raw.replace(tag, "").trim();
      for (const t of stamps) out.push({ t, text: body, tl: "" });
    }
    out.sort((a, b) => a.t - b.t);
    const credit = /^(作词|作曲|编曲|制作人|监制|混音|母带|录音|吉他|贝斯|鼓|键盘|和声|弦乐|出品|发行|OP|SP|词|曲)\s*[:：]/;
    return out.filter((line) => line.text && !credit.test(line.text));
  }

  /** 把翻译按时间最近原则贴到原文行上（±1.2s 内）。 */
  function attachTranslation(lines, tl) {
    if (!tl.length) return;
    for (const line of lines) {
      let best = null;
      let gap = 1200;
      for (const t of tl) {
        const d = Math.abs(t.t - line.t);
        if (d < gap) {
          gap = d;
          best = t;
        }
      }
      if (best && best.text) line.tl = best.text;
    }
  }

  async function loadLyric(row) {
    const key = row.key || api.mergeKey(row);
    S.lyric = { key, lines: [], active: -1, loading: true, error: "", lockUntil: 0 };
    if (S.showLyric) renderView();

    let lrc = "";
    let tlrc = "";
    // 合并行可能有好几个来源，取第一个真给歌词的
    for (const src of sourcesFor(row).slice(0, 2)) {
      try {
        const res = await api.lyrics(src.provider, src.id);
        if (res.lrc) {
          lrc = res.lrc;
          tlrc = res.tlyric;
          break;
        }
      } catch (_) {
        /* 换个来源再试 */
      }
    }
    if (S.lyric.key !== key) return;

    const lines = parseLRC(lrc);
    attachTranslation(lines, parseLRC(tlrc));
    S.lyric.lines = lines;
    S.lyric.loading = false;
    S.lyric.error = lines.length ? "" : "暂无歌词";
    if (S.showLyric) renderView();
    syncLyric(true);
  }

  /** 二分找当前行，只在变化时更新 DOM。 */
  function syncLyric(force) {
    const lines = S.lyric.lines;
    if (!lines.length) return;
    const t = (audio.currentTime || 0) * 1000;
    let lo = 0;
    let hi = lines.length - 1;
    let idx = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (lines[mid].t <= t) {
        idx = mid;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }
    if (idx === S.lyric.active && !force) return;
    S.lyric.active = idx;
    paintLyricActive();
  }

  function paintLyricActive() {
    const curLine = S.lyric.lines[S.lyric.active];
    const mini = $("#np-lyric");
    if (mini) {
      mini.textContent = curLine ? curLine.text : "";
      mini.classList.toggle("is-empty", !curLine);
    }
    const host = $("#lyric-body");
    if (!host) return;
    const nodes = host.querySelectorAll(".lyric-line");
    nodes.forEach((n, i) => n.classList.toggle("is-active", i === S.lyric.active));
    const act = nodes[S.lyric.active];
    if (act && Date.now() > S.lyric.lockUntil) {
      host.scrollTo({ top: act.offsetTop - host.clientHeight / 2 + act.clientHeight / 2, behavior: "auto" });
    }
  }

  function lyricView() {
    const view = el("div", "view lyric-view");

    const head = el("div", "lyric-head");
    const back = el("button", "btn btn-sm btn-ghost");
    back.type = "button";
    back.appendChild(icon("list"));
    back.appendChild(el("span", null, "返回列表"));
    back.addEventListener("click", () => {
      S.showLyric = false;
      renderView();
      renderPlayer();
    });
    head.appendChild(back);
    const meta = el("div", "lyric-meta");
    meta.appendChild(el("b", null, S.playing ? S.playing.title : "未播放"));
    meta.appendChild(el("small", null, S.playing ? S.playing.artists.join(" / ") : ""));
    head.appendChild(meta);
    const tlToggle = el("button", "btn btn-sm " + (S.showTl !== false ? "btn-primary" : "btn-ghost"));
    tlToggle.type = "button";
    tlToggle.textContent = "译";
    tlToggle.title = "显示/隐藏翻译歌词";
    tlToggle.addEventListener("click", () => {
      S.showTl = S.showTl === false;
      renderView();
      syncLyric(true);
    });
    head.appendChild(tlToggle);
    view.appendChild(head);

    const body = el("div", "lyric-body scroller");
    body.id = "lyric-body";
    body.addEventListener(
      "wheel",
      () => {
        S.lyric.lockUntil = Date.now() + 4000;
      },
      { passive: true }
    );

    if (S.lyric.loading) {
      for (let i = 0; i < 7; i++) body.appendChild(el("div", "lyric-skeleton"));
    } else if (!S.lyric.lines.length) {
      const box = el("div", "lyric-empty");
      box.appendChild(el("p", null, S.lyric.error || "暂无歌词"));
      box.appendChild(el("small", null, S.playing ? S.playing.title + " · " + S.playing.artists.join(" / ") : ""));
      body.appendChild(box);
    } else {
      S.lyric.lines.forEach((line, i) => {
        const row = el("button", "lyric-line" + (i === S.lyric.active ? " is-active" : ""));
        row.type = "button";
        row.appendChild(el("span", "lg-text", line.text || "…"));
        if (line.tl && S.showTl !== false) row.appendChild(el("span", "lg-tl", line.tl));
        row.addEventListener("click", () => {
          audio.currentTime = line.t / 1000;
          S.lyric.lockUntil = 0;
          syncLyric(true);
          if (audio.paused) audio.play().catch(() => {});
        });
        body.appendChild(row);
      });
    }
    view.appendChild(body);
    return view;
  }

  function toggleLyric() {
    if (!S.showLyric && !S.playing) {
      toast("先播一首");
      return;
    }
    S.showLyric = !S.showLyric;
    renderView();
    renderPlayer();
    if (S.showLyric) syncLyric(true);
  }

  /* ------------------------------------------------------------- 播放器 */

  const MODES = [
    { id: "list", label: "顺序播放", icon: "repeat" },
    { id: "shuffle", label: "随机播放", icon: "shuffle" },
    { id: "one", label: "单曲循环", icon: "one" },
  ];

  function renderMode() {
    const btn = $("#mode");
    if (!btn) return;
    const m = MODES.find((x) => x.id === S.mode) || MODES[0];
    btn.innerHTML = "";
    btn.appendChild(icon(m.icon));
    btn.title = m.label + " · 点击切换";
    btn.classList.toggle("is-on", S.mode !== "list");
  }

  function cycleMode() {
    const i = MODES.findIndex((m) => m.id === S.mode);
    S.mode = MODES[(i + 1) % MODES.length].id;
    try {
      localStorage.setItem("saku.studio.mode", S.mode);
    } catch (_) {
      /* 忽略 */
    }
    renderMode();
    toast(MODES.find((m) => m.id === S.mode).label);
  }

  /** 播放器左侧的唱片：转起来 + 外圈音波光环 */
  function discNode(row) {
    const wrap = el("div", "np-art");
    const waves = el("div", "np-waves");
    for (let i = 0; i < 3; i++) waves.appendChild(el("i"));

    const disc = el("div", "np-disc");
    if (row && row.cover) {
      const im = el("img");
      im.alt = "";
      im.src = api.img(row.cover, 120);
      im.addEventListener(
        "error",
        () => {
          im.remove();
        },
        { once: true }
      );
      disc.appendChild(im);
    } else {
      disc.appendChild(el("div", "np-groove"));
    }
    // 光环画在唱片之上：线条不会挡住封面，扩出去时也看得见
    wrap.appendChild(disc);
    wrap.appendChild(waves);
    return wrap;
  }

  function renderPlayer() {
    const art = $("#np-art");
    const title = $("#np-title");
    const sub = $("#np-sub");
    const playBtn = $("#play");
    if (!art) return;

    art.innerHTML = "";
    if (!S.playing) {
      applyTint("");
      art.appendChild(discNode(null));
      title.textContent = "未播放";
      sub.textContent = "";
      playBtn.innerHTML = "";
      playBtn.appendChild(icon("play"));
      updateProgress(0, 0);
      return;
    }
    art.appendChild(discNode(asRow(S.playing)));
    title.textContent = S.playing.title;
    if (S.playError) {
      sub.textContent = S.playError;
      sub.classList.add("is-error");
    } else {
      sub.textContent = S.playing.artists.join(" / ");
      sub.classList.remove("is-error");
    }
    const playing = $("#player").classList.contains("is-playing");
    playBtn.innerHTML = "";
    playBtn.appendChild(icon(playing ? "pause" : "play"));

    const lyricBtn = $("#lyric-btn");
    if (lyricBtn) {
      lyricBtn.classList.toggle("is-on", S.showLyric);
      lyricBtn.setAttribute("aria-pressed", String(S.showLyric));
    }
    const likeBtn = $("#np-like");
    if (likeBtn) {
      const liked = !!(S.playing && api.isLiked(S.playing.provider, S.playing.id));
      likeBtn.classList.toggle("is-liked", liked);
      likeBtn.setAttribute("aria-pressed", String(liked));
    }
    renderBr();
  }

  const BR_LEVELS = [
    { br: 128, label: "128k" },
    { br: 320, label: "320k" },
    { br: 999, label: "FLAC" },
  ];

  function renderBr() {
    const btn = $("#br-btn");
    if (btn) {
      const item = BR_LEVELS.find((x) => x.br === S.br) || BR_LEVELS[1];
      btn.textContent = item.label;
      btn.title = "音质：" + item.label + " · 点击选择";
    }
    document.querySelectorAll("#br-menu .br-opt").forEach((opt) => {
      opt.classList.toggle("is-active", Number(opt.dataset.br) === S.br);
    });
  }

  function setBr(br) {
    const item = BR_LEVELS.find((x) => x.br === Number(br));
    if (!item) return;
    S.br = item.br;
    try {
      localStorage.setItem("saku.studio.br", String(S.br));
    } catch (_) {
      /* 忽略 */
    }
    urlCache.clear();
    renderBr();
    const wrap = $("#br-wrap");
    if (wrap) wrap.classList.remove("is-open");
    toast("音质切换为 " + item.label);
  }

  async function toggleLike(row) {
    if (!row || !row.id) return;
    const p = row.provider;
    const prov = providerOf(p);
    if (!prov.loggedIn && !api.state.accounts[p]) {
      toast("请先登录 " + (prov.short || p));
      openLogin(p);
      return;
    }
    const currentlyLiked = api.isLiked(p, row.id);
    const nextLiked = !currentlyLiked;
    try {
      await api.likeTrack(p, row.id, nextLiked, row.title);
      const g = api.state.groups[p];
      if (g && Array.isArray(g.tracks)) {
        if (nextLiked) {
          if (!api.isLiked(p, row.id)) g.tracks.unshift(row);
        } else {
          const target = String(row.id).toLowerCase();
          g.tracks = g.tracks.filter((t) => String(t.id).toLowerCase() !== target);
        }
      }
      document.querySelectorAll(`.track[data-id="${CSS.escape(String(row.id))}"] [data-action="like"]`).forEach((btn) => {
        btn.classList.toggle("is-liked", nextLiked);
        btn.title = nextLiked ? "取消收藏" : "收藏";
      });
      renderPlayer();
      toast(nextLiked ? "已添加到我喜欢" : "已取消喜欢");
    } catch (err) {
      toast(err.message || "操作失败");
    }
  }

  function updateProgress(ms, total) {
    const bar = $("#bar");
    if (bar) {
      const ratio = total ? Math.min(1, Math.max(0, ms / total)) : 0;
      bar.style.setProperty("--p", (ratio * 100).toFixed(2) + "%");
      bar.style.setProperty("--p-scale", ratio.toFixed(4));
    }
    const cur = $("#t-cur");
    const dur = $("#t-dur");
    if (cur) cur.textContent = fmtTime(ms);
    if (dur) dur.textContent = fmtTime(total);
  }

  function markPlaying() {
    document.querySelectorAll(".track").forEach((node) => {
      node.classList.toggle("is-playing", node.dataset.key === S.playingKey);
    });
    if ($("#drawer-queue") && $("#drawer-queue").classList.contains("is-open")) renderQueue();
  }

  /* --------------------------------------------------- 播放地址缓存 / 预取 */

  const urlCache = new Map();

  async function resolveCached(provider, id) {
    const key = provider + ":" + id + ":" + S.br;
    const hit = urlCache.get(key);
    if (hit && Date.now() - hit.at < 4 * 60 * 1000) return hit;
    const res = await api.resolveAudio(provider, id, S.br);
    if (res && res.url) urlCache.set(key, { url: res.url, message: res.message || "", at: Date.now() });
    return res;
  }

  function nextRow() {
    if (!S.queue.length) return null;
    if (S.mode === "shuffle") {
      const pool =
        S.queue.length > 1 ? S.queue.filter((t) => (t.key || api.mergeKey(t)) !== S.playingKey) : S.queue;
      return pool[Math.floor(Math.random() * pool.length)];
    }
    const i = queueIndex();
    return S.queue[(i + 1 + S.queue.length) % S.queue.length];
  }

  /** 提前把下一首的地址解析好，切歌时就是瞬切（只预取第一个来源，省一次请求）。 */
  function prefetchNext() {
    const raw = nextRow();
    if (!raw) return;
    const n = asRow(raw);
    const first = sourcesFor(n)[0];
    if (!first) return;
    if (urlCache.has(first.provider + ":" + first.id + ":" + S.br)) return;
    resolveCached(first.provider, first.id).catch(() => {});
  }

  /* ------------------------------------------------------- 封面取色 */

  const tintCache = new Map();

  function hexToRgba(hex, alpha) {
    const h = hex.replace("#", "");
    const n = parseInt(h.length === 3 ? h.replace(/(.)/g, "$1$1") : h, 16);
    const r = (n >> 16) & 255;
    const g = (n >> 8) & 255;
    const b = n & 255;
    return "rgba(" + r + ", " + g + ", " + b + ", " + alpha + ")";
  }

  function applyTint(hex) {
    const root = document.documentElement;
    if (!hex) {
      root.style.removeProperty("--art");
      root.style.removeProperty("--art-glow");
      return;
    }
    root.style.setProperty("--art", hex);
    root.style.setProperty("--art-glow", hexToRgba(hex, 0.5));
  }

  /** 用封面缩略图算一个主色（跳过过暗/过亮像素），失败就返回空串。 */
  function tintFor(url) {
    if (!url) return Promise.resolve("");
    if (tintCache.has(url)) return Promise.resolve(tintCache.get(url));
    return new Promise((resolve) => {
      const img = new Image();
      img.decoding = "async";
      img.onerror = () => resolve("");
      img.onload = () => {
        try {
          const c = document.createElement("canvas");
          c.width = 8;
          c.height = 8;
          const ctx = c.getContext("2d");
          ctx.drawImage(img, 0, 0, 8, 8);
          const data = ctx.getImageData(0, 0, 8, 8).data;
          let r = 0;
          let g = 0;
          let b = 0;
          let n = 0;
          for (let i = 0; i < data.length; i += 4) {
            if (data[i + 3] < 128) continue;
            const l = data[i] * 0.299 + data[i + 1] * 0.587 + data[i + 2] * 0.114;
            if (l < 22 || l > 236) continue;
            r += data[i];
            g += data[i + 1];
            b += data[i + 2];
            n += 1;
          }
          if (!n) return resolve("");
          const avg = (v) => Math.round(v / n);
          const hex = "#" + [avg(r), avg(g), avg(b)].map((v) => v.toString(16).padStart(2, "0")).join("");
          tintCache.set(url, hex);
          resolve(hex);
        } catch (_) {
          resolve("");
        }
      };
      img.src = api.img(url, 48);
    });
  }

  let playSeq = 0;

  function restorePreviousPlayback(prevSrc, prevTime, wasPlaying) {
    if (!prevSrc) return;
    audio.src = prevSrc;
    const seekAndPlay = () => {
      try {
        if (Number.isFinite(prevTime) && prevTime > 0) audio.currentTime = prevTime;
      } catch (_) {}
      if (wasPlaying) audio.play().catch(() => {});
    };
    if (audio.readyState >= 1) {
      seekAndPlay();
    } else {
      audio.addEventListener("loadedmetadata", seekAndPlay, { once: true });
    }
  }

  async function playRow(row) {
    const seq = ++playSeq;
    const prevPlaying = S.playing;
    const prevKey = S.playingKey;
    const prevSrc = audio.currentSrc || audio.getAttribute("src") || "";
    const prevTime = audio.currentTime || 0;
    const wasPlaying = !!prevSrc && !audio.paused;
    const hasCurrent = !!prevPlaying && !!prevSrc;

    const player = $("#player");
    if (!hasCurrent) {
      S.playing = row;
      S.playingKey = row.key;
      S.playError = "";
      if (!S.queue.length) S.queue = S.rows.slice();
      markPlaying();
      player.classList.add("is-playing");
      renderPlayer();
    }

    try {
      const sources = sourcesFor(row);
      let url = "";
      let lastMessage = "";
      let lastErr = null;
      for (const src of sources) {
        try {
          const res = await resolveCached(src.provider, src.id);
          if (res && res.url) {
            url = res.url;
            break;
          }
          if (res && res.message) lastMessage = res.message;
        } catch (err) {
          lastErr = err;
        }
      }
      if (seq !== playSeq) return;
      if (!url) {
        const names = sources.map((s) => providerOf(s.provider).short).join(" / ");
        const loggedIn = sources.some((s) => !!(api.state.accounts || {})[s.provider] || providerOf(s.provider).loggedIn);
        let reason = "";
        if (lastErr && !lastMessage) {
          reason = "接口异常：" + (lastErr.message || lastErr.code || "请求失败");
        } else if (lastMessage && /试听|会员|VIP|版权/.test(lastMessage)) {
          reason = "无播放权限（需 VIP 或版权受限）：" + lastMessage;
        } else if (!loggedIn || (lastMessage && /登录/.test(lastMessage))) {
          reason = "需要登录 " + names + " 后才能播放";
        } else if (lastMessage) {
          reason = lastMessage;
        } else if (row.fee === 1 || row.fee === 4 || row.playable === false) {
          reason = "需要 " + names + " VIP 会员或付费后才能播放";
        } else {
          reason = "接口未返回播放地址（" + names + "）";
        }
        if (!hasCurrent) {
          player.classList.remove("is-playing");
          S.playError = reason;
          renderPlayer();
        }
        toast(reason);
        return;
      }

      const nextSrc = "/api/v1/audio?url=" + encodeURIComponent(url);
      audio.src = nextSrc;
      audio.volume = S.volume;
      await audio.play();
      if (seq !== playSeq) return;

      S.playing = row;
      S.playingKey = row.key;
      S.playError = "";
      if (!S.queue.length) S.queue = S.rows.slice();
      markPlaying();
      player.classList.add("is-playing");
      renderPlayer();
      loadLyric(row);
      prefetchNext();
      tintFor(row.cover).then(applyTint);
    } catch (err) {
      if (seq !== playSeq) return;
      const reason = err.code === "network" ? "接口异常：网关不可达" : "播放失败：" + (err.message || "音频流加载异常");
      if (hasCurrent) {
        S.playing = prevPlaying;
        S.playingKey = prevKey;
        markPlaying();
        player.classList.toggle("is-playing", wasPlaying);
        renderPlayer();
        restorePreviousPlayback(prevSrc, prevTime, wasPlaying);
        toast("无法播放「" + (row.name || "该歌曲") + "」，已保持当前播放");
      } else {
        player.classList.remove("is-playing");
        S.playError = reason;
        renderPlayer();
        toast(reason);
      }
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

  function queueIndex() {
    return S.queue.findIndex((t) => (t.key || api.mergeKey(t)) === S.playingKey);
  }

  function step(delta) {
    if (!S.queue.length) return;
    // 单曲循环只管"播完自动续"，手动上一首 / 下一首照样按队列走
    let pick;
    if (S.mode === "shuffle") {
      // 从整屏队列里随机挑一首，尽量不重复当前这首
      const pool = S.queue.length > 1 ? S.queue.filter((t) => (t.key || api.mergeKey(t)) !== S.playingKey) : S.queue;
      pick = pool[Math.floor(Math.random() * pool.length)];
    } else {
      const index = queueIndex();
      pick = S.queue[(index + delta + S.queue.length) % S.queue.length];
    }
    if (pick) playRow(asRow(pick));
  }

  /* --------------------------------------------------------------- 导航 */

  async function go(target) {
    Object.assign(S, target);
    // 任何导航都先离开歌词视图，否则搜索/平台页会被歌词挡住
    S.showLyric = false;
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

  async function goDiscover(providerId) {
    if (providerId) S.discoverProvider = providerId;
    const p = S.discoverProvider || (loggedInProviders()[0] && loggedInProviders()[0].id) || "netease";
    S.discoverProvider = p;
    if (!S.discoverCache[p]) {
      S.loading = true;
      go({ view: "discover" });
      try {
        S.discoverCache[p] = await api.loadDiscover(p);
      } catch (err) {
        toast(err.message || "获取推荐失败");
      } finally {
        S.loading = false;
        if (S.view === "discover") renderView();
      }
      return;
    }
    go({ view: "discover" });
  }

  async function goPlaylist(providerId, playlistId) {
    S.provider = providerId;
    S.playlistId = playlistId;
    S.playlistMeta = null;
    S.collectionType = "playlist";
    S.collectionHasMore = false;
    S.collectionOffset = 0;
    S.loading = true;
    go({ view: "playlist" });
    try {
      const res = await api.loadPlaylist(providerId, playlistId, 0, 200);
      if (S.view !== "playlist" || S.playlistId !== playlistId) return;
      S.playlistMeta = res.meta;
      S.collectionHasMore = res.hasMore;
      S.collectionOffset = res.tracks.length;
      S.rows = res.tracks.map(asRow);
    } catch (err) {
      S.rows = [];
      toast(err.message);
    } finally {
      S.loading = false;
      renderView();
    }
  }

  async function loadMorePlaylist() {
    if (S.view !== "playlist" || !S.playlistId || !S.collectionHasMore) return;
    try {
      const res = await api.loadPlaylist(S.provider, S.playlistId, S.collectionOffset, 200);
      if (S.view !== "playlist") return;
      S.collectionHasMore = res.hasMore;
      S.collectionOffset += res.tracks.length;
      S.rows = S.rows.concat(res.tracks.map(asRow));
      renderView();
    } catch (err) {
      toast(err.message);
    }
  }

  async function goAlbum(providerId, albumId, meta) {
    S.provider = providerId;
    S.playlistId = albumId;
    S.collectionType = "album";
    S.collectionHasMore = false;
    S.playlistMeta = {
      id: albumId,
      name: (meta && meta.name) || "专辑",
      cover: (meta && meta.coverUrl) || "",
      creator: meta && meta.artists ? meta.artists.map((a) => a.name).join(" / ") : "",
    };
    S.loading = true;
    go({ view: "playlist" });
    try {
      const res = await api.loadAlbum(providerId, albumId);
      if (S.view !== "playlist" || S.playlistId !== albumId) return;
      S.rows = res.tracks.map(asRow);
    } catch (err) {
      S.rows = [];
      toast(err.message);
    } finally {
      S.loading = false;
      renderView();
    }
  }

  async function goArtist(providerId, artistId, meta) {
    S.provider = providerId;
    S.playlistId = artistId;
    S.collectionType = "artist";
    S.collectionHasMore = false;
    S.playlistMeta = {
      id: artistId,
      name: (meta && meta.name) || "艺术家",
      cover: (meta && meta.avatarUrl) || "",
      creator: meta && meta.albumSize ? meta.albumSize + " 张专辑" : "",
    };
    S.loading = true;
    go({ view: "playlist" });
    try {
      const res = await api.loadArtist(providerId, artistId);
      if (S.view !== "playlist" || S.playlistId !== artistId) return;
      S.rows = res.tracks.map(asRow);
    } catch (err) {
      S.rows = [];
      toast(err.message);
    } finally {
      S.loading = false;
      renderView();
    }
  }

  function runSearch(query, kind, providerOverride) {
    S.query = query;
    S.searchKind = kind || S.searchKind || "song";
    if (providerOverride !== undefined) S.searchProvider = providerOverride;
    else if (!S.searchProvider) S.searchProvider = api.provider(S.provider) && api.provider(S.provider).registered ? S.provider : "";
    S.loading = true;
    go({ view: "search" });
    const want = S.searchKind;
    api
      .search(query, S.searchProvider, want)
      .then((res) => {
        if (S.view !== "search" || S.query !== query || S.searchKind !== want) return;
        S.results = res;
        S.rows = (res.tracks || []).map(asRow);
      })
      .catch((err) => {
        if (S.view !== "search" || S.query !== query) return;
        S.results = { tracks: [], albums: [], artists: [], playlists: [] };
        S.rows = [];
        if (err.code === "not_supported" && want !== "song") {
          // 这个平台只支持单曲，自动退回单曲页签
          S.searchKind = "song";
          renderView();
          toast("该平台只支持搜单曲");
          return;
        }
        toast(err.message);
      })
      .finally(() => {
        if (S.view !== "search" || S.query !== query) return;
        S.loading = false;
        renderView();
      });
  }

  function searchAgain(query, kind) {
    const input = $("#search");
    if (input) input.value = query;
    runSearch(query, kind);
  }

  /* --------------------------------------------------------------- 登录 */

  function openLogin(providerId, method) {
    auth.open(providerId, {
      method: method,
      onDone: async (id, account) => {
        await refreshProvider(id, account);
        toast("已登录 " + (providerOf(id).name || id));
        if (id === "kugou") {
          maybeAutoClaimKugouVIP(true);
        }
      },
    });
  }

  async function refreshProvider(id, account) {
    // 先把后端给的 profile 记下来：QQ / 酷狗有时取不到完整资料，
    // 但"已经登录"这件事已经成立，不能让界面继续显示登录卡。
    if (account && (account.nickname || account.userId || account.provider)) {
      api.state.accounts[id] = account;
    }
    const p0 = api.provider(id);
    if (p0) p0.loggedIn = true;

    try {
      await api.loadProviders();
      const p = api.provider(id);
      if (p && p.loggedIn) {
        S.provider = id;
        await api.loadLibrary(id).catch(() => null);
      }
    } catch (_) {
      /* 刷新失败就下次再说 */
    }
    // 登录完直接停在该平台页，肉眼能看到状态变化（昵称 / 退出 / 个人库）
    S.view = "platform";
    S.provider = id;
    S.showLyric = false;
    renderView();
    renderRail();
    renderTopbar();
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

  /* --------------------------------------------------------------- 队列 */

  function renderQueue() {
    const host = $("#queue-list");
    if (!host) return;
    const count = $("#q-count");
    if (count) count.textContent = S.queue.length ? S.queue.length + " 首" : "";

    host.innerHTML = "";
    if (!S.queue.length) {
      const box = el("div", "q-empty");
      box.appendChild(el("p", null, "队列是空的"));
      host.appendChild(box);
      return;
    }

    S.queue.forEach((track, i) => {
      const row = el("div", "q-item" + ((track.key || api.mergeKey(track)) === S.playingKey ? " is-playing" : ""));
      row.appendChild(el("span", "q-idx", String(i + 1)));

      const meta = el("div", "q-meta");
      meta.appendChild(el("b", null, track.title));
      meta.appendChild(el("small", null, (track.artists || []).join(" / ")));
      row.appendChild(meta);

      row.appendChild(discFor(track.provider || (track.sources && track.sources[0] && track.sources[0].provider) || ""));

      const del = el("button", "mini-btn q-del");
      del.type = "button";
      del.title = "移出队列";
      del.appendChild(icon("close"));
      del.addEventListener("click", (e) => {
        e.stopPropagation();
        S.queue.splice(i, 1);
        renderQueue();
        toast("已移出队列");
      });
      row.appendChild(del);

      row.addEventListener("click", () => playRow(asRow(track)));
      host.appendChild(row);
    });
  }

  function openQueue() {
    renderQueue();
    openDrawer("#drawer-queue");
  }

  /* --------------------------------------------------------------- 事件 */

  function closeLayers() {
    const app = $("#app");
    if (app && app.getAttribute("data-rail") === "mobile-open") app.setAttribute("data-rail", "collapsed");
    ["#layer-login", "#layer-account", "#layer-settings", "#drawer-skin", "#drawer-queue"].forEach((sel) => {
      const node = $(sel);
      if (node) node.classList.remove("is-open");
    });
    const brWrap = $("#br-wrap");
    if (brWrap) brWrap.classList.remove("is-open");
    $("#scrim").classList.remove("is-open");
    auth.close();
  }

  function todayKey() {
    const d = new Date();
    return d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0");
  }

  async function maybeAutoClaimKugouVIP(force) {
    const kg = providerOf("kugou");
    if (!kg || !kg.loggedIn) return;
    const today = todayKey();
    try {
      if (!force && localStorage.getItem("saku.kugou.vipClaimDate") === today) return;
    } catch (_) {}
    try {
      const res = await api.checkinKugouVIP();
      try { localStorage.setItem("saku.kugou.vipClaimDate", today); } catch (_) {}
      if (res && res.ok) {
        toast(res.message || "酷狗每日 VIP 已自动领取");
      } else if (force && res && res.message) {
        toast(res.message);
      }
      await api.loadProviders().catch(() => null);
      renderRail();
    } catch (_) {
      /* 自动领取失败时不打扰，仍可在账号弹窗手动重试 */
    }
  }

  async function doKugouVIPCheckin(btn) {
    if (btn) btn.disabled = true;
    try {
      const res = await api.checkinKugouVIP();
      try { localStorage.setItem("saku.kugou.vipClaimDate", todayKey()); } catch (_) {}
      toast(res.message || (res.ok ? "酷狗 VIP 领取成功" : "今日已领取或暂不可用"));
      await api.loadProviders().catch(() => null);
      renderRail();
    } catch (err) {
      toast(err.message || "酷狗 VIP 签到失败");
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  function openAccountModal() {
    const host = $("#account-list");
    if (!host) return;
    host.innerHTML = "";
    for (const p of api.state.providers) {
      const signedIn = !!p.loggedIn;
      const acc = signedIn ? api.state.accounts[p.id] : null;
      const card = el("div", "acc-card");

      const left = el("div", "acc-left");
      if (acc && acc.avatarUrl) {
        const im = el("img", "acc-avatar");
        im.alt = "";
        im.src = api.img(acc.avatarUrl, 96);
        left.appendChild(im);
      } else {
        left.appendChild(discFor(p.id));
      }
      const meta = el("div", "acc-meta");
      const nameRow = el("div", "acc-name");
      nameRow.appendChild(el("b", null, (acc && acc.nickname) || (signedIn ? p.name + "（已登录）" : p.name)));
      if (acc && (acc.vipLabel || acc.vip || acc.vipType > 0)) {
        nameRow.appendChild(el("span", "vip-tag", acc.vipLabel || "VIP"));
      }
      meta.appendChild(nameRow);
      meta.appendChild(el("small", null, signedIn ? p.short + " · 已登录" : "未登录"));
      left.appendChild(meta);
      card.appendChild(left);

      const ops = el("div", "acc-ops");
      if (signedIn && p.id === "kugou") {
        const vipBtn = el("button", "btn btn-sm");
        vipBtn.type = "button";
        vipBtn.textContent = "领每日 VIP";
        vipBtn.addEventListener("click", () => doKugouVIPCheckin(vipBtn));
        ops.appendChild(vipBtn);
      }
      const btn = el("button", "btn btn-sm " + (signedIn ? "btn-ghost" : "btn-primary"));
      btn.type = "button";
      btn.textContent = signedIn ? "退出" : "登录";
      btn.addEventListener("click", () => {
        closeLayers();
        if (signedIn) doLogout(p.id);
        else openLogin(p.id);
      });
      ops.appendChild(btn);
      card.appendChild(ops);
      host.appendChild(card);
    }
    openDrawer("#layer-account");
  }

  async function downloadTrack(row) {
    if (!row || !row.provider || !row.id) {
      toast("当前没有可下载的曲目");
      return;
    }
    const artist = Array.isArray(row.artists) ? row.artists.join(", ") : (row.artist || "");
    const dir = (S.downloadDir || "").trim();
    if (dir) {
      toast("正在保存：" + (row.title || "曲目"));
      try {
        const res = await fetch("/api/v1/download", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            provider: row.provider,
            id: String(row.id),
            br: S.br || 320,
            title: row.title || "",
            artist,
            dir,
          }),
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          toast((data && (data.message || data.error)) || "下载失败");
          return;
        }
        toast("已保存至 " + (data.filename || dir));
      } catch (err) {
        toast("下载失败：" + (err && err.message ? err.message : "网络错误"));
      }
      return;
    }
    const qs = new URLSearchParams({
      provider: row.provider,
      id: String(row.id),
      br: String(S.br || 320),
      title: row.title || "",
      artist,
    });
    const a = document.createElement("a");
    a.href = "/api/v1/download?" + qs.toString();
    a.download = "";
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast("开始下载：" + (row.title || "曲目"));
  }

  function openSettingsModal() {
    const host = $("#settings-body");
    if (!host) return;
    host.innerHTML = "";

    const addRow = (title, desc, ctrl) => {
      const row = el("div", "set-row");
      const info = el("div", "set-info");
      info.appendChild(el("b", null, title));
      if (desc) info.appendChild(el("small", null, desc));
      row.appendChild(info);
      row.appendChild(ctrl);
      host.appendChild(row);
    };

    const dlBox = el("div", "set-dl-box");
    dlBox.style.cssText = "display:flex;gap:6px;align-items:center;min-width:220px;";
    const dlInput = el("input", "input");
    dlInput.type = "text";
    dlInput.placeholder = "留空则使用浏览器默认下载";
    dlInput.value = S.downloadDir || "";
    dlInput.style.cssText = "height:30px;padding:0 10px;font-size:12px;border-radius:8px;border:1px solid var(--line-soft);background:var(--panel);color:var(--ink);width:170px;";
    const dlSave = el("button", "btn btn-sm btn-primary");
    dlSave.type = "button";
    dlSave.textContent = "保存";
    dlSave.addEventListener("click", () => {
      S.downloadDir = dlInput.value.trim();
      try {
        if (S.downloadDir) localStorage.setItem("saku.studio.downloadDir", S.downloadDir);
        else localStorage.removeItem("saku.studio.downloadDir");
      } catch (_) {}
      toast(S.downloadDir ? "下载目录已保存" : "已恢复浏览器默认下载");
    });
    dlBox.appendChild(dlInput);
    dlBox.appendChild(dlSave);
    addRow("下载目录", "填写本地绝对路径（如 E:\\Music）直接写入硬盘", dlBox);

    const brGrp = el("div", "chips");
    BR_LEVELS.forEach((b) => {
      const c = el("button", "chip" + (S.br === b.br ? " is-active" : ""));
      c.type = "button";
      c.textContent = b.label;
      c.addEventListener("click", () => {
        setBr(b.br);
        openSettingsModal();
      });
      brGrp.appendChild(c);
    });
    addRow("默认音质", "切换后自动清空地址缓存", brGrp);

    const thGrp = el("div", "chips");
    [["light", "浅色"], ["dark", "深色"]].forEach(([mode, label]) => {
      const c = el("button", "chip" + (theme.state.theme === mode ? " is-active" : ""));
      c.type = "button";
      c.textContent = label;
      c.addEventListener("click", (e) => {
        theme.setTheme(mode, e.currentTarget).then(() => {
          renderTheme();
          openSettingsModal();
        });
      });
      thGrp.appendChild(c);
    });
    addRow("外观主题", "支持深浅色平滑切换", thGrp);

    const tlBtn = el("button", "btn btn-sm " + (S.showTl !== false ? "btn-primary" : "btn-ghost"));
    tlBtn.type = "button";
    tlBtn.textContent = S.showTl !== false ? "已开启" : "已关闭";
    tlBtn.addEventListener("click", () => {
      S.showTl = S.showTl === false;
      openSettingsModal();
      if (S.showLyric) renderView();
    });
    addRow("歌词翻译", "在支持翻译的曲目下方显示译文", tlBtn);

    const dedupeBtn = el("button", "btn btn-sm " + (S.dedupe ? "btn-primary" : "btn-ghost"));
    dedupeBtn.type = "button";
    dedupeBtn.textContent = S.dedupe ? "已开启" : "已关闭";
    dedupeBtn.addEventListener("click", () => {
      S.dedupe = !S.dedupe;
      openSettingsModal();
      if (S.view === "aggregate") renderView();
    });
    addRow("跨平台去重", "全部收藏页自动合并同名曲目", dedupeBtn);

    const clrBtn = el("button", "btn btn-sm btn-ghost");
    clrBtn.type = "button";
    clrBtn.textContent = "清除并刷新";
    clrBtn.addEventListener("click", () => {
      api.clearCache();
      urlCache.clear();
      S.discoverCache = {};
      closeLayers();
      toast("缓存已清空");
      boot();
    });
    addRow("本地缓存", "清空预加载的个人库与播放链接缓存", clrBtn);

    openDrawer("#layer-settings");
  }

  function openDrawer(sel) {
    closeLayers();
    $(sel).classList.add("is-open");
    $("#scrim").classList.add("is-open");
  }

  function bindWidthResizer(handle, opts) {
    if (!handle) return;
    let dragging = false;
    let startX = 0;
    let startWidth = 0;
    let pointerId = null;

    const finish = () => {
      if (!dragging) return;
      dragging = false;
      handle.classList.remove("is-active");
      document.body.classList.remove("is-resizing");
      if (opts.container) opts.container.classList.remove("is-resizing");
      if (pointerId != null) {
        try { handle.releasePointerCapture(pointerId); } catch (_) {}
      }
      pointerId = null;
      if (opts.onEnd) opts.onEnd(opts.getWidth());
    };

    handle.addEventListener("pointerdown", (e) => {
      if (e.button !== 0 && e.pointerType === "mouse") return;
      if (opts.canStart && !opts.canStart()) return;
      e.preventDefault();
      dragging = true;
      startX = e.clientX;
      startWidth = opts.getWidth();
      pointerId = e.pointerId;
      handle.classList.add("is-active");
      document.body.classList.add("is-resizing");
      if (opts.container) opts.container.classList.add("is-resizing");
      try { handle.setPointerCapture(pointerId); } catch (_) {}
    });

    handle.addEventListener("pointermove", (e) => {
      if (!dragging) return;
      const dx = (e.clientX - startX) * (opts.direction || 1);
      const maxW = opts.maxWidth();
      const next = Math.min(maxW, Math.max(opts.minWidth, startWidth + dx));
      opts.setWidth(next);
    });

    handle.addEventListener("pointerup", finish);
    handle.addEventListener("pointercancel", finish);
    handle.addEventListener("dblclick", (e) => {
      e.preventDefault();
      opts.resetWidth();
    });
  }

  function initResizers() {
    const app = $("#app");
    const rail = $("#rail");
    bindWidthResizer($("#rail-resizer"), {
      container: app,
      minWidth: 180,
      maxWidth: () => Math.max(220, Math.min(480, window.innerWidth - 360)),
      canStart: () => window.innerWidth > 960 && app && app.getAttribute("data-rail") !== "collapsed",
      getWidth: () => (rail ? rail.getBoundingClientRect().width : theme.state.railWidth),
      setWidth: (w) => theme.applyRailWidth(w, false),
      onEnd: (w) => theme.applyRailWidth(w, true),
      resetWidth: () => theme.applyRailWidth(248, true),
    });

    document.querySelectorAll(".drawer .drawer-resizer").forEach((handle) => {
      const drawer = handle.closest(".drawer");
      bindWidthResizer(handle, {
        container: drawer,
        direction: -1,
        minWidth: 260,
        maxWidth: () => Math.max(300, Math.min(680, window.innerWidth - 28)),
        canStart: () => window.innerWidth > 960,
        getWidth: () => (drawer ? drawer.getBoundingClientRect().width : theme.state.drawerWidth),
        setWidth: (w) => theme.applyDrawerWidth(w, false),
        onEnd: (w) => theme.applyDrawerWidth(w, true),
        resetWidth: () => theme.applyDrawerWidth(300, true),
      });
    });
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
        if (window.innerWidth <= 860) {
          const open = app.getAttribute("data-rail") !== "mobile-open";
          app.setAttribute("data-rail", open ? "mobile-open" : "collapsed");
          $("#scrim").classList.toggle("is-open", open);
        } else {
          theme.applyRail("expanded");
        }
      });
    }
    initResizers();

    $("#avatar").addEventListener("click", openAccountModal);
    const railFoot = $("#rail-foot");
    if (railFoot) railFoot.addEventListener("click", openAccountModal);
    const settingsBtn = $("#settings-btn");
    if (settingsBtn) settingsBtn.addEventListener("click", openSettingsModal);
    const npArt = $("#np-art");
    if (npArt) npArt.addEventListener("click", () => toggleLyric());
    const npDl = $("#np-download");
    if (npDl) npDl.addEventListener("click", () => downloadTrack(S.playing));

    $("#theme-btn").addEventListener("click", (e) => {
      theme.toggleTheme(e.currentTarget).then(() => renderTheme());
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
      else if (node.dataset.action === "go-discover") goDiscover();
      else if (node.dataset.action === "go-platform") goPlatform(node.dataset.provider);
      else if (node.dataset.action === "go-playlist") goPlaylist(node.dataset.provider, node.dataset.playlist);
    });

    $("#stage").addEventListener("click", (e) => {
      const node = e.target.closest("[data-action]");
      if (!node) return;
      if (node.dataset.action === "filter") {
        S.filter = node.dataset.filter;
        renderView();
      } else if (node.dataset.action === "discover-provider") {
        if (node.dataset.provider !== S.discoverProvider) goDiscover(node.dataset.provider);
      } else if (node.dataset.action === "search-kind") {
        if (node.dataset.kind === S.searchKind) return;
        S.searchKind = node.dataset.kind;
        runSearch(S.query, S.searchKind, S.searchProvider);
      } else if (node.dataset.action === "search-provider") {
        if (node.dataset.provider === S.searchProvider) return;
        runSearch(S.query, S.searchKind, node.dataset.provider);
      } else if (node.dataset.action === "dedupe") {
        S.dedupe = !S.dedupe;
        renderView();
      }
    });

    $("#play").addEventListener("click", togglePlay);
    $("#next").addEventListener("click", () => step(1));
    $("#prev").addEventListener("click", () => step(-1));
    $("#mode").addEventListener("click", cycleMode);
    $("#lyric-btn").addEventListener("click", toggleLyric);
    $("#queue-btn").addEventListener("click", openQueue);
    const likeBtn = $("#np-like");
    if (likeBtn) likeBtn.addEventListener("click", () => S.playing && toggleLike(S.playing));
    const miniLyric = $("#np-lyric");
    if (miniLyric) miniLyric.addEventListener("click", () => S.playing && toggleLyric());
    const brBtn = $("#br-btn");
    const brWrap = $("#br-wrap");
    if (brBtn && brWrap) {
      brBtn.addEventListener("click", (e) => {
        e.stopPropagation();
        brWrap.classList.toggle("is-open");
      });
      document.querySelectorAll("#br-menu .br-opt").forEach((opt) => {
        opt.addEventListener("click", () => setBr(opt.dataset.br));
      });
      document.addEventListener("click", (e) => {
        if (!brWrap.contains(e.target)) brWrap.classList.remove("is-open");
      });
    }
    $("#q-clear").addEventListener("click", () => {
      S.queue = [];
      renderQueue();
      toast("队列已清空");
    });

    audio.addEventListener("timeupdate", () => {
      updateProgress(audio.currentTime * 1000, (audio.duration || 0) * 1000);
      if (S.lyric.lines.length) syncLyric(false);
    });
    audio.addEventListener("play", () => {
      $("#player").classList.add("is-playing");
      renderPlayer();
    });
    audio.addEventListener("pause", () => {
      $("#player").classList.remove("is-playing");
      renderPlayer();
    });
    audio.addEventListener("ended", () => {
      if (S.mode === "one" && S.playing) {
        playRow(S.playing);
        return;
      }
      step(1);
    });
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
      } else if (e.key === "l" || e.key === "L") {
        toggleLyric();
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
      if (s.thumb) thumb.style.background = s.thumb;
      card.appendChild(thumb);
      const text = el("div", "skin-text");
      text.appendChild(el("b", null, s.name));
      if (s.blurb) text.appendChild(el("small", null, s.blurb));
      card.appendChild(text);
      card.appendChild(el("span", "badge", s.available ? (s.id === theme.state.skin ? "使用中" : "可用") : "待接入"));
      card.addEventListener("click", () => {
        theme.changeSkin(s.id, card).then((changed) => {
          renderSkins();
          renderTheme();
          if (changed) setTimeout(closeLayers, 220);
        });
      });
      grid.appendChild(card);
    }
  }

  function renderTheme() {
    const dark = theme.state.theme === "dark";
    const btn = $("#theme-btn");
    if (btn) {
      btn.setAttribute("aria-checked", dark ? "true" : "false");
      btn.title = dark ? "切换浅色模式" : "切换深色模式";
    }
    const icon = $("#theme-icon");
    if (icon) {
      icon.innerHTML = dark
        ? '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><path d="M12 4v2M12 18v2M4 12h2M18 12h2M6.3 6.3l1.4 1.4M16.3 16.3l1.4 1.4M6.3 17.7l1.4-1.4M16.3 7.7l1.4-1.4"/><circle cx="12" cy="12" r="4"/></svg>'
        : '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><path d="M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5z"/></svg>';
    }

    const swatch = $("#skin-swatch");
    const s = theme.skin(theme.state.skin);
    if (swatch && s.thumb) swatch.style.background = s.thumb;
    const skinLabel = $("#skin-label");
    if (skinLabel) skinLabel.textContent = s.name;
  }
  /* --------------------------------------------------------------- 启动 */

  async function boot() {
    theme.init();
    audio = $("#audio");
    if (!audio) return;
    try {
      S.mode = localStorage.getItem("saku.studio.mode") || "list";
      S.br = Number(localStorage.getItem("saku.studio.br")) || 320;
    } catch (_) {
      S.mode = "list";
      S.br = 320;
    }
    bind();
    renderTheme();
    renderMode();
    renderPlayer();

    const hasCache = api.hydrateCache();
    if (hasCache) {
      const firstCached = loggedInProviders()[0];
      if (firstCached) S.provider = firstCached.id;
      S.loading = false;
      renderView();
    } else {
      S.loading = true;
      renderView();
    }

    const [online] = await Promise.all([
      api.detect(),
      api.loadProviders().catch(() => null),
    ]);
    if (!online) {
      S.loading = false;
      renderView();
      return;
    }

    try {
      const first = loggedInProviders()[0];
      if (first && !S.provider) S.provider = first.id;
      const discTarget = (first && first.id) || "netease";
      S.discoverProvider = discTarget;
      await Promise.all([
        api.loadAllLibraries(),
        api.loadDiscover(discTarget).then((d) => { S.discoverCache[discTarget] = d; }).catch(() => null),
      ]);
      api.saveCache();
    } catch (err) {
      toast(err.message);
    }

    S.loading = false;
    renderView();
    maybeAutoClaimKugouVIP(false);
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
