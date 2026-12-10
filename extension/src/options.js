'use strict';
(function () {
  const { $, h, fill, logo } = UI;
  const api = globalThis.browser || globalThis.chrome;
  const ALT = { permissions: ['scripting'], origins: ['<all_urls>'] };

  async function load() {
    const s = Object.assign({}, RDL.DEFAULTS, await api.storage.local.get(Object.keys(RDL.DEFAULTS)));
    $('#capture').checked = !!s.capture;
    $('#minMB').value = String(s.minMB);
    $('#altSkip').checked = !!s.altSkip;
    $('#showFinished').checked = !!s.showFinished;
    $('#hideDeleted').checked = !!s.hideDeleted;
    $('#excluded').value = (s.excluded || []).join('\n');
  }

  // The Alt key needs a tiny script on every page; it is registered only
  // when the user turns this on (and the permission is given back when off).
  async function setAlt(on) {
    if (on) {
      const ok = await api.permissions.contains(ALT);
      if (!ok) return false;
      try { await api.scripting.unregisterContentScripts({ ids: ['rdl-alt'] }); } catch (e) { /* not registered */ }
      await api.scripting.registerContentScripts([{ id: 'rdl-alt', js: ['alt.js'], matches: ['<all_urls>'], allFrames: true, runAt: 'document_start' }]);
      return true;
    }
    try { await api.scripting.unregisterContentScripts({ ids: ['rdl-alt'] }); } catch (e) { /* not registered */ }
    try { await api.permissions.remove(ALT); } catch (e) { /* not granted */ }
    return false;
  }

  async function save() {
    const excluded = [...new Set($('#excluded').value.split(/[\s,]+/).map(RDL.normalizeSite).filter(Boolean))];
    const min = Math.max(0, Math.round(Number($('#minMB').value)));
    const altWanted = $('#altSkip').checked;
    const prev = await api.storage.local.get(['altSkip']);
    let altSkip = !!prev.altSkip;
    if (altWanted !== altSkip) altSkip = await setAlt(altWanted);
    await api.storage.local.set({ capture: $('#capture').checked, minMB: Number.isFinite(min) ? min : RDL.DEFAULTS.minMB, excluded, altSkip,
      showFinished: $('#showFinished').checked, hideDeleted: $('#hideDeleted').checked });
    await load();
    $('#saved').textContent = altWanted && !altSkip ? 'Saved. Alt needs the permission the browser asked for.' : 'Saved.';
    setTimeout(() => { $('#saved').textContent = ''; }, 2500);
  }

  async function checkConnection() {
    const n = new RDLNative();
    const r = await n.call('folders', [], null, 15000);
    n.close();
    const el = $('#conn');
    if (r.ok) el.textContent = 'Connected. rdl saves into ' + ((r.data || []).length) + ' save folder(s).';
    else { el.textContent = r.message; el.className = 'error'; }
  }

  fill($('#top'), h('span', { class: 'brand' }, logo(), 'rdl settings'));
  $('#save').addEventListener('click', save);
  // Ask right in the click (browsers only allow permission prompts there).
  $('#altSkip').addEventListener('change', (e) => {
    if (!e.target.checked) return;
    api.permissions.request(ALT).then((ok) => { if (!ok) e.target.checked = false; }, () => { e.target.checked = false; });
  });
  load();
  checkConnection();
})();
