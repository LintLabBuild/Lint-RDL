// Browser test of the Setup page (task 10). Runs in CI (the "browser" job
// in .github/workflows/ci.yml). Run it from the repository root:
//
//   node internal/webui/e2e/setup.e2e.js          # needs Go, Node and Playwright (chromium)
//   SHOTS=1 node internal/webui/e2e/setup.e2e.js  # also writes docs/tasks/10-setup-page/screenshots/*.png
//
// (NODE_PATH=/opt/node22/lib/node_modules if require('playwright') fails.)
//
// Checks: at the PC every section has its controls and changes work
// (connections per file, a save folder, a wrong Telegram token, a torrent
// client that doesn't answer); the restart notice shows. Through a tunnel
// (a proxy header on every request, as Tailscale serve sends) the same
// page is read-only, shows no folder paths, and a request forged with a
// valid session and CSRF token is refused by the server. No overflow at
// 1280 and 390 px, light and dark; no console errors or CSP violations.
'use strict';
const { chromium } = require('playwright');
const { spawn, execFileSync } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const net = require('net');

const repo = path.resolve(__dirname, '..', '..', '..');
const shotsDir = path.join(repo, 'docs', 'tasks', '10-setup-page', 'screenshots');
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'rdl-setup-e2e-'));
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

async function main() {
  log('build');
  const bin = path.join(tmp, 'bin');
  execFileSync('go', ['build', '-o', path.join(bin, 'rdl' + exe), './cmd/rdl'], { cwd: repo, stdio: 'inherit' });
  const rdlBin = path.join(bin, 'rdl' + exe);
  const root = path.join(tmp, 'Downloads-e2e-root');
  const extra = path.join(tmp, 'Second-e2e-folder');
  fs.mkdirSync(root, { recursive: true });
  fs.mkdirSync(extra, { recursive: true });
  const port = await freePort();
  const cfgDir = path.join(tmp, 'cfg');
  fs.mkdirSync(cfgDir);
  fs.writeFileSync(path.join(cfgDir, 'config.yaml'), [
    'roots:', '  - ' + JSON.stringify(root), 'disk_min_free_gb: 0', 'favorite_folders: false',
    'web:', '  enabled: true', '  bind: 127.0.0.1:' + port, '',
  ].join('\n'));
  const env = Object.assign({}, process.env, {
    RDL_CONFIG: path.join(cfgDir, 'config.yaml'), RDL_CONFIG_DIR: cfgDir, RDL_STATE_DIR: path.join(tmp, 'st'),
    NO_PROXY: '127.0.0.1,localhost', no_proxy: '127.0.0.1,localhost',
  });
  const rdl = (...args) => execFileSync(rdlBin, args, { env, encoding: 'utf8' });
  // A password, so the tunnel run below is let in at all.
  execFileSync(rdlBin, ['web', 'password'], { env, input: 'e2e-password-123\ne2e-password-123\n', encoding: 'utf8' });
  await start(rdlBin, ['serve'], env, /web UI on http/);
  const origin = 'http://127.0.0.1:' + port;
  if (process.env.SHOTS) fs.mkdirSync(shotsDir, { recursive: true });

  const browser = await chromium.launch();
  const errors = [];
  // atPC: sign in with the link `rdl web link` makes at the PC (owner
  // rights). Otherwise sign in with the password, as a visitor through a
  // tunnel does: since #42 only the at-the-PC link can change settings.
  async function open(opts, label, atPC = true) {
    const ctx = await browser.newContext(opts);
    const page = await ctx.newPage();
    page.on('console', (m) => { if (m.type() === 'error') errors.push(label + ': ' + m.text()); });
    page.on('pageerror', (e) => errors.push(label + ': ' + e.message));
    await page.addInitScript(() => {
      document.addEventListener('securitypolicyviolation', (e) => { window.__csp = (window.__csp || []).concat(e.violatedDirective + ' ' + e.blockedURI); });
    });
    if (atPC) {
      await page.goto(rdl('web', 'link').split('\n')[0].trim());
      await page.click('#code-btn');
    } else {
      await page.goto(origin + '/login');
      await page.fill('#password', 'e2e-password-123');
      await page.click('#login-form button');
    }
    await page.waitForURL(origin + '/');
    await page.click('.nav-item[data-view="setup"]');
    await page.waitForSelector('#setup-web');
    return { ctx, page };
  }
  const sections = ['web', 'telegram', 'torrent', 'network', 'folders', 'mcp', 'start'];

  log('at the PC (1280 px, light)');
  const pc = await open({ viewport: { width: 1280, height: 900 } }, 'pc');
  let page = pc.page;
  for (const s of sections) check(await page.isVisible('#setup-' + s), 'section ' + s + ' is shown');
  check(await page.isHidden('#setup-remote-banner'), 'no "away from the PC" banner');
  for (const sel of ['#web-pw1', '#web-hosts', '#tg-token', '#tor-client', '#tor-pass', '#net-segments', '#roots-new', '#deny-new']) {
    check(await page.isVisible(sel), 'control ' + sel + ' is there');
  }
  check(await page.$$eval('input[type=password]', (els) => els.every((e) => e.value === '')), 'password fields start empty');
  check(/claude mcp add rdl/.test(await page.textContent('#setup-mcp')), 'MCP: the claude mcp add line');
  check(/tailscale serve --bg --https=443 http:\/\/127\.0\.0\.1:/.test(await page.textContent('#setup-web')), 'the tailscale serve command');

  await page.selectOption('#net-segments', '4');
  await page.click('#setup-network [data-act="segments"]');
  await page.waitForSelector('#setup-restart');
  check(/segments_per_file: 4/.test(rdl('config', 'show')), 'connections per file saved in config.yaml');
  check(/Restart rdl/.test(await page.textContent('#setup-restart')), 'restart notice shown');

  await page.fill('#roots-new', extra);
  await page.click('#setup-folders [data-act="roots-add"]');
  await page.waitForFunction((p) => document.querySelector('#setup-folders').textContent.includes(p), extra);
  check(rdl('roots', 'list').includes(extra), 'save folder added');

  // Browse… picks any folder on the PC (not only the suggestions): walk
  // from the drive list / top of the disk down to a folder and choose it.
  const pickParent = path.join(tmp, 'browse-me');
  const pickDir = path.join(pickParent, 'Picked-by-browse');
  fs.mkdirSync(pickDir, { recursive: true });
  await page.click('#setup-folders [data-act="roots-browse"]');
  await page.waitForSelector('#picker-dialog[open] ul.browse li button');
  const dialog = '#picker-dialog ';
  const rootDir = path.parse(pickDir).root; // "/" or "C:\\": both are in the first list
  const parts = pickDir.slice(rootDir.length).split(path.sep).filter(Boolean);
  const steps = [rootDir];
  for (const part of parts) steps.push(path.join(steps[steps.length - 1], part));
  for (const want of steps) {
    await page.click(dialog + 'ul.browse button[title=' + JSON.stringify(want) + ']');
    await page.waitForSelector(dialog + '[data-act="pick"]');
  }
  await page.click(dialog + '[data-act="pick"]');
  await page.waitForFunction((p) => document.querySelector('#setup-folders').textContent.includes(p), pickDir);
  check(rdl('roots', 'list').includes(pickDir), 'Browse… added a folder outside the suggestions');

  await page.fill('#tg-token', 'not-a-token');
  await page.click('#setup-telegram [data-act="telegram-token"]');
  await page.waitForSelector('#toast.error:not([hidden])');
  check(/doesn.t look like a bot token/.test(await page.textContent('#toast')), 'a wrong Telegram token is refused: ' + await page.textContent('#toast'));
  check(!(await page.textContent('#toast')).includes('not-a-token'), 'the typed token is not echoed back');
  check(await page.inputValue('#tg-token') === '', 'the token field is cleared');

  await page.fill('#tor-url', 'http://127.0.0.1:1');
  await page.fill('#tor-pass', 'e2e-torrent-secret');
  await page.click('#setup-torrent [data-act="torrent-test"]');
  await page.waitForFunction(() => /could not reach/i.test(document.querySelector('#toast').textContent));
  check(!(await page.textContent('#toast')).includes('e2e-torrent-secret'), 'torrent error does not show the password');

  let bad = await page.evaluate(overflowing);
  check(bad.length === 0, 'no overflow at 1280 px' + (bad.length ? ': ' + bad.join('; ') : ''));
  if (process.env.SHOTS) await page.screenshot({ path: path.join(shotsDir, 'setup-pc.png'), fullPage: true });

  log('at the PC: dark and phone width');
  const dark = await open({ viewport: { width: 1280, height: 900 }, colorScheme: 'dark' }, 'pc-dark');
  if (process.env.SHOTS) await dark.page.screenshot({ path: path.join(shotsDir, 'setup-pc-dark.png'), fullPage: true });
  await dark.ctx.close();
  const phone = await open({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 }, 'phone');
  bad = await phone.page.evaluate(overflowing);
  check(bad.length === 0, 'no overflow at 390 px at the PC' + (bad.length ? ': ' + bad.join('; ') : ''));
  if (process.env.SHOTS) await phone.page.screenshot({ path: path.join(shotsDir, 'setup-pc-phone.png'), fullPage: true });
  await phone.ctx.close();

  log('through a tunnel (proxy header on every request): read-only');
  for (const scheme of ['light', 'dark']) {
    const rc = await open({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, colorScheme: scheme,
      extraHTTPHeaders: { 'X-Forwarded-For': '100.64.0.7', 'Tailscale-User-Login': 'me@example.com' } }, 'tunnel-' + scheme, false);
    const rp = rc.page;
    check(await rp.isVisible('#setup-remote-banner'), scheme + ': "away from the PC" banner');
    for (const s of sections) check(await rp.isVisible('#setup-' + s), scheme + ': section ' + s + ' still shows its state');
    const controls = await rp.$$('#view-setup input, #view-setup select, #view-setup [data-act]:not([data-act="copy"])');
    check(controls.length === 0, scheme + ': no setting controls (' + controls.length + ')');
    check(await rp.locator('.setup-remote').count() >= 5, scheme + ': "Change this at the PC" notes');
    const text = await rp.textContent('#view-setup');
    check(!text.includes(root) && !text.includes(extra), scheme + ': no folder paths shown');
    if (scheme === 'light') {
      // An attacker who knows the request: valid session, CSRF token, Origin.
      const res = await rp.evaluate(async () => {
        const s = await (await fetch('/session')).json();
        const r = await fetch('/v1/command', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Rdl-Csrf': s.csrf },
          body: JSON.stringify({ name: 'setup', args: ['segments', '9'] }) });
        return { atPC: s.at_pc, body: await r.json() };
      });
      check(res.atPC === false, 'the session says at_pc=false through the tunnel');
      check(res.body.ok === false && /only be changed at the PC/.test(res.body.message), 'forged setup request refused: ' + res.body.message);
      check(/segments_per_file: 4/.test(rdl('config', 'show')), 'config unchanged after the forged request');
    }
    bad = await rp.evaluate(overflowing);
    check(bad.length === 0, scheme + ': no overflow at 390 px through the tunnel' + (bad.length ? ': ' + bad.join('; ') : ''));
    if (process.env.SHOTS) await rp.screenshot({ path: path.join(shotsDir, 'setup-remote-phone' + (scheme === 'dark' ? '-dark' : '') + '.png'), fullPage: true });
    const csp = await rp.evaluate(() => window.__csp || []);
    check(csp.length === 0, scheme + ': no CSP violations' + (csp.length ? ': ' + csp.join('; ') : ''));
    await rc.ctx.close();
  }

  const csp = await page.evaluate(() => window.__csp || []);
  check(csp.length === 0, 'no CSP violations' + (csp.length ? ': ' + csp.join('; ') : ''));
  check(errors.length === 0, 'no console errors' + (errors.length ? ': ' + errors.join('; ') : ''));
  const audit = rdl('audit', '-n', '60');
  check(/setup segments/.test(audit) && /only be changed at the PC/.test(audit), 'audit has the change and the refused remote request');
  check(!/e2e-torrent-secret|e2e-password-123/.test(audit), 'no secret in the audit log');
  await browser.close();
}

function overflowing() {
  const out = [];
  if (document.documentElement.scrollWidth > window.innerWidth + 1) out.push('page is ' + document.documentElement.scrollWidth + 'px wide');
  for (const el of document.querySelectorAll('#view-setup *')) {
    if (!el.offsetParent) continue;
    const p = el.parentElement;
    const r = el.getBoundingClientRect();
    const pr = p.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (getComputedStyle(p).overflowX === 'auto' || getComputedStyle(p).overflow === 'auto') continue;
    if (r.right > pr.right + 1 || r.left < pr.left - 1) out.push((el.id || el.className.baseVal || el.className || el.tagName) + ' sticks out');
  }
  return out;
}

main().then(() => {
  console.log(failures ? `\n${failures} check(s) FAILED` : '\nall setup browser checks passed');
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
