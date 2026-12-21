'use strict';
// The rdl window for one link: what it is (probe), where to save it
// (suggestions, a parent's subfolders newest first, New folder, Other…),
// then "Download with rdl" or "Let the browser download it".
// Opened as pick.html?move=<job id> it only moves a finished file.
(function () {
  const { $, h, fill, ell, logo, folderIcon, kindIcon, kindOf, join, base } = UI;
  const api = globalThis.browser || globalThis.chrome;
  const native = new RDLNative();
  const q = new URLSearchParams(location.search);
  const link = q.get('url') || '';
  const source = q.get('source') || 'menu'; // capture | menu | github
  const browserName = RDL.baseName(q.get('name') || '');
  const moveId = q.get('move') || '';

  // st: {probe, suggestions, choice, extra, browse, error, busy, done}
  const st = { suggestions: [] };

  function fact(label, value, cls, full) {
    return h('span', { class: 'fact ' + (cls || ''), title: full || undefined }, h('span', { class: 'muted' }, label), h('b', { class: 'ellipsis' }, value));
  }

  function duration(s) {
    s = Math.max(0, Math.round(s));
    if (s < 3600) return Math.max(1, Math.round(s / 60)) + ' min';
    return Math.floor(s / 3600) + ' h ' + Math.round((s % 3600) / 60) + ' min';
  }

  function facts(p) {
    const f = [];
    if (p.type) f.push(fact('Type', p.type.description));
    if (p.kind === 'git' && p.git) {
      f.push(fact('Repository', p.git.repo.owner + '/' + p.git.repo.name, '', p.url));
      if (p.git.repo.ref) f.push(fact('Branch', p.git.repo.ref));
      f.push(fact('Git installed', p.git.git_installed ? 'yes' : 'no', p.git.git_installed ? 'good' : 'bad'));
      if (p.git.info && p.git.info.size_kb > 0) f.push(fact('Size', RDL.bytes(p.git.info.size_kb * 1024)));
    }
    if (p.kind === 'file') {
      f.push(fact('Size', RDL.bytes(p.size)));
      f.push(fact('Resumable', p.can_resume ? 'yes' : 'no', p.can_resume ? 'good' : '', p.resumable));
      if (p.sha256) f.push(fact('SHA-256', p.sha256.slice(0, 12) + '…', 'good', p.sha256));
    }
    if (p.signed) f.push(fact('Signed link', p.expires_in ? 'expires in ' + duration(p.expires_in / 1e9) : 'yes'));
    return f;
  }

  function contentsEl(c) {
    if (!c || !(c.entries || []).length) return null;
    const max = 100;
    const rows = c.entries.slice(0, max).map((e) =>
      h('li', {}, ell(e.name + (e.dir && !e.name.endsWith('/') ? '/' : '')), e.dir ? null : h('span', { class: 'size' }, e.size >= 0 ? RDL.bytes(e.size) : '')));
    const more = c.entries.length > max || c.truncated ? h('li', { class: 'muted' }, '… more not shown') : null;
    return h('details', { class: 'contents', open: c.entries.length <= 6 ? true : undefined }, h('summary', {}, c.summary || 'Contents'), h('ul', {}, ...rows, more));
  }

  function header() {
    let site = '';
    try { site = new URL(link).hostname.replace(/^www\./, ''); } catch (e) { /* shown as is */ }
    const from = source === 'capture' ? 'Download from ' + site : source === 'github' ? 'Repository on GitHub' : 'Link from ' + site;
    fill($('#top'), h('span', { class: 'brand' }, logo(), 'rdl'), h('span', { class: 'spacer' }), ell(from, 'muted small'));
  }

  const canBrowser = () => source !== 'github' && RDL.isHttpUrl(link);
  // The server refused rdl (403, 404...): rdl has no cookies, the browser may.
  const refused = (p) => !!p && p.kind === 'file' && p.status >= 400;

  async function letBrowser() {
    st.busy = true;
    render();
    try {
      await api.runtime.sendMessage({ type: 'browser-download', url: link });
      window.close();
    } catch (e) {
      st.busy = false;
      st.error = 'The browser could not start the download: ' + ((e && e.message) || e);
      render();
    }
  }

  function choose(s, custom) {
    if (custom) st.extra = { path: s.path, label: s.label, reason: s.reason || 'chosen just now' };
    st.choice = { path: s.path, label: s.label, reason: s.reason ? 'suggested "' + s.label + '": ' + s.reason : 'picked in the browser' };
    st.browse = null;
    render();
  }

  // ---- folder browser (a parent's subfolders, or Other…) ----
  async function openBrowse(opts) {
    st.browse = { opts, stack: opts.start ? [{ name: base(opts.start), path: opts.start }] : [], kids: [], mkdir: false, loading: true };
    render();
    await loadBrowse();
  }

  async function loadBrowse() {
    const b = st.browse;
    b.loading = true;
    b.mkdir = false;
    b.error = '';
    render();
    if (!b.stack.length) {
      const r = await native.call('folders');
      b.kids = r.ok ? (r.data || []).map((f) => ({ name: f.label, path: f.path, hint: f.path })) : [];
      b.error = r.ok ? '' : r.message;
      // "+ New folder" with one save folder: go straight to the name.
      if (b.opts.create && !b.entered && b.kids.length === 1) {
        b.entered = true;
        b.stack.push({ name: b.kids[0].name, path: b.kids[0].path });
        return loadBrowse();
      }
    } else {
      const cur = b.stack[b.stack.length - 1].path;
      const r = await native.call('children', [cur]);
      b.kids = r.ok ? (r.data || []).map((n) => ({ name: n, path: join(cur, n) })) : [];
      b.error = r.ok ? '' : r.message;
    }
    b.loading = false;
    render();
  }

  function browseEl() {
    const b = st.browse;
    const cur = b.stack.length ? b.stack[b.stack.length - 1] : null;
    const crumbs = h('nav', { class: 'crumbs', 'aria-label': 'Folder path' },
      b.opts.start ? null : h('button', { type: 'button', onclick: () => { b.stack = []; loadBrowse(); } }, 'Save folders'),
      ...b.stack.map((s, i) => [i > 0 || !b.opts.start ? h('span', { 'aria-hidden': 'true' }, '›') : null,
        h('button', { type: 'button', title: s.path, onclick: () => { b.stack = b.stack.slice(0, i + 1); loadBrowse(); } }, s.name)]));
    const items = b.loading ? [h('li', { class: 'empty-row' }, 'Loading…')] : b.kids.map((k) => h('li', {},
      h('button', { type: 'button', title: k.path, onclick: () => { b.stack.push({ name: k.name, path: k.path }); loadBrowse(); } },
        folderIcon(), ell(k.name), k.hint ? ell(k.hint, 'muted small') : null)));
    if (!b.loading && !items.length) items.push(h('li', { class: 'empty-row' }, b.error || (cur ? 'No subfolders yet. Use “New folder” or save here.' : 'No save folders. Add one at the PC: rdl roots add <folder>')));
    const body = [h('div', { class: 'row' }, h('p', { class: 'label tight grow' }, b.opts.title),
      h('button', { type: 'button', class: 'btn small quiet', onclick: () => { if (moveId) { window.close(); return; } st.browse = null; render(); } }, moveId ? 'Cancel' : 'Back')),
    crumbs, cur ? h('p', { class: 'muted small' }, 'Newest first') : null, h('ul', { class: 'browse' }, ...items)];
    if (b.error && b.kids.length) body.push(h('p', { class: 'error' }, b.error));
    if (cur && (b.mkdir || b.opts.create) && !b.loading) {
      const inp = h('input', { type: 'text', placeholder: 'New folder name', 'aria-label': 'New folder name', maxlength: 120 });
      const make = async () => {
        const name = inp.value.trim();
        if (!name) return;
        const r = await native.call('mkdir', [name], { in: cur.path });
        if (!r.ok) { b.error = r.message; render(); return; }
        if (b.opts.create) { b.opts.onPick(r.data); return; }
        b.stack.push({ name: base(r.data), path: r.data });
        loadBrowse();
      };
      inp.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); make(); } });
      body.push(h('div', { class: 'row' }, inp, h('button', { type: 'button', class: 'btn', onclick: make }, 'Create')));
      setTimeout(() => inp.focus(), 0);
    }
    if (cur && !b.loading) {
      body.push(h('div', { class: 'actions' },
        b.opts.create ? null : h('button', { type: 'button', class: 'btn', onclick: () => { b.mkdir = !b.mkdir; render(); } }, 'New folder'),
        h('button', { type: 'button', class: 'btn primary', id: 'save-here', onclick: () => b.opts.onPick(cur.path) }, b.opts.action || 'Save here')));
    }
    return h('section', { class: 'card', 'aria-label': 'Choose a folder' }, ...body);
  }

  function openParent(s) {
    openBrowse({ title: s.label.replace(/\s*▸.*$/, '') + ' ▸', start: s.path, onPick: (path) => {
      const inside = path !== s.path ? '; you picked ' + base(path) + ' inside' : '';
      st.extra = { path, label: path === s.path ? base(path) : base(s.path) + ' / ' + base(path), reason: 'picked inside ' + base(s.path) };
      st.choice = { path, label: st.extra.label, reason: 'suggested "' + s.label + '": ' + s.reason + inside };
      st.browse = null;
      render();
    } });
  }

  function choicesEl() {
    const all = (st.extra ? [st.extra] : []).concat(st.suggestions);
    const out = all.map((s) => {
      const sel = !!st.choice && st.choice.path === s.path && !s.is_parent;
      return h('button', { type: 'button', class: 'choice' + (sel ? ' selected' : ''), 'aria-pressed': String(sel), title: s.path,
        onclick: () => (s.is_parent ? openParent(s) : choose(s)) },
      h('input', { type: 'radio', name: 'dest', tabindex: '-1', checked: sel || undefined, 'aria-hidden': 'true' }),
      h('span', { class: 'text' }, ell(s.label, 'name'), ell(s.reason || s.path, 'why')),
      s.is_parent ? h('span', { class: 'chev', 'aria-hidden': 'true' }, 'open') : null);
    });
    out.push(h('button', { type: 'button', class: 'choice', onclick: () => openBrowse({ title: 'Save to…', onPick: (path) => choose({ path, label: base(path), reason: '' }, true) }) },
      h('span', { class: 'text' }, h('span', { class: 'name' }, 'Other…'), h('span', { class: 'why' }, 'Browse your save folders'))));
    out.push(h('button', { type: 'button', class: 'choice', id: 'new-folder', onclick: () => openBrowse({ title: 'New folder in…', create: true, onPick: (path) => choose({ path, label: base(path), reason: '' }, true) }) },
      h('span', { class: 'text' }, h('span', { class: 'name' }, '+ New folder'), h('span', { class: 'why' }, 'Create one inside a save folder and use it'))));
    return h('div', { class: 'choices' }, ...out);
  }

  async function download() {
    const r = st.probe;
    if (!st.choice || !r) return;
    st.busy = true;
    render();
    const flags = { to: st.choice.path, reason: st.choice.reason, kind: r.type ? r.type.kind : '' };
    if (r.kind === 'file') {
      if (r.sha256) flags.sha256 = r.sha256;
      if (r.size > 0 && !r.encoding) flags.size = r.size;
      // The browser knew the name and the server didn't say: keep it.
      if (browserName && r.filename_source === 'none (default)') flags.name = browserName;
    }
    const res = await native.call('add', [link], flags);
    st.busy = false;
    if (!res.ok) { st.error = res.message; render(); return; }
    st.done = { name: (res.data && res.data.name) || r.filename, folder: st.choice.label };
    render();
    try { api.runtime.sendMessage({ type: 'jobs-changed' }); } catch (e) { /* badge only */ }
    setTimeout(() => window.close(), 2500);
  }

  async function moveTo(path) {
    const r = await native.call('move', [moveId, path]);
    if (!r.ok) { st.browse.error = r.message; st.error = r.message; render(); return; }
    st.done = { name: r.data.name, folder: r.data.dir };
    render();
    setTimeout(() => window.close(), 2500);
  }

  function renderMove(main) {
    if (st.done) {
      fill(main, h('section', { class: 'card done-box', id: 'done' },
        h('span', { class: 'check-big' }, UI.svg('0 0 24 24', '', 'M5 12.5l4.5 4.5L19 7.5')),
        h('h1', {}, 'Moved'),
        h('p', { class: 'muted small' }, st.done.name + ' → ' + st.done.folder),
        h('button', { type: 'button', class: 'btn', onclick: () => window.close() }, 'Close')));
      return;
    }
    fill(main, st.browse ? browseEl() : null,
      st.error ? h('section', { class: 'card' }, h('p', { class: 'error', id: 'error' }, st.error)) : null);
  }

  async function startMove() {
    fill($('#top'), h('span', { class: 'brand' }, logo(), 'rdl'), h('span', { class: 'spacer' }), ell('Move a download', 'muted small'));
    const r = await native.call('status', [moveId]);
    if (!r.ok) { st.error = r.message; render(); return; }
    await openBrowse({ title: 'Move ' + r.data.name + ' to…', action: 'Move here', onPick: moveTo });
  }

  function render() {
    const main = $('#main');
    if (moveId) { renderMove(main); return; }
    if (st.done) {
      let site = '';
      try { site = new URL(link).hostname.replace(/^www\./, ''); } catch (e) { /* none */ }
      fill(main, h('section', { class: 'card done-box', id: 'done' },
        h('span', { class: 'check-big' }, UI.svg('0 0 24 24', '', 'M5 12.5l4.5 4.5L19 7.5')),
        h('h1', {}, 'rdl is downloading it'),
        h('p', { class: 'muted small' }, st.done.name + ' → ' + st.done.folder),
        h('p', { class: 'hint' }, 'It resumes after drops and restarts. rdl will suggest this folder for ' + (site || 'links like this') + ' next time.'),
        h('button', { type: 'button', class: 'btn', onclick: () => window.close() }, 'Close')));
      return;
    }
    const p = st.probe;
    const parts = [];
    if (!p && !st.error) {
      parts.push(h('section', { class: 'card' }, h('div', { class: 'probe-head' }, kindIcon('other'),
        h('div', { class: 'text' }, ell(browserName || link, '', 'h1'), h('span', { class: 'muted small' }, 'Checking the link…')))));
    }
    if (p) {
      const title = p.kind === 'folder' ? 'Web folder' : (p.kind === 'git' && p.git ? p.git.repo.owner + '/' + p.git.repo.name : (p.filename || link));
      const notes = [...(p.warnings || []).map((w) => h('p', { class: 'warn' }, w))];
      if (p.kind === 'git' && p.git && !p.git.git_installed) notes.push(h('p', { class: 'warn' }, 'Git isn’t installed on this PC, so rdl can’t clone repositories. Install Git, then try again.'));
      if (p.kind === 'git' && p.git && p.git.info && p.git.info.description) notes.push(h('p', { class: 'note' }, p.git.info.description));
      if (p.verdict) notes.push(h('p', { class: refused(p) ? 'warn' : 'note' }, p.verdict));
      if (refused(p) && canBrowser()) notes.push(h('p', { class: 'note', id: 'browser-advice' }, 'The browser may have the login or cookie this site needs: let it download this one.'));
      parts.push(h('section', { class: 'card', id: 'probe' },
        h('div', { class: 'probe-head' }, kindIcon(kindOf(p.type, p.filename)), h('div', { class: 'text' }, ell(title, '', 'h1'), ell(link, 'muted small'))),
        h('div', { class: 'facts' }, ...facts(p)),
        notes.length ? h('div', { class: 'notes' }, ...notes) : null,
        contentsEl(p.contents)));
      if (st.browse) parts.push(browseEl());
      else parts.push(h('section', { class: 'card', id: 'folders' }, h('p', { class: 'label tight' }, 'Save to'), choicesEl(),
        h('p', { class: 'hint tight' }, 'Suggestions come from where you saved similar links. rdl learns from your choice.')));
    }
    if (st.error) parts.push(h('section', { class: 'card' }, h('p', { class: 'error', id: 'error' }, st.error)));
    const gitBlocked = p && p.kind === 'git' && p.git && !p.git.git_installed;
    const folderLink = p && p.kind === 'folder';
    const can = !!p && !!st.choice && !st.busy && !gitBlocked && !folderLink && !st.browse;
    parts.push(h('div', { class: 'actions' },
      h('span', { class: 'grow' }),
      canBrowser() ? h('button', { type: 'button', class: refused(p) || (st.error && !p) ? 'btn primary' : 'btn', id: 'browser-btn', disabled: st.busy || undefined, onclick: letBrowser }, 'Let the browser download it')
        : h('button', { type: 'button', class: 'btn', onclick: () => window.close() }, 'Cancel'),
      h('button', { type: 'button', class: refused(p) || (st.error && !p && canBrowser()) ? 'btn' : 'btn primary', id: 'download-btn', disabled: !can || undefined, onclick: download }, 'Download with rdl')));
    if (folderLink) parts.splice(parts.length - 1, 0, h('p', { class: 'hint' }, 'This is a web folder: add its files from rdl’s web UI or with “rdl get”.'));
    fill(main, ...parts);
  }

  async function start() {
    header();
    if (!RDL.isHttpUrl(link)) { st.error = 'rdl can only download http(s) links.'; render(); return; }
    render();
    const r = await native.call('probe', [link]);
    if (!r.ok) { st.error = r.message; render(); return; }
    st.probe = r.data;
    const name = st.probe.filename || browserName;
    const sg = await native.call('suggest', name ? [link, name] : [link], { kind: st.probe.type ? st.probe.type.kind : '' });
    st.suggestions = sg.ok ? (sg.data || []).slice(0, 5) : [];
    const first = st.suggestions.find((s) => !s.is_parent);
    if (first && st.suggestions[0] === first) choose(first); else render();
  }
  if (moveId) startMove();
  else start();
})();
