'use strict';
// End-to-end test of the real extension in Chromium with a real rdl
// service (runs in CI, the "browser" job):
//
//   NODE_PATH=/opt/node22/lib/node_modules node extension/test/e2e.js [--screenshots]
//
// It builds rdl and the extension, starts `rdl serve` in a temporary state
// folder, registers the native host in the test browser profile, loads the
// unpacked extension and clicks through: a captured download, a Hugging
// Face-style resolve link, the GitHub button, "Let the browser download
// it", and downloads that must not be captured.
const { chromium } = require('playwright');
const assert = require('node:assert');
const { execFileSync, spawn } = require('node:child_process');
const crypto = require('node:crypto');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');

const repo = path.resolve(__dirname, '..', '..');
const shots = process.argv.includes('--screenshots') ? path.join(repo, 'docs', 'tasks', '05-browser-extension', 'screenshots') : '';
const EXT_ID = 'hifjggkfgfbbhjdkmpljflgoapmllbfn';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const sha256 = (b) => crypto.createHash('sha256').update(b).digest('hex');

function content(n, seed) {
  const b = Buffer.alloc(n);
  let x = seed;
  for (let i = 0; i < n; i++) { x = (x * 1103515245 + 12345) & 0x7fffffff; b[i] = x >> 16; }
  return b;
}

// Local file server: a page with download links, a Hugging Face-style
// resolve link (302 to a "CDN" with X-Linked-ETag / X-Linked-Size), and
// files with range support.
function fileServer(files) {
  const srv = http.createServer((req, res) => {
    const u = new URL(req.url, 'http://x');
    if (u.pathname === '/favicon.ico') { res.writeHead(204); res.end(); return; }
    if (u.pathname === '/page.html') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(srv.page);
      return;
    }
    if (u.pathname === '/org/model/resolve/main/model.safetensors') {
      const f = files['/cdn/model.safetensors'];
      res.writeHead(302, {
        Location: '/cdn/model.safetensors?X-Amz-Expires=3600&X-Amz-Signature=abc123',
        'X-Linked-ETag': '"' + sha256(f) + '"', 'X-Linked-Size': String(f.length), 'X-Repo-Commit': 'deadbeef',
      });
      res.end();
      return;
    }
    // A file only the logged-in browser may fetch (a cookie rdl doesn't have).
    if (u.pathname === '/gated.bin' && !/(^|;\s*)session=ok/.test(req.headers.cookie || '')) {
      res.writeHead(403, { 'Content-Type': 'text/plain' });
      res.end('log in first');
      return;
    }
    const f = files[u.pathname];
    if (!f) { res.writeHead(404); res.end('not found'); return; }
    const headers = {
      'Content-Type': 'application/octet-stream', 'Accept-Ranges': 'bytes', ETag: '"' + sha256(f).slice(0, 16) + '"',
      'Last-Modified': 'Tue, 01 Dec 2026 10:00:00 GMT', 'Content-Disposition': 'attachment; filename="' + path.basename(u.pathname) + '"',
    };
    const m = /^bytes=(\d+)-(\d*)$/.exec(req.headers.range || '');
    if (m) {
      const start = +m[1];
      const end = m[2] ? Math.min(+m[2], f.length - 1) : f.length - 1;
      res.writeHead(206, Object.assign(headers, { 'Content-Range': `bytes ${start}-${end}/${f.length}`, 'Content-Length': end - start + 1 }));
      res.end(req.method === 'HEAD' ? undefined : f.subarray(start, end + 1));
      return;
    }
    res.writeHead(200, Object.assign(headers, { 'Content-Length': f.length }));
    res.end(req.method === 'HEAD' ? undefined : f);
  });
  return new Promise((r) => srv.listen(0, '127.0.0.1', () => r(srv)));
}

async function waitFile(p, want, ms) {
  const end = Date.now() + (ms || 30000);
  while (Date.now() < end) {
    try {
      const b = fs.readFileSync(p);
      if (sha256(b) === want) return;
    } catch (e) { /* not yet */ }
    await sleep(200);
  }
  throw new Error('file not finished: ' + p);
}

async function main() {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'rdl-e2e-'));
  const env = Object.assign({}, process.env, {
    RDL_STATE_DIR: path.join(tmp, 'st'), RDL_CONFIG: path.join(tmp, 'cfg', 'config.yaml'), RDL_CONFIG_DIR: path.join(tmp, 'cfg'),
    // The browser and rdl reach the local test servers directly.
    NO_PROXY: '127.0.0.1,localhost', no_proxy: '127.0.0.1,localhost',
  });
  const root = path.join(tmp, 'Downloads');
  fs.mkdirSync(root);
  const rdlBin = path.join(tmp, 'rdl');
  const rdl = (...args) => execFileSync(rdlBin, args, { env, encoding: 'utf8' });
  console.log('building rdl, rdl-testserver and the extension…');
  execFileSync('go', ['build', '-o', rdlBin, './cmd/rdl'], { cwd: repo, stdio: 'inherit' });
  execFileSync('go', ['build', '-o', path.join(tmp, 'rdl-testserver'), './cmd/rdl-testserver'], { cwd: repo, stdio: 'inherit' });
  execFileSync('go', ['run', './extension/build', '-out', path.join(tmp, 'ext')], { cwd: repo, stdio: 'inherit' });
  rdl('roots', 'add', root);
  rdl('allow-private', 'add', '127.0.0.1'); // this temporary config only
  rdl('config', 'set', 'favorite_folders', 'false');
  rdl('config', 'set', 'disk_min_free_gb', '0');

  // rdl-testserver: the file for case (a).
  // Big enough that the browser can't finish it before the extension
  // cancels it (a 3 MB local file sometimes completed first on CI, and the
  // extension then leaves it to the browser: no pick window).
  const ts = spawn(path.join(tmp, 'rdl-testserver'), ['-size', '256MB'], { env });
  const tsInfo = await new Promise((resolve, reject) => {
    let out = '';
    ts.stdout.on('data', (d) => {
      out += d;
      const m = /at (http\S+)[\s\S]*sha256 ([0-9a-f]{64})/.exec(out);
      if (m) resolve({ url: m[1], sha: m[2] });
    });
    ts.on('exit', () => reject(new Error('testserver exited: ' + out)));
  });

  const files = {
    '/cdn/model.safetensors': content(2 << 20, 7),
    '/big.bin': content(2 << 20, 3),
    '/small.bin': content(10 << 10, 5),
    '/excluded.bin': content(2 << 20, 9),
    '/gated.bin': content(2 << 20, 11),
  };
  const fsrv = await fileServer(files);
  const port = fsrv.address().port;
  const base = 'http://127.0.0.1:' + port;
  fsrv.page = `<!doctype html><title>Downloads</title><h1>Test downloads</h1><ul>
    <li><a id="a" href="${tsInfo.url}">file.bin (rdl-testserver)</a>
    <li><a id="hf" href="${base}/org/model/resolve/main/model.safetensors?download=true">model.safetensors (Hugging Face style)</a>
    <li><a id="big" href="${base}/big.bin">big.bin</a>
    <li><a id="small" href="${base}/small.bin">small.bin (10 KB)</a>
    <li><a id="gated" href="${base}/gated.bin">gated.bin (needs the browser's login cookie)</a>
    <li><a id="excluded" href="http://localhost:${port}/excluded.bin">excluded.bin (on localhost)</a></ul>`;

  // rdl serve in the temporary state folder.
  const serve = spawn(rdlBin, ['serve'], { env, stdio: ['ignore', 'ignore', 'pipe'] });
  let serveLog = '';
  serve.stderr.on('data', (d) => { serveLog += d; });
  for (let i = 0; ; i++) {
    try { rdl('serve', 'status'); break; } catch (e) { if (i > 100) throw new Error('rdl serve did not start: ' + serveLog); await sleep(100); }
  }

  // The test profile: Chromium reads user-level hosts from
  // <user-data-dir>/NativeMessagingHosts.
  const profile = path.join(tmp, 'profile');
  rdl('browser', 'install', '--dir', path.join(profile, 'NativeMessagingHosts'));
  const extDir = path.join(tmp, 'ext', 'chrome');
  const ctx = await chromium.launchPersistentContext(profile, {
    channel: 'chromium', // the new headless mode, which loads extensions
    headless: !process.env.HEADED,
    env,
    deviceScaleFactor: 2,
    viewport: { width: 1100, height: 720 },
    args: ['--disable-extensions-except=' + extDir, '--load-extension=' + extDir, '--no-proxy-server'],
  });
  debugCtx = ctx;
  const problems = [];
  const watch = (p) => {
    p.on('console', (m) => { if (m.type() === 'error' || /Content Security Policy/i.test(m.text())) problems.push(p.url() + ': ' + m.text()); });
    p.on('pageerror', (e) => problems.push(p.url() + ': ' + e.message));
  };
  ctx.on('page', watch);
  let sw = ctx.serviceWorkers()[0];
  if (!sw) sw = await ctx.waitForEvent('serviceworker');
  assert.equal(new URL(sw.url()).host, EXT_ID, 'the key in the manifest fixes the extension ID');
  sw.on('console', (m) => { if (m.type() === 'error') problems.push('service worker: ' + m.text()); });

  const pickWindow = () => ctx.waitForEvent('page', { predicate: (p) => p.url().includes('/pick.html'), timeout: 15000 });
  const noPickWindow = async (ms) => {
    try { await ctx.waitForEvent('page', { predicate: (p) => p.url().includes('/pick.html'), timeout: ms }); } catch (e) { return; }
    throw new Error('a download was captured that should not have been');
  };
  const page = await ctx.newPage();
  await page.goto(base + '/page.html');

  // (a) A download link → captured → probe + suggestions → New folder → rdl.
  console.log('(a) captured download');
  let [pick] = await Promise.all([pickWindow(), page.click('#a')]);
  await pick.waitForSelector('#probe .fact');
  await pick.waitForSelector('#folders .choice');
  const facts = await pick.locator('#probe .facts').innerText();
  assert.match(facts, /Size\s*256 MB/);
  assert.match(facts, /Resumable\s*yes/);
  assert.ok(await pick.locator('.choice').count() >= 2, 'suggestions plus Other…');
  assert.ok(await pick.locator('#browser-btn').isVisible(), 'the browser fallback is offered');
  await pick.click('text=Other…');
  await pick.click('.browse button >> nth=0');
  await pick.click('button:has-text("New folder")');
  await pick.fill('input[aria-label="New folder name"]', 'From browser');
  await pick.click('button:has-text("Create")');
  await pick.waitForSelector('.crumbs >> text=From browser');
  await pick.click('#save-here');
  await pick.waitForSelector('.choice.selected >> text=From browser');
  await pick.click('#download-btn');
  await pick.waitForSelector('#done');
  await waitFile(path.join(root, 'From browser', 'file.bin'), tsInfo.sha);
  const browserItems = await sw.evaluate((u) => chrome.downloads.search({ url: u }), tsInfo.url);
  assert.equal(browserItems.filter((i) => i.state === 'complete').length, 0, 'the browser\'s own download was cancelled');

  // (b) Hugging Face resolve link: captured; the checksum from the redirect.
  console.log('(b) Hugging Face resolve link');
  [pick] = await Promise.all([pickWindow(), page.click('#hf')]);
  const hfURL = new URL(pick.url()).searchParams.get('url');
  assert.match(hfURL, /\/resolve\/main\/model\.safetensors/, 'rdl gets the resolve link, not the signed CDN link');
  await pick.waitForSelector('#probe .fact');
  await pick.waitForSelector('#download-btn:not([disabled])');
  const hfFacts = await pick.locator('#probe').innerText();
  assert.match(hfFacts, /SHA-256/);
  assert.match(hfFacts, /model\.safetensors/);
  if (shots) {
    // Screenshots of the same window in a normal tab (fixed size, 2x).
    const shot = await ctx.newPage();
    await shot.setViewportSize({ width: 480, height: 640 });
    for (const scheme of ['light', 'dark']) {
      await shot.emulateMedia({ colorScheme: scheme });
      await shot.goto(pick.url());
      await shot.waitForSelector('#download-btn:not([disabled])');
      await shot.screenshot({ path: path.join(shots, 'popup-' + scheme + '.png') });
    }
    await shot.close();
  }
  // rdl learned the folder picked in (a) for this site: it is first.
  const hfDir = await pick.locator('.choice.selected').getAttribute('title');
  assert.equal(hfDir, path.join(fs.realpathSync(root), 'From browser'));
  assert.match(await pick.locator('.choice.selected').innerText(), /last time for 127\.0\.0\.1|127\.0\.0\.1/);
  await pick.click('#download-btn');
  await pick.waitForSelector('#done');
  await waitFile(path.join(hfDir, 'model.safetensors'), sha256(files['/cdn/model.safetensors']));

  // (b2) "+ New folder" in the folder list, then "Move…" from the popup.
  console.log('(b2) + New folder and Move');
  const np = await ctx.newPage();
  await np.goto(`chrome-extension://${EXT_ID}/pick.html?` + new URLSearchParams({ url: tsInfo.url, source: 'menu' }));
  await np.click('#new-folder');
  await np.fill('input[aria-label="New folder name"]', 'Made here');
  await np.click('button:has-text("Create")');
  await np.waitForSelector('.choice.selected >> text=Made here');
  await np.close();
  const bar = await ctx.newPage();
  await bar.goto(`chrome-extension://${EXT_ID}/popup.html`);
  const job = bar.locator('li.job', { hasText: 'model.safetensors' });
  await job.locator('button[aria-label="Open folder"]').waitFor();
  const [mv] = await Promise.all([pickWindow(), job.locator('button[aria-label="Move…"]').click()]);
  await mv.click('.browse button >> nth=0');
  await mv.click('.browse button:has-text("Made here")');
  await mv.click('#save-here');
  await mv.waitForSelector('#done');
  await waitFile(path.join(root, 'Made here', 'model.safetensors'), sha256(files['/cdn/model.safetensors']));
  await bar.close();

  // (c) GitHub: the button next to "Code", after client-side navigation too.
  console.log('(c) GitHub button');
  const fixture = fs.readFileSync(path.join(__dirname, 'fixtures', 'github-repo.html'), 'utf8');
  await ctx.route('https://github.com/**', (r) => r.fulfill({ status: 200, contentType: 'text/html', body: fixture }));
  const gh = await ctx.newPage();
  await gh.goto('https://github.com/octocat/Hello-World');
  await gh.waitForSelector('[data-rdl-button]');
  const placed = await gh.evaluate(() => {
    const b = document.querySelector('[data-rdl-button]');
    const prev = b.previousElementSibling;
    return { url: b.getAttribute('data-rdl-button'), nextToCode: !!prev && /Code/.test(prev.textContent), count: document.querySelectorAll('[data-rdl-button]').length };
  });
  assert.deepEqual(placed, { url: 'https://github.com/octocat/Hello-World', nextToCode: true, count: 1 });
  if (shots) {
    for (const scheme of ['light', 'dark']) {
      await gh.emulateMedia({ colorScheme: scheme });
      await gh.locator('#file-nav').screenshot({ path: path.join(shots, 'github-button-' + scheme + '.png') });
    }
    await gh.emulateMedia({ colorScheme: 'light' });
  }
  // Turbo-style navigation: new URL, the header re-rendered.
  await gh.evaluate(() => {
    history.pushState({}, '', '/octocat/Hello-World/tree/dev');
    const nav = document.querySelector('#file-nav');
    const fresh = nav.cloneNode(true);
    fresh.querySelector('[data-rdl-button]').remove();
    nav.replaceWith(fresh);
    document.dispatchEvent(new Event('turbo:load'));
  });
  await gh.waitForSelector('[data-rdl-button="https://github.com/octocat/Hello-World/tree/dev"]');
  assert.equal(await gh.locator('[data-rdl-button]').count(), 1);
  // Not a repository page: no button.
  await gh.evaluate(() => { history.pushState({}, '', '/octocat/Hello-World/issues'); document.body.append(document.createElement('div')); });
  await gh.waitForSelector('[data-rdl-button]', { state: 'detached' });
  await gh.evaluate(() => { history.pushState({}, '', '/octocat/Hello-World'); document.body.append(document.createElement('div')); });
  await gh.waitForSelector('[data-rdl-button="https://github.com/octocat/Hello-World"]');
  [pick] = await Promise.all([pickWindow(), gh.click('[data-rdl-button]')]);
  await pick.waitForSelector('#probe .fact', { timeout: 30000 });
  const gitFacts = await pick.locator('#probe').innerText();
  assert.match(gitFacts, /Git repository/);
  assert.match(gitFacts, /Repository\s*octocat\/Hello-World/);
  assert.match(gitFacts, /Git installed/);
  assert.equal(await pick.locator('#browser-btn').count(), 0, 'no browser fallback for a repository');
  await pick.waitForSelector('#folders .choice');
  if (shots) {
    const shot = await ctx.newPage();
    await shot.setViewportSize({ width: 480, height: 640 });
    await shot.goto(pick.url());
    await shot.waitForSelector('#folders .choice');
    await shot.screenshot({ path: path.join(shots, 'popup-git-light.png') });
    await shot.close();
  }
  await pick.close();
  // "Download raw file": rdl asks, with the file's own link.
  await gh.evaluate(() => {
    history.pushState({}, '', '/octocat/Hello-World/blob/main/README');
    const b = document.createElement('button');
    b.setAttribute('data-testid', 'download-raw-button');
    b.textContent = 'Download raw file';
    b.addEventListener('click', () => { window.pageDownloaded = true; });
    document.body.append(b);
  });
  [pick] = await Promise.all([pickWindow(), gh.click('[data-testid="download-raw-button"]')]);
  assert.equal(new URL(pick.url()).searchParams.get('url'), 'https://github.com/octocat/Hello-World/raw/main/README');
  assert.equal(await gh.evaluate(() => !!window.pageDownloaded), false, 'the page\'s own download did not start');
  await pick.close();
  await gh.close();

  // (d) "Let the browser download it": the browser downloads it, once,
  // and it isn't captured again.
  console.log('(d) let the browser download it');
  [pick] = await Promise.all([pickWindow(), page.click('#big')]);
  await pick.waitForSelector('#browser-btn');
  await Promise.all([pick.waitForEvent('close'), noPickWindow(3000), pick.click('#browser-btn')]);
  const big = await sw.evaluate((u) => chrome.downloads.search({ url: u }), base + '/big.bin');
  assert.equal(big.length, 1, 'one browser download');

  // (e) Below the size threshold, and an excluded site: not captured.
  console.log('(e) small file and excluded site');
  await Promise.all([noPickWindow(3000), page.click('#small')]);
  await sw.evaluate(() => chrome.storage.local.set({ excluded: ['localhost'] }));
  await Promise.all([noPickWindow(3000), page.click('#excluded')]);
  for (const u of [base + '/small.bin', 'http://localhost:' + port + '/excluded.bin']) {
    const items = await sw.evaluate((x) => chrome.downloads.search({ url: x }), u);
    assert.equal(items.length, 1, u + ' downloaded by the browser');
  }
  assert.equal(fs.existsSync(path.join(root, 'big.bin')) || fs.existsSync(path.join(root, 'small.bin')), false, 'rdl did not download them');

  // (g) A download that needs the browser's login cookie: rdl's probe is
  // refused and says so, and "Let the browser download it" still gets it.
  console.log('(g) gated download falls back to the browser');
  await ctx.addCookies([{ name: 'session', value: 'ok', url: base }]);
  [pick] = await Promise.all([pickWindow(), page.click('#gated')]);
  await pick.waitForSelector('#probe .note, #error');
  assert.match(await pick.locator('main').innerText(), /Access denied \(403\)|needs a login/);
  await pick.waitForSelector('#browser-advice');
  assert.match(await pick.locator('#browser-btn').getAttribute('class'), /primary/, 'the browser is the main way out');
  assert.doesNotMatch(await pick.locator('#download-btn').getAttribute('class'), /primary/);
  if (shots) {
    const shot = await ctx.newPage();
    await shot.setViewportSize({ width: 480, height: 640 });
    await shot.goto(pick.url());
    await shot.waitForSelector('#browser-advice');
    await shot.screenshot({ path: path.join(shots, 'popup-refused-light.png') });
    await shot.close();
  }
  await Promise.all([pick.waitForEvent('close'), noPickWindow(3000), pick.click('#browser-btn')]);
  for (let i = 0; ; i++) {
    const g = await sw.evaluate((u) => chrome.downloads.search({ url: u }), base + '/gated.bin');
    if (g.length === 1 && g[0].state === 'complete' && g[0].fileSize === files['/gated.bin'].length) break;
    if (i > 50) throw new Error('the browser did not download the gated file: ' + JSON.stringify(g));
    await sleep(100);
  }

  // (h) A link rdl's policy refuses (a private address): rdl's reason is
  // shown and the browser fallback is offered, so the download isn't lost.
  console.log('(h) refused link keeps the browser fallback');
  const refused = await ctx.newPage();
  await refused.goto(`chrome-extension://${EXT_ID}/pick.html?` + new URLSearchParams({ url: 'http://10.255.255.1/x.bin', source: 'capture' }));
  await refused.waitForSelector('#error');
  assert.match(await refused.locator('#error').innerText(), /private|not allowed|refuse|blocked/i);
  assert.ok(await refused.locator('#browser-btn').isVisible(), 'the browser fallback is offered for a refused link');
  assert.match(await refused.locator('#browser-btn').getAttribute('class'), /primary/);
  await refused.close();

  // (i) The GitHub page's own scripts can't press the button: a synthetic
  // click opens nothing.
  console.log('(i) synthetic click on the GitHub button');
  const gh2 = await ctx.newPage();
  await gh2.goto('https://github.com/octocat/Hello-World');
  await gh2.waitForSelector('[data-rdl-button]');
  await Promise.all([noPickWindow(3000), gh2.evaluate(() => document.querySelector('[data-rdl-button]').click())]);
  await gh2.close();

  // The toolbar popup lists this browser's rdl downloads.
  const pop = await ctx.newPage();
  await pop.setViewportSize({ width: 380, height: 420 });
  await pop.goto(`chrome-extension://${EXT_ID}/popup.html`);
  await pop.waitForSelector('.job');
  assert.equal(await pop.locator('.job').count(), 2);
  assert.match(await pop.locator('.jobs').innerText(), /Done/);

  // The popup never scrolls sideways or clips, however long names and paths
  // are; its buttons are icons with a name, no two alike.
  for (const width of [320, 410, 600]) {
    await pop.setViewportSize({ width, height: 420 });
    const bad = await pop.evaluate(() => {
      // In one step: the popup's 2 s refresh can't put the short text back.
      for (const e of document.querySelectorAll('.job-name, .where')) e.textContent = 'very-long-name-'.repeat(20);
      const out = [];
      const wrap = document.querySelector('.wrap');
      if (document.documentElement.scrollWidth > innerWidth) out.push('page scrolls sideways');
      if (wrap.scrollWidth > wrap.clientWidth) out.push('list scrolls sideways');
      for (const li of document.querySelectorAll('li.job')) {
        const edge = li.getBoundingClientRect().right;
        for (const e of li.querySelectorAll('.pill, button')) {
          if (e.getBoundingClientRect().right > Math.min(edge, innerWidth)) out.push('clipped: ' + e.className);
        }
        const buttons = [...li.querySelectorAll('button')];
        if (buttons.some((b) => !b.title || !b.getAttribute('aria-label') || b.textContent)) out.push('a button without a name, or with text');
        const icons = buttons.map((b) => b.innerHTML);
        if (new Set(icons).size !== icons.length) out.push('two buttons look the same');
      }
      return out;
    });
    assert.deepEqual(bad, [], 'popup at ' + width + ' px');
  }
  await pop.setViewportSize({ width: 380, height: 420 });
  if (shots) {
    for (const scheme of ['light', 'dark']) {
      await pop.emulateMedia({ colorScheme: scheme });
      await pop.screenshot({ path: path.join(shots, 'toolbar-' + scheme + '.png') });
    }
    const opt = await ctx.newPage();
    await opt.setViewportSize({ width: 700, height: 760 });
    await opt.goto(`chrome-extension://${EXT_ID}/options.html`);
    await opt.waitForSelector('#conn:not(:empty)');
    await opt.waitForFunction(() => !/Checking/.test(document.querySelector('#conn').textContent));
    await opt.screenshot({ path: path.join(shots, 'options-light.png') });
  }
  const jobs = JSON.parse(rdl('list', '--json'));
  assert.deepEqual([...new Set(jobs.map((j) => j.owner))], ['browser:chromium']);

  // (f) No console errors and no CSP violations anywhere.
  assert.deepEqual(problems, []);
  await ctx.close();
  rdl('serve', '--stop');
  ts.kill();
  fsrv.close();
  fs.rmSync(tmp, { recursive: true, force: true });
  console.log('e2e: all passed');
}

let debugCtx = null;
main().catch(async (e) => {
  console.error(e);
  if (debugCtx) for (const p of debugCtx.pages()) { try { console.error('--- ' + p.url() + '\n' + await p.evaluate(() => document.body.innerText)); } catch (x) { /* closed */ } }
  process.exit(1);
});
