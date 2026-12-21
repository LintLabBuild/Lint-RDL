'use strict';
// rdl web UI: plain DOM, no framework, no build step. Everything shown from
// the server goes in with textContent (file names and links are untrusted).
(function () {
  const $ = (s, el) => (el || document).querySelector(s);
  const SVGNS = 'http://www.w3.org/2000/svg';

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
  // An inline SVG from a list of [tag, attrs] or path strings, built with
  // DOM calls (never parsed from markup).
  function svg(spec, cls, viewBox) {
    const s = document.createElementNS(SVGNS, 'svg');
    s.setAttribute('viewBox', viewBox || '0 0 24 24');
    s.setAttribute('aria-hidden', 'true');
    if (cls) s.setAttribute('class', cls);
    for (const part of spec) {
      const [tag, a] = typeof part === 'string' ? ['path', part] : part;
      const el = document.createElementNS(SVGNS, tag);
      if (typeof a === 'string') el.setAttribute('d', a);
      else for (const [k, v] of Object.entries(a)) el.setAttribute(k, String(v));
      s.append(el);
    }
    return s;
  }
  function folderIcon() {
    return svg(['M2.5 5.5a1.5 1.5 0 0 1 1.5-1.5h3.6l1.8 2h6.6a1.5 1.5 0 0 1 1.5 1.5v7a1.5 1.5 0 0 1-1.5 1.5H4a1.5 1.5 0 0 1-1.5-1.5z'], 'folder-icon', '0 0 20 20');
  }
  // replaceChildren turns null into the text "null": drop empty slots first.
  const fill = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));
  // A one-line text that ends with "…" when too long, full text on hover.
  const ell = (text, cls, tag) => h(tag || 'span', { class: 'ellipsis ' + (cls || ''), title: text }, text);

  // ---- icons: one style (24-unit grid, 2 px round strokes) ----
  const UI = {
    pause: ['M9 5.5v13', 'M15 5.5v13'],
    play: ['M8 5.3v13.4a.6.6 0 0 0 .9.5l10.4-6.7a.6.6 0 0 0 0-1L8.9 4.8a.6.6 0 0 0-.9.5z'],
    rotate: ['M19.5 12a7.5 7.5 0 1 1-2.6-5.7', 'M19.5 4.5v4h-4'],
    folderMove: ['M3.5 7.5A1.5 1.5 0 0 1 5 6h4l2 2.2h8a1.5 1.5 0 0 1 1.5 1.5v8.3a1.5 1.5 0 0 1-1.5 1.5H5a1.5 1.5 0 0 1-1.5-1.5z', 'M9 14h6.5m0 0-2.2-2.2m2.2 2.2-2.2 2.2'],
    folderOpen: ['M3.5 18V7.5A1.5 1.5 0 0 1 5 6h4l2 2.2h6.5A1.5 1.5 0 0 1 19 9.7V11', 'M3.5 18l2.6-6a1.5 1.5 0 0 1 1.4-1h12.3a1 1 0 0 1 .9 1.4L18.3 18a1.5 1.5 0 0 1-1.4 1H4.5a1 1 0 0 1-1-1z'],
    folderPlus: ['M3.5 7.5A1.5 1.5 0 0 1 5 6h4l2 2.2h8a1.5 1.5 0 0 1 1.5 1.5v8.3a1.5 1.5 0 0 1-1.5 1.5H5a1.5 1.5 0 0 1-1.5-1.5z', 'M12 11v5.5M9.25 13.75h5.5'],
    layers: ['M12 4l8.5 4.5L12 13 3.5 8.5z', 'M3.5 12.5L12 17l8.5-4.5', 'M3.5 16.5L12 21l8.5-4.5'],
    x: ['M6.5 6.5l11 11', 'M17.5 6.5l-11 11'],
    broom: ['M20 4l-6.5 6.5', 'M11.2 8.8l4 4', 'M11.2 8.8L5.5 13a1 1 0 0 0-.1 1.5l4.1 4.1a1 1 0 0 0 1.5-.1l4.2-5.7', 'M8 16l-1.8 1.8M10.3 17.8l-1.5 1.7'],
    eye: ['M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z', ['circle', { cx: 12, cy: 12, r: 3 }]],
    eyeOff: ['M4 4l16 16', 'M9.9 5.8A9.6 9.6 0 0 1 12 5.5c6 0 9.5 6.5 9.5 6.5a17 17 0 0 1-2.6 3.4M14.1 14.2A3 3 0 0 1 9.8 9.9M6.6 6.9C4 8.6 2.5 12 2.5 12S6 18.5 12 18.5a9 9 0 0 0 4.5-1.2'],
    download: ['M12 4v11m0 0-4.5-4.5M12 15l4.5-4.5', 'M5 20h14'],
    check: ['M5 12.5l4.5 4.5L19 7.5'],
    chevRight: ['M10 7l5 5-5 5'],
    more: [['circle', { cx: 6, cy: 12, r: 1.2 }], ['circle', { cx: 12, cy: 12, r: 1.2 }], ['circle', { cx: 18, cy: 12, r: 1.2 }]],
    plus: ['M12 5.5v13M5.5 12h13'],
    copy: [['rect', { x: 9, y: 9, width: 11, height: 11, rx: 2 }], 'M5.5 15H5a1.5 1.5 0 0 1-1.5-1.5V5A1.5 1.5 0 0 1 5 3.5h8.5A1.5 1.5 0 0 1 15 5v.5'],
    plug: ['M9 3.5v4.5M15 3.5v4.5', 'M6.5 8h11v3a5.5 5.5 0 0 1-11 0z', 'M12 16.5v4'],
    power: ['M12 3.5v8', 'M7.2 6.6a7 7 0 1 0 9.6 0'],
    lock: [['rect', { x: 5, y: 10.5, width: 14, height: 10, rx: 2 }], 'M8.5 10.5V7.5a3.5 3.5 0 0 1 7 0v3'],
    key: [['circle', { cx: 8, cy: 15, r: 4 }], 'M11 12l8.5-8.5M16.5 6.5l2.5 2.5M14 9l2 2'],
  };
  const icon = (name) => { const s = svg(UI[name], 'i'); s.setAttribute('data-icon', name); return s; };

  // A button that explains itself: icon + label, a tooltip (data-tip) on
  // hover and keyboard focus, and the same words in its accessible name.
  function btn(o) {
    return h('button', {
      type: 'button', id: o.id, class: 'btn ' + (o.cls || ''), 'data-act': o.act,
      'data-tip': o.tip, 'data-tip-title': o.label, 'aria-label': o.label + ': ' + o.tip, disabled: o.disabled,
      onclick: o.onclick,
    }, icon(o.icon), o.iconOnly ? null : h('span', {}, o.label));
  }

  // ---- motion helpers (durations come from theme.css) ----
  const reduceMQ = matchMedia('(prefers-reduced-motion: reduce)');
  const phoneMQ = matchMedia('(max-width: 760px)');
  const motionOK = () => !reduceMQ.matches;
  function token(name) { return getComputedStyle(document.documentElement).getPropertyValue(name).trim(); }
  function dur(name) {
    const v = token(name);
    const n = parseFloat(v);
    if (!isFinite(n)) return 0;
    return /ms$/.test(v) ? n : n * 1000;
  }
  const ease = () => token('--ease-out') || 'ease-out';
  const easeIO = () => token('--ease-in-out') || 'ease-in-out';

  // A new row expands and slides down into place.
  function animateIn(el) {
    if (!motionOK() || !el.offsetParent) return;
    el.classList.add('enter');
    const cs = getComputedStyle(el);
    const a = el.animate([
      { height: '0px', paddingTop: '0px', paddingBottom: '0px', opacity: 0, transform: 'translateY(-10px)' },
      { height: el.offsetHeight + 'px', paddingTop: cs.paddingTop, paddingBottom: cs.paddingBottom, opacity: 1, transform: 'none' },
    ], { duration: dur('--dur-slow'), easing: ease() });
    const end = () => el.classList.remove('enter');
    a.onfinish = end;
    a.oncancel = end;
  }
  // A row collapses and goes away.
  function leave(el) {
    if (el.classList.contains('leaving')) return;
    if (!motionOK() || !el.offsetParent) { el.remove(); return; }
    el.classList.add('leaving');
    const cs = getComputedStyle(el);
    const a = el.animate([
      { height: el.offsetHeight + 'px', paddingTop: cs.paddingTop, paddingBottom: cs.paddingBottom, opacity: 1 },
      { height: '0px', paddingTop: '0px', paddingBottom: '0px', opacity: 0 },
    ], { duration: dur('--dur'), easing: easeIO(), fill: 'forwards' });
    a.onfinish = () => el.remove();
    a.oncancel = () => el.remove();
  }
  function bump(el) {
    if (!el || !motionOK()) return;
    el.classList.remove('bump');
    void el.offsetWidth;
    el.classList.add('bump');
  }
  // Update an element in place from a freshly built copy, so running CSS
  // animations (the moving stripes) and transitions (bar width) carry on.
  // Buttons are matched by their action (data-act); a different action
  // gets a new element. Event handlers look the job up by id at click time.
  const KEEP = ['enter', 'leaving'];
  const refit = new Set(); // path elements morph changed: fitted again by refitPaths
  function morph(a, b) {
    if (a.nodeType !== b.nodeType || a.nodeName !== b.nodeName ||
      (a.nodeType === 1 && a.getAttribute('data-act') !== b.getAttribute('data-act'))) { a.replaceWith(b); return; }
    if (a.nodeType === 3) { if (a.nodeValue !== b.nodeValue) a.nodeValue = b.nodeValue; return; }
    if (a.nodeType !== 1) return;
    // A path that didn't change keeps its fitted text: measuring it again on
    // every progress event would force a layout per row.
    if (a.classList.contains('tail-path')) {
      if (a.getAttribute('data-path') === b.getAttribute('data-path') && a.hasAttribute('data-raw') === b.hasAttribute('data-raw')) return;
      refit.add(a);
    }
    const kept = KEEP.filter((c) => a.classList.contains(c));
    for (const at of [...a.attributes]) if (at.name !== 'style' && !b.hasAttribute(at.name)) a.removeAttribute(at.name);
    for (const at of [...b.attributes]) if (at.name !== 'style' && a.getAttribute(at.name) !== at.value) a.setAttribute(at.name, at.value);
    for (const c of kept) a.classList.add(c);
    if (a.style && a.style.cssText !== b.style.cssText) a.style.cssText = b.style.cssText;
    const ak = [...a.childNodes];
    const bk = [...b.childNodes];
    for (let i = 0; i < bk.length; i++) { if (i < ak.length) morph(ak[i], bk[i]); else a.append(bk[i]); }
    for (let i = bk.length; i < ak.length; i++) ak[i].remove();
  }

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
  async function cmd(name, args, flags, retried) {
    const clean = {};
    for (const [k, v] of Object.entries(flags || {})) if (v !== '' && v !== undefined && v !== null) clean[k] = String(v);
    const res = await fetch('/v1/command', {
      method: 'POST', credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-Rdl-Csrf': csrf },
      body: JSON.stringify({ name, args: args || [], flags: clean }),
    });
    if (res.status === 401) { location.replace('/login'); throw new Error('signed out'); }
    const body = await res.json().catch(() => ({ ok: false, message: 'bad answer (' + res.status + ')' }));
    if (res.status === 403 && /CSRF/.test(body.message || '') && !retried) {
      await session();
      return cmd(name, args, flags, true);
    }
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

  // ---- tooltips: one element, shown on hover (after a short delay) and
  // at once on keyboard focus; Escape, scrolling or a click hide it ----
  function setupTips() {
    const tip = $('#tip');
    let timer = 0;
    let anchor = null;
    let pending = null;
    let lastPointer = 0;
    const place = (el) => {
      const host = el.closest('dialog') || document.body;
      if (tip.parentElement !== host) host.append(tip);
      const desc = el.getAttribute('data-tip');
      const title = el.getAttribute('data-tip-title');
      fill(tip, title ? h('strong', {}, title) : null, h('span', {}, desc));
      tip.hidden = false;
      tip.classList.remove('show');
      const r = el.getBoundingClientRect();
      const tr = tip.getBoundingClientRect();
      let top = r.top - tr.height - 8;
      if (top < 8) top = r.bottom + 8;
      const left = Math.max(8, Math.min(r.left + r.width / 2 - tr.width / 2, window.innerWidth - tr.width - 8));
      tip.style.left = Math.round(left) + 'px';
      tip.style.top = Math.round(top) + 'px';
      anchor = el;
      el.setAttribute('aria-describedby', 'tip');
      requestAnimationFrame(() => { if (anchor === el) tip.classList.add('show'); });
    };
    const hide = () => {
      clearTimeout(timer);
      pending = null;
      if (anchor) anchor.removeAttribute('aria-describedby');
      anchor = null;
      tip.classList.remove('show');
      tip.hidden = true;
    };
    document.addEventListener('pointerover', (e) => {
      if (e.pointerType === 'touch') return;
      const el = e.target.closest ? e.target.closest('[data-tip]') : null;
      if (el && (el === anchor || el === pending)) return;
      hide();
      if (!el) return;
      pending = el;
      timer = setTimeout(() => { pending = null; if (el.isConnected) place(el); }, dur('--dur-tip-delay'));
    });
    document.addEventListener('pointerdown', () => { lastPointer = Date.now(); hide(); });
    document.addEventListener('focusin', (e) => {
      const el = e.target.closest ? e.target.closest('[data-tip]') : null;
      hide();
      if (el && Date.now() - lastPointer > 400) place(el);
    });
    document.addEventListener('focusout', hide);
    document.addEventListener('keydown', (e) => { if (e.key === 'Escape') hide(); });
    window.addEventListener('scroll', hide, true);
    window.addEventListener('resize', hide);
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
  const VIEWS = ['downloads', 'finished', 'folders', 'setup'];
  function show(view) {
    if (!VIEWS.includes(view)) view = 'downloads';
    document.body.dataset.view = view;
    for (const t of document.querySelectorAll('.nav-item[data-view]')) {
      if (t.dataset.view === view) t.setAttribute('aria-current', 'page'); else t.removeAttribute('aria-current');
    }
    $('#view-downloads').hidden = view === 'folders' || view === 'setup';
    $('#view-folders').hidden = view !== 'folders';
    $('#view-setup').hidden = view !== 'setup';
    if (view === 'folders') loadFolders();
    if (view === 'setup') loadSetup();
    const hash = view === 'downloads' ? '' : '#' + view;
    if (location.hash !== hash) history.replaceState(null, '', hash || '/');
  }

  // ---- sections: on a phone, Queue and Finished fold away (remembered) ----
  function store(k, v) { try { localStorage.setItem(k, v); } catch (e) { /* blocked */ } }
  function load(k) { try { return localStorage.getItem(k); } catch (e) { return null; } }
  function setupSections() {
    for (const sec of document.querySelectorAll('.group[data-section]')) {
      const key = 'rdl.collapsed.' + sec.dataset.section;
      const toggle = sec.querySelector('.group-toggle');
      const body = sec.querySelector('.group-body');
      // Only a phone folds sections. On a desktop each view shows one
      // section, so the title is not a control there: no tab stop and no
      // aria-expanded (it would announce a toggle that does nothing).
      const mode = () => {
        if (phoneMQ.matches) {
          toggle.removeAttribute('tabindex');
          toggle.setAttribute('aria-expanded', String(!sec.classList.contains('collapsed') && !sec.classList.contains('collapsing')));
        } else {
          toggle.setAttribute('tabindex', '-1');
          toggle.removeAttribute('aria-expanded');
        }
      };
      const set = (c) => {
        sec.classList.toggle('collapsed', c);
        sec.classList.remove('collapsing');
        mode();
      };
      set(load(key) === '1');
      phoneMQ.addEventListener('change', mode);
      toggle.addEventListener('click', () => {
        if (!phoneMQ.matches) return;
        const c = !sec.classList.contains('collapsed') && !sec.classList.contains('collapsing');
        store(key, c ? '1' : '0');
        for (const a of body.getAnimations()) a.cancel();
        if (!motionOK()) { set(c); return; }
        if (c) {
          toggle.setAttribute('aria-expanded', 'false');
          sec.classList.add('collapsing');
          const a = body.animate([{ height: body.offsetHeight + 'px' }, { height: '0px' }], { duration: dur('--dur-slow'), easing: easeIO() });
          a.onfinish = () => set(true);
        } else {
          set(false);
          body.animate([{ height: '0px' }, { height: body.offsetHeight + 'px' }], { duration: dur('--dur-slow'), easing: easeIO() });
        }
      });
    }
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
    torrent: [['path', 'M6 4v7a6 6 0 0 0 12 0V4h-4v7a2 2 0 0 1-4 0V4zM6 8h4M14 8h4']],
    other: [['path', 'M6 3h8l4 4v13a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zM14 3v4h4']],
    done: [['path', 'M5 12.5l4.5 4.5L19 7.5']],
  };
  function fileKind(j) {
    if (j.kind === 'git') return 'repository';
    if (j.kind === 'torrent') return 'torrent';
    const m = /\.([a-z0-9]+)$/i.exec(j.name || '');
    if (!m) return 'other';
    const ext = m[1].toLowerCase();
    for (const [k, list] of Object.entries(EXT)) if (list.split(' ').includes(ext)) return k;
    return 'other';
  }
  function kindIcon(kind, shown) {
    return h('span', { class: 'kind-icon', 'data-kind': kind, title: kind[0].toUpperCase() + kind.slice(1) }, svg(ICONS[shown || kind] || ICONS.other));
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
  function pathSegs(p, raw) {
    let segs, j;
    if (raw || relPath(p) === p) {
      j = sepOf(p);
      segs = p.split(j);
      while (segs.length > 1 && segs[segs.length - 1] === '') segs.pop();
    } else {
      j = ' › ';
      segs = relPath(p).split(j);
    }
    return { segs, join: j };
  }
  const pathEl = (p, prefix, raw) => {
    const pp = pathSegs(p, raw);
    const el = h('span', { class: 'tail-path', title: p, 'data-path': p, 'data-raw': raw || undefined }, h('span', {}, pp.segs.join(pp.join)));
    pathParts.set(el, pp);
    if (pathRO) pathRO.observe(el);
    return prefix ? h('span', { class: 'where' }, h('span', { class: 'where-to' }, prefix), el) : el;
  };
  // Morphing put a new path into a kept path element: fit those again.
  function refitPaths() {
    const els = [...refit];
    refit.clear();
    for (const el of els) {
      pathParts.set(el, pathSegs(el.getAttribute('data-path'), el.hasAttribute('data-raw')));
      if (pathRO) pathRO.observe(el);
      fitPath(el);
    }
  }

  // ---- queue ----
  const jobs = new Map();
  const whyText = new Map();
  const openRows = new Set(); // compact rows whose actions are shown on a phone
  // Jobs kept in the queue for a moment so their change can be seen: a
  // finished download shows "Done" before it moves to Finished; a cancelled
  // one turns red before it collapses. id → {kind, job}
  const holds = new Map();
  let rendered = false;
  const STATE = {
    queued: 'Queued', running: 'Downloading', retrying: 'Retrying', paused: 'Paused',
    'paused-disk': 'Waiting for space', 'paused-nodir': 'Folder missing', verifying: 'Verifying',
    done: 'Done', failed: 'Failed', cancelled: 'Cancelled',
  };
  const ACTIVE = ['queued', 'running', 'retrying', 'verifying', 'paused-disk', 'paused-nodir'];
  const FINISHED = ['done', 'cancelled'];
  const isFinished = (j) => FINISHED.includes(j.state);

  // Signed in from this PC's own browser: "Open folder" shows on its screen.
  let atPC = false;

  // Every job action: label, icon, what it does (tooltip), look.
  const ACT = {
    pause: { label: 'Pause', icon: 'pause', tip: 'Stop for now. Keeps what is downloaded; Resume continues from there.' },
    resume: { label: 'Resume', icon: 'play', tip: 'Continue from where it stopped.', cls: 'accent' },
    retry: { label: 'Retry', icon: 'rotate', tip: 'Try this download again.', cls: 'accent' },
    cancel: { label: 'Cancel', icon: 'x', tip: 'Stop this download and delete the partial file.', cls: 'danger' },
    move: { label: 'Move…', icon: 'folderMove', tip: 'Move the file to another folder. rdl suggests that folder next time.' },
    reveal: { label: 'Open folder', icon: 'folderMove', tip: 'Show the file in its folder on this PC. The file is not opened.' },
    why: { label: 'Why here?', icon: 'eye', tip: 'Show why rdl chose this folder.', cls: 'quiet' },
    hidewhy: { label: 'Hide why', icon: 'eyeOff', tip: 'Hide the explanation.', cls: 'quiet' },
    clear: { label: 'Clear', icon: 'broom', tip: 'Clear from the list.' },
    cleardone: { label: 'Clear', icon: 'broom', tip: 'Clear from the list. The file stays where it is.' },
  };
  function actBtn(kind, id, extraCls) {
    const a = ACT[kind];
    return btn({ act: kind, label: a.label, icon: a.icon, tip: a.tip, cls: 'small ' + (a.cls || '') + ' ' + (extraCls || ''), onclick: () => doAct(kind, id) });
  }
  function doAct(kind, id) {
    const j = jobs.get(id);
    if (!j) return;
    if (kind === 'cancel') return cancelJob(id);
    if (kind === 'move') return openBrowse({ title: 'Move ' + j.name, action: 'Move here', start: j.dir, onPick: (p) => act('move', j, [p]) });
    if (kind === 'hidewhy') { whyText.delete(id); return renderQueue(); }
    if (kind === 'clear' || kind === 'cleardone') return act('remove', j);
    return act(kind, j);
  }

  function upsert(j) {
    if (!j || !j.id) return;
    const prev = jobs.get(j.id);
    jobs.set(j.id, j);
    // Finished while on screen: show "Done" in place, then move it.
    if (prev && !isFinished(prev) && j.state === 'done' && !holds.has(j.id) && motionOK()) {
      const li = $('#queue > #job-' + CSS.escape(j.id));
      if (li && li.offsetParent) {
        holds.set(j.id, { kind: 'finish' });
        setTimeout(() => { holds.delete(j.id); renderQueue(); bump($('#nav-finished-count')); }, dur('--dur-done'));
      }
    }
    renderQueue();
  }
  function renderQueue() {
    const list = [...jobs.values()].sort((a, b) => (b.created_at || '').localeCompare(a.created_at || ''));
    const open = [];
    const fin = [];
    for (const j of list) {
      const hold = holds.get(j.id);
      if (hold) open.push(hold.kind === 'cancel' ? hold.job : j);
      else if (isFinished(j)) fin.push(j);
      else open.push(j);
    }
    const entered = reconcile($('#queue'), open, true).concat(reconcile($('#finished'), fin, false));
    if (rendered) for (const el of entered) animateIn(el);
    rendered = true;
    const active = open.filter((j) => ACTIVE.includes(j.state)).length;
    const real = list.filter((j) => !isFinished(j)).length;
    $('#queue-count').textContent = open.length ? String(open.length) : '';
    $('#queue-sub').textContent = active ? active + ' active' : '';
    $('#finished-count').textContent = fin.length ? String(fin.length) : '';
    $('#nav-queue-count').textContent = real ? String(real) : '';
    $('#nav-finished-count').textContent = fin.length ? String(fin.length) : '';
    $('#queue-idle').hidden = open.length > 0 || list.length === 0;
    $('#queue-empty').hidden = list.length > 0;
    $('#finished-empty').hidden = fin.length > 0;
  }
  // Bring a list in line with `arr` (in order): existing rows are updated
  // in place, new rows are returned (to animate in), missing rows collapse.
  function reconcile(listEl, arr, inQueue) {
    const have = new Map();
    for (const li of listEl.children) if (!li.classList.contains('leaving')) have.set(li.id, li);
    const keep = new Set();
    const entered = [];
    let prev = null;
    for (const j of arr) {
      const id = 'job-' + j.id;
      const fresh = jobEl(j, inQueue);
      let el = have.get(id);
      if (el) { morph(el, fresh); refitPaths(); } else { el = fresh; entered.push(el); }
      keep.add(id);
      let want = prev ? prev.nextSibling : listEl.firstChild;
      while (want && want !== el && want.classList.contains('leaving')) want = want.nextSibling;
      if (want !== el) listEl.insertBefore(el, want);
      prev = el;
    }
    for (const [id, li] of have) if (!keep.has(id)) leave(li);
    return entered;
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
    if (!r.ok) {
      toast(r.message, true);
      // The file may have vanished since the list loaded: re-read the job so the row says "File missing".
      if (name === 'move' || name === 'why') { const s = await cmd('status', [j.id]); if (s.ok) upsert(s.data); }
      return r;
    }
    if (name === 'remove') { jobs.delete(j.id); whyText.delete(j.id); openRows.delete(j.id); renderQueue(); }
    else if (name === 'reveal') toast(r.message);
    else if (name === 'why') { whyText.set(j.id, r.data || {}); renderQueue(); }
    else if (name === 'move') { upsert(r.data); toast('Moved to ' + relPath(r.data.dir) + '. rdl will suggest that folder next time.'); }
    else { const s = await cmd('status', [j.id]); if (s.ok) upsert(s.data); }
    return r;
  }

  // Cancel: the row turns red for a moment, then collapses; the job then
  // shows under Finished as "Cancelled".
  async function cancelJob(id) {
    const j = jobs.get(id);
    if (!j || holds.has(id)) return;
    holds.set(id, { kind: 'cancel', job: j });
    renderQueue();
    const t0 = performance.now();
    const r = await cmd('cancel', [id]);
    if (!r.ok) { holds.delete(id); renderQueue(); toast(r.message, true); return; }
    const wait = Math.max(0, dur('--dur-slow') * 1.5 - (performance.now() - t0));
    setTimeout(async () => {
      const s = await cmd('status', [id]);
      holds.delete(id);
      if (s.ok) jobs.set(id, s.data);
      renderQueue();
    }, wait);
  }

  function jobEl(j, inQueue) {
    const hold = holds.get(j.id);
    const st = j.state;
    const size = j.expected_size;
    const gone = st === 'done' && !!j.file_missing; // finished, but the file was deleted or moved away
    const done = st === 'done' && !gone;
    const where = j.final_path || j.dir || '';
    const pill = gone ? h('span', { class: 'pill missing', 'data-tip': 'The file is no longer where rdl saved it.' }, 'File missing')
      : h('span', { class: 'pill ' + st }, done ? icon('check') : null, STATE[st] || st);

    const msgs = [];
    if (j.error && (st === 'failed' || st === 'retrying' || st.startsWith('paused-'))) msgs.push(h('p', { class: 'job-msg error' }, j.error));
    if (j.notice && !isFinished(j)) msgs.push(h('p', { class: 'job-msg notice' }, j.notice));
    const w = whyText.get(j.id);
    if (w) msgs.push(h('p', { class: 'job-why' }, (w.reason || 'No suggestion was used: the folder was chosen directly, or it is the default folder.')));

    const actions = [];
    if (!hold) {
      if (ACTIVE.includes(st)) actions.push(actBtn('pause', j.id), actBtn('cancel', j.id));
      if (st === 'paused') actions.push(actBtn('resume', j.id), actBtn('cancel', j.id));
      if (st === 'failed') actions.push(actBtn('retry', j.id));
      if (done && atPC) actions.push(actBtn('reveal', j.id));
      if (done) actions.push(actBtn('move', j.id));
      if (where && !gone) actions.push(actBtn(w ? 'hidewhy' : 'why', j.id));
      if (done || gone || st === 'failed' || st === 'cancelled') actions.push(actBtn(done ? 'cleardone' : 'clear', j.id));
    }
    const actionsEl = actions.length ? h('div', { class: 'job-actions' }, ...actions) : null;

    if (isFinished(j) && !inQueue) {
      const open = openRows.has(j.id);
      // Toggled in place (not re-rendered) so keyboard focus stays on "⋯";
      // Tab then reaches the actions, Escape closes them again.
      const setOpen = (li, on) => {
        if (on) openRows.add(j.id); else openRows.delete(j.id);
        li.classList.toggle('open', on);
        li.querySelector('.more-btn').setAttribute('aria-expanded', String(on));
      };
      const more = h('button', { type: 'button', class: 'btn small icon-only more-btn', 'data-act': 'more', 'aria-expanded': String(open),
        'aria-label': 'Actions for ' + (j.name || 'this download'), 'data-tip': 'Show Move, Why here? and Clear', 'data-tip-title': 'Actions',
        onclick: (e) => setOpen(e.currentTarget.closest('li'), !openRows.has(j.id)) }, icon('more'));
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

    const pct = done ? 100 : size > 0 ? Math.min(100, (j.downloaded / size) * 100) : -1;
    const barState = done ? 'done' : st === 'paused' || st === 'paused-disk' || st === 'paused-nodir' ? 'paused' : st;
    const bar = h('div', { class: 'bar ' + barState + (pct < 0 && st === 'running' ? ' indeterminate' : ''), role: 'progressbar',
      'aria-label': 'Progress', 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': pct >= 0 ? Math.round(pct) : undefined }, h('span'));
    if (pct >= 0) bar.firstChild.style.width = pct.toFixed(1) + '%';
    else bar.firstChild.style.width = st === 'running' ? '100%' : '0%';

    const rate = [];
    if (st === 'running' && j.kind === 'torrent') {
      if (j.torrent_state === 'metadata') rate.push('getting the file list from peers');
      else if (j.torrent_state && j.torrent_state !== 'downloading') rate.push(j.torrent_state);
      rate.push((j.peers || 0) + (j.peers === 1 ? ' peer' : ' peers'));
    }
    if (st === 'running' && j.host_wait) rate.push('waiting for a free connection to the site');
    if (st === 'running' && j.speed > 0) rate.push(bytes(j.speed) + '/s');
    if (st === 'running' && j.eta > 0) rate.push(duration(j.eta) + ' left');
    if (st === 'retrying' && j.next_retry) {
      const s = (Date.parse(j.next_retry) - Date.now()) / 1000;
      if (s > 0) rate.push('next try in ' + duration(s));
    }
    let amount;
    if (j.kind === 'git') amount = 'Git clone';
    else if (j.kind === 'torrent' && !done) amount = (size > 0 ? bytes(j.downloaded) + ' of ' + bytes(size) + ' · ' + Math.floor(pct) + '%' : 'torrent') + ' · ' + (j.torrent_client || 'torrent client');
    else if (done) amount = bytes(size > 0 ? size : j.downloaded) + ' · done';
    else amount = size > 0 ? bytes(j.downloaded) + ' of ' + bytes(size) + ' · ' + Math.floor(pct) + '%' : bytes(j.downloaded);

    const cls = 'job' + (hold && hold.kind === 'finish' ? ' finishing' : '') + (hold && hold.kind === 'cancel' ? ' cancelling' : '');
    return h('li', { class: cls, id: 'job-' + j.id },
      kindIcon(fileKind(j), hold && hold.kind === 'finish' ? 'done' : ''),
      h('div', { class: 'job-body' },
        h('div', { class: 'job-top' }, ell(j.name || j.url, 'job-name'), pill),
        st === 'failed' ? null : h('div', { class: 'progress' }, bar, rate.length ? h('span', { class: 'rate' }, rate.join(' · ')) : null),
        h('div', { class: 'job-meta' }, h('span', {}, amount), where ? pathEl(where, 'to') : null),
        ...msgs,
        actionsEl));
  }

  // ---- live events ----
  let es = null;
  function setLive(on) {
    $('#live').classList.toggle('on', on);
    $('#live-dot').classList.toggle('on', on);
    $('#live-text').textContent = on ? 'Live' : 'Reconnecting…';
    $('#live-dot').title = on ? 'Live updates on' : 'Reconnecting…';
  }
  function connect() {
    if (es) es.close();
    es = new EventSource('/v1/events');
    es.addEventListener('open', () => { setLive(true); refresh(); loadPower(); });
    es.addEventListener('error', () => {
      setLive(false);
      if (es.readyState === EventSource.CLOSED) setTimeout(() => session().then(connect).catch(() => {}), 3000);
    });
    es.addEventListener('removed', (e) => {
      try {
        const ev = JSON.parse(e.data);
        if (ev.job && jobs.delete(ev.job.id)) renderQueue();
      } catch (err) { /* ignore a bad event */ }
    });
    es.addEventListener('power', (e) => {
      try { renderPower(JSON.parse(e.data).power); } catch (err) { /* ignore a bad event */ }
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

  // ---- power: "when done" and the countdown banner ----
  const powerNames = { sleep: 'sleep', hibernate: 'hibernate', shutdown: 'shut down' };
  let lastPower = null;
  function renderPower(st) {
    if (!st) return;
    const prev = lastPower;
    lastPower = st;
    const whenDone = (st.state === 'armed' || st.state === 'countdown') && st.reason === 'when-done';
    for (const sel of document.querySelectorAll('.when-select')) sel.value = whenDone ? st.action : 'nothing';
    const b = $('#power-banner');
    const verb = powerNames[st.action] || st.action;
    if (st.state === 'countdown') {
      b.className = 'power-banner counting';
      $('#power-title').textContent = 'The PC will ' + verb + ' in ' + st.remaining + ' s';
      $('#power-sub').textContent = st.reason === 'when-done' ? 'Every download is finished.' : 'Asked by ' + st.by + '.';
      $('#power-count').textContent = st.remaining;
      $('#power-cancel-label').textContent = 'Cancel';
      $('#power-cancel').setAttribute('aria-label', 'Cancel: the PC will not ' + verb);
      b.hidden = false;
    } else if (st.state === 'armed') {
      b.className = 'power-banner armed';
      $('#power-title').textContent = 'When downloads finish: ' + verb;
      $('#power-sub').textContent = st.message;
      $('#power-cancel-label').textContent = 'Turn off';
      $('#power-cancel').setAttribute('aria-label', 'Turn off: do nothing when downloads finish');
      b.hidden = false;
    } else {
      b.hidden = true;
      const wasPending = prev && (prev.state === 'countdown' || prev.state === 'armed' || prev.state === 'running');
      if (st.state === 'running') toast(st.message, false);
      else if (wasPending && st.message) toast(st.message, st.state === 'failed');
      else if (st.state === 'failed') toast(st.message, true);
    }
  }
  async function loadPower() {
    const r = await cmd('power', ['status']);
    if (r.data) renderPower(r.data);
  }
  async function setWhenDone(v) {
    const r = await cmd('when-done', [v]);
    if (!r.ok) toast(r.message, true);
    if (r.data) renderPower(r.data);
    else loadPower();
  }
  function setupPower() {
    for (const sel of document.querySelectorAll('.when-select')) sel.addEventListener('change', () => setWhenDone(sel.value));
    $('#power-cancel').addEventListener('click', async () => {
      const r = await cmd('cancel-power');
      if (!r.ok) toast(r.message, true);
      if (r.data) renderPower(r.data);
    });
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
      if (p.kind === 'torrent' && p.torrent) f.push(fact('Client', p.torrent.client || 'off (rdl torrent setup)', p.torrent.client ? 'good' : ''));
      else if (p.kind !== 'git') f.push(fact('Resumable', p.can_resume ? 'yes' : 'no', p.can_resume ? 'good' : '', p.resumable));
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

  // The probe opens under the link bar (height animates), and folds away.
  function openProbe() {
    const wrap = $('#probe-wrap');
    if (!wrap.hidden) return;
    wrap.hidden = false;
    $('#adder').classList.add('open');
    if (motionOK()) wrap.animate([{ height: '0px', opacity: 0 }, { height: wrap.offsetHeight + 'px', opacity: 1 }], { duration: dur('--dur'), easing: ease() });
  }
  function closeProbe() {
    const wrap = $('#probe-wrap');
    if (wrap.hidden) return;
    const done = () => { wrap.hidden = true; $('#adder').classList.remove('open'); if (!pending) fill($('#probe')); };
    if (!motionOK()) { done(); return; }
    const a = wrap.animate([{ height: wrap.offsetHeight + 'px', opacity: 1 }, { height: '0px', opacity: 0 }], { duration: dur('--dur'), easing: easeIO() });
    a.onfinish = done;
  }
  const closeBtn = (label) => btn({ act: 'close', label, icon: 'x', tip: 'Close this without downloading anything.', cls: 'small quiet', onclick: clearAdd });

  function renderProbe() {
    const box = $('#probe');
    const p = pending;
    if (!p) { closeProbe(); return; }
    if (p.loading) { fill(box, h('p', { class: 'muted' }, 'Checking the link…')); openProbe(); return; }
    if (p.error) {
      fill(box, h('div', { class: 'probe-head' }, h('h3', {}, 'Can’t download this link'), closeBtn('Close')), h('p', { class: 'error' }, p.error));
      openProbe();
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
        s.is_parent ? h('span', { class: 'chev', 'aria-hidden': 'true' }, 'open', icon('chevRight')) : null));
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
      h('div', { class: 'probe-head' }, ell(title, '', 'h3'), closeBtn('Cancel')),
      h('div', { class: 'facts' }, ...probeFacts(r)),
      notes.length ? h('div', { class: 'notes' }, ...notes) : null,
      contentsEl(r.contents),
      h('div', {}, h('p', { class: 'label' }, 'Save to'), h('div', { class: 'choices' }, ...choices),
        h('p', { class: 'hint' }, 'Suggestions come from where you saved similar links. rdl learns from your choice.')),
      allBox,
      h('div', { class: 'picker-actions' },
        p.choice ? h('span', { class: 'muted small path-wrap' }, pathEl(p.choice.path, 'to')) : h('span', { class: 'muted small' }, 'Pick a folder'),
        btn({ id: 'download-btn', act: 'download', label: 'Download', icon: 'download', cls: 'primary', disabled: !can || undefined,
          tip: 'Start downloading into the chosen folder. It keeps going when you close this page.', onclick: download })),
    );
    openProbe();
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
    const b = $('#download-btn');
    b.disabled = true;
    const kind = r.type ? r.type.kind : '';
    const common = { to: p.choice.path, reason: p.choice.reason, kind };
    if (r.kind === 'torrent') common.as = 'torrent';
    let urls = [[p.url, { sha256: r.sha256, size: r.kind === 'file' && r.size > 0 && !r.encoding ? r.size : '' }]];
    if (r.kind === 'folder') urls = r.contents.entries.filter((e) => !e.dir && e.url).map((e) => [e.url, {}]);
    let ok = 0;
    let failed = 0;
    let last = null;
    for (const [u, extra] of urls) {
      const res = await cmd('add', [u], Object.assign({}, common, extra));
      if (res.ok) { ok++; last = res.data; upsert(res.data); } else { failed++; toast(res.message, true); }
    }
    if (ok && failed) toast(ok + ' added, ' + failed + ' failed', true);
    if (ok) {
      const site = (() => { try { return new URL(p.url).hostname.replace(/^www\./, ''); } catch (e) { return ''; } })();
      if (!failed) toast((ok > 1 ? ok + ' downloads' : last.name) + ' → ' + p.choice.label + '. rdl will suggest this folder for ' + (site ? site + ' ' : '') + 'links like this.');
      $('#link').value = '';
      clearAdd();
      if (document.body.dataset.view !== 'downloads') show('downloads');
      refresh();
    } else {
      b.disabled = false;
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
    if (!items.length) items.push(h('li', { class: 'empty-row' }, cur ? 'No subfolders here yet. Use “New folder” or save here.' : 'No save folders. Add one in Setup → Save folders (Browse…) at the PC, or: rdl roots add <folder>'));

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
      body.push(h('div', { class: 'row' }, inp, btn({ act: 'create', label: 'Create', icon: 'plus', tip: 'Create this folder here and open it.', onclick: make })));
      setTimeout(() => inp.focus(), 0);
    }
    const acts = [];
    if (cur) {
      acts.push(btn({ act: 'mkdir', label: 'New folder', icon: 'folderPlus', tip: 'Make a new folder inside this one.', onclick: () => { b.mkdir = !b.mkdir; renderBrowse(); } }));
      if (b.opts.parents && b.stack.length > 1) {
        const isParent = b.parents.includes(cur.path);
        acts.push(btn({ act: 'parent', label: isParent ? 'Unmark parent' : 'Mark as parent', icon: 'layers',
          tip: isParent ? 'Show this folder’s subfolders as separate suggestions again.' : 'Suggest this folder as one entry; pick a subfolder when you save.',
          onclick: async () => {
            const r = await cmd('parent', [isParent ? 'remove' : 'add', cur.path]);
            toast(r.message, !r.ok);
            loadBrowse(); loadFolders();
          } }));
      }
    }
    if (cur && b.opts.onPick) {
      acts.push(btn({ act: 'pick', label: b.opts.action || 'Choose', icon: 'check', cls: 'primary', tip: 'Use the folder shown here.',
        onclick: () => { $('#picker-dialog').close(); b.opts.onPick(cur.path); } }));
    }
    if (!cur && !b.opts.start) body.push(h('p', { class: 'muted small' }, 'Want a folder or drive that isn\u2019t listed? ', h('a', { href: '#setup', onclick: () => { $('#picker-dialog').close(); show('setup'); } }, 'Add it in Setup → Save folders (Browse…)'), ' at the PC.'));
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
      btn({ act: 'browse', label: 'Browse', icon: 'folderOpen', cls: 'small', tip: 'Look inside, make folders, mark parents.',
        onclick: () => openBrowse({ title: x.label, start: x.path, rootLabel: x.label, parents: true }) })));
    for (const pp of parents) {
      rows.push(h('li', {}, h('span', { class: 'text' }, ell(base(pp) + ' ▸', 'name'), h('span', { class: 'path' }, pathEl(pp, '', true))), h('span', { class: 'tag' }, 'parent'),
        btn({ act: 'unmark', label: 'Unmark', icon: 'x', cls: 'small', tip: 'Stop treating this folder as a parent. Nothing is deleted.',
          onclick: async () => { const r = await cmd('parent', ['remove', pp]); toast(r.message, !r.ok); loadFolders(); } })));
    }
    if (!rows.length) rows.push(h('li', {}, h('span', { class: 'muted' }, 'No save folders yet. Add one in Setup → Save folders (Browse…) at the PC, or: rdl roots add <folder>')));
    fill($('#folders'), ...rows);
    const disks = (d.ok ? d.data || [] : []).map((x) => {
      const used = x.total ? 1 - x.free / x.total : 0;
      const m = h('div', { class: 'meter', role: 'meter', 'aria-label': 'Used space', 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': Math.round(used * 100) }, h('span'));
      m.firstChild.style.width = (used * 100).toFixed(1) + '%';
      return h('li', {}, h('span', { class: 'text' }, ell(x.folder, 'name'), h('span', { class: 'path' }, bytes(x.free) + ' free of ' + bytes(x.total)), m));
    });
    fill($('#disks'), ...(disks.length ? disks : [h('li', {}, h('span', { class: 'muted' }, 'No disk information.'))]));
  }

  // ---- setup view (task 10) ----
  // The server decides, per request, whether this page is used at the PC
  // (status.at_pc) and refuses every change from anywhere else. Away from
  // the PC the page only shows the state; hiding the controls is a
  // courtesy, not the protection.
  let pairShown = null;
  const TORRENT_URLS = { qbittorrent: 'http://127.0.0.1:8080', transmission: 'http://127.0.0.1:9091/transmission/rpc', aria2: 'http://127.0.0.1:6800/jsonrpc' };
  const pillEl = (text, kind) => h('span', { class: 'pill ' + (kind || '') }, text);
  const field = (label, input, hint) => h('label', { class: 'field' }, h('span', { class: 'label' }, label), input, hint ? h('span', { class: 'hint' }, hint) : null);
  const facts = (...pairs) => h('div', { class: 'facts' }, ...pairs.map(([k, v]) => h('span', { class: 'fact' }, k, h('b', {}, String(v)))));
  const remoteNote = () => h('p', { class: 'setup-remote' }, icon('lock'), 'Change this at the PC.');
  async function copyText(text) {
    try { await navigator.clipboard.writeText(text); toast('Copied.'); } catch (e) { toast('Could not copy: select the text and copy it yourself.', true); }
  }
  function copyBox(text, what) {
    return h('div', { class: 'copy-box' }, h('code', { class: 'copy-text' }, text),
      btn({ act: 'copy', label: 'Copy', icon: 'copy', cls: 'small', tip: 'Copy ' + what + ' to the clipboard.', onclick: () => copyText(text) }));
  }
  function setupSec(id, title, pill, ...kids) {
    return h('section', { class: 'group setup-sec', id: 'setup-' + id },
      h('h2', { class: 'group-head' }, h('span', { class: 'group-title' }, title), pill),
      h('div', { class: 'setup-body' }, ...kids));
  }
  async function setupAct(action, args, flags) {
    const r = await cmd('setup', [action, ...(args || [])], flags);
    toast(r.message, !r.ok);
    if (r.ok) await loadSetup();
    return r;
  }
  const pw = (id, placeholder, auto) => h('input', { type: 'password', id, placeholder, autocomplete: auto || 'new-password' });
  const txt = (id, value, placeholder) => h('input', { type: 'text', id, value: value || '', placeholder: placeholder || '', autocomplete: 'off', spellcheck: 'false' });

  function webSec(st, at) {
    const w = st.web;
    const kids = [h('p', { class: 'hint' }, 'Use rdl from your phone through a private tunnel such as Tailscale. Tunnels only work once a password is set.')];
    if (!at) {
      kids.push(facts(['Password', w.password_set ? 'set' : 'not set'], ['Tunnel names', w.hosts_count]), remoteNote());
    } else {
      const p1 = pw('web-pw1', 'At least 10 characters');
      const p2 = pw('web-pw2', 'The same again');
      const hosts = txt('web-hosts', (w.hosts || []).join(', '), 'mypc.tail1234.ts.net');
      kids.push(
        h('div', { class: 'setup-row' }, field('New remote access password', p1), field('Again', p2)),
        h('div', { class: 'row wrap-row' },
          btn({ act: 'web-password', label: 'Save password', icon: 'key', cls: 'primary', tip: 'Store the password (only a salted hash is kept). It works at once.',
            onclick: async () => {
              if (p1.value !== p2.value) { toast('The two passwords differ; nothing changed.', true); return; }
              const v = p1.value;
              p1.value = ''; p2.value = '';
              await setupAct('web-password', [], { password: v });
            } }),
          w.password_set ? btn({ act: 'web-password-clear', label: 'Remove password', icon: 'x', cls: 'danger', tip: 'Only this PC can connect afterwards; tunnels are refused.',
            onclick: () => setupAct('web-password-clear') }) : null),
        field('Tailscale host name', hosts, 'Your PC\u2019s name in Tailscale (tailscale serve status shows it). Several: separate with commas.'),
        h('div', { class: 'row wrap-row' },
          btn({ act: 'web-hosts', label: 'Save host name', icon: 'check', tip: 'Let rdl answer to this name. Applies after rdl restarts.',
            onclick: () => setupAct('web-hosts', hosts.value.split(/[\s,]+/).filter(Boolean)) })),
        h('p', { class: 'label' }, 'Then run this once on the PC'),
        copyBox(w.tailscale_cmd, 'the tailscale serve command'),
        h('p', { class: 'hint' }, 'Never use tailscale funnel: it puts the page on the whole internet.'));
    }
    return setupSec('web', 'Web & phone access', w.password_set ? pillEl('Password set', 'done') : pillEl('No password'), ...kids);
  }

  function telegramSec(st, at) {
    const tg = st.telegram;
    const pill = tg.running ? pillEl('Running', 'done') : tg.token_set ? pillEl('Restart needed', 'paused') : pillEl('Off');
    const kids = [h('p', { class: 'hint' }, 'Add downloads by sending links to your own Telegram bot. Make one with @BotFather (/newbot) and paste its token here.')];
    if (!at) {
      kids.push(facts(['Bot token', tg.token_set ? 'set' : 'not set'], ['Paired accounts', tg.paired_count]), remoteNote());
      return setupSec('telegram', 'Telegram', pill, ...kids);
    }
    const tok = pw('tg-token', tg.token_set ? 'A token is saved; paste a new one to replace it' : '123456789:AA…', 'off');
    kids.push(field('Bot token', tok),
      h('div', { class: 'row wrap-row' },
        btn({ act: 'telegram-token', label: 'Save token', icon: 'key', cls: 'primary', tip: 'Check the token with Telegram and store it (only your account can read it).',
          onclick: async () => { const v = tok.value; tok.value = ''; await setupAct('telegram-token', [], { token: v }); } }),
        tg.token_set ? btn({ act: 'telegram-disable', label: 'Turn off', icon: 'power', cls: 'danger', tip: 'Stop the bot and delete its token. Paired accounts are kept.',
          onclick: () => setupAct('telegram-disable') }) : null));
    const role = h('select', { class: 'select', id: 'tg-role', 'aria-label': 'Pair as' }, h('option', { value: 'user' }, 'as a user'), h('option', { value: 'owner' }, 'as the owner'));
    kids.push(h('p', { class: 'label' }, 'Pair a Telegram account'),
      h('div', { class: 'row wrap-row' }, role,
        btn({ act: 'telegram-pair', label: 'Make pairing code', icon: 'plus', disabled: !tg.running,
          tip: tg.running ? 'A one-time code you send to your bot. It works once, for 5 minutes.' : 'The bot isn\u2019t running yet: save a token, then restart rdl.',
          onclick: async () => {
            const r = await cmd('setup', ['telegram-pair'], { role: role.value });
            if (!r.ok) { toast(r.message, true); return; }
            pairShown = r.data;
            loadSetup();
          } })));
    if (pairShown && new Date(pairShown.expires) > new Date()) {
      kids.push(h('div', { class: 'pair-code', id: 'pair-code' },
        h('p', { class: 'hint' }, 'Send this message to your bot in Telegram:'),
        h('p', { class: 'pair-cmd' }, pairShown.command),
        h('div', { class: 'row wrap-row' }, btn({ act: 'copy', label: 'Copy', icon: 'copy', cls: 'small', tip: 'Copy the /pair message.', onclick: () => copyText(pairShown.command) }),
          h('span', { class: 'hint' }, 'Works once, until ' + new Date(pairShown.expires).toLocaleTimeString() + ', as ' + pairShown.role + '. Restarting rdl cancels it.'))));
    }
    const rows = (tg.paired || []).map((u) => h('li', {},
      h('span', { class: 'text' }, ell(u.name || ('Telegram ' + u.id), 'name'), h('span', { class: 'path' }, 'id ' + u.id + ' · paired ' + new Date(u.paired).toLocaleDateString())),
      h('span', { class: 'tag' }, u.role),
      btn({ act: 'unpair', label: 'Remove', icon: 'x', cls: 'small', tip: 'This account can no longer use the bot. It works at once.', onclick: () => setupAct('telegram-unpair', [u.id]) })));
    kids.push(h('p', { class: 'label' }, 'Paired accounts'),
      rows.length ? h('ul', { class: 'rows list setup-items' }, ...rows) : h('p', { class: 'hint' }, 'Nobody is paired yet.'));
    return setupSec('telegram', 'Telegram', pill, ...kids);
  }

  function torrentSec(st, at) {
    const t = st.torrent;
    const pill = !t.enabled ? pillEl('Off') : t.connected ? pillEl('Connected', 'done') : pillEl('Not connected', 'failed');
    const kids = [h('p', { class: 'hint' }, 'rdl hands magnet links and .torrent files to the torrent client you already run (its Web UI or RPC must be on). You are responsible for what you download.')];
    if (!at) {
      kids.push(facts(['Client', t.enabled ? t.name : 'none'], ['Password', t.password_set ? 'set' : 'not set']), remoteNote());
      return setupSec('torrent', 'Torrents', pill, ...kids);
    }
    const client = h('select', { class: 'select', id: 'tor-client' }, ...Object.keys(TORRENT_URLS).map((k) => h('option', { value: k }, { qbittorrent: 'qBittorrent', transmission: 'Transmission', aria2: 'aria2' }[k])));
    client.value = t.enabled ? t.client : 'qbittorrent';
    const addr = txt('tor-url', t.enabled ? t.address : '', TORRENT_URLS[client.value]);
    const user = txt('tor-user', t.user || '', 'empty if none');
    const pass = pw('tor-pass', t.password_set ? 'Saved; leave empty to keep it' : 'empty if none', 'off');
    client.addEventListener('change', () => { addr.placeholder = TORRENT_URLS[client.value]; });
    const flags = () => ({ client: client.value, url: addr.value.trim(), user: user.value.trim(), password: pass.value, 'keep-password': t.password_set && !pass.value ? 'yes' : '' });
    kids.push(h('div', { class: 'setup-row' }, field('Client', client), field('Address', addr)),
      h('div', { class: 'setup-row' }, field('User name', user), field(client.value === 'aria2' ? 'RPC secret' : 'Password', pass)),
      h('div', { class: 'row wrap-row' },
        btn({ act: 'torrent-test', label: 'Test connection', icon: 'plug', tip: 'Ask the client if it answers with these settings. Nothing is saved.',
          onclick: async () => { const r = await cmd('setup', ['torrent-test'], flags()); toast(r.message, !r.ok); } }),
        btn({ act: 'torrent-save', label: 'Save', icon: 'check', cls: 'primary', tip: 'Test the connection, then save (the password in its own file, readable only by you).',
          onclick: async () => { const f = flags(); pass.value = ''; await setupAct('torrent-save', [], f); } }),
        t.enabled ? btn({ act: 'torrent-disable', label: 'Turn off', icon: 'power', cls: 'danger', tip: 'Stop sending torrents to the client and delete the stored password.',
          onclick: () => setupAct('torrent-disable') }) : null));
    if (t.enabled && !t.connected && t.error) kids.push(h('p', { class: 'warn' }, t.error));
    return setupSec('torrent', 'Torrents', pill, ...kids);
  }

  function networkSec(st, at) {
    const n = st.network;
    const pill = n.segments_per_file > 1 || n.interfaces !== 'off' ? pillEl('On', 'done') : pillEl('Off');
    const kids = [h('p', { class: 'hint' }, 'Download one file over several connections at once, and use Wi-Fi and Ethernet together. Some sites limit connections; 4 is a good start.')];
    if (!at) {
      kids.push(facts(['Connections per file', n.segments_per_file], ['Network adapters', n.interfaces]), remoteNote());
      return setupSec('network', 'Faster downloads', pill, ...kids);
    }
    const seg = h('select', { class: 'select', id: 'net-segments', 'aria-label': 'Connections per file' }, ...Array.from({ length: 16 }, (_, i) => h('option', { value: i + 1 }, String(i + 1))));
    seg.value = String(n.segments_per_file);
    kids.push(h('div', { class: 'row wrap-row' }, h('span', { class: 'label inline' }, 'Connections per file'), seg,
      btn({ act: 'segments', label: 'Save', icon: 'check', tip: 'Applies after rdl restarts.', onclick: () => setupAct('segments', [seg.value]) })));
    let mode = n.interfaces || 'off';
    const radios = [['off', 'Let the system choose (off)'], ['auto', 'Every adapter with internet (auto)'], ['list', 'Only the adapters I tick']].map(([v, label]) =>
      h('label', { class: 'check' }, h('input', { type: 'radio', name: 'net-mode', value: v, checked: mode === v, onchange: () => { mode = v; syncBoxes(); } }), h('span', {}, label)));
    const boxes = (n.adapters || []).map((a) => {
      const notes = [a.addr, a.up ? '' : 'down', a.internet ? '' : 'no internet', a.tunnel ? 'VPN' : '', a.metered ? 'metered' : '', a.used ? 'used by rdl' : ''].filter(Boolean).join(' · ');
      const cb = h('input', { type: 'checkbox', value: a.name, checked: (n.names || []).includes(a.name) });
      return h('label', { class: 'check' }, cb, h('span', { class: 'text' }, h('span', {}, a.name), h('span', { class: 'hint' }, notes)));
    });
    const boxList = h('div', { class: 'adapters' }, ...(boxes.length ? boxes : [h('p', { class: 'hint' }, 'No network adapters found.')]));
    function syncBoxes() { for (const cb of boxList.querySelectorAll('input')) cb.disabled = mode !== 'list'; }
    syncBoxes();
    kids.push(h('fieldset', { class: 'radios' }, h('legend', { class: 'label' }, 'Network adapters'), ...radios), boxList,
      h('div', { class: 'row wrap-row' }, btn({ act: 'interfaces', label: 'Save adapters', icon: 'check', tip: 'Applies after rdl restarts. A VPN is only used when you tick it.',
        onclick: () => {
          const names = [...boxList.querySelectorAll('input:checked')].map((x) => x.value);
          if (mode === 'list' && !names.length) { toast('Tick at least one adapter.', true); return; }
          setupAct('interfaces', mode === 'list' ? names : [mode]);
        } })));
    return setupSec('network', 'Faster downloads', pill, ...kids);
  }

  function folderList(which, paths, addLabel, tip) {
    const rows = paths.map((p) => h('li', {}, h('span', { class: 'text' }, ell(base(p) || p, 'name'), h('span', { class: 'path' }, ell(p, ''))),
      btn({ act: which + '-remove', label: 'Remove', icon: 'x', cls: 'small', tip: 'Take it off the list. Nothing on disk is deleted.', onclick: () => setupAct(which + '-remove', [p]) })));
    const inp = txt(which + '-new', '', which === 'roots' ? 'Full path, e.g. D:\\Downloads or /home/me/Downloads' : 'Full path of a folder rdl must never write to');
    const pick = btn({ act: which + '-browse', label: 'Browse…', icon: 'folderOpen', tip: 'Look through this PC\u2019s drives and folders and pick one.',
      onclick: () => openSystemBrowse({ title: which === 'roots' ? 'Pick a save folder' : 'Pick a folder to block', action: addLabel,
        onPick: (path) => setupAct(which + '-add', [path]) }) });
    return [rows.length ? h('ul', { class: 'rows list setup-items' }, ...rows) : h('p', { class: 'hint' }, 'None yet.'),
      h('div', { class: 'add-row' }, inp, pick, btn({ act: which + '-add', label: addLabel, icon: 'plus', tip, onclick: () => { if (inp.value.trim()) setupAct(which + '-add', [inp.value.trim()]); } }))];
  }

  // Browse every drive and folder on this PC. The server only answers this
  // at the PC itself (like every setup change), so a phone or tunnel never
  // gets here: it has no Setup buttons and the server refuses the call.
  let sysBrowse = null; // {opts, path, parent, up, dirs, mkdir}
  async function openSystemBrowse(opts) {
    const dlg = $('#picker-dialog');
    $('#picker-title').textContent = opts.title;
    sysBrowse = { opts, path: '', parent: '', up: false, dirs: [], mkdir: false };
    if (!dlg.open) dlg.showModal();
    await loadSystemBrowse('');
  }

  async function loadSystemBrowse(path, newName) {
    const r = await cmd('setup', ['browse', path], newName ? { new: newName } : {});
    if (!r.ok || !r.data) { toast(r.message || 'Can\u2019t open that folder.', true); if (!sysBrowse.dirs.length && !sysBrowse.path) fill($('#picker-body')); else renderSystemBrowse(); return; }
    Object.assign(sysBrowse, { path: r.data.path || '', parent: r.data.parent || '', up: !!r.data.up, dirs: r.data.dirs || [], mkdir: false });
    renderSystemBrowse();
  }

  function renderSystemBrowse() {
    const b = sysBrowse;
    const items = b.dirs.map((d) => h('li', {}, h('button', { type: 'button', title: d.path, onclick: () => loadSystemBrowse(d.path) }, folderIcon(), ell(d.name))));
    if (!items.length) items.push(h('li', { class: 'empty-row' }, b.path ? 'No subfolders here. Use “New folder” or choose this one.' : 'No drives found.'));
    const body = [h('ul', { class: 'browse' }, ...items)];
    const top = [];
    if (b.path) top.push(btn({ act: 'up', label: b.parent ? 'Up' : 'All drives', icon: 'folderOpen', cls: 'small', tip: 'Go one level up.',
      onclick: () => loadSystemBrowse(b.parent) }));
    if (b.path && b.mkdir) {
      const inp = h('input', { type: 'text', placeholder: 'New folder name', 'aria-label': 'New folder name', maxlength: 120 });
      const make = () => { const n = inp.value.trim(); if (n) loadSystemBrowse(b.path, n); };
      inp.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); make(); } });
      body.push(h('div', { class: 'row' }, inp, btn({ act: 'create', label: 'Create', icon: 'plus', tip: 'Create this folder here and open it.', onclick: make })));
      setTimeout(() => inp.focus(), 0);
    }
    const acts = [];
    if (b.path) {
      acts.push(btn({ act: 'mkdir', label: 'New folder', icon: 'folderPlus', tip: 'Make a new folder inside this one.', onclick: () => { b.mkdir = !b.mkdir; renderSystemBrowse(); } }));
      acts.push(btn({ act: 'pick', label: b.opts.action || 'Choose', icon: 'check', cls: 'primary', tip: 'Use the folder shown here.',
        onclick: () => { $('#picker-dialog').close(); b.opts.onPick(b.path); } }));
    }
    body.unshift(h('nav', { class: 'crumbs', 'aria-label': 'Folder path' }, ...top, h('span', { class: 'muted small path-wrap' }, b.path ? pathEl(b.path) : 'This PC: pick a drive')));
    body.push(h('div', { class: 'picker-actions' }, h('span', { class: 'muted small' }, 'Only you, at this PC, can browse here.'), h('div', { class: 'row wrap-row' }, ...acts)));
    fill($('#picker-body'), ...body);
  }

  function foldersSec(st, at) {
    const f = st.folders;
    const kids = [h('p', { class: 'hint' }, 'rdl only saves inside save folders. Blocked folders are never written to, even inside a save folder.')];
    if (!at) {
      kids.push(facts(['Save folders', f.roots_count], ['Blocked folders', f.deny_count]), remoteNote());
    } else {
      kids.push(h('p', { class: 'label' }, 'Save folders'), ...folderList('roots', f.roots || [], 'Add folder', 'The folder must exist. Applies after rdl restarts.'),
        h('p', { class: 'label' }, 'Blocked folders'), ...folderList('deny', f.deny || [], 'Block folder', 'rdl never writes here. Applies after rdl restarts.'));
    }
    return setupSec('folders', 'Save folders', pillEl(f.roots_count + ' save folder' + (f.roots_count === 1 ? '' : 's'), f.roots_count ? 'done' : 'failed'), ...kids);
  }

  function mcpSec(st, at) {
    const kids = [h('p', { class: 'hint' }, 'Let an AI agent (Claude Code, Claude Desktop, other MCP clients) add and watch downloads. Agents can\u2019t change settings or power.')];
    if (!at || !st.mcp.snippet) kids.push(remoteNote());
    else {
      kids.push(h('p', { class: 'label' }, 'Claude Code'), copyBox(st.mcp.claude_add, 'the claude mcp add command'),
        h('p', { class: 'label' }, 'Other MCP clients (config file)'), copyBox(st.mcp.snippet, 'the MCP config'));
    }
    return setupSec('mcp', 'AI agents (MCP)', null, ...kids);
  }

  function startSec(st, at) {
    const a = st.autostart;
    const b = st.browser;
    const apill = !a.known ? null : !a.supported ? pillEl('Not supported here') : a.installed ? pillEl('On', 'done') : pillEl('Off');
    const bpill = !b.known ? null : b.registered ? pillEl('Registered', 'done') : pillEl('Not registered');
    const kids = [
      h('div', { class: 'setup-line' }, h('span', { class: 'label inline' }, 'Start rdl when you log in'), apill),
      h('div', { class: 'setup-line' }, h('span', { class: 'label inline' }, 'Browser extension'), bpill)];
    if (!at) {
      kids.push(remoteNote());
      return setupSec('start', 'Start at login & browser extension', null, ...kids);
    }
    const aOn = a.known && a.installed;
    kids.splice(1, 0, h('div', { class: 'row wrap-row' },
      aOn ? btn({ act: 'autostart-off', label: 'Stop starting at login', icon: 'power', cls: 'danger', tip: 'Remove the login entry. rdl keeps running until you stop it.', onclick: () => setupAct('autostart-off') })
        : btn({ act: 'autostart-on', label: 'Start at login', icon: 'power', cls: 'primary', disabled: a.known && !a.supported, tip: 'Make rdl start in the background when you log in to this PC.', onclick: () => setupAct('autostart-on') })));
    kids.push(h('div', { class: 'row wrap-row' },
      btn({ act: 'browser-on', label: b.registered ? 'Register again' : 'Register with browsers', icon: 'plug', cls: b.registered ? '' : 'primary', tip: 'Let the rdl browser extension talk to rdl (Chrome, Edge, Brave, Firefox).', onclick: () => setupAct('browser-on') }),
      b.registered ? btn({ act: 'browser-off', label: 'Remove', icon: 'x', cls: 'danger', tip: 'Unregister rdl from the browsers.', onclick: () => setupAct('browser-off') }) : null),
      h('p', { class: 'hint' }, 'After registering, restart the browser, then load the extension from the release (docs/BROWSER.md).'));
    return setupSec('start', 'Start at login & browser extension', null, ...kids);
  }

  async function loadSetup() {
    const r = await cmd('setup', ['status']);
    if (!r.ok) {
      fill($('#setup-top'), h('p', { class: 'warn' }, r.message));
      fill($('#setup'));
      return;
    }
    const st = r.data;
    const at = !!st.at_pc;
    document.body.classList.toggle('remote', !at);
    const top = [];
    if (!at) {
      top.push(h('div', { class: 'setup-banner', id: 'setup-remote-banner' }, icon('lock'),
        h('div', {}, h('p', { class: 'power-title' }, 'You\u2019re away from the PC'),
          h('p', { class: 'hint' }, 'This page came through a tunnel or another device, so it shows how rdl is set up but can\u2019t change it. Change settings in a browser on the PC itself.'))));
    }
    if (st.restart_needed) {
      top.push(h('div', { class: 'setup-banner warn-banner', id: 'setup-restart' }, icon('rotate'),
        h('div', {}, h('p', { class: 'power-title' }, 'Restart rdl to apply your changes'),
          h('p', { class: 'hint' }, 'Run rdl serve --stop, then rdl serve (or systemctl --user restart rdl). The remote access password and Telegram pairing work at once.'))));
    }
    fill($('#setup-top'), ...top);
    fill($('#setup'), webSec(st, at), telegramSec(st, at), torrentSec(st, at), networkSec(st, at), foldersSec(st, at), mcpSec(st, at), startSec(st, at));
  }

  // ---- start ----
  async function start() {
    applyAccent(getAccent());
    setupTips();
    setupSections();
    const s = await session();
    atPC = !!s.at_pc;
    $('#whoami').textContent = 'Connected as the owner. The connection ends after 12 h without use, or on ' + new Date(s.expires).toLocaleDateString() + '.';
    for (const t of document.querySelectorAll('.nav-item[data-view]')) t.addEventListener('click', () => show(t.dataset.view));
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
    show(location.hash.slice(1) || 'downloads');
    setupPower();
    await loadSaveFolders();
    await refresh();
    connect();
    // Retry countdowns and "next try in" need a tick even without events.
    setInterval(() => { if ([...jobs.values()].some((j) => j.state === 'retrying')) renderQueue(); }, 1000);
  }
  start().catch((e) => { if (e.message !== 'signed out') toast('Could not load: ' + e.message, true); });
})();
