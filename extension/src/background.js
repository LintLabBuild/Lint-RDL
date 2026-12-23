'use strict';
// rdl background: captures browser downloads, the context menu, the GitHub
// button's requests and the toolbar badge. Chrome runs it as a service
// worker (importScripts), Firefox as a background script after lib.js and
// native.js.
if (typeof importScripts === 'function' && typeof RDL === 'undefined') importScripts('lib.js', 'native.js');

const api = globalThis.browser || globalThis.chrome;
const native = new RDLNative();
const EXT_BASE = api.runtime.getURL('');

// Links the user chose to download in the browser: not captured again
// (once each, for a minute).
const bypass = new Map();
// The last link clicked with Alt held (only when that setting is on).
let alt = { url: '', until: 0 };

async function settings() {
  try {
    const s = await api.storage.local.get(Object.keys(RDL.DEFAULTS));
    return Object.assign({}, RDL.DEFAULTS, s);
  } catch (e) {
    return Object.assign({}, RDL.DEFAULTS);
  }
}

function takeBypass(...urls) {
  const now = Date.now();
  for (const [u, exp] of bypass) if (exp < now) bypass.delete(u);
  for (const u of urls) {
    if (u && bypass.has(u)) { bypass.delete(u); return true; }
  }
  return false;
}

function openPick(d) {
  const url = api.runtime.getURL('pick.html') + '?' + RDL.pickQuery(d);
  return api.windows.create({ url, type: 'popup', width: 480, height: 700, focused: true });
}

api.downloads.onCreated.addListener(async (item) => {
  const s = await settings();
  const altHeld = s.altSkip && Date.now() < alt.until && (alt.url === item.url || alt.url === item.finalUrl || !alt.url);
  const d = RDL.shouldCapture(item, s, { selfId: api.runtime.id, bypass: takeBypass(item.url, item.finalUrl), alt: altHeld });
  if (!d.capture) return;
  try {
    await api.downloads.cancel(item.id);
  } catch (e) { /* finished already: see below */ }
  try {
    const [now] = await api.downloads.search({ id: item.id });
    if (now && now.state === 'complete') return; // too quick: the browser has it
    await api.downloads.erase({ id: item.id });
  } catch (e) { /* gone */ }
  // rdl follows redirects itself (each hop is checked), keeps the link that
  // stays valid (signed CDN links expire), and reads Hugging Face's checksum
  // from the redirect: so it gets the link that was clicked.
  openPick({
    url: item.url, referrer: item.referrer || '', name: RDL.baseName(item.filename), mime: item.mime || '',
    size: item.totalBytes > 0 ? item.totalBytes : '', source: 'capture',
  });
});

// One entry per kind of thing right-clicked, each with its own title (the
// browser groups an extension's entries under one submenu, so identical
// titles looked like duplicates). A linked image shows two: link and image.
const MENUS = [
  { id: 'rdl-link', title: 'Download link with rdl', contexts: ['link'] },
  { id: 'rdl-image', title: 'Download image with rdl', contexts: ['image'] },
  { id: 'rdl-video', title: 'Download video with rdl', contexts: ['video'] },
  { id: 'rdl-audio', title: 'Download audio with rdl', contexts: ['audio'] },
  { id: 'rdl-page', title: 'Download this page with rdl', contexts: ['page'] },
];
function createMenus() {
  api.contextMenus.removeAll(() => {
    for (const m of MENUS) api.contextMenus.create(m);
  });
}
// The badge isn't refreshed at browser start: that would start rdl's
// service just because the browser opened.
api.runtime.onInstalled.addListener(createMenus);

api.contextMenus.onClicked.addListener((info) => {
  const url = info.menuItemId === 'rdl-link' ? info.linkUrl : info.menuItemId === 'rdl-page' ? (info.frameUrl || info.pageUrl) : info.srcUrl;
  // Only direct http(s) links: blob:, data: and stream sources can't be
  // fetched by rdl (and streaming sites are refused by rdl anyway).
  if (!RDL.isHttpUrl(url)) return;
  openPick({ url, referrer: info.pageUrl || '', source: 'menu' });
});

api.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  const m = RDL.validateMessage(msg, sender, api.runtime.id, EXT_BASE);
  if (!m) return false;
  handle(m).then(sendResponse, (e) => sendResponse({ ok: false, message: String((e && e.message) || e) }));
  return true;
});

async function handle(m) {
  switch (m.type) {
    case 'github-repo':
      await openPick({ url: m.url, source: 'github' });
      return { ok: true };
    case 'github-file':
      // 'capture': the window also offers "Let the browser download it",
      // which a private repository needs (rdl has no GitHub login).
      await openPick({ url: m.url, referrer: 'https://github.com/', source: 'capture' });
      return { ok: true };
    case 'alt-click':
      alt = { url: m.url, until: Date.now() + 4000 };
      return { ok: true };
    case 'browser-download':
      bypass.set(m.url, Date.now() + 60000);
      await api.downloads.download({ url: m.url });
      return { ok: true };
    case 'jobs-changed':
      refreshBadge();
      return { ok: true };
  }
  return { ok: false };
}

// The badge shows how many rdl downloads are active. rdl pushes a
// "changed" message through the open native port when a job of this
// browser changes state, so the badge updates on change and uses none of
// the per-minute command budget; each change costs one list. When nothing
// is active the port is closed and rdl's host process exits. (An older rdl
// without "watch" is polled every 3 s as before.)
let watching = false;
let refreshTimer = null;
let polling = false;

native.onEvent = (name) => { if (name === 'changed') scheduleRefresh(); };
native.onDisconnect = () => { watching = false; };

function scheduleRefresh() {
  if (refreshTimer) return;
  refreshTimer = setTimeout(() => { refreshTimer = null; refreshBadge(); }, 500);
}

// showBadge lists the jobs, sets the badge and returns the active count
// (-1 if rdl didn't answer).
async function showBadge() {
  const r = await native.call('list', [], null, 15000);
  const n = r.ok ? RDL.activeCount(r.data) : 0;
  await api.action.setBadgeText({ text: n ? String(n) : '' });
  if (n) await api.action.setBadgeBackgroundColor({ color: '#2f6fd6' });
  return r.ok ? n : -1;
}

function stopWatching() {
  watching = false;
  if (refreshTimer) { clearTimeout(refreshTimer); refreshTimer = null; }
  native.close();
}

async function refreshBadge() {
  if (polling) return;
  if (!watching) {
    const w = await native.call('watch', [], null, 15000);
    if (!w.ok) {
      if (w.disconnected || !/not available/.test(w.message)) { native.close(); await showBadgeOnce(); return; }
      await pollBadge(); // an older rdl: no event stream
      return;
    }
    watching = true;
  }
  const n = await showBadge();
  if (n <= 0) stopWatching();
}

// showBadgeOnce: rdl isn't reachable, so show nothing and stay idle.
async function showBadgeOnce() {
  watching = false;
  await api.action.setBadgeText({ text: '' });
}

// pollBadge is the fallback for an rdl that can't push changes.
async function pollBadge() {
  polling = true;
  try {
    for (;;) {
      if ((await showBadge()) <= 0) break;
      await new Promise((res) => setTimeout(res, 3000));
    }
  } finally {
    polling = false;
    native.close();
  }
}
