'use strict';
// Toolbar popup: the downloads this browser gave rdl, with pause / resume /
// cancel. Refreshes every 2 s while open.
(function () {
  const { $, h, fill, ell, logo, kindIcon, kindOf, svg } = UI;
  const api = globalThis.browser || globalThis.chrome;
  const native = new RDLNative();
  const LABEL = { queued: 'Queued', running: 'Downloading', retrying: 'Retrying', paused: 'Paused', 'paused-disk': 'Waiting for space',
    'paused-nodir': 'Folder missing', verifying: 'Verifying', done: 'Done', failed: 'Failed', cancelled: 'Cancelled' };
  const ORDER = { running: 0, verifying: 1, retrying: 2, queued: 3, paused: 4, 'paused-disk': 4, 'paused-nodir': 4, failed: 5, done: 6, cancelled: 7 };

  function settingsBtn() {
    return h('button', { type: 'button', class: 'icon-btn', title: 'Settings', 'aria-label': 'Settings', onclick: () => api.runtime.openOptionsPage() },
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

  function jobEl(j) {
    const size = j.expected_size > 0 ? j.expected_size : -1;
    const active = ['running', 'queued', 'retrying', 'verifying'].includes(j.state);
    const acts = [];
    if (active) acts.push(h('button', { type: 'button', class: 'btn small', onclick: () => act('pause', j.id) }, 'Pause'));
    if (j.state.startsWith('paused')) acts.push(h('button', { type: 'button', class: 'btn small', onclick: () => act('resume', j.id) }, 'Resume'));
    if (j.state === 'failed') acts.push(h('button', { type: 'button', class: 'btn small', onclick: () => act('retry', j.id) }, 'Retry'));
    if (j.state !== 'done' && j.state !== 'cancelled') acts.push(h('button', { type: 'button', class: 'btn small danger', onclick: () => act('cancel', j.id) }, 'Cancel'));
    const meta = [h('span', {}, size > 0 && j.state !== 'done' ? RDL.bytes(j.downloaded) + ' of ' + RDL.bytes(size) : RDL.bytes(size > 0 ? size : j.downloaded))];
    if (j.state === 'running' && j.speed > 0) meta.push(h('span', {}, RDL.bytes(j.speed) + '/s'));
    meta.push(h('span', { class: 'ellipsis grow', title: j.dir || '' }, 'in ' + UI.base(j.dir || '')));
    return h('li', { class: 'job' },
      h('div', { class: 'job-top' }, kindIcon(kindOf(null, j.name)), ell(j.name || j.url, 'job-name'), h('span', { class: 'pill ' + j.state }, LABEL[j.state] || j.state)),
      active || j.state.startsWith('paused') ? h('div', { class: 'bar' }, h('span', { class: 'fill' })) : null,
      h('div', { class: 'job-meta' }, ...meta),
      j.state === 'failed' && j.error ? h('p', { class: 'job-msg' }, j.error) : null,
      acts.length ? h('div', { class: 'job-actions' }, ...acts) : null);
  }

  async function refresh() {
    const r = await native.call('list', [], null, 15000);
    const main = $('#main');
    if (!r.ok) {
      fill(main, h('div', { class: 'empty' }, h('p', { class: 'empty-title' }, 'rdl isn’t reachable'), h('p', { class: 'small' }, r.message)));
      return;
    }
    const jobs = (r.data || []).slice().sort((a, b) => (ORDER[a.state] - ORDER[b.state]) || String(b.created_at || '').localeCompare(String(a.created_at || ''))).slice(0, 20);
    if (!jobs.length) {
      fill(main, h('div', { class: 'empty' }, h('p', { class: 'empty-title' }, 'No downloads from this browser yet'),
        h('p', { class: 'small' }, 'Click a download link as usual: rdl takes it over. Or right-click a link → Download with rdl.')));
      return;
    }
    const items = jobs.map(jobEl);
    fill(main, lastError ? h('p', { class: 'error' }, lastError) : null, h('ul', { class: 'jobs' }, ...items));
    // Progress widths go through the CSSOM (inline style attributes are
    // blocked by the page's CSP).
    jobs.forEach((j, i) => {
      const f = items[i].querySelector('.fill');
      if (f) f.style.width = (j.expected_size > 0 ? Math.min(100, (j.downloaded / j.expected_size) * 100) : 0) + '%';
    });
    lastError = '';
  }

  fill($('#top'), h('span', { class: 'brand' }, logo(), 'rdl'), h('span', { class: 'spacer' }), settingsBtn());
  refresh();
  setInterval(refresh, 2000);
})();
