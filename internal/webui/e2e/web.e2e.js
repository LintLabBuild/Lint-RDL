// Browser test of the rdl web UI (tasks 04 and 04b). Not run in CI (CI has no
// Playwright). Run it from the repository root:
//
//   node internal/webui/e2e/web.e2e.js            # needs Go, Node and Playwright (chromium)
//   SHOTS=1 node internal/webui/e2e/web.e2e.js    # also writes docs/tasks/04b-ui-polish/screenshots/*.png
//
// It builds rdl and rdl-testserver, starts `rdl serve` with the web UI in a
// temporary config/state (allow_private 127.0.0.1 only there), signs in
// with `rdl web link`, adds a link, checks the probe, picks a suggested
// folder, watches progress to done, pauses and resumes another job, signs in
// with a password, and checks: no console errors or CSP violations, no
// element overflowing its container at 1280 / 1024 / 853 / 640 / 390 px
// (100 / 125 / 150 / 200 % zoom and a phone), security headers.
'use strict';
const { chromium } = require('playwright');
const { spawn, execFileSync } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const net = require('net');

const repo = path.resolve(__dirname, '..', '..', '..');
const shotsDir = path.join(repo, 'docs', 'tasks', '04b-ui-polish', 'screenshots');
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'rdl-e2e-'));
const exe = process.platform === 'win32' ? '.exe' : '';
const procs = [];
let failures = 0;

function log(...a) { console.log('·', ...a); }
function check(cond, msg) {
  if (cond) { console.log('  ok  ', msg); return; }
  failures++;
  console.log('  FAIL', msg);
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function freePort() {
  return new Promise((resolve) => {
    const s = net.createServer();
    s.listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => resolve(p)); });
  });
}

function start(cmd, args, env, waitFor) {
  return new Promise((resolve, reject) => {
    const p = spawn(cmd, args, { env, stdio: ['ignore', 'pipe', 'pipe'] });
    procs.push(p);
    let out = '';
    const on = (b) => {
      out += b.toString();
      const m = out.match(waitFor);
      if (m) resolve({ p, m, out: () => out });
    };
    p.stdout.on('data', on);
    p.stderr.on('data', on);
    p.on('exit', (code) => reject(new Error(cmd + ' exited ' + code + ':\n' + out)));
    setTimeout(() => reject(new Error('timeout waiting for ' + waitFor + ' from ' + cmd + ':\n' + out)), 60000);
  });
}

async function main() {
  log('build');
  const bin = path.join(tmp, 'bin');
  execFileSync('go', ['build', '-o', path.join(bin, 'rdl' + exe), './cmd/rdl'], { cwd: repo, stdio: 'inherit' });
  execFileSync('go', ['build', '-o', path.join(bin, 'rdl-testserver' + exe), './cmd/rdl-testserver'], { cwd: repo, stdio: 'inherit' });
  const rdlBin = path.join(bin, 'rdl' + exe);

  // Save folders with a few subfolders, so the picker has something to show.
  const root = path.join(tmp, 'Downloads');
  for (const d of ['Models', 'Games/Cyberpunk 2077/Mods', 'Projects/Lint-RDL', 'Projects/A very long project folder name that must not clip the layout', 'College']) {
    fs.mkdirSync(path.join(root, d), { recursive: true });
  }
  const now = Date.now() / 1000;
  fs.utimesSync(path.join(root, 'Projects/Lint-RDL'), now, now + 10);
  const port = await freePort();
  const cfgDir = path.join(tmp, 'cfg');
  fs.mkdirSync(cfgDir);
  fs.writeFileSync(path.join(cfgDir, 'config.yaml'), [
    'roots:', '  - ' + JSON.stringify(root), 'disk_min_free_gb: 0', 'favorite_folders: false',
    'allow_private: [127.0.0.1]', "speed_limit: '3MB/s'",
    'web:', '  enabled: true', '  bind: 127.0.0.1:' + port, '',
  ].join('\n'));
  const env = Object.assign({}, process.env, {
    RDL_CONFIG: path.join(cfgDir, 'config.yaml'), RDL_CONFIG_DIR: cfgDir, RDL_STATE_DIR: path.join(tmp, 'st'),
    NO_PROXY: '127.0.0.1,localhost', no_proxy: '127.0.0.1,localhost',
  });
  const rdl = (...args) => execFileSync(rdlBin, args, { env, encoding: 'utf8' });

  log('test server');
  const ts = await start(path.join(bin, 'rdl-testserver' + exe), ['-size', '12MB'], env, /serving \d+ bytes at (http:\/\/[^\s/]+)/);
  const base = ts.m[1];

  log('rdl serve with the web UI on port', port);
  await start(rdlBin, ['serve'], env, /web UI on http/);
  const origin = 'http://127.0.0.1:' + port;

  // Teach rdl one choice and mark a parent, so suggestions have reasons.
  rdl('add', base + '/model.safetensors?learn=1', '--to', path.join(root, 'Models'));
  rdl('folders', 'parent', 'add', path.join(root, 'Projects'));

  const link = rdl('web', 'link').split('\n')[0].trim();
  check(link.startsWith(origin + '/login?code='), 'rdl web link prints a login link: ' + link.replace(/code=.*/, 'code=…'));

  const browser = await chromium.launch();
  const errors = [];
  const watch = (page, label) => {
    page.on('console', (m) => { if (m.type() === 'error') errors.push(label + ': ' + m.text()); });
    page.on('pageerror', (e) => errors.push(label + ': ' + e.message));
  };

  // Not signed in: the app redirects to the sign-in page.
  const anon = await browser.newContext({ viewport: { width: 1280, height: 860 } });
  const ap = await anon.newPage();
  watch(ap, 'anon');
  const r0 = await ap.goto(origin + '/');
  check(ap.url().endsWith('/login'), 'no session → /login');
  const h0 = r0.headers();
  check((h0['content-security-policy'] || '').includes("script-src 'self'") && h0['x-content-type-options'] === 'nosniff' &&
    h0['referrer-policy'] === 'no-referrer' && (h0['content-security-policy'] || '').includes("frame-ancestors 'none'"), 'security headers on the sign-in page');
  const api401 = await ap.evaluate(async () => (await fetch('/v1/command', { method: 'POST', body: '{"name":"list"}' })).status);
  check(api401 === 401 || api401 === 403, 'API without a session is refused (' + api401 + ')');
  if (process.env.SHOTS) await shot(ap, 'login-light.png');

  log('sign in with the link');
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 } });
  const page = await ctx.newPage();
  watch(page, 'app');
  const csp = [];
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (e) => { window.__csp = (window.__csp || []).concat(e.violatedDirective + ' ' + e.blockedURI); });
  });
  await page.goto(link);
  check(page.url() === origin + '/login', 'the code leaves the address bar at once');
  await page.click('#code-btn');
  await page.waitForURL(origin + '/');
  await page.waitForSelector('li.job');
  check(true, 'signed in, the queue shows the earlier job');
  const cookies = await ctx.cookies();
  const sc = cookies.find((c) => c.name === 'rdl_session');
  check(sc && sc.httpOnly && sc.sameSite === 'Strict', 'session cookie is HttpOnly + SameSite=Strict');
  const again = await (await browser.newContext()).newPage();
  await again.goto(link);
  await again.click('#code-btn');
  await again.waitForSelector('#code-error:not([hidden])');
  check(/already used/.test(await again.textContent('#code-error')), 'the login link works only once');
  await again.context().close();

  log('add a link: probe first');
  await page.fill('#link', base + '/file.bin?web=1');
  await page.click('#check-btn');
  await page.waitForSelector('#probe .facts');
  const facts = await page.textContent('#probe .facts');
  check(/Size/.test(facts) && /12(\.0)? MB/.test(facts) && /Resumable\s*yes/.test(facts), 'probe shows size and resumable: ' + facts.replace(/\s+/g, ' '));
  check(!/\bnull\b|undefined/.test(await page.textContent('#probe')), 'no "null"/"undefined" text in the probe card');
  const choices = await page.$$eval('#probe .choice .name', (els) => els.map((e) => e.textContent));
  check(choices.length >= 3 && choices.length <= 6 && choices[choices.length - 1] === 'Other…', 'folder picker: suggestions + Other…: ' + choices.join(' | '));
  const reasons = await page.$$eval('#probe .choice .why', (els) => els.map((e) => e.textContent));
  check(reasons.some((r) => /last time|you use this|default/i.test(r)), 'suggestions carry reasons: ' + reasons.slice(0, 3).join(' | '));
  if (process.env.SHOTS) {
    await page.click('#probe .choice:has-text("Models")');
    await shot(page, 'desktop-add-light.png');
  }

  // Pick the parent folder: it opens its children, newest first.
  await page.click('#probe .choice:has-text("Projects")');
  await page.waitForSelector('#picker-dialog[open] .browse li button');
  const kids = await page.$$eval('#picker-dialog .browse li button', (els) => els.map((e) => e.textContent));
  check(kids[0] && kids[0].includes('Lint-RDL'), 'parent ▸ lists children newest first: ' + kids.join(' | '));
  await page.click('#picker-dialog .browse li button:has-text("Lint-RDL")');
  await page.click('#picker-dialog .btn.primary');
  const chosen = await page.textContent('#probe .picker-actions');
  check(chosen.includes('Lint-RDL'), 'picked a child of the parent');
  // …but we go with the learned "Models" suggestion.
  await page.click('#probe .choice:has-text("Models")');
  await page.click('#download-btn');
  await page.waitForSelector('#probe', { state: 'hidden' });
  log('watch progress to done');
  const sawProgress = await page.waitForSelector('li.job .pill.running', { timeout: 20000 }).then(() => true, () => false);
  check(sawProgress, 'live progress (SSE) shows the download running');
  if (process.env.SHOTS) await sleep(1200);
  await page.waitForFunction(() => [...document.querySelectorAll('li.job')].filter((li) => li.querySelector('.pill.done')).length >= 2, null, { timeout: 60000 });
  check(fs.existsSync(path.join(root, 'Models', 'file.bin')), 'file saved in the picked folder (Models/file.bin)');

  log('pause and resume another job');
  rdl('add', base + '/file.bin?web=2', '--to', path.join(root, 'College'));
  await page.waitForSelector('li.job:has(.pill.running) >> text=Pause', { timeout: 20000 });
  await page.click('li.job:has(.pill.running) button:has-text("Pause")');
  await page.waitForSelector('li.job .pill.paused', { timeout: 10000 });
  check(true, 'paused');
  await page.click('li.job:has(.pill.paused) button:has-text("Resume")');
  await page.waitForFunction(() => !document.querySelector('li.job .pill.paused'), null, { timeout: 10000 });
  check(true, 'resumed');

  // A long name and an error, to check clipping.
  rdl('add', base + '/file.bin?x=' + 'long'.repeat(10), '--to', path.join(root, 'Projects/A very long project folder name that must not clip the layout'), '--name',
    'A really long file name that keeps going and going to check the ellipsis in the queue list.bin');
  await page.waitForSelector('li.job .job-name[title*="really long"]');
  await page.click('li.job:has(.pill.done) button:has-text("Why here?")');
  await page.waitForSelector('.job-why');
  check(true, 'why shows the reason');

  log('polish (04b): buttons, pills, compact finished rows, relative paths');
  {
    const ui = await page.evaluate(pillsAndButtons);
    check(ui.pills > 0 && ui.samePill.length === 0, 'status pills have their own filled background (' + ui.pills + ' pills)' + (ui.samePill.length ? ': ' + ui.samePill.join(', ') : ''));
    check(ui.lowContrast.length === 0, 'pill text contrast >= 4.5:1 (light)' + (ui.lowContrast.length ? ': ' + ui.lowContrast.join(', ') : ''));
    check(ui.actions > 0 && ui.notButtons.length === 0, 'every job action is a <button> (' + ui.actions + ')' + (ui.notButtons.length ? ': ' + ui.notButtons.join(', ') : ''));
    check(ui.unbordered.length === 0, 'job actions look like buttons (visible border)' + (ui.unbordered.length ? ': ' + ui.unbordered.join(', ') : ''));
    check(ui.heights.filter((x) => /^card/.test(x)).length <= 1 && ui.heights.filter((x) => /^row/.test(x)).length <= 1, 'job action buttons share one height per layout (Move… included): ' + ui.heights.join(', '));
    check(ui.dangerFilled.length === 0, 'Cancel / Clear are outlined, not filled red' + (ui.dangerFilled.length ? ': ' + ui.dangerFilled.join(', ') : ''));
    check(ui.cardShadow, 'cards have a visible shadow in light mode');
  }
  {
    const c = await page.evaluate(() => ({
      finished: [...document.querySelectorAll('#finished li.job')].map((li) => ({ compact: li.classList.contains('compact'), h: li.querySelector('.job-why') ? 0 : li.getBoundingClientRect().height, done: !!li.querySelector('.pill.done') })),
      openCompact: document.querySelectorAll('#queue li.job.compact').length,
      openDone: document.querySelectorAll('#queue li.job .pill.done').length,
      head: (document.querySelector('#finished-head') || {}).textContent || '',
      clear: [...document.querySelectorAll('#finished li.job button')].filter((b) => b.textContent === 'Clear').map((b) => b.title),
      remove: [...document.querySelectorAll('li.job button')].filter((b) => b.textContent === 'Remove').length,
    }));
    check(c.finished.length >= 2 && c.finished.every((f) => f.compact && f.done), 'finished jobs render as compact rows in "Finished": ' + c.finished.length);
    check(c.finished.every((f) => f.h < 72), 'compact rows are short at 1280 px (without an open "why"): ' + c.finished.map((f) => Math.round(f.h)).join(', ') + ' px');
    check(c.openCompact === 0 && c.openDone === 0, 'active jobs stay full cards in the queue');
    check(/Finished\s*\(\d+\)/.test(c.head), 'section header "' + c.head.trim().replace(/\s+/g, ' ') + '"');
    check(c.remove === 0 && c.clear.length >= 2 && c.clear.every((t) => /file stays/.test(t)), '"Remove" is now "Clear", tooltip says the file stays');
  }
  {
    const models = path.join(root, 'Models');
    const longDir = path.join(root, 'Projects/A very long project folder name that must not clip the layout');
    const pv = await page.evaluate(([m, l]) => {
      const one = (sel) => { const e = document.querySelector(sel); return e ? { text: e.textContent, title: e.title } : null; };
      return { done: one('#finished li.job .tail-path[title="' + m + '"]'), long: one('li.job .tail-path[title="' + l + '"]') };
    }, [models, longDir]);
    check(pv.done && pv.done.text === 'Downloads › Models', 'finished path is relative to the save folder: ' + (pv.done && pv.done.text) + ' (title: full path)');
    check(pv.long && /^(to )?Downloads › Projects › A very long project folder name that must not clip the layout$/.test(pv.long.text), 'long path is relative: ' + (pv.long && pv.long.text));
    const icons = await page.$$eval('li.job .kind-icon', (els) => els.map((e) => e.dataset.kind));
    check(icons.length > 0 && icons.includes('model') && icons.includes('other'), 'file-type icons per job: ' + [...new Set(icons)].join(', '));
    await page.setViewportSize({ width: 390, height: 900 });
    await sleep(250);
    const narrow = await page.evaluate(paths);
    const badCut = narrow.filter((x) => !x.ok);
    check(narrow.length > 0 && badCut.length === 0, 'at 390 px every path starts with "… ›" or a whole first segment, never a cut word' +
      (badCut.length ? ': ' + badCut.map((x) => JSON.stringify(x.text) + ' (' + x.why + ')').join('; ') : ''));
    const longCut = narrow.filter((x) => x.title === longDir);
    check(longCut.length > 0 && longCut.every((x) => x.text.startsWith('… › ')), 'the long path is shortened by whole segments at 390 px: ' + longCut.map((x) => JSON.stringify(x.text)).join(', '));
    const gaps = narrow.filter((x) => x.gap !== null).map((x) => x.gap);
    check(gaps.length > 0 && gaps.every((g) => g >= 0 && g <= 8), '"to" and the path are one space apart: ' + [...new Set(gaps)].join(', ') + ' px');
    const rows = await page.$$eval('#finished li.job.compact', (els) => els.filter((li) => !li.querySelector('.job-why')).map((li) => Math.round(li.getBoundingClientRect().height)));
    check(rows.length > 0 && rows.every((x) => x < 64), 'phone: finished rows are one line each: ' + rows.join(', ') + ' px');
    const firstRow = '#finished li.job.compact:not(:has(.job-why))';
    check(!(await page.isVisible(firstRow + ' button:has-text("Clear")')), 'phone: row actions are tucked under ⋯');
    await page.click(firstRow + ' .more-btn');
    check(await page.isVisible('#finished li.job.compact.open button:has-text("Clear")'), 'phone: ⋯ (a <button>) shows Move… / Why here? / Clear');
    const badOpen = await page.evaluate(overflowing);
    await page.click('#finished li.job.compact.open .more-btn');
    // Keyboard: Enter on "⋯" opens the row and keeps focus there, Tab reaches its
    // first action, Escape closes it and puts focus back on "⋯".
    await page.focus(firstRow + ' .more-btn');
    await page.keyboard.press('Enter');
    const kb1 = await page.evaluate(() => ({ open: !!document.querySelector('#finished li.job.compact.open'), focus: document.activeElement.classList.contains('more-btn'),
      expanded: document.activeElement.getAttribute('aria-expanded'), label: document.activeElement.getAttribute('aria-label') || '' }));
    await page.keyboard.press('Tab');
    const kb2 = await page.evaluate(() => ({ text: document.activeElement.textContent, outline: getComputedStyle(document.activeElement).outlineStyle }));
    await page.keyboard.press('Escape');
    const kb3 = await page.evaluate(() => ({ open: !!document.querySelector('#finished li.job.compact.open'), focus: document.activeElement.classList.contains('more-btn'), expanded: document.activeElement.getAttribute('aria-expanded') }));
    check(kb1.open && kb1.focus && kb1.expanded === 'true' && /^Actions for /.test(kb1.label), 'keyboard: Enter on "⋯" (aria-label "' + kb1.label + '") opens the row, focus stays');
    check(/Move/.test(kb2.text) && kb2.outline !== 'none', 'keyboard: Tab reaches "' + kb2.text + '" with a visible focus ring');
    check(!kb3.open && kb3.focus && kb3.expanded === 'false', 'keyboard: Escape closes the row and returns focus to "⋯"');
    await page.click(firstRow + ' .more-btn');
    check(badOpen.length === 0, 'phone: an opened row does not overflow' + (badOpen.length ? ': ' + badOpen.slice(0, 5).join('; ') : ''));
    await page.click('#finished li.job.compact.open .more-btn');
    await page.setViewportSize({ width: 1280, height: 860 });
    await sleep(250);
    const wide = await page.evaluate(paths);
    check(wide.filter((x) => x.title === longDir).every((x) => !x.text.startsWith('…')) && wide.every((x) => x.ok),
      'back at 1280 px the paths are shown whole again (re-fitted on resize)');
  }

  if (process.env.SHOTS) {
    // More kinds of files for the screenshots: a video and a failed link.
    rdl('add', base + '/file.bin?shot=video', '--to', path.join(root, 'College'), '--name', 'lecture-01.mp4');
    try { rdl('add', base + '/missing?shot=1', '--to', path.join(root, 'Games/Cyberpunk 2077/Mods'), '--name', 'textures-pack.zip'); } catch (e) { /* refused at once */ }
    await sleep(1500);
    await shot(page, 'desktop-light.png');
  }

  log('layout: no overflow at 100/125/150/200 % zoom and a phone');
  for (const w of [1280, 1024, 853, 640, 390]) {
    await page.setViewportSize({ width: w, height: 900 });
    for (const view of ['downloads', 'folders']) {
      await page.click('.tab[data-view="' + view + '"]');
      await sleep(250);
      const bad = await page.evaluate(overflowing);
      check(bad.length === 0, `no overflow at ${w}px (${view})` + (bad.length ? ': ' + bad.slice(0, 5).join('; ') : ''));
    }
    await page.click('.tab[data-view="downloads"]');
  }
  await page.setViewportSize({ width: 1280, height: 860 });

  log('hostile names: shown as text, never as HTML, and never overflowing');
  {
    const evil = '<img src=x onerror=window.__xss=1>';
    const errsBefore = errors.length;
    const evilDir = path.join(root, 'Projects', process.platform === 'win32' ? 'img src=x onerror' : evil);
    fs.mkdirSync(evilDir, { recursive: true });
    const long = 'x'.repeat(200) + '.bin'; // rdl may shorten it: match the start
    rdl('add', base + '/file.bin?evil=1', '--to', evilDir, '--name', long);
    // A link that fails: its error message carries attacker text.
    try { rdl('add', base + '/missing?' + evil, '--to', path.join(root, 'College')); } catch (e) { /* refused at once is fine too */ }
    await page.waitForSelector('li.job .job-name[title^="xxxxxxxxxx"]', { timeout: 20000 });
    await page.waitForSelector('li.job:has(.job-name[title^="xxxxxxxxxx"]) .pill.done', { timeout: 60000 });
    // The parent picker lists the hostile folder name as text.
    await page.click('.tab[data-view="folders"]');
    await page.waitForSelector('#folders li button:has-text("Browse")');
    await page.click('#folders li:has(.tag:has-text("save folder")) button:has-text("Browse")');
    await page.waitForSelector('#picker-dialog[open] .browse li button');
    await page.click('#picker-dialog .browse li button:has-text("Projects")');
    await page.waitForSelector('#picker-dialog .browse li button:has-text("onerror")');
    const ev = await page.evaluate(() => ({
      imgs: document.querySelectorAll('img').length,
      xss: window.__xss === 1,
      text: document.body.innerText.includes('src=x onerror'),
    }));
    check(ev.imgs === 0 && !ev.xss && ev.text, 'hostile folder and file names render as plain text (no <img>, no script)');
    const badPicker = await page.evaluate(overflowing);
    check(badPicker.length === 0, 'picker with a hostile name does not overflow' + (badPicker.length ? ': ' + badPicker.slice(0, 5).join('; ') : ''));
    await page.click('#picker-dialog button[value="cancel"]');
    await page.click('.tab[data-view="downloads"]');
    for (const w of [1280, 390]) {
      await page.setViewportSize({ width: w, height: 900 });
      await sleep(250);
      const bad = await page.evaluate(overflowing);
      check(bad.length === 0, `a 200-character name and a hostile path don't overflow at ${w}px` + (bad.length ? ': ' + bad.slice(0, 5).join('; ') : ''));
    }
    await page.setViewportSize({ width: 1280, height: 860 });
    check(await page.evaluate(() => document.querySelectorAll('img').length === 0 && window.__xss !== 1), 'no injected element in the queue either');
    // Clean up so later screenshots stay as they were.
    for (const sel of ['li.job:has(.job-name[title^="xxxxxxxxxx"])', 'li.job:has(.job-name[title="missing"])']) {
      const b = await page.$(sel + ' button:has-text("Clear")');
      if (b) { await b.click(); await page.waitForSelector(sel, { state: 'detached', timeout: 10000 }); }
    }
    errors.splice(errsBefore, errors.length, ...errors.slice(errsBefore).filter((e) => !/404/.test(e)));
  }

  log('folders view');
  await page.click('.tab[data-view="folders"]');
  await page.waitForSelector('#folders li .tag');
  const fv = await page.textContent('#folders');
  check(fv.includes('Downloads') && fv.includes('parent'), 'folders view lists the save folder and the parent');
  check(/free of/.test(await page.textContent('#disks')), 'free space shown');
  await page.click('.tab[data-view="downloads"]');

  const v = await page.evaluate(() => window.__csp || []);
  check(v.length === 0, 'no CSP violations' + (v.length ? ': ' + v.join(', ') : ''));

  log('password sign-in');
  execFileSync(rdlBin, ['web', 'password'], { env, input: 'correct horse battery\ncorrect horse battery\n' });
  const pctx = await browser.newContext({ viewport: { width: 1280, height: 860 } });
  const pp = await pctx.newPage();
  watch(pp, 'password');
  await pp.goto(origin + '/login');
  await pp.fill('#password', 'wrong password!');
  await pp.click('#login-form button');
  await pp.waitForSelector('#login-error:not([hidden])');
  check(/wrong password/.test(await pp.textContent('#login-error')), 'wrong password refused');
  errors.splice(0, errors.length, ...errors.filter((e) => !/401/.test(e))); // the failed fetch logs a 401
  await pp.fill('#password', 'correct horse battery');
  await pp.click('#login-form button');
  await pp.waitForURL(origin + '/');
  await pp.waitForSelector('li.job');
  check(true, 'password sign-in works');
  await pctx.close();

  if (process.env.SHOTS) {
    log('screenshots');
    // A running and a paused download, so the dark and phone shots show cards too.
    rdl('add', base + '/file.bin?shot=flux', '--to', path.join(root, 'Models'), '--name', 'flux1-dev-fp8.safetensors');
    rdl('add', base + '/file.bin?shot=paused', '--to', path.join(root, 'Games/Cyberpunk 2077/Mods'), '--name', 'HD-Reworked-Project.7z');
    const pj = JSON.parse(rdl('list', '--json')).find((j) => j.name === 'HD-Reworked-Project.7z');
    if (pj) rdl('pause', pj.id);
    const dark = await browser.newContext({ viewport: { width: 1280, height: 860 }, deviceScaleFactor: 2, colorScheme: 'dark' });
    await dark.addCookies(cookies);
    const dp = await dark.newPage();
    watch(dp, 'dark');
    await dp.goto(origin + '/');
    await dp.waitForSelector('li.job');
    await sleep(600);
    const dui = await dp.evaluate(pillsAndButtons);
    check(dui.pills > 0 && dui.samePill.length === 0 && dui.lowContrast.length === 0, 'dark: pills filled, text contrast >= 4.5:1' + (dui.lowContrast.length ? ': ' + dui.lowContrast.join(', ') : ''));
    const depth = await dp.evaluate(() => {
      const card = document.querySelector('li.job');
      return { bg: getComputedStyle(document.body).backgroundColor, card: getComputedStyle(card).backgroundColor, shadow: getComputedStyle(card).boxShadow };
    });
    check(depth.bg !== depth.card && /inset/.test(depth.shadow), 'dark: depth from surfaces (page ' + depth.bg + ', card ' + depth.card + ', top highlight)');
    await hideToast(dp);
    await dp.screenshot({ path: path.join(shotsDir, 'desktop-dark.png'), fullPage: true });
    await dp.fill('#link', base + '/model.safetensors?shot=1');
    await dp.click('#check-btn');
    await dp.waitForSelector('#probe .choice');
    await sleep(600);
    await hideToast(dp);
    await dp.screenshot({ path: path.join(shotsDir, 'desktop-add-dark.png'), fullPage: true });
    await dark.close();

    for (const scheme of ['light', 'dark']) {
      const phone = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, colorScheme: scheme });
      await phone.addCookies(cookies);
      const php = await phone.newPage();
      watch(php, 'phone-' + scheme);
      await php.goto(origin + '/');
      await php.waitForSelector('li.job');
      await sleep(600);
      const bad = await php.evaluate(overflowing);
      check(bad.length === 0, 'phone ' + scheme + ': no overflow' + (bad.length ? ': ' + bad.slice(0, 5).join('; ') : ''));
      const pc = (await php.evaluate(paths)).filter((x) => !x.ok);
      check(pc.length === 0, 'phone ' + scheme + ': paths cut by whole segments' + (pc.length ? ': ' + pc.map((x) => JSON.stringify(x.text) + ' (' + x.why + ')').join('; ') : ''));
      await hideToast(php);
      await php.screenshot({ path: path.join(shotsDir, 'phone-' + scheme + '.png'), fullPage: true });
      if (scheme === 'light') {
        await php.fill('#link', base + '/file.bin?phone=1');
        await php.click('#check-btn');
        await php.waitForSelector('#probe .choice');
        await sleep(400);
        await hideToast(php);
        await php.screenshot({ path: path.join(shotsDir, 'phone-add-light.png'), fullPage: true });
        await php.click('.tab[data-view="folders"]');
        await php.waitForSelector('#disks li');
        await sleep(300);
        await hideToast(php);
        await php.screenshot({ path: path.join(shotsDir, 'phone-folders-light.png') });
      }
      await phone.close();
    }
  }

  check(errors.length === 0, 'no console errors' + (errors.length ? ':\n    ' + errors.join('\n    ') : ''));
  await browser.close();
}

// Elements sticking out of their parent (parent not scrolling/clipping), or
// a page wider than the window.
function overflowing() {
  const out = [];
  if (document.documentElement.scrollWidth > window.innerWidth + 1) out.push('page is ' + document.documentElement.scrollWidth + 'px wide');
  for (const el of document.querySelectorAll('body *')) {
    if (!el.offsetParent && getComputedStyle(el).position !== 'fixed') continue;
    const p = el.parentElement;
    if (!p || p === document.body) continue;
    const ps = getComputedStyle(p);
    if (ps.overflowX !== 'visible' || ps.display === 'contents') continue;
    const r = el.getBoundingClientRect();
    const pr = p.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (r.right > pr.right + 1 || r.left < pr.left - 1) {
      out.push((el.id || el.className || el.tagName) + ' in ' + (p.id || p.className || p.tagName) + ` (${Math.round(r.left)}..${Math.round(r.right)} vs ${Math.round(pr.left)}..${Math.round(pr.right)})`);
    }
  }
  // Text cut off without an ellipsis.
  for (const el of document.querySelectorAll('body *')) {
    if (!el.offsetParent) continue;
    const s = getComputedStyle(el);
    if ((s.overflowX === 'hidden' || s.overflowX === 'clip') && s.textOverflow !== 'ellipsis' && el.scrollWidth > el.clientWidth + 1 && el.children.length === 0) {
      out.push('clipped text: ' + el.textContent.slice(0, 40));
    }
  }
  return out;
}

// Status pills, job actions and card depth (task 04b).
// Every visible relative path (.tail-path): what it shows, and whether that
// is "… › rest", the whole path, or "… › last" cut at its END only.
function paths() {
  return [...document.querySelectorAll('.tail-path')].filter((e) => e.offsetParent && e.textContent.includes(' › ')).map((e) => {
    const text = e.textContent;
    const parts = text.split(' › ');
    const segs = e.title.split(/[\\/]+/).filter(Boolean);
    const first = parts[0];
    let ok = true, why = '';
    if (first === '…') { if (parts.length < 2 || !parts[1]) { ok = false; why = 'nothing after "… ›"'; } }
    else if (first.includes('…') || !(first === 'Downloads' || segs.includes(first))) { ok = false; why = 'first segment "' + first + '" is not whole'; }
    for (const p of parts.slice(1, -1)) if (!segs.includes(p)) { ok = false; why = 'middle segment "' + p + '" is not whole'; }
    const cutEnd = e.scrollWidth > e.clientWidth + 1;
    if (cutEnd && !(parts.length === 2 && first === '…')) { ok = false; why = 'cut at the end while more than the last segment is shown'; }
    if (!cutEnd && parts.length && !segs.includes(parts[parts.length - 1]) && parts[parts.length - 1] !== 'Downloads') { ok = false; why = 'last segment is not whole'; }
    const to = e.previousElementSibling && e.previousElementSibling.classList.contains('where-to') ? e.previousElementSibling : null;
    let gap = null;
    if (to) {
      const r = document.createRange();
      r.selectNodeContents(e.firstChild);
      gap = Math.round(r.getBoundingClientRect().left - to.getBoundingClientRect().right);
    }
    return { text, title: e.title, ok, why, gap };
  });
}

function pillsAndButtons() {
  const rgb = (c) => {
    const m = c.match(/[\d.]+/g);
    if (!m) return null;
    let v = m.map(Number);
    if (/^color\(/.test(c)) v = [v[0] * 255, v[1] * 255, v[2] * 255, v.length > 3 ? v[3] : 1];
    return { r: v[0], g: v[1], b: v[2], a: v.length > 3 ? v[3] : 1 };
  };
  const lum = (c) => {
    const f = (x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); };
    return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b);
  };
  const ratio = (a, b) => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const out = { pills: 0, samePill: [], lowContrast: [], actions: 0, notButtons: [], unbordered: [], heights: [], dangerFilled: [], cardShadow: false };
  for (const p of document.querySelectorAll('li.job .pill')) {
    if (!p.offsetParent) continue;
    out.pills++;
    const bg = getComputedStyle(p).backgroundColor;
    const card = getComputedStyle(p.closest('li.job')).backgroundColor;
    const b = rgb(bg);
    if (!b || b.a === 0 || bg === card) out.samePill.push(p.textContent);
    const fg = rgb(getComputedStyle(p).color);
    if (b && fg && ratio(fg, b) < 4.5) out.lowContrast.push(p.textContent + ' ' + ratio(fg, b).toFixed(2));
  }
  const hs = new Set();
  for (const a of document.querySelectorAll('li.job .job-actions > *')) {
    out.actions++;
    if (a.tagName !== 'BUTTON') out.notButtons.push(a.tagName + ' ' + a.textContent);
    const s = getComputedStyle(a);
    const bc = rgb(s.borderTopColor);
    if (parseFloat(s.borderTopWidth) < 1 || !bc || bc.a === 0) out.unbordered.push(a.textContent);
    hs.add((a.closest('.compact') ? 'row ' : 'card ') + Math.round(a.getBoundingClientRect().height) + ' px');
    if (/Cancel|Clear/.test(a.textContent)) {
      const bg = rgb(s.backgroundColor);
      if (bg && bg.r > 150 && bg.g < 90 && bg.a > 0.5) out.dangerFilled.push(a.textContent);
    }
  }
  out.heights = [...hs]; // one size in cards, one (smaller) in compact rows
  const card = document.querySelector('li.job');
  out.cardShadow = !!card && getComputedStyle(card).boxShadow !== 'none';
  return out;
}

async function hideToast(p) {
  await p.evaluate(() => { const t = document.getElementById('toast'); if (t) t.hidden = true; });
}

async function shot(page, name) {
  const ctx = page.context();
  const big = await ctx.browser().newContext({ viewport: page.viewportSize(), deviceScaleFactor: 2 });
  await big.addCookies(await ctx.cookies());
  const p = await big.newPage();
  await p.goto(page.url());
  await p.waitForLoadState('networkidle').catch(() => {});
  await sleep(500);
  if (name === 'desktop-add-light.png') {
    const input = await page.inputValue('#link');
    await p.fill('#link', input);
    await p.click('#check-btn');
    await p.waitForSelector('#probe .choice');
    await p.click('#probe .choice:has-text("Models")');
  }
  if (name === 'login-light.png') await p.waitForSelector('#login-form');
  else await p.waitForSelector('li.job');
  await sleep(300);
  await p.evaluate(() => { const t = document.getElementById('toast'); if (t) t.hidden = true; });
  await p.screenshot({ path: path.join(shotsDir, name), fullPage: true });
  await big.close();
}

main().then(() => {
  console.log(failures ? `\n${failures} check(s) FAILED` : '\nall browser checks passed');
}, (e) => {
  failures++;
  console.error(e);
}).finally(() => {
  try { execFileSync(path.join(tmp, 'bin', 'rdl' + exe), ['serve', '--stop'], { env: Object.assign({}, process.env, { RDL_STATE_DIR: path.join(tmp, 'st') }), stdio: 'ignore' }); } catch (e) { /* not running */ }
  for (const p of procs) { try { p.kill(); } catch (e) { /* gone */ } }
  setTimeout(() => {
    try { fs.rmSync(tmp, { recursive: true, force: true }); } catch (e) { /* busy */ }
    process.exit(failures ? 1 : 0);
  }, 500);
});
