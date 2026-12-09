'use strict';
// rdl web UI: plain DOM, no framework, no build step. Everything shown from
// the server goes in with textContent (file names and links are untrusted).
(function () {
  const $ = (s, el) => (el || document).querySelector(s);

  // h('div', {class: 'x', onclick: fn, title: 't'}, child, 'text', ...)
  function h(tag, attrs, ...kids) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === undefined || v === null || v === false) continue;
      if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
      else if (k === 'class') el.className = v;
      else if (k === 'text') el.textContent = v;
      else el.setAttribute(k, v === true ? '' : String(v));
    }
    for (const c of kids.flat()) {
      if (c === undefined || c === null || c === false) continue;
      el.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
    return el;
  }
  function folderIcon() {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', '0 0 20 20');
    svg.setAttribute('class', 'folder-icon');
    svg.setAttribute('aria-hidden', 'true');
    const path = document.createElementNS(ns, 'path');
    path.setAttribute('d', 'M2.5 5.5a1.5 1.5 0 0 1 1.5-1.5h3.6l1.8 2h6.6a1.5 1.5 0 0 1 1.5 1.5v7a1.5 1.5 0 0 1-1.5 1.5H4a1.5 1.5 0 0 1-1.5-1.5z');
    svg.append(path);
    return svg;
  }
  // replaceChildren turns null into the text "null": drop empty slots first.
  const fill = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));
  // A one-line text that ends with "…" when too long, full text on hover.
  const ell = (text, cls, tag) => h(tag || 'span', { class: 'ellipsis ' + (cls || ''), title: text }, text);

  // ---- formatting ----
  function bytes(n) {
    if (n === undefined || n === null || n < 0) return 'unknown size';
    const u = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
    return (i === 0 ? n : n.toFixed(n < 10 ? 1 : 0)) + ' ' + u[i];
  }
  function duration(s) {
    s = Math.max(0, Math.round(s));
    if (s < 60) return s + ' s';
    if (s < 3600) return Math.floor(s / 60) + ' min ' + (s % 60 ? (s % 60) + ' s' : '');
    return Math.floor(s / 3600) + ' h ' + Math.round((s % 3600) / 60) + ' min';
  }
  const sepOf = (p) => (/^[A-Za-z]:\\|^\\\\/.test(p) ? '\\' : '/');
  const join = (p, name) => (p.endsWith(sepOf(p)) ? p + name : p + sepOf(p) + name);
  const base = (p) => { const parts = p.split(/[\\/]+/).filter(Boolean); return parts.length ? parts[parts.length - 1] : p; };

  // ---- server ----
  let csrf = '';
  async function session() {
    const res = await fetch('/session', { credentials: 'same-origin' });
    if (res.status === 401) { location.replace('/login'); throw new Error('signed out'); }
    const s = await res.json();
    csrf = s.csrf;
    return s;
  }
  async function cmd(name, args, flags) {
    const clean = {};
    for (const [k, v] of Object.entries(flags || {})) if (v !== '' && v !== undefined && v !== null) clean[k] = String(v);
    const res = await fetch('/v1/command', {
      method: 'POST', credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-Rdl-Csrf': csrf },
      body: JSON.stringify({ name, args: args || [], flags: clean }),
    });
    if (res.status === 401) { location.replace('/login'); throw new Error('signed out'); }
    const body = await res.json().catch(() => ({ ok: false, message: 'bad answer (' + res.status + ')' }));
    if (res.status === 403 && /CSRF/.test(body.message || '')) await session();
    return body;
  }

  // ---- toast ----
  let toastTimer = 0;
  function toast(msg, isError) {
    const t = $('#toast');
    t.textContent = msg;
    t.className = 'toast' + (isError ? ' error' : '');
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { t.hidden = true; }, isError ? 7000 : 4500);
  }

  // ---- accent colour ----
  const ACCENTS = [['Blue', '#2f6fd6'], ['Teal', '#0f7f86'], ['Green', '#2e7d4f'], ['Purple', '#6a4fd0'],
    ['Rose', '#c03d68'], ['Orange', '#c2600f'], ['Graphite', '#4b5563']];
  function getAccent() { try { return localStorage.getItem('rdl.accent') || ''; } catch (e) { return ''; } }
  function applyAccent(hex) {
    const st = document.documentElement.style;
    if (/^#[0-9a-f]{6}$/i.test(hex)) { st.setProperty('--accent', hex); st.setProperty('--on-accent', '#fff'); }
    else { st.removeProperty('--accent'); st.removeProperty('--on-accent'); }
  }
  function setAccent(hex) {
    try { if (hex) localStorage.setItem('rdl.accent', hex); else localStorage.removeItem('rdl.accent'); } catch (e) { /* blocked */ }
    applyAccent(hex);
    renderSwatches();
  }
  function renderSwatches() {
    const cur = getAccent().toLowerCase();
    const box = $('#swatches');
    fill(box, 
      h('button', { type: 'button', class: 'swatch system', title: 'System accent', 'aria-label': 'System accent', 'aria-pressed': String(!cur), onclick: () => setAccent('') }, 'Auto'),
      ...ACCENTS.map(([name, hex]) => {
        const b = h('button', { type: 'button', class: 'swatch', title: name, 'aria-label': name, 'aria-pressed': String(cur === hex), onclick: () => setAccent(hex) });
        b.style.background = hex;
        return b;
      }),
      (() => {
        const custom = cur && !ACCENTS.some(([, x]) => x === cur);
        const lab = h('label', { class: 'swatch system', title: 'Your own colour', 'aria-pressed': String(custom) }, '+');
        if (custom) { lab.style.background = cur; lab.textContent = ''; }
        const inp = h('input', { type: 'color', value: cur || '#2f6fd6', 'aria-label': 'Your own colour', class: 'color-input' });
        inp.addEventListener('change', () => setAccent(inp.value));
        lab.append(inp);
        return lab;
      })(),
    );
  }

  // ---- views ----
  function show(view) {
    for (const t of document.querySelectorAll('.tab')) {
      if (t.dataset.view === view) t.setAttribute('aria-current', 'page'); else t.removeAttribute('aria-current');
    }
    $('#view-downloads').hidden = view !== 'downloads';
    $('#view-folders').hidden = view !== 'folders';
    if (view === 'folders') loadFolders();
    if (location.hash !== '#' + view) history.replaceState(null, '', view === 'downloads' ? '/' : '#' + view);
  }

  // ---- file-type icons (inline SVG, drawn with DOM calls) ----
  const EXT = {
    model: 'safetensors ckpt pt pth gguf ggml onnx h5 keras tflite pb mlmodel mar nemo',
    video: 'mp4 mkv webm mov avi m4v wmv flv mpg mpeg 3gp',
    audio: 'mp3 flac wav ogg oga m4a aac opus wma aiff',
    image: 'png jpg jpeg gif webp svg bmp tif tiff heic avif ico psd',
    archive: 'zip 7z rar tar gz tgz bz2 xz zst lz4 iso cab',
    document: 'pdf doc docx odt rtf txt md epub xls xlsx ods csv ppt pptx odp json yaml yml',
    program: 'exe msi dmg pkg deb rpm appimage apk sh bat cmd ps1 jar msix',
  };
  const ICONS = {
    model: [['path', 'M12 3l8 4.5v9L12 21l-8-4.5v-9z'], ['path', 'M4 7.5l8 4.5 8-4.5M12 12v9']],
    video: [['rect', { x: 3, y: 6, width: 13, height: 12, rx: 2 }], ['path', 'M16 10.5l5-3v9l-5-3']],
    audio: [['path', 'M9 17.5V6l10-2v11.5'], ['circle', { cx: 6.5, cy: 17.5, r: 2.5 }], ['circle', { cx: 16.5, cy: 15.5, r: 2.5 }]],
    image: [['rect', { x: 3.5, y: 4.5, width: 17, height: 15, rx: 2 }], ['circle', { cx: 9, cy: 10, r: 1.6 }], ['path', 'M4 17l5-4.5 4 3.5 3-2.5 4.5 3.5']],
    archive: [['rect', { x: 3.5, y: 4, width: 17, height: 4, rx: 1 }], ['path', 'M5 8v11a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V8M10 12h4']],
    document: [['path', 'M6 3h8l4 4v13a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zM14 3v4h4'], ['path', 'M8.5 12h7M8.5 15.5h7']],
    program: [['rect', { x: 3, y: 4.5, width: 18, height: 15, rx: 2 }], ['path', 'M3 8.5h18M7 12.5l2.5 2-2.5 2M12 16.5h4']],
    repository: [['circle', { cx: 7, cy: 5.5, r: 2 }], ['circle', { cx: 7, cy: 18.5, r: 2 }], ['circle', { cx: 17, cy: 7.5, r: 2 }], ['path', 'M7 7.5v9M17 9.5c0 4-4 4-8.5 7.5']],
    other: [['path', 'M6 3h8l4 4v13a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zM14 3v4h4']],
  };
  function fileKind(j) {
    if (j.kind === 'git') return 'repository';
    const m = /\.([a-z0-9]+)$/i.exec(j.name || '');
    if (!m) return 'other';
    const ext = m[1].toLowerCase();
    for (const [k, list] of Object.entries(EXT)) if (list.split(' ').includes(ext)) return k;
    return 'other';
  }
  function kindIcon(kind) {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    for (const [tag, a] of ICONS[kind] || ICONS.other) {
      const el = document.createElementNS(ns, tag);
      if (typeof a === 'string') el.setAttribute('d', a);
      else for (const [k, v] of Object.entries(a)) el.setAttribute(k, String(v));
      svg.append(el);
    }
    return h('span', { class: 'kind-icon', 'data-kind': kind, title: kind[0].toUpperCase() + kind.slice(1) }, svg);
  }

  // ---- paths relative to the save folders ----
  let saveFolders = []; // [{label, path}] from `folders`
  async function loadSaveFolders() {
    const r = await cmd('folders');
    if (r.ok) saveFolders = (r.data || []).filter((f) => f && f.path);
  }
  // "Downloads › Models › file.bin" for a path inside a save folder (the
  // deepest one wins), else the path as it is.
  function relPath(p) {
    if (!p) return '';
    const sep = sepOf(p);
    const fold = (x) => (sep === '\\' ? x.toLowerCase() : x);
    let best = null;
    for (const f of saveFolders) {
      const fp = f.path.replace(/[\\/]+$/, '');
      if (fold(p) === fold(fp) || fold(p).startsWith(fold(fp) + sep)) {
        if (!best || fp.length > best.fp.length) best = { fp, label: f.label || base(fp) };
      }
    }
    if (!best) return p;
    const rest = p.slice(best.fp.length).split(/[\\/]+/).filter(Boolean);
    return [best.label, ...rest].join(' › ');
  }
  // One line; when too long, WHOLE segments are dropped from the start
  // ("… › Games › Mods"), so the last folder or file name stays readable.
  // Only when the last segment alone doesn't fit is its end cut with "…"
  // (CSS). Full path on hover. Measured in the DOM, again on every resize.
  const pathWidths = new WeakMap();
  const pathRO = typeof ResizeObserver === 'function' ? new ResizeObserver((entries) => {
    for (const e of entries) {
      if (!e.target.isConnected) { pathRO.unobserve(e.target); continue; }
      const w = Math.round(e.contentRect.width);
      if (w > 0 && pathWidths.get(e.target) !== w) { pathWidths.set(e.target, w); fitPath(e.target); }
    }
  }) : null;
  const pathParts = new WeakMap(); // element → {segs, join}
  function fitPath(el) {
    const pp = pathParts.get(el);
    const span = el.firstChild;
    if (!pp || !span) return;
    const { segs, join: j } = pp;
    span.textContent = segs.join(j);
    if (el.scrollWidth <= el.clientWidth) return;
    for (let i = 1; i < segs.length; i++) {
      span.textContent = '…' + j + segs.slice(i).join(j);
      if (el.scrollWidth <= el.clientWidth) return;
    }
    // Only the last segment is left: it stays, and CSS cuts its end.
  }
  const pathEl = (p, prefix, raw) => {
    let segs, j;
    if (raw || relPath(p) === p) {
      j = sepOf(p);
      segs = p.split(j);
      while (segs.length > 1 && segs[segs.length - 1] === '') segs.pop();
    } else {
      j = ' › ';
      segs = relPath(p).split(j);
    }
    const el = h('span', { class: 'tail-path', title: p }, h('span', {}, segs.join(j)));
    pathParts.set(el, { segs, join: j });
    if (pathRO) pathRO.observe(el);
    return prefix ? h('span', { class: 'where' }, h('span', { class: 'where-to' }, prefix), el) : el;
  };

  // ---- queue ----
  const jobs = new Map();
  const whyText = new Map();
  const openRows = new Set(); // compact rows whose actions are shown on a phone
  const STATE = {
    queued: 'Queued', running: 'Downloading', retrying: 'Retrying', paused: 'Paused',
    'paused-disk': 'Waiting for space', 'paused-nodir': 'Folder missing', verifying: 'Verifying',
    done: 'Done', failed: 'Failed', cancelled: 'Cancelled',
  };
  const ACTIVE = ['queued', 'running', 'retrying', 'verifying', 'paused-disk', 'paused-nodir'];
  const FINISHED = ['done', 'cancelled'];
  const isFinished = (j) => FINISHED.includes(j.state);

  function upsert(j) {
    if (!j || !j.id) return;
    const prev = jobs.get(j.id);
    jobs.set(j.id, j);
    const old = document.getElementById('job-' + j.id);
    if (old && prev && isFinished(prev) === isFinished(j)) old.replaceWith(jobEl(j)); else renderQueue();
    $('#queue-count').textContent = countText();
  }
  function countText() {
    let active = 0;
    for (const j of jobs.values()) if (ACTIVE.includes(j.state)) active++;
    return jobs.size ? (active ? active + ' active · ' : '') + jobs.size + ' total' : '';
  }
  function renderQueue() {
    const list = [...jobs.values()].sort((a, b) => (b.created_at || '').localeCompare(a.created_at || ''));
    const open = list.filter((j) => !isFinished(j));
    const fin = list.filter(isFinished);
    fill($('#queue'), ...open.map(jobEl));
    fill($('#finished'), ...fin.map(jobEl));
    $('#queue-idle').hidden = open.length > 0 || fin.length === 0;
    $('#finished-head').hidden = fin.length === 0;
    $('#finished-count').textContent = '(' + fin.length + ')';
    $('#queue-empty').hidden = list.length > 0;
    $('#queue-count').textContent = countText();
  }
  async function refresh() {
    const r = await cmd('list');
    if (!r.ok) { toast(r.message, true); return; }
    jobs.clear();
    for (const j of r.data || []) jobs.set(j.id, j);
    renderQueue();
  }

  async function act(name, j, args) {
    const r = await cmd(name, [j.id].concat(args || []));
    if (!r.ok) { toast(r.message, true); return r; }
    if (name === 'remove') { jobs.delete(j.id); whyText.delete(j.id); openRows.delete(j.id); renderQueue(); }
    else if (name === 'why') { whyText.set(j.id, r.data || {}); upsert(jobs.get(j.id)); }
    else if (name === 'move') { upsert(r.data); toast('Moved to ' + relPath(r.data.dir) + '. rdl will suggest that folder next time.'); }
    else { const s = await cmd('status', [j.id]); if (s.ok) upsert(s.data); }
    return r;
  }

  function jobEl(j) {
    const st = j.state;
    const size = j.expected_size;
    const done = st === 'done';
    const where = j.final_path || j.dir || '';
    const pill = h('span', { class: 'pill ' + st }, STATE[st] || st);

    const msgs = [];
    if (j.error && (st === 'failed' || st === 'retrying' || st.startsWith('paused-'))) msgs.push(h('p', { class: 'job-msg error' }, j.error));
    if (j.notice && !isFinished(j)) msgs.push(h('p', { class: 'job-msg notice' }, j.notice));
    const w = whyText.get(j.id);
    if (w) msgs.push(h('p', { class: 'job-why' }, (w.reason || 'No suggestion was used: the folder was chosen directly, or it is the default folder.')));

    const B = (label, fn, cls, title) => h('button', { type: 'button', class: 'btn small ' + (cls || ''), title, onclick: fn }, label);
    const actions = [];
    if (ACTIVE.includes(st)) actions.push(B('Pause', () => act('pause', j)), B('Cancel', () => act('cancel', j), 'danger', 'Stop this download and delete the partial file'));
    if (st === 'paused') actions.push(B('Resume', () => act('resume', j), 'primary'), B('Cancel', () => act('cancel', j), 'danger', 'Stop this download and delete the partial file'));
    if (st === 'failed') actions.push(B('Retry', () => act('retry', j), 'primary'));
    if (done) actions.push(B('Move…', () => openBrowse({ title: 'Move ' + j.name, action: 'Move here', start: j.dir, onPick: (p) => act('move', j, [p]) })));
    if (where) actions.push(B(w ? 'Hide why' : 'Why here?', () => { if (w) { whyText.delete(j.id); upsert(j); } else act('why', j); }, 'quiet', 'Why rdl saved it in this folder'));
    if (done || st === 'failed' || st === 'cancelled') {
      actions.push(B('Clear', () => act('remove', j), 'danger', done ? 'Clear from the list. The file stays where it is.' : 'Clear from the list'));
    }
    const actionsEl = actions.length ? h('div', { class: 'job-actions' }, ...actions) : null;

    if (isFinished(j)) {
      const open = openRows.has(j.id);
      // Toggled in place (not re-rendered) so keyboard focus stays on "⋯";
      // Tab then reaches the actions, Escape closes them again.
      const setOpen = (li, on) => {
        if (on) openRows.add(j.id); else openRows.delete(j.id);
        li.classList.toggle('open', on);
        li.querySelector('.more-btn').setAttribute('aria-expanded', String(on));
      };
      const more = h('button', { type: 'button', class: 'btn small more-btn', 'aria-expanded': String(open), 'aria-label': 'Actions for ' + (j.name || 'this download'), title: 'Actions',
        onclick: (e) => setOpen(e.currentTarget.closest('li'), !openRows.has(j.id)) }, '⋯');
      const sz = j.kind === 'git' ? (j.file_count ? j.file_count + ' files' : 'cloned') : (done ? bytes(size > 0 ? size : j.downloaded) : '');
      return h('li', { class: 'job compact' + (open ? ' open' : ''), id: 'job-' + j.id,
        onkeydown: (e) => {
          if (e.key !== 'Escape' || !openRows.has(j.id)) return;
          const li = e.currentTarget;
          setOpen(li, false);
          li.querySelector('.more-btn').focus();
        } },
        kindIcon(fileKind(j)),
        h('div', { class: 'text' }, ell(j.name || j.url, 'job-name'),
          h('div', { class: 'sub' }, sz ? h('span', { class: 'size' }, sz) : null, sz && where ? h('span', { 'aria-hidden': 'true' }, '·') : null, where ? pathEl(done ? (j.dir || where) : where) : null)),
        pill, more, actionsEl, ...msgs);
    }

    const pct = size > 0 ? Math.min(100, (j.downloaded / size) * 100) : -1;
    const bar = h('div', { class: 'bar' + (pct < 0 && st === 'running' ? ' indeterminate' : ''), role: 'progressbar',
      'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': pct >= 0 ? Math.round(pct) : undefined }, h('span'));
    if (pct >= 0) bar.firstChild.style.width = pct.toFixed(1) + '%';
    else if (st !== 'running') bar.firstChild.style.width = '0';

    const rate = [];
    if (st === 'running' && j.speed > 0) rate.push(bytes(j.speed) + '/s');
    if (st === 'running' && j.eta > 0) rate.push(duration(j.eta) + ' left');
    if (st === 'retrying' && j.next_retry) {
      const s = (Date.parse(j.next_retry) - Date.now()) / 1000;
      if (s > 0) rate.push('next try in ' + duration(s));
    }
    let amount;
    if (j.kind === 'git') amount = 'Git clone';
    else amount = size > 0 ? bytes(j.downloaded) + ' of ' + bytes(size) + ' · ' + Math.floor(pct) + '%' : bytes(j.downloaded);

    return h('li', { class: 'job', id: 'job-' + j.id },
      kindIcon(fileKind(j)),
      h('div', { class: 'job-body' },
        h('div', { class: 'job-top' }, ell(j.name || j.url, 'job-name'), pill),
        st === 'failed' ? null : h('div', { class: 'progress' }, bar, rate.length ? h('span', { class: 'rate' }, rate.join(' · ')) : null),
        h('div', { class: 'job-meta' }, h('span', {}, amount), where ? pathEl(where, 'to') : null),
        ...msgs,
        actionsEl));
  }

  // ---- live events ----
  let es = null;
  function connect() {
    if (es) es.close();
    es = new EventSource('/v1/events');
    const live = $('#live');
    es.addEventListener('open', () => { live.classList.add('on'); live.title = 'Live updates on'; refresh(); });
    es.addEventListener('error', () => {
      live.classList.remove('on'); live.title = 'Reconnecting…';
      if (es.readyState === EventSource.CLOSED) setTimeout(() => session().then(connect).catch(() => {}), 3000);
    });
    for (const t of ['queued', 'state', 'progress', 'done', 'failed', 'notice']) {
      es.addEventListener(t, (e) => {
        try {
          const ev = JSON.parse(e.data);
          upsert(ev.job);
          if (t === 'done') toast('Done: ' + ev.job.name);
          if (t === 'failed') toast('Failed: ' + ev.job.name + (ev.job.error ? ' — ' + ev.job.error : ''), true);
        } catch (err) { /* ignore a bad event */ }
      });
    }
  }

  // ---- add: probe, folder picker, download ----
  let pending = null; // {url, probe, suggestions, choice: {path, label, reason}, extra}

  function fact(label, value, cls, full) {
    return h('span', { class: 'fact ' + (cls || ''), title: full || undefined }, h('span', { class: 'muted' }, label), h('b', { class: 'ellipsis' }, value));
  }

  function probeFacts(p) {
    const f = [];
    if (p.type) f.push(fact('Type', p.type.description));
    if (p.kind === 'git' && p.git) {
      f.push(fact('Repository', p.git.repo.owner + '/' + p.git.repo.name, '', p.url));
      f.push(fact('Git installed', p.git.git_installed ? 'yes' : 'no', p.git.git_installed ? 'good' : ''));
    }
    if (p.kind !== 'folder') {
      f.push(fact('Size', bytes(p.size)));
      if (p.kind !== 'git') f.push(fact('Resumable', p.can_resume ? 'yes' : 'no', p.can_resume ? 'good' : '', p.resumable));
      if (p.sha256) f.push(fact('SHA-256', p.sha256.slice(0, 12) + '…', 'good', p.sha256));
    }
    if (p.signed) f.push(fact('Signed link', p.expires_in ? 'expires in ' + duration(p.expires_in / 1e9) : 'yes'));
    return f;
  }

  function contentsEl(c) {
    if (!c) return null;
    const max = 200;
    const rows = (c.entries || []).slice(0, max).map((e) =>
      h('li', {}, ell(e.name + (e.dir && !e.name.endsWith('/') ? '/' : '')), e.dir ? null : h('span', { class: 'size' }, e.size >= 0 ? bytes(e.size) : '')));
    const more = (c.entries || []).length > max || c.truncated ? h('li', { class: 'muted' }, '… more not shown') : null;
    return h('details', { class: 'contents', open: (c.entries || []).length <= 8 ? true : undefined },
      h('summary', {}, c.summary || 'Contents'), h('ul', {}, ...rows, more));
  }

  function renderProbe() {
    const box = $('#probe');
    const p = pending;
    if (!p) { box.hidden = true; fill(box); return; }
    box.hidden = false;
    if (p.loading) { fill(box, h('p', { class: 'muted' }, 'Checking the link…')); return; }
    if (p.error) {
      fill(box, h('div', { class: 'probe-head' }, h('h3', {}, 'Can’t download this link'),
        h('button', { type: 'button', class: 'btn small', onclick: clearAdd }, 'Close')), h('p', { class: 'error' }, p.error));
      return;
    }
    const r = p.probe;
    const title = r.kind === 'folder' ? 'Web folder' : (r.filename || r.url);
    const notes = [...(r.warnings || []).map((w) => h('p', { class: 'warn' }, w)), ...(r.notes || []).map((n) => h('p', { class: 'note' }, n))];
    if (r.verdict) notes.push(h('p', { class: 'note' }, r.verdict));

    const choices = [];
    const all = (p.extra ? [p.extra] : []).concat(p.suggestions);
    all.forEach((s) => {
      const sel = p.choice && p.choice.path === s.path && !s.is_parent;
      choices.push(h('button', { type: 'button', class: 'choice' + (sel ? ' selected' : ''), 'aria-pressed': String(!!sel), title: s.path,
        onclick: () => (s.is_parent ? openParent(s) : choose(s)) },
        h('input', { type: 'radio', name: 'dest', tabindex: '-1', checked: sel || undefined, 'aria-hidden': 'true' }),
        h('span', { class: 'text' }, ell(s.label, 'name'), ell(s.reason || s.path, 'why')),
        s.is_parent ? h('span', { class: 'chev', 'aria-hidden': 'true' }, 'open') : null));
    });
    choices.push(h('button', { type: 'button', class: 'choice', onclick: () => openBrowse({ title: 'Save to…', action: 'Save here', onPick: (path) => choose({ path, label: base(path), reason: '' }, true) }) },
      h('span', { class: 'text' }, h('span', { class: 'name' }, 'Other…'), h('span', { class: 'why' }, 'Browse your save folders'))));

    let allBox = null;
    let files = 0;
    if (r.kind === 'folder') {
      files = ((r.contents && r.contents.entries) || []).filter((e) => !e.dir && e.url).length;
      allBox = h('label', { class: 'check' },
        h('input', { type: 'checkbox', id: 'all-files', checked: p.all || undefined, onchange: (e) => { p.all = e.target.checked; renderProbe(); } }),
        h('span', {}, 'Download all ' + files + ' files (subfolders are not included)'));
    }
    const can = !!p.choice && (r.kind !== 'folder' || (p.all && files > 0));
    fill(box, 
      h('div', { class: 'probe-head' }, ell(title, '', 'h3'), h('button', { type: 'button', class: 'btn small', onclick: clearAdd }, 'Cancel')),
      h('div', { class: 'facts' }, ...probeFacts(r)),
      notes.length ? h('div', { class: 'notes' }, ...notes) : null,
      contentsEl(r.contents),
      h('div', {}, h('p', { class: 'label' }, 'Save to'), h('div', { class: 'choices' }, ...choices),
        h('p', { class: 'hint' }, 'Suggestions come from where you saved similar links. rdl learns from your choice.')),
      allBox,
      h('div', { class: 'picker-actions' },
        p.choice ? h('span', { class: 'muted small path-wrap' }, pathEl(p.choice.path, 'to')) : h('span', { class: 'muted small' }, 'Pick a folder'),
        h('button', { type: 'button', class: 'btn primary', id: 'download-btn', disabled: !can || undefined, onclick: download }, 'Download')),
    );
  }

  function choose(s, custom) {
    if (custom) pending.extra = { path: s.path, label: s.label, reason: s.reason || 'chosen just now' };
    pending.choice = { path: s.path, label: s.label, reason: s.reason ? 'suggested "' + s.label + '": ' + s.reason : (s.why || '') };
    renderProbe();
  }

  function openParent(s) {
    openBrowse({ title: s.label.replace(/\s*▸.*$/, ''), action: 'Save here', start: s.path, rootLabel: base(s.path), onPick: (path) => {
      const inside = path !== s.path ? '; you picked ' + base(path) + ' inside' : '';
      pending.extra = { path, label: path === s.path ? base(path) : base(s.path) + ' / ' + base(path), reason: 'picked inside ' + base(s.path) };
      pending.choice = { path, label: pending.extra.label, reason: 'suggested "' + s.label + '": ' + s.reason + inside };
      renderProbe();
    } });
  }

  function clearAdd() { pending = null; renderProbe(); }

  async function check(url) {
    pending = { url, loading: true, suggestions: [] };
    renderProbe();
    const r = await cmd('probe', [url]);
    if (!pending || pending.url !== url) return;
    if (!r.ok) { pending = { url, error: r.message }; renderProbe(); return; }
    const p = r.data;
    const sg = await cmd('suggest', p.filename ? [url, p.filename] : [url], { kind: p.type ? p.type.kind : '' });
    pending = { url, probe: p, suggestions: sg.ok ? (sg.data || []).slice(0, 5) : [] };
    const first = pending.suggestions.find((s) => !s.is_parent);
    if (first && pending.suggestions[0] === first) choose(first); else renderProbe();
  }

  async function download() {
    const p = pending;
    if (!p || !p.choice) return;
    const r = p.probe;
    const btn = $('#download-btn');
    btn.disabled = true;
    const kind = r.type ? r.type.kind : '';
    const common = { to: p.choice.path, reason: p.choice.reason, kind };
    let urls = [[p.url, { sha256: r.sha256, size: r.kind === 'file' && r.size > 0 && !r.encoding ? r.size : '' }]];
    if (r.kind === 'folder') urls = r.contents.entries.filter((e) => !e.dir && e.url).map((e) => [e.url, {}]);
    let ok = 0;
    let last = null;
    for (const [u, extra] of urls) {
      const res = await cmd('add', [u], Object.assign({}, common, extra));
      if (res.ok) { ok++; last = res.data; } else toast(res.message, true);
    }
    if (ok) {
      const site = (() => { try { return new URL(p.url).hostname.replace(/^www\./, ''); } catch (e) { return ''; } })();
      toast((ok > 1 ? ok + ' downloads' : last.name) + ' → ' + p.choice.label + '. rdl will suggest this folder for ' + (site ? site + ' ' : '') + 'links like this.');
      $('#link').value = '';
      clearAdd();
      refresh();
    } else {
      btn.disabled = false;
    }
  }

  // ---- folder browser (Other…, parent folders, Move, Folders view) ----
  let browse = null; // {opts, stack: [{name, path}], kids: [], mkdir: bool, parents: []}

  async function openBrowse(opts) {
    const dlg = $('#picker-dialog');
    browse = { opts, stack: [], kids: [], parents: [] };
    $('#picker-title').textContent = opts.title || 'Choose a folder';
    if (opts.start) browse.stack = [{ name: opts.rootLabel || base(opts.start), path: opts.start }];
    if (!dlg.open) dlg.showModal();
    await loadBrowse();
  }

  async function loadBrowse() {
    const b = browse;
    b.mkdir = false;
    if (!b.stack.length) {
      const r = await cmd('folders');
      b.kids = r.ok ? (r.data || []).map((f) => ({ name: f.label, path: f.path, hint: f.source === 'root' ? f.path : 'pinned · ' + f.path })) : [];
    } else {
      const cur = b.stack[b.stack.length - 1].path;
      const r = await cmd('children', [cur]);
      if (!r.ok) { toast(r.message, true); b.kids = []; } else b.kids = (r.data || []).map((n) => ({ name: n, path: join(cur, n) }));
    }
    if (b.opts.parents) {
      const r = await cmd('parent', ['list']);
      b.parents = r.ok ? r.data || [] : [];
    }
    renderBrowse();
  }

  function renderBrowse() {
    const b = browse;
    const cur = b.stack.length ? b.stack[b.stack.length - 1] : null;
    const crumbs = h('nav', { class: 'crumbs', 'aria-label': 'Folder path' },
      b.opts.start ? null : h('button', { type: 'button', onclick: () => { b.stack = []; loadBrowse(); } }, 'Save folders'),
      ...b.stack.map((s, i) => [i > 0 || !b.opts.start ? h('span', { 'aria-hidden': 'true' }, '›') : null,
        h('button', { type: 'button', title: s.path, onclick: () => { b.stack = b.stack.slice(0, i + 1); loadBrowse(); } }, s.name)]));
    const items = b.kids.map((k) => h('li', {}, h('button', { type: 'button', title: k.path, onclick: () => { b.stack.push({ name: k.name, path: k.path }); loadBrowse(); } },
      folderIcon(), ell(k.name), k.hint ? ell(k.hint, 'muted small') : null)));
    if (!items.length) items.push(h('li', { class: 'empty-row' }, cur ? 'No subfolders here yet. Use “New folder” or save here.' : 'No save folders. Add one at the PC: rdl roots add <folder>'));

    const body = [crumbs, b.stack.length && !b.opts.start ? null : (cur ? h('p', { class: 'muted small' }, 'Newest first') : null), h('ul', { class: 'browse' }, ...items)];
    if (cur && b.mkdir) {
      const inp = h('input', { type: 'text', placeholder: 'New folder name', 'aria-label': 'New folder name', maxlength: 120 });
      const make = async () => {
        const name = inp.value.trim();
        if (!name) return;
        const r = await cmd('mkdir', [name], { in: cur.path });
        if (!r.ok) { toast(r.message, true); return; }
        b.stack.push({ name: base(r.data), path: r.data });
        loadBrowse();
      };
      inp.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); make(); } });
      body.push(h('div', { class: 'row' }, inp, h('button', { type: 'button', class: 'btn', onclick: make }, 'Create')));
      setTimeout(() => inp.focus(), 0);
    }
    const acts = [];
    if (cur) {
      acts.push(h('button', { type: 'button', class: 'btn', onclick: () => { b.mkdir = !b.mkdir; renderBrowse(); } }, 'New folder'));
      if (b.opts.parents && b.stack.length > 1) {
        const isParent = b.parents.includes(cur.path);
        acts.push(h('button', { type: 'button', class: 'btn', onclick: async () => {
          const r = await cmd('parent', [isParent ? 'remove' : 'add', cur.path]);
          toast(r.message, !r.ok);
          loadBrowse(); loadFolders();
        } }, isParent ? 'Unmark parent' : 'Mark as parent'));
      }
    }
    if (cur && b.opts.onPick) {
      acts.push(h('button', { type: 'button', class: 'btn primary', onclick: () => { $('#picker-dialog').close(); b.opts.onPick(cur.path); } }, b.opts.action || 'Choose'));
    }
    body.push(h('div', { class: 'picker-actions' }, cur ? h('span', { class: 'muted small path-wrap' }, pathEl(cur.path)) : h('span', { class: 'muted small' }, 'Pick a save folder'), h('div', { class: 'row wrap-row' }, ...acts)));
    fill($('#picker-body'), ...body);
  }

  // ---- folders view ----
  async function loadFolders() {
    const [f, p, d] = await Promise.all([cmd('folders'), cmd('parent', ['list']), cmd('disk')]);
    if (f.ok) saveFolders = (f.data || []).filter((x) => x && x.path);
    const parents = p.ok ? p.data || [] : [];
    const rows = (f.ok ? f.data || [] : []).map((x) => h('li', {},
      h('span', { class: 'text' }, ell(x.label, 'name'), h('span', { class: 'path' }, pathEl(x.path, '', true))),
      h('span', { class: 'tag' }, x.source === 'root' ? 'save folder' : 'pinned'),
      h('button', { type: 'button', class: 'btn small', onclick: () => openBrowse({ title: x.label, start: x.path, rootLabel: x.label, parents: true }) }, 'Browse')));
    for (const pp of parents) {
      rows.push(h('li', {}, h('span', { class: 'text' }, ell(base(pp) + ' ▸', 'name'), h('span', { class: 'path' }, pathEl(pp, '', true))), h('span', { class: 'tag' }, 'parent'),
        h('button', { type: 'button', class: 'btn small', onclick: async () => { const r = await cmd('parent', ['remove', pp]); toast(r.message, !r.ok); loadFolders(); } }, 'Unmark')));
    }
    if (!rows.length) rows.push(h('li', {}, h('span', { class: 'muted' }, 'No save folders yet. Add one at the PC: rdl roots add <folder>')));
    fill($('#folders'), ...rows);
    const disks = (d.ok ? d.data || [] : []).map((x) => {
      const used = x.total ? 1 - x.free / x.total : 0;
      const m = h('div', { class: 'meter', role: 'meter', 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': Math.round(used * 100) }, h('span'));
      m.firstChild.style.width = (used * 100).toFixed(1) + '%';
      return h('li', {}, h('span', { class: 'text' }, ell(x.folder, 'name'), h('span', { class: 'path' }, bytes(x.free) + ' free of ' + bytes(x.total)), m));
    });
    fill($('#disks'), ...(disks.length ? disks : [h('li', {}, h('span', { class: 'muted' }, 'No disk information.'))]));
  }

  // ---- start ----
  async function start() {
    applyAccent(getAccent());
    const s = await session();
    $('#whoami').textContent = 'Signed in as ' + s.identity + ' (owner). The session ends after 12 h without use, or on ' + new Date(s.expires).toLocaleDateString() + '.';
    for (const t of document.querySelectorAll('.tab')) t.addEventListener('click', () => show(t.dataset.view));
    $('#add-form').addEventListener('submit', (e) => {
      e.preventDefault();
      const u = $('#link').value.trim();
      if (u) check(u);
    });
    $('#settings-btn').addEventListener('click', () => { renderSwatches(); $('#settings-dialog').showModal(); });
    $('#logout-btn').addEventListener('click', async () => {
      await fetch('/logout', { method: 'POST', credentials: 'same-origin', headers: { 'X-Rdl-Csrf': csrf } });
      location.replace('/login');
    });
    show(location.hash === '#folders' ? 'folders' : 'downloads');
    await loadSaveFolders();
    await refresh();
    connect();
    // Retry countdowns and "next try in" need a tick even without events.
    setInterval(() => { for (const j of jobs.values()) if (j.state === 'retrying') upsert(j); }, 1000);
  }
  start().catch((e) => { if (e.message !== 'signed out') toast('Could not load: ' + e.message, true); });
})();
