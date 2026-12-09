// Browser test of the power controls in the web UI (task 09). Not run in
// CI (CI has no Playwright). Run it from the repository root:
//
//   node internal/webui/e2e/power.e2e.js          # needs Go, Node and Playwright (chromium)
//   SHOTS=1 node internal/webui/e2e/power.e2e.js  # also writes docs/tasks/09-power/screenshots/*.png
//
// (NODE_PATH=/opt/node22/lib/node_modules if require('playwright') fails.)
//
// `rdl serve` runs with RDL_POWER_DRYRUN=1: the power action is only
// logged, this PC never sleeps or shuts down (the test stops at once if the
// service does not confirm the dry run). Countdown: 4 s.
//
// Checks: the "When done" control (sidebar and settings), the armed
// banner, the countdown banner after the last download finishes, Cancel
// stops it, "power now" runs (dry run) at zero, no overflow at 1280 and
// 390 px, no console errors or CSP violations.
'use strict';
const { chromium } = require('playwright');
const { spawn, execFileSync } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const net = require('net');

const repo = path.resolve(__dirname, '..', '..', '..');
const shotsDir = path.join(repo, 'docs', 'tasks', '09-power', 'screenshots');
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'rdl-power-e2e-'));
const exe = process.platform === 'win32' ? '.exe' : '';
const procs = [];
let failures = 0;
const log = (...a) => console.log('·', ...a);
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
    setTimeout(() => reject(new Error('timeout waiting for ' + waitFor + ':\n' + out)), 60000);
  });
}
async function until(fn, what, ms) {
  const end = Date.now() + (ms || 15000);
  while (Date.now() < end) {
    if (await fn()) return true;
    await sleep(100);
  }
  check(false, 'timed out: ' + what);
  return false;
}

async function main() {
  log('build');
  const bin = path.join(tmp, 'bin');
  execFileSync('go', ['build', '-o', path.join(bin, 'rdl' + exe), './cmd/rdl'], { cwd: repo, stdio: 'inherit' });
  execFileSync('go', ['build', '-o', path.join(bin, 'rdl-testserver' + exe), './cmd/rdl-testserver'], { cwd: repo, stdio: 'inherit' });
  const rdlBin = path.join(bin, 'rdl' + exe);
  const root = path.join(tmp, 'Downloads');
  fs.mkdirSync(root, { recursive: true });
  const port = await freePort();
  const cfgDir = path.join(tmp, 'cfg');
  fs.mkdirSync(cfgDir);
  fs.writeFileSync(path.join(cfgDir, 'config.yaml'), [
    'roots:', '  - ' + JSON.stringify(root), 'disk_min_free_gb: 0', 'favorite_folders: false',
    'allow_private: [127.0.0.1]', "speed_limit: '4MB/s'",
    'web:', '  enabled: true', '  bind: 127.0.0.1:' + port,
    'power:', '  countdown_seconds: 4', '',
  ].join('\n'));
  const env = Object.assign({}, process.env, {
    RDL_CONFIG: path.join(cfgDir, 'config.yaml'), RDL_CONFIG_DIR: cfgDir, RDL_STATE_DIR: path.join(tmp, 'st'),
    RDL_POWER_DRYRUN: '1', NO_PROXY: '127.0.0.1,localhost', no_proxy: '127.0.0.1,localhost',
  });
  const rdl = (...args) => execFileSync(rdlBin, args, { env, encoding: 'utf8' });

  const ts = await start(path.join(bin, 'rdl-testserver' + exe), ['-size', '6MB'], env, /serving \d+ bytes at (http:\/\/[^\s/]+)/);
  const base = ts.m[1];
  const serve = await start(rdlBin, ['serve'], env, /web UI on http/);
  if (!/power actions: dry run/.test(serve.out())) {
    serve.p.kill();
    throw new Error('the service did not confirm the power dry run; stopping before anything else');
  }
  check(true, 'service runs with the power dry run');
  const origin = 'http://127.0.0.1:' + port;

  const browser = await chromium.launch();
  const errors = [];
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  const page = await ctx.newPage();
  page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()); });
  page.on('pageerror', (e) => errors.push(e.message));
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (e) => { window.__csp = (window.__csp || []).concat(e.violatedDirective + ' ' + e.blockedURI); });
  });
  await page.goto(rdl('web', 'link').split('\n')[0].trim());
  await page.click('#code-btn');
  await page.waitForURL(origin + '/');
  await page.waitForSelector('#live.on');

  log('when done: shut down (sidebar)');
  check(await page.isVisible('#when-side'), 'the "When done" control is in the sidebar');
  check(await page.isHidden('#power-banner'), 'no banner while nothing is set');
  await page.selectOption('#when-side', 'shutdown');
  await page.waitForSelector('#power-banner.armed:not([hidden])');
  check(/shut down/.test(await page.textContent('#power-title')), 'armed banner: ' + (await page.textContent('#power-title')));
  check(/shut down/.test(rdl('power', 'status')), 'the service has it armed (rdl power status)');
  if (process.env.SHOTS) {
    fs.mkdirSync(shotsDir, { recursive: true });
    await page.screenshot({ path: path.join(shotsDir, 'armed.png') });
  }

  log('a download finishes: the countdown starts');
  rdl('add', base + '/file.bin?p=1');
  await page.waitForSelector('#power-banner.counting:not([hidden])', { timeout: 20000 });
  const n1 = Number(await page.textContent('#power-count'));
  check(n1 >= 1 && n1 <= 4, 'countdown banner with the seconds left: ' + n1);
  check(/finished/.test(await page.textContent('#power-sub')), 'it says every download is finished');
  const cancelH = await page.evaluate(() => document.getElementById('power-cancel').getBoundingClientRect().height);
  check(cancelH >= 40, 'the Cancel button is big (' + cancelH + 'px)');
  if (process.env.SHOTS) await page.screenshot({ path: path.join(shotsDir, 'countdown.png') });
  const bad = await page.evaluate(overflowing);
  check(bad.length === 0, 'no overflow at 1280px with the banner' + (bad.length ? ': ' + bad.join('; ') : ''));
  await page.click('#power-cancel');
  await page.waitForSelector('#power-banner', { state: 'hidden' });
  check(/Cancelled/.test(await page.textContent('#toast')), 'cancel works: ' + await page.textContent('#toast'));
  check(await page.inputValue('#when-side') === 'nothing', 'the control is back to Nothing');
  await sleep(5000);
  check(!/would shut down/.test(serve.out()), 'nothing ran after cancel');

  log('phone width');
  const pc = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 });
  const pp = await pc.newPage();
  pp.on('console', (m) => { if (m.type() === 'error') errors.push('phone: ' + m.text()); });
  await pp.goto(rdl('web', 'link').split('\n')[0].trim());
  await pp.click('#code-btn');
  await pp.waitForURL(origin + '/');
  await pp.waitForSelector('#live-dot.on');
  rdl('power', 'sleep', '--confirm');
  await pp.waitForSelector('#power-banner.counting:not([hidden])');
  await page.waitForSelector('#power-banner.counting:not([hidden])');
  const badP = await pp.evaluate(overflowing);
  check(badP.length === 0, 'no overflow at 390px with the banner' + (badP.length ? ': ' + badP.join('; ') : ''));
  if (process.env.SHOTS) await pp.screenshot({ path: path.join(shotsDir, 'countdown-phone.png') });

  log('power now runs at zero (dry run)');
  await until(() => /dry run: would sleep now/.test(serve.out()), 'the action at zero', 10000);
  check(/dry run: would sleep now/.test(serve.out()), 'sleep ran at zero (dry run)');
  await page.waitForSelector('#power-banner', { state: 'hidden' });
  check(/Ran sleep/.test(await page.textContent('#toast')), 'the page says it ran: ' + await page.textContent('#toast'));

  log('settings dialog');
  await page.click('#settings-btn');
  await page.selectOption('#when-settings', 'hibernate');
  await page.waitForSelector('#power-banner.armed:not([hidden])');
  check(await page.inputValue('#when-side') === 'hibernate', 'settings and sidebar stay in sync');
  await sleep(600); // the dialog's fade-in
  if (process.env.SHOTS) await page.screenshot({ path: path.join(shotsDir, 'settings.png') });
  await page.selectOption('#when-settings', 'nothing');
  await page.waitForSelector('#power-banner', { state: 'hidden' });
  await page.keyboard.press('Escape');

  if (process.env.SHOTS) {
    const dc = await browser.newContext({ viewport: { width: 1280, height: 800 }, colorScheme: 'dark' });
    const dp = await dc.newPage();
    await dp.goto(rdl('web', 'link').split('\n')[0].trim());
    await dp.click('#code-btn');
    await dp.waitForSelector('#live.on');
    rdl('power', 'shutdown', '--confirm');
    await dp.waitForSelector('#power-banner.counting:not([hidden])');
    await sleep(300);
    await dp.screenshot({ path: path.join(shotsDir, 'countdown-dark.png') });
    rdl('cancel-power');
    await dc.close();
  }

  const csp = await page.evaluate(() => window.__csp || []);
  check(csp.length === 0, 'no CSP violations' + (csp.length ? ': ' + csp.join('; ') : ''));
  check(errors.length === 0, 'no console errors' + (errors.length ? ': ' + errors.join('; ') : ''));
  const audit = rdl('audit', '-n', '40');
  check(/when-done/.test(audit) && /cancel-power/.test(audit) && /fired/.test(audit), 'audit has the arm, the cancel and the action');
  await browser.close();
}

function overflowing() {
  const out = [];
  if (document.documentElement.scrollWidth > window.innerWidth + 1) out.push('page is ' + document.documentElement.scrollWidth + 'px wide');
  for (const el of document.querySelectorAll('#power-banner *, .side-when *, .side-when')) {
    if (!el.offsetParent) continue;
    const p = el.parentElement;
    const r = el.getBoundingClientRect();
    const pr = p.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (r.right > pr.right + 1 || r.left < pr.left - 1) out.push((el.id || el.className.baseVal || el.className || el.tagName) + ' sticks out');
  }
  return out;
}

main().then(() => {
  console.log(failures ? `\n${failures} check(s) FAILED` : '\nall power browser checks passed');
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
