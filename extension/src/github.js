'use strict';
// GitHub: a "Download with rdl" button next to the "Code" button on a
// repository's main page and folder views. If the Code button can't be
// found (GitHub changed its page), nothing is added: the page is never
// broken. It also hands GitHub's "Download raw file" button to rdl. Only
// the repository or file link is sent to the extension.
(function () {
  const api = globalThis.browser || globalThis.chrome;
  const MARK = 'data-rdl-button';

  function text(el) { return (el.textContent || '').replace(/\s+/g, ' ').trim(); }

  // findCodeButton tries several ways, newest GitHub first.
  function findCodeButton() {
    // 1. The React repository header: a primary button with the code icon.
    for (const b of document.querySelectorAll('button[data-variant="primary"], button[data-testid*="code-button" i]')) {
      if (text(b) === 'Code' || b.querySelector('svg.octicon-code')) return b;
    }
    // 2. The older <get-repo> menu (a <details> with a "Code" summary).
    const gr = document.querySelector('get-repo');
    if (gr) return gr;
    // 3. Any button or menu summary labelled exactly "Code" (not the "Code"
    // tab, which is a link).
    for (const b of document.querySelectorAll('button, summary')) {
      if (text(b) === 'Code' && (b.getAttribute('aria-haspopup') || b.closest('details') || b.querySelector('svg'))) return b;
    }
    return null;
  }

  function icon() {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', '0 0 16 16');
    svg.setAttribute('width', '16');
    svg.setAttribute('height', '16');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('class', 'rdl-gh-icon');
    const path = document.createElementNS(ns, 'path');
    path.setAttribute('d', 'M8 2.5v7.25m0 0L5 6.75m3 3 3-3M3 13h10');
    svg.append(path);
    return svg;
  }

  function makeButton(repo) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'rdl-gh-btn';
    b.setAttribute(MARK, repo.url);
    b.title = 'Clone ' + repo.owner + '/' + repo.repo + ' with rdl (you pick the folder)';
    const label = document.createElement('span');
    label.textContent = 'Download with rdl';
    b.append(icon(), label);
    b.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      // Only a real click: the page's own scripts share this DOM and could
      // call b.click() to open rdl windows without the user.
      if (!e.isTrusted) return;
      try {
        const p = api.runtime.sendMessage({ type: 'github-repo', url: b.getAttribute(MARK) });
        if (p && p.catch) p.catch(() => {});
      } catch (err) { /* the extension was reloaded: nothing to do */ }
    });
    return b;
  }

  // "Download raw file" saves through a blob: link made by the page, which
  // rdl can't fetch, so the click is taken before GitHub handles it.
  const RAW_BUTTON = '[data-testid="download-raw-button"], button[aria-label="Download raw content"], button[aria-label="Download raw file"]';
  let prefs = {};
  function loadPrefs() {
    try { api.storage.local.get(Object.keys(RDL.DEFAULTS)).then((s) => { prefs = s; }, () => {}); } catch (e) { /* reloaded */ }
  }
  loadPrefs();
  try { api.storage.onChanged.addListener(loadPrefs); } catch (e) { /* defaults apply */ }
  window.addEventListener('click', (e) => {
    if (!e.isTrusted || !(e.target && e.target.closest && e.target.closest(RAW_BUTTON))) return;
    const url = RDL.githubRawUrl(location.pathname);
    // No runtime id: the extension was reloaded, so leave the click alone.
    if (!url || !api.runtime || !api.runtime.id || !RDL.interceptRaw(prefs, e.altKey)) return;
    try {
      const p = api.runtime.sendMessage({ type: 'github-file', url });
      if (p && p.catch) p.catch(() => {});
    } catch (err) { return; }
    e.preventDefault();
    e.stopImmediatePropagation();
  }, true);

  function ensure() {
    const repo = RDL.githubRepo(location.pathname);
    const existing = document.querySelectorAll('[' + MARK + ']');
    if (!repo) { existing.forEach((e) => e.remove()); return; }
    for (const e of existing) {
      if (e.getAttribute(MARK) === repo.url && e.isConnected) return;
      e.remove();
    }
    const code = findCodeButton();
    if (!code || !code.parentElement) return;
    // Put it after the Code button's own wrapper, if it has one.
    let anchor = code;
    while (anchor.parentElement && anchor.parentElement.children.length === 1 && anchor.parentElement.tagName !== 'BODY') anchor = anchor.parentElement;
    anchor.insertAdjacentElement('afterend', makeButton(repo));
  }

  // GitHub changes pages without reloading (Turbo): check again after its
  // events and after DOM changes, at most every 250 ms.
  let timer = 0;
  function schedule() {
    if (timer) return;
    timer = setTimeout(() => { timer = 0; try { ensure(); } catch (e) { /* never break the page */ } }, 250);
  }
  for (const ev of ['turbo:load', 'turbo:render', 'pjax:end', 'popstate']) window.addEventListener(ev, schedule);
  document.addEventListener('turbo:load', schedule);
  new MutationObserver(schedule).observe(document.documentElement, { childList: true, subtree: true });
  schedule();
})();
