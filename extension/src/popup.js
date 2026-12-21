'use strict';
// Toolbar popup: the downloads this browser gave rdl, with pause / resume /
// cancel, and a way to clear finished ones. Refreshes every 2 s while open,
// patching only what changed.
(function () {
  const { $, h, fill, ell, logo, kindIcon, kindOf, svg } = UI;
  const api = globalThis.browser || globalThis.chrome;
  const native = new RDLNative();
  const LABEL = { queued: 'Queued', running: 'Downloading', retrying: 'Retrying', paused: 'Paused', 'paused-disk': 'Waiting for space',
    'paused-nodir': 'Folder missing', verifying: 'Verifying', done: 'Done', failed: 'Failed', cancelled: 'Cancelled' };

  function settingsBtn() {
    return h('button', { type: 'button', class: 'icon-btn', title: 'Settings: what to hand to rdl, and what this list shows', 'aria-label': 'Settings', onclick: () => api.runtime.openOptionsPage() },
      svg('0 0 24 24', '', 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z', 'M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z'));
  }

  async function act(name, id) {
    const r = await native.call(name, [id]);
    if (!r.ok) showError(r.message);
    await refresh();
    try { api.runtime.sendMessage({ type: 'jobs-changed' }); } catch (e) { /* badge only */ }
  }

  let lastError = '';
  function showError(m) { lastError = m; }

  // Each job has one <li> that lives as long as the job does. A refresh only
  // changes the parts whose value changed (text, bar width, buttons), so the
  // page is never rebuilt under the user's hands: a text selection or a
  // focused button survives the 2 s polling.
  const rows = new Map(); // job id -> row
  let ul = null;

  function setText(el, text) { if (el.textContent !== text) el.textContent = text; }
  function setAttr(el, k, v) { if (el.getAttribute(k) !== v) el.setAttribute(k, v); }

  function newRow(j) {
    const r = {
      id: j.id, sig: '',
      name: h('span', { class: 'ellipsis job-name' }),
      pill: h('span', { class: 'pill' }),
      icon: h('span', {}),
      fill: h('span', { class: 'fill' }),
      bar: h('div', { class: 'bar' }),
      size: h('span'), speed: h('span'),
      where: h('span', { class: 'ellipsis grow where' }),
      msg: h('p', { class: 'job-msg' }),
      acts: h('div', { class: 'job-actions' }),
    };
    r.bar.append(r.fill);
    r.top = h('div', { class: 'job-top' }, r.icon, r.name, r.pill);
    r.meta = h('div', { class: 'job-meta' }, r.size, r.speed, r.where);
    r.li = h('li', { class: 'job' }, r.top, r.bar, r.meta, r.msg, r.acts);
    return r;
  }

  function btn(label, cls, fn) {
    return h('button', { type: 'button', class: 'btn small ' + cls, onclick: fn }, label);
  }

  function update(r, j) {
    const missing = j.state === 'done' && j.file_missing;
    const active = ['running', 'queued', 'retrying', 'verifying'].includes(j.state);
    const paused = j.state.startsWith('paused');
    const size = j.expected_size > 0 ? j.expected_size : -1;
    setText(r.name, j.name || j.url);
    setAttr(r.name, 'title', j.name || j.url);
    setText(r.pill, missing ? 'File deleted' : (LABEL[j.state] || j.state));
    r.pill.className = 'pill ' + (missing ? 'deleted' : j.state);
    // The icon depends on the name only; replace it when that changes.
    const kind = kindOf(null, j.name);
    if (r.kind !== kind) { r.kind = kind; const ic = kindIcon(kind); r.icon.replaceWith(ic); r.icon = ic; }
    r.bar.hidden = !(active || paused);
    r.fill.style.width = (size > 0 ? Math.min(100, (j.downloaded / size) * 100) : 0) + '%';
    setText(r.size, size > 0 && j.state !== 'done' ? RDL.bytes(j.downloaded) + ' of ' + RDL.bytes(size) : RDL.bytes(size > 0 ? size : j.downloaded));
    setText(r.speed, j.state === 'running' && j.speed > 0 ? RDL.bytes(j.speed) + '/s' : '');
    r.speed.hidden = !r.speed.textContent;
    // Where it went: the full path for a finished file, else the folder.
    const where = j.state === 'done' ? (j.final_path || (j.dir ? UI.join(j.dir, j.name) : '')) : (j.dir || '');
    setText(r.where, missing ? 'Was saved to ' + where : (j.state === 'done' ? 'Saved to ' + where : (where ? 'to ' + where : '')));
    setAttr(r.where, 'title', where);
    setText(r.msg, j.state === 'failed' && j.error ? j.error : '');
    r.msg.hidden = !r.msg.textContent;
    // Buttons are rebuilt only when the set of buttons changes.
    const sig = j.state + (missing ? ':missing' : '');
    if (r.sig !== sig) {
      r.sig = sig;
      const a = [];
      if (active) a.push(btn('Pause', '', () => act('pause', j.id)));
      if (paused) a.push(btn('Resume', '', () => act('resume', j.id)));
      if (j.state === 'failed' || j.state === 'cancelled') a.push(btn('Retry', '', () => act('retry', j.id)));
      if (j.state === 'done' && !missing && where) a.push(btn('Open folder', '', () => act('reveal', j.id)));
      // Git clones and torrents can't be moved by rdl.
      if (j.state === 'done' && !missing && where && j.kind !== 'git' && j.kind !== 'torrent') a.push(btn('Move…', '', () => openMove(j.id)));
      if (j.state === 'done' && !missing && where) a.push(btn('Copy path', '', (e) => copyPath(e.currentTarget, where)));
      if (!active && !paused) a.push(btn('Remove from list', '', () => act('remove', j.id)));
      else a.push(btn('Cancel', 'danger', () => act('cancel', j.id)));
      r.acts.replaceChildren(...a);
    }
  }

  // The folder browser is in the rdl window, which outlives this popup.
  function openMove(id) {
    const url = api.runtime.getURL('pick.html') + '?' + new URLSearchParams({ move: id });
    api.windows.create({ url, type: 'popup', width: 480, height: 700, focused: true });
  }

  async function copyPath(button, text) {
    try { await navigator.clipboard.writeText(text); button.textContent = 'Copied'; } catch (e) { button.textContent = 'Copy failed'; }
    setTimeout(() => { button.textContent = 'Copy path'; }, 1500);
  }

  async function clearFinished() {
    const r = await native.call('list', [], null, 15000);
    if (r.ok) for (const j of RDL.clearable(r.data)) await native.call('remove', [j.id]);
    await refresh();
  }

  async function settings() {
    const s = await api.storage.local.get(Object.keys(RDL.DEFAULTS));
    return Object.assign({}, RDL.DEFAULTS, s);
  }

  async function refresh() {
    const r = await native.call('list', [], null, 15000);
    const main = $('#main');
    if (!r.ok) {
      rows.clear(); ul = null;
      fill(main, h('div', { class: 'empty' }, h('p', { class: 'empty-title' }, 'rdl isn’t reachable'), h('p', { class: 'small' }, r.message)));
      return;
    }
    const jobs = RDL.listedJobs(r.data, await settings(), 20);
    $('#clear').hidden = RDL.clearable(r.data).length === 0;
    if (!jobs.length) {
      rows.clear(); ul = null;
      fill(main, h('div', { class: 'empty' }, h('p', { class: 'empty-title' }, 'No downloads from this browser yet'),
        h('p', { class: 'small' }, 'Click a download link as usual: rdl takes it over. Or right-click a link, image or page → Download … with rdl.')));
      return;
    }
    if (!ul || !ul.isConnected) {
      ul = h('ul', { class: 'jobs' });
      fill(main, ul);
    }
    let err = main.querySelector('.error');
    if (lastError) {
      if (!err) { err = h('p', { class: 'error' }); main.prepend(err); }
      setText(err, lastError);
    } else if (err) err.remove();
    lastError = '';
    const keep = new Set(jobs.map((j) => j.id));
    for (const [id, row] of rows) if (!keep.has(id)) { row.li.remove(); rows.delete(id); }
    jobs.forEach((j, i) => {
      let row = rows.get(j.id);
      if (!row) { row = newRow(j); rows.set(j.id, row); }
      update(row, j);
      // Move a row only when it is out of place.
      if (ul.children[i] !== row.li) ul.insertBefore(row.li, ul.children[i] || null);
    });
  }

  fill($('#top'), h('span', { class: 'brand' }, logo(), 'rdl'), h('span', { class: 'spacer' }),
    h('button', { type: 'button', class: 'btn small', id: 'clear', hidden: true, title: 'Forget finished, failed and cancelled downloads. Files stay on disk.', onclick: clearFinished }, 'Clear finished'), settingsBtn());
  refresh();
  setInterval(refresh, 2000);
})();
