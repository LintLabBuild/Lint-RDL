'use strict';
// Pure logic shared by the background, the pages and the Node tests:
// what to capture, which messages to accept, GitHub repository links.
// No browser APIs here.
(function (root) {
  const DEFAULTS = Object.freeze({
    capture: true, // hand browser downloads to rdl
    minMB: 1, // only files at least this big (unknown size: captured)
    excluded: [], // sites whose downloads stay in the browser
    altSkip: false, // hold Alt while clicking: the browser downloads it
    showFinished: true, // the popup lists finished downloads
    hideDeleted: true, // ...but not those whose file was deleted or moved
  });

  const HOST_NAME = 'com.lintlab.rdl';
  const MAX_URL = 8192;

  function parseUrl(u) {
    if (typeof u !== 'string' || u.length > MAX_URL) return null;
    try { return new URL(u); } catch (e) { return null; }
  }

  function isHttpUrl(u) {
    const p = parseUrl(u);
    return !!p && (p.protocol === 'http:' || p.protocol === 'https:') && !!p.hostname;
  }

  // normalizeSite turns "https://www.Example.com/x" or "example.com" into
  // "example.com" ("" when it isn't a host name).
  function normalizeSite(s) {
    if (typeof s !== 'string') return '';
    s = s.trim().toLowerCase();
    if (!s) return '';
    if (s.includes('://')) { const p = parseUrl(s); s = p ? p.hostname : ''; }
    s = s.replace(/\/.*$/, '').replace(/:\d+$/, '').replace(/^\*\./, '').replace(/^www\./, '').replace(/\.$/, '');
    return /^[a-z0-9.-]{1,253}$/.test(s) && !s.startsWith('.') ? s : '';
  }

  // hostMatches: the site itself and its subdomains.
  function hostMatches(host, site) {
    host = (host || '').toLowerCase().replace(/\.$/, '');
    site = normalizeSite(site);
    return !!site && (host === site || host.endsWith('.' + site));
  }

  function hostOf(u) { const p = parseUrl(u); return p ? p.hostname : ''; }

  // shouldCapture decides whether a browser download goes to rdl.
  // item: {url, finalUrl, referrer, totalBytes, fileSize, byExtensionId, state}
  // ctx: {selfId, bypass: bool, alt: bool}
  function shouldCapture(item, settings, ctx) {
    const s = Object.assign({}, DEFAULTS, settings || {});
    ctx = ctx || {};
    if (!s.capture) return { capture: false, reason: 'capture is off' };
    if (ctx.bypass || (ctx.selfId && item.byExtensionId === ctx.selfId)) return { capture: false, reason: 'the browser was asked to download it' };
    if (ctx.alt && s.altSkip) return { capture: false, reason: 'Alt was held' };
    if (item.state && item.state !== 'in_progress') return { capture: false, reason: 'already ' + item.state };
    if (!isHttpUrl(item.url)) return { capture: false, reason: 'not an http(s) link' };
    const hosts = [hostOf(item.url), hostOf(item.finalUrl), hostOf(item.referrer)].filter(Boolean);
    for (const site of s.excluded || []) {
      if (hosts.some((h) => hostMatches(h, site))) return { capture: false, reason: 'excluded site ' + normalizeSite(site) };
    }
    const size = item.totalBytes > 0 ? item.totalBytes : (item.fileSize > 0 ? item.fileSize : -1);
    const min = Math.max(0, Number(s.minMB) || 0) * 1024 * 1024;
    if (size >= 0 && size < min) return { capture: false, reason: 'smaller than ' + s.minMB + ' MB' };
    return { capture: true, reason: '' };
  }

  // GitHub pages that are not repositories.
  const GH_RESERVED = new Set(['settings', 'orgs', 'organizations', 'marketplace', 'explore', 'topics', 'login', 'logout',
    'join', 'signup', 'sponsors', 'features', 'about', 'users', 'search', 'notifications', 'new', 'apps', 'collections',
    'trending', 'pricing', 'enterprise', 'help', 'codespaces', 'issues', 'pulls', 'discussions', 'dashboard', 'site',
    'security', 'customer-stories', 'readme', 'team', 'contact', 'stars', 'watching', 'account', 'copilot', 'models',
    'resources', 'solutions', 'partners', 'github-copilot', 'enterprises', 'events', 'gist', 'mobile', 'premium-support']);
  const GH_SEG = /^[A-Za-z0-9._-]{1,100}$/;

  // githubRepo returns {owner, repo, ref, url} for a repository's root
  // ("/owner/repo") or a folder view ("/owner/repo/tree/<ref>[/path]"),
  // else null. Other repository pages (issues, a file...) get no button.
  function githubRepo(pathname) {
    if (typeof pathname !== 'string') return null;
    const parts = pathname.split('/').filter(Boolean);
    if (parts.length < 2) return null;
    const [owner, repo0] = parts;
    const repo = repo0.replace(/\.git$/, '');
    if (!GH_SEG.test(owner) || !GH_SEG.test(repo) || GH_RESERVED.has(owner.toLowerCase()) || repo.startsWith('.')) return null;
    let ref = '';
    if (parts.length > 2) {
      if (parts[2] !== 'tree' || parts.length < 4) return null;
      ref = decodeURIComponentSafe(parts[3]);
      if (!/^[A-Za-z0-9._\/-]{1,200}$/.test(ref)) return null;
    }
    const url = 'https://github.com/' + owner + '/' + repo + (ref ? '/tree/' + encodeURIComponent(ref) : '');
    return { owner, repo, ref, url };
  }

  // githubRawUrl turns a file view ("/owner/repo/blob/<ref>/<path>") into
  // the link of the file itself, else ''. GitHub redirects it to the raw
  // host; a ref with slashes stays as it is.
  function githubRawUrl(pathname) {
    if (typeof pathname !== 'string') return '';
    const parts = pathname.split('/').filter(Boolean);
    if (parts.length < 5 || parts[2] !== 'blob') return '';
    const [owner, repo] = parts;
    if (!GH_SEG.test(owner) || !GH_SEG.test(repo) || GH_RESERVED.has(owner.toLowerCase())) return '';
    return 'https://github.com/' + [owner, repo, 'raw'].concat(parts.slice(3)).join('/');
  }

  // interceptRaw: does a real click on GitHub's "Download raw file" button
  // go to rdl? The size threshold doesn't apply (the size isn't known yet).
  function interceptRaw(settings, altKey) {
    const s = Object.assign({}, DEFAULTS, settings || {});
    return !!s.capture && !(altKey && s.altSkip) && !(s.excluded || []).some((site) => hostMatches('github.com', site));
  }

  function decodeURIComponentSafe(s) { try { return decodeURIComponent(s); } catch (e) { return ''; } }

  function exactKeys(o, keys) {
    if (!o || typeof o !== 'object' || Array.isArray(o)) return false;
    const k = Object.keys(o).sort();
    return k.length === keys.length && [...keys].sort().every((x, i) => x === k[i]);
  }

  // validateMessage accepts only the messages each context may send to the
  // background. Content scripts (GitHub, Alt tracking) may only pass a link;
  // extension pages may ask for a browser download or a badge refresh.
  // Returns the cleaned message or null.
  function validateMessage(msg, sender, selfId, extBase) {
    if (!sender || sender.id !== selfId || !msg || typeof msg.type !== 'string') return null;
    const fromPage = typeof sender.url === 'string' && !!extBase && sender.url.startsWith(extBase);
    const senderHost = fromPage ? '' : hostOf(sender.url || '');
    switch (msg.type) {
      case 'github-repo': {
        if (fromPage || senderHost !== 'github.com' || !exactKeys(msg, ['type', 'url'])) return null;
        const p = parseUrl(msg.url);
        if (!p || p.protocol !== 'https:' || p.hostname !== 'github.com' || p.search || p.hash) return null;
        const r = githubRepo(p.pathname);
        return r ? { type: msg.type, url: r.url } : null;
      }
      case 'github-file': {
        if (fromPage || senderHost !== 'github.com' || !exactKeys(msg, ['type', 'url'])) return null;
        const p = parseUrl(msg.url);
        if (!p || p.protocol !== 'https:' || p.hostname !== 'github.com' || p.search || p.hash) return null;
        // Only a raw file link, rebuilt the same way it was made.
        const url = githubRawUrl(p.pathname.replace(/^(\/[^/]+\/[^/]+)\/raw\//, '$1/blob/'));
        return url && url === msg.url ? { type: msg.type, url } : null;
      }
      case 'alt-click':
        if (fromPage || !exactKeys(msg, ['type', 'url']) || !isHttpUrl(msg.url)) return null;
        return { type: msg.type, url: msg.url };
      case 'browser-download':
        if (!fromPage || !exactKeys(msg, ['type', 'url']) || !isHttpUrl(msg.url)) return null;
        return { type: msg.type, url: msg.url };
      case 'jobs-changed':
        if (!fromPage || !exactKeys(msg, ['type'])) return null;
        return { type: msg.type };
    }
    return null;
  }

  // listedJobs picks and orders the jobs the popup shows. Jobs whose saved
  // file is gone are dropped (hideDeleted) so "done" never points at a
  // missing file; finished jobs can be hidden altogether (showFinished).
  const ORDER = { running: 0, verifying: 1, retrying: 2, queued: 3, paused: 4, 'paused-disk': 4, 'paused-nodir': 4, failed: 5, done: 6, cancelled: 7 };
  function listedJobs(jobs, settings, limit) {
    const s = Object.assign({}, DEFAULTS, settings || {});
    const rank = (j) => (j.state in ORDER ? ORDER[j.state] : 8);
    return (jobs || [])
      .filter((j) => !(j.state === 'done' && ((!s.showFinished) || (s.hideDeleted && j.file_missing))))
      .sort((a, b) => (rank(a) - rank(b)) || String(b.created_at || '').localeCompare(String(a.created_at || '')))
      .slice(0, limit || 50);
  }

  // clearable: jobs "Clear finished" may forget (never a running one).
  const CLEARABLE = new Set(['done', 'failed', 'cancelled']);
  function clearable(jobs) { return (jobs || []).filter((j) => CLEARABLE.has(j.state)); }

  const ACTIVE = new Set(['queued', 'running', 'retrying', 'verifying']);
  function activeCount(jobs) { return (jobs || []).filter((j) => ACTIVE.has(j.state)).length; }

  function bytes(n) {
    if (n === undefined || n === null || n < 0) return 'unknown size';
    const u = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
    return (i === 0 ? n : n.toFixed(n < 10 ? 1 : 0)) + ' ' + u[i];
  }

  // baseName of a browser's download path ("C:\\x\\a.zip" -> "a.zip").
  function baseName(p) {
    if (typeof p !== 'string') return '';
    const parts = p.split(/[\\/]+/).filter(Boolean);
    return parts.length ? parts[parts.length - 1] : '';
  }

  // pickQuery builds the query string of the rdl window for a link.
  function pickQuery(d) {
    const q = new URLSearchParams();
    for (const k of ['url', 'referrer', 'name', 'mime', 'size', 'source']) {
      if (d[k] !== undefined && d[k] !== null && d[k] !== '') q.set(k, String(d[k]).slice(0, MAX_URL));
    }
    return q.toString();
  }

  // hostError turns a native messaging failure into advice.
  function hostError(text) {
    text = String(text || '');
    if (/not found|no such native application|isn't installed|not installed/i.test(text)) {
      return 'rdl isn’t connected to this browser yet. Run “rdl browser install”, then restart the browser.';
    }
    if (/forbidden|access to the specified native messaging host is forbidden/i.test(text)) {
      return 'rdl doesn’t accept this copy of the extension. Run “rdl browser install --extension-id <id>” with this extension’s ID.';
    }
    if (/exited|disconnected|closed/i.test(text) || !text) {
      return 'rdl stopped answering. Check that rdl is installed (“rdl browser status”).';
    }
    return text;
  }

  const RDL = { DEFAULTS, HOST_NAME, isHttpUrl, normalizeSite, hostMatches, shouldCapture, githubRepo, githubRawUrl, interceptRaw, validateMessage,
    activeCount, listedJobs, clearable, bytes, baseName, pickQuery, hostError };
  root.RDL = RDL;
  if (typeof module !== 'undefined' && module.exports) module.exports = RDL;
})(typeof globalThis !== 'undefined' ? globalThis : this);
