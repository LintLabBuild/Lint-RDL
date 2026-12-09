'use strict';
// Registered only when "Hold Alt to let the browser download" is on (it
// needs access to every site, which the user grants then). It tells the
// extension which link was clicked with Alt held, nothing else.
(function () {
  const api = globalThis.browser || globalThis.chrome;
  document.addEventListener('click', (e) => {
    if (!e.altKey || !e.isTrusted) return; // the page can't fake it
    const a = e.target && e.target.closest && e.target.closest('a[href]');
    if (!a || !/^https?:/i.test(a.href)) return;
    try {
      const p = api.runtime.sendMessage({ type: 'alt-click', url: a.href });
      if (p && p.catch) p.catch(() => {});
    } catch (err) { /* extension reloaded */ }
  }, true);
})();
