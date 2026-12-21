// Browser test of the rdl web UI (tasks 04, 04b and 04c). Runs in CI (the
// "browser" job in .github/workflows/ci.yml). Run it from the repository root:
//
//   node internal/webui/e2e/web.e2e.js            # needs Go, Node and Playwright (chromium)
//   SHOTS=1 node internal/webui/e2e/web.e2e.js    # also writes docs/tasks/04c-ui-motion/screenshots/*.png
//                                                 # and the demo video docs/tasks/04c-ui-motion/demo.webm
//
// (NODE_PATH=/opt/node22/lib/node_modules if require('playwright') fails.)
//
// It builds rdl and rdl-testserver, starts `rdl serve` with the web UI in a
// temporary config/state (allow_private 127.0.0.1 only there), signs in
// with `rdl web link`, adds a link, checks the probe, picks a suggested
// folder, watches progress to done, pauses and resumes another job, signs in
// with a password, and checks: the moving stripes (and that they stop when
// paused, and under reduced motion), icon buttons with tooltips, the sidebar
// views, the phone's collapsible sections, the enter / finish / cancel
// motion, the theme tokens, no console errors or CSP violations, no element
// overflowing its container at 1440 / 1280 / 1024 / 853 / 640 / 390 px.
'use strict';
const { chromium } = require('playwright');
const { spawn, execFileSync } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const net = require('net');

const repo = path.resolve(__dirname, '..', '..', '..');
const taskDir = path.join(repo, 'docs', 'tasks', '04c-ui-motion');
const shotsDir = path.join(taskDir, 'screenshots');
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

const view = async (page, v) => { await page.click('.nav-item[data-view="' + v + '"]'); await sleep(200); };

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
  const jobId = (name) => { const j = JSON.parse(rdl('list', '--json')).find((x) => x.name === name); return j && j.id; };

  log('test servers');
  const ts = await start(path.join(bin, 'rdl-testserver' + exe), ['-size', '12MB'], env, /serving \d+ bytes at (http:\/\/[^\s/]+)/);
  const base = ts.m[1];
  // A big file: downloads that stay "running" long enough to look at.
  const big = (await start(path.join(bin, 'rdl-testserver' + exe), ['-size', '400MB'], env, /serving \d+ bytes at (http:\/\/[^\s/]+)/)).m[1];
  // A tiny file: ten of them finish within about a second (the burst check).
  const tiny = (await start(path.join(bin, 'rdl-testserver' + exe), ['-size', '64KB'], env, /serving \d+ bytes at (http:\/\/[^\s/]+)/)).m[1];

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
  const cspWatch = () => {
    document.addEventListener('securitypolicyviolation', (e) => { window.__csp = (window.__csp || []).concat(e.violatedDirective + ' ' + e.blockedURI); });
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
  const loginBtn = await ap.evaluate(() => getComputedStyle(document.querySelector('#login-form .btn.primary')).backgroundColor);
  check(loginBtn !== 'rgba(0, 0, 0, 0)', 'sign-in page gets the theme (button colour ' + loginBtn + ')');
  if (process.env.SHOTS) {
    fs.mkdirSync(shotsDir, { recursive: true });
    const lc = await browser.newContext({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 2 });
    const lp = await lc.newPage();
    await lp.goto(origin + '/login');
    await lp.waitForSelector('#login-form');
    await lp.screenshot({ path: path.join(shotsDir, 'login-light.png') });
    await lc.close();
  }

  log('sign in with the link');
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 } });
  const page = await ctx.newPage();
  watch(page, 'app');
  await page.addInitScript(cspWatch);
  await page.goto(link);
  check(page.url() === origin + '/login', 'the code leaves the address bar at once');
  await page.click('#code-btn');
  await page.waitForURL(origin + '/');
  await page.waitForSelector('li.job', { state: 'attached' });
  check(true, 'signed in, the list shows the earlier job');
  const cookies = await ctx.cookies();
  const sc = cookies.find((c) => c.name === 'rdl_session');
  check(sc && sc.httpOnly && sc.sameSite === 'Strict', 'session cookie is HttpOnly + SameSite=Strict');
  const again = await (await browser.newContext()).newPage();
  await again.goto(link);
  await again.click('#code-btn');
  await again.waitForSelector('#code-error:not([hidden])');
  check(/already used/.test(await again.textContent('#code-error')), 'the login link works only once');
  await again.context().close();

  // Record rows that arrive with the enter animation, rows that get the
  // finishing / cancelling look, and where they end up.
  await page.evaluate(() => {
    window.__entered = [];
    window.__finishing = [];
    window.__cancelling = [];
    const mo = new MutationObserver((recs) => {
      for (const r of recs) {
        for (const n of r.addedNodes) if (n.nodeType === 1 && n.matches('li.job') && n.classList.contains('enter')) window.__entered.push(n.id);
        if (r.type === 'attributes' && r.target.matches && r.target.matches('li.job')) {
          if (r.target.classList.contains('finishing') && !window.__finishing.includes(r.target.id)) window.__finishing.push(r.target.id);
          if (r.target.classList.contains('cancelling') && !window.__cancelling.includes(r.target.id)) window.__cancelling.push(r.target.id);
        }
      }
    });
    for (const id of ['queue', 'finished']) mo.observe(document.getElementById(id), { childList: true, attributes: true, attributeFilter: ['class'], subtree: true });
  });

  log('add a link: probe first');
  await page.fill('#link', base + '/file.bin?web=1');
  await page.click('#check-btn');
  await page.waitForSelector('#probe .facts');
  const facts = await page.textContent('#probe .facts');
  check(/Size/.test(facts) && /12(\.0)? MB/.test(facts) && /Resumable\s*yes/.test(facts), 'probe shows size and resumable: ' + facts.replace(/\s+/g, ' '));
  check(!/\bnull\b|undefined/.test(await page.textContent('#probe')), 'no "null"/"undefined" text in the probe panel');
  const attached = await page.evaluate(() => document.querySelector('#probe-wrap').parentElement.id === 'adder' && document.getElementById('adder').classList.contains('open'));
  check(attached, 'the probe opens inside the link bar (one "add" block, not a floating card)');
  const choices = await page.$$eval('#probe .choice .name', (els) => els.map((e) => e.textContent));
  check(choices.length >= 3 && choices.length <= 6 && choices[choices.length - 1] === 'Other…', 'folder picker: suggestions + Other…: ' + choices.join(' | '));
  const reasons = await page.$$eval('#probe .choice .why', (els) => els.map((e) => e.textContent));
  check(reasons.some((r) => /last time|you use this|default/i.test(r)), 'suggestions carry reasons: ' + reasons.slice(0, 3).join(' | '));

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
  await page.waitForSelector('#probe-wrap', { state: 'hidden' });
  log('watch progress: stripes, then the finish moment');
  const sawProgress = await page.waitForSelector('#queue li.job .pill.running', { timeout: 20000 }).then(() => true, () => false);
  check(sawProgress, 'live progress (SSE) shows the download running');
  const fileJob = 'job-' + jobId('file.bin');
  {
    const ent = await page.evaluate(() => window.__entered.slice());
    check(ent.includes(fileJob), 'the new download entered with the enter animation (class "enter")');
    const s = await page.evaluate((id) => {
      const span = document.querySelector('#' + id + ' .bar > span');
      span.__mark = 1;
      const cs = getComputedStyle(span);
      return { name: cs.animationName, state: cs.animationPlayState, img: cs.backgroundImage };
    }, fileJob);
    check(s.name === 'bar-stripes' && s.state === 'running' && /gradient/.test(s.img), 'downloading: diagonal stripes move along the bar (' + s.name + ', ' + s.state + ')');
    await sleep(1200);
    const kept = await page.evaluate((id) => { const span = document.querySelector('#' + id + ' .bar > span'); return !span || span.__mark === 1; }, fileJob);
    check(kept, 'progress updates keep the same bar element, so the stripes never restart');
  }
  await page.waitForFunction((id) => document.querySelector('#finished > #' + id + ' .pill.done') && !document.querySelector('#queue > #' + id), fileJob, { timeout: 60000 });
  const fin = await page.evaluate(() => window.__finishing.slice());
  check(fin.includes(fileJob), 'finish: the row showed the "done" moment (green bar, check) in the queue');
  check(true, 'finish: then it moved to Finished, and left the queue');
  check(fs.existsSync(path.join(root, 'Models', 'file.bin')), 'file saved in the picked folder (Models/file.bin)');

  log('pause and resume: stripes stop and start');
  rdl('add', big + '/file.bin?web=2', '--to', path.join(root, 'College'), '--name', 'pause-me.bin');
  const pauseJob = 'job-' + jobId('pause-me.bin');
  await page.waitForSelector('#' + pauseJob + ' .pill.running', { timeout: 20000 });
  await page.click('#' + pauseJob + ' button[data-act="pause"]');
  await page.waitForSelector('#' + pauseJob + ' .pill.paused', { timeout: 10000 });
  await sleep(400); // the colour change is a short transition
  const ps = await page.evaluate((id) => { const cs = getComputedStyle(document.querySelector('#' + id + ' .bar > span')); return { state: cs.animationPlayState, bg: cs.backgroundColor }; }, pauseJob);
  const pausedColour = await page.evaluate(() => { const d = document.createElement('div'); d.style.color = 'var(--status-paused)'; document.body.append(d); const c = getComputedStyle(d).color; d.remove(); return c; });
  check(ps.state === 'paused' && ps.bg === pausedColour, 'paused: the stripes stand still and the bar takes the paused colour (' + ps.state + ', ' + ps.bg + ')');
  await page.click('#' + pauseJob + ' button[data-act="resume"]');
  await page.waitForSelector('#' + pauseJob + ' .pill.running', { timeout: 10000 });
  const rs = await page.evaluate((id) => getComputedStyle(document.querySelector('#' + id + ' .bar > span')).animationPlayState, pauseJob);
  check(rs === 'running', 'resumed: the stripes move again');

  log('cancel: red, collapse, then under Finished');
  {
    await page.click('#' + pauseJob + ' button[data-act="cancel"]');
    const tint = await page.evaluate((id) => { const li = document.getElementById(id); return li && li.classList.contains('cancelling') ? getComputedStyle(li).backgroundColor : ''; }, pauseJob);
    check(tint && tint !== 'rgba(0, 0, 0, 0)', 'cancel: the row turns red first (' + tint + ')');
    await page.waitForFunction((id) => !document.querySelector('#queue > #' + id) && document.querySelector('#finished > #' + id + ' .pill.cancelled'), pauseJob, { timeout: 10000 });
    const c = await page.evaluate(() => window.__cancelling.slice());
    check(c.includes(pauseJob), 'cancel: then it collapsed out of the queue and shows as Cancelled under Finished');
  }

  log('burst: ten downloads finish within about a second');
  {
    await page.evaluate(() => {
      window.__long = 0;
      window.__gap = 0;
      try { new PerformanceObserver((l) => { for (const e of l.getEntries()) window.__long = Math.max(window.__long, e.duration); }).observe({ type: 'longtask' }); } catch (e) { /* no longtask API */ }
      let last = performance.now();
      window.__sampling = true;
      const tick = (t) => { window.__gap = Math.max(window.__gap, t - last); last = t; if (window.__sampling) requestAnimationFrame(tick); };
      requestAnimationFrame(tick);
    });
    const names = [];
    for (let i = 0; i < 10; i++) {
      const n = 'burst-' + String(i).padStart(2, '0') + '.bin';
      names.push(n);
      rdl('add', tiny + '/file.bin?burst=' + i, '--to', path.join(root, 'College'), '--name', n);
    }
    await page.waitForFunction((ns) => ns.every((n) => document.querySelector('#finished li.job .job-name[title="' + n + '"]') && !document.querySelector('#queue li.job .job-name[title="' + n + '"]')), names, { timeout: 30000 });
    await sleep(1500); // every hold, collapse and enter is over by now
    const st = await page.evaluate((ns) => {
      window.__sampling = false;
      const ids = [...document.querySelectorAll('[id]')].map((e) => e.id);
      const rows = ns.map((n) => [...document.querySelectorAll('li.job')].filter((li) => li.querySelector('.job-name[title="' + n + '"]')));
      return {
        dupIds: ids.filter((x, i) => ids.indexOf(x) !== i),
        perName: rows.map((r) => r.length),
        stuck: document.querySelectorAll('li.job.leaving, li.job.enter, li.job.finishing, li.job.cancelling, .group.collapsing').length,
        finite: document.getAnimations().filter((a) => a.effect && a.effect.getTiming().iterations !== Infinity).length,
        inline: [...document.querySelectorAll('li.job')].filter((li) => li.getAttribute('style')).length,
        long: Math.round(window.__long), gap: Math.round(window.__gap),
      };
    }, names);
    check(st.dupIds.length === 0 && st.perName.every((x) => x === 1), 'burst: each finished download has exactly one row, no duplicate ids' + (st.dupIds.length ? ': ' + st.dupIds.join(', ') : ''));
    check(st.stuck === 0 && st.finite === 0 && st.inline === 0, 'burst: nothing stuck half-collapsed or mid-animation (' + st.stuck + ' rows in a motion state, ' + st.finite + ' finite animations)');
    check(st.long < 200 && st.gap < 250, 'burst: no long jank (longest task ' + st.long + ' ms, longest frame gap ' + st.gap + ' ms)');
    // Clear all ten at once: they collapse together, and none is left behind.
    await view(page, 'finished');
    const clicked = await page.evaluate(() => {
      const bs = [...document.querySelectorAll('#finished li.job:has(.job-name[title^="burst-"]) button[data-act="cleardone"]')];
      for (const b of bs) b.click();
      return bs.length;
    });
    let cleared = true;
    try {
      await page.waitForFunction(() => !document.querySelector('li.job .job-name[title^="burst-"]'), null, { timeout: 10000 });
    } catch (e) {
      cleared = false;
      const left = await page.evaluate(() => ({
        rows: [...document.querySelectorAll('li.job')].filter((li) => li.querySelector('.job-name[title^="burst-"]')).map((li) => li.className + ' ' + li.querySelector('.job-name').title),
        toast: document.querySelector('#toast') ? document.querySelector('#toast').textContent : '',
      }));
      console.log('    clicked', clicked, 'Clear buttons; still listed:', JSON.stringify(left));
    }
    check(cleared, 'burst: clearing ten rows at once collapses them all');
    await view(page, 'downloads');
  }

  // A long name, a paused and a failed job, to check buttons and clipping.
  rdl('add', big + '/file.bin?x=' + 'long'.repeat(10), '--to', path.join(root, 'Projects/A very long project folder name that must not clip the layout'), '--name',
    'A really long file name that keeps going and going to check the ellipsis in the queue list.bin');
  rdl('add', big + '/file.bin?p=1', '--to', path.join(root, 'Games/Cyberpunk 2077/Mods'), '--name', 'HD-Reworked-Project.7z');
  rdl('pause', jobId('HD-Reworked-Project.7z'));
  try { rdl('add', base + '/missing?btn=1', '--to', path.join(root, 'College'), '--name', 'textures-pack.zip'); } catch (e) { /* refused at once */ }
  await page.waitForSelector('li.job .job-name[title*="really long"]');
  await page.waitForSelector('li.job .pill.paused');
  // The failed job brings Retry and Clear; on a busy runner it can show up
  // after the others, and a row appearing mid-check moves the buttons
  // (the hover below once landed on Retry).
  const failedShown = await page.waitForSelector('li.job:has(.job-name[title="textures-pack.zip"]) button[data-act="retry"]', { timeout: 20000 }).then(() => true, () => false);
  check(failedShown, 'the failed download shows its Retry button (within 20 s)');
  await sleep(500);

  log('buttons: icon + text + tooltip, Cancel is tinted red');
  {
    const b = await page.evaluate(buttons);
    check(b.count > 5 && b.noIcon.length === 0, 'every action button has an icon (' + b.count + ' buttons)' + (b.noIcon.length ? ': ' + b.noIcon.join(', ') : ''));
    check(b.noName.length === 0, 'every action button has visible text or an aria-label' + (b.noName.length ? ': ' + b.noName.join(', ') : ''));
    check(b.noTip.length === 0, 'every action button explains itself (data-tip, and the same words in aria-label)' + (b.noTip.length ? ': ' + b.noTip.join(', ') : ''));
    check(b.kinds.includes('pause') && b.kinds.includes('resume') && b.kinds.includes('cancel') && b.kinds.includes('why') && b.kinds.includes('retry') && b.kinds.includes('clear'),
      'actions seen: ' + b.kinds.join(', '));
    check(b.icons.pause === 'pause' && b.icons.resume === 'play' && b.icons.retry === 'rotate' && b.icons.cancel === 'x' && b.icons.why === 'eye' && b.icons.clear === 'broom',
      'icons: Pause ⏸, Resume ▶, Retry ↻, Cancel ×, Why here? eye, Clear broom: ' + JSON.stringify(b.icons));
    check(b.cancel.length > 0 && b.cancel.every((c) => c.redText && c.tint && c.redBorder), 'Cancel is tinted red (red text and ×, light red tint, red border; not a solid fill): ' + [...new Set(b.cancel.map((c) => c.bg + ' / ' + c.fg + ' / ' + c.border))].join(', '));
    check(b.cancel.every((c) => c.ratio >= 4.5), 'Cancel text contrast >= 4.5:1: ' + b.cancel.map((c) => c.ratio.toFixed(2)).join(', '));
    check(b.gradientButtons.length === 0, 'no gradient buttons' + (b.gradientButtons.length ? ': ' + b.gradientButtons.join(', ') : ''));
    check(b.heights.length === 1, 'job buttons in cards share one height: ' + b.heights.join(', '));
    const ui = await page.evaluate(pills);
    check(ui.pills > 0 && ui.samePill.length === 0, 'status pills have their own filled background (' + ui.pills + ' pills)');
    check(ui.lowContrast.length === 0, 'pill text contrast >= 4.5:1 (light)' + (ui.lowContrast.length ? ': ' + ui.lowContrast.join(', ') : ''));
    const q = await page.evaluate(() => { const g = document.getElementById('sec-queue'); const cs = getComputedStyle(g); return { border: parseFloat(cs.borderTopWidth), radius: parseFloat(cs.borderTopLeftRadius), cards: [...g.querySelectorAll('li.job')].filter((li) => getComputedStyle(li).boxShadow !== 'none' && parseFloat(getComputedStyle(li).borderTopWidth) > 0 && getComputedStyle(li).borderBottomWidth !== '0px').length }; });
    check(q.border >= 1 && q.radius > 0, 'the queue is one bordered group enclosing its rows');
  }
  log('tooltips: on hover and on keyboard focus');
  {
    await page.hover('#queue li.job button[data-act="pause"]');
    await page.waitForSelector('#tip.show', { timeout: 2000 }).catch(() => {});
    const t1 = await page.evaluate(() => { const t = document.getElementById('tip'); return { shown: !t.hidden && t.classList.contains('show'), text: t.textContent }; });
    check(t1.shown && /Pause/.test(t1.text) && /Stop for now/.test(t1.text), 'hover on Pause shows its tooltip: "' + t1.text + '"');
    if (process.env.SHOTS) {
      const tc = await browser.newContext({ viewport: { width: 1280, height: 860 }, deviceScaleFactor: 2 });
      await tc.addCookies(cookies);
      const tp = await tc.newPage();
      await tp.goto(origin + '/');
      await tp.waitForSelector('#queue li.job button[data-act="why"]');
      await sleep(600);
      await tp.evaluate(() => { document.getElementById('toast').hidden = true; });
      await tp.hover('#queue li.job:has(.pill.paused) button[data-act="why"]');
      await tp.waitForSelector('#tip.show');
      await sleep(250);
      await tp.screenshot({ path: path.join(shotsDir, 'tooltip-light.png') });
      await tc.close();
    }
    await page.mouse.move(5, 5);
    await sleep(100);
    check(await page.evaluate(() => document.getElementById('tip').hidden), 'the tooltip goes away when the pointer leaves');
    await page.focus('#link');
    await page.keyboard.press('Tab');
    await sleep(100);
    const t2 = await page.evaluate(() => { const t = document.getElementById('tip'); const a = document.activeElement; return { id: a.id, shown: !t.hidden, text: t.textContent, ring: getComputedStyle(a).boxShadow, desc: a.getAttribute('aria-describedby') }; });
    check(t2.id === 'check-btn' && t2.shown && /before anything is downloaded/.test(t2.text) && t2.desc === 'tip', 'keyboard focus on Check shows its tooltip (aria-describedby="tip")');
    check(t2.ring && t2.ring !== 'none', 'focused button has a visible focus ring');
    await page.keyboard.press('Escape');
    check(await page.evaluate(() => document.getElementById('tip').hidden), 'Escape hides the tooltip');
  }

  log('sidebar: views on desktop');
  {
    const vis = () => page.evaluate(() => ({
      queue: !!document.getElementById('sec-queue').offsetParent, finished: !!document.getElementById('sec-finished').offsetParent,
      folders: !!document.getElementById('view-folders').offsetParent, current: (document.querySelector('.nav-item[aria-current="page"]') || {}).dataset.view,
      side: getComputedStyle(document.querySelector('.side')).display !== 'none' && document.querySelector('.side').getBoundingClientRect().left < 10,
    }));
    const a = await vis();
    check(a.side && a.queue && !a.finished && !a.folders && a.current === 'downloads', 'desktop: a left sidebar; "Downloads" shows the queue only');
    const badges = await page.evaluate(() => [document.getElementById('nav-queue-count').textContent, document.getElementById('nav-finished-count').textContent]);
    check(/^\d+$/.test(badges[0]) && /^\d+$/.test(badges[1]), 'nav shows counts: Downloads ' + badges[0] + ', Finished ' + badges[1]);
    await view(page, 'finished');
    const b = await vis();
    check(!b.queue && b.finished && !b.folders && b.current === 'finished' && page.url().endsWith('#finished'), '"Finished" shows the finished list');
    await view(page, 'folders');
    const c = await vis();
    check(!c.queue && !c.finished && c.folders && c.current === 'folders', '"Folders" shows the folders view');
    await view(page, 'downloads');
  }

  log('finished rows (04b), relative paths');
  await view(page, 'finished');
  await page.click('#finished li.job:has(.pill.done) button[data-act="why"]');
  await page.waitForSelector('#finished .job-why');
  check(true, 'why shows the reason');
  {
    const c = await page.evaluate(() => ({
      finished: [...document.querySelectorAll('#finished li.job')].map((li) => ({ compact: li.classList.contains('compact'), h: li.querySelector('.job-why') ? 0 : li.getBoundingClientRect().height })),
      openDone: document.querySelectorAll('#queue li.job .pill.done').length,
      head: document.querySelector('#sec-finished .group-head').textContent,
      clear: [...document.querySelectorAll('#finished li.job button[data-act="cleardone"]')].map((b) => b.getAttribute('aria-label') + ' ' + b.dataset.tip),
      remove: [...document.querySelectorAll('li.job button')].filter((b) => b.textContent === 'Remove').length,
    }));
    check(c.finished.length >= 2 && c.finished.every((f) => f.compact), 'finished jobs render as compact rows: ' + c.finished.length);
    check(c.finished.every((f) => f.h < 72), 'compact rows are short at 1280 px: ' + c.finished.map((f) => Math.round(f.h)).join(', ') + ' px');
    check(c.openDone === 0, 'no finished job left among the queue rows');
    check(/Finished\s*\d+/.test(c.head), 'section header "' + c.head.trim().replace(/\s+/g, ' ') + '"');
    check(c.remove === 0 && c.clear.length >= 2 && c.clear.every((t) => /file stays/.test(t)), '"Clear" says the file stays');
    const models = path.join(root, 'Models');
    const pv = await page.evaluate((m) => { const e = document.querySelector('#finished li.job .tail-path[title="' + m + '"]'); return e ? e.textContent : null; }, models);
    check(pv === 'Downloads › Models', 'finished path is relative to the save folder: ' + pv);
  }
  await view(page, 'downloads');
  {
    const longDir = path.join(root, 'Projects/A very long project folder name that must not clip the layout');
    const pv = await page.evaluate((l) => { const e = document.querySelector('li.job .tail-path[title="' + l + '"]'); return e ? e.textContent : null; }, longDir);
    check(pv && /^Downloads › Projects › A very long project folder name that must not clip the layout$/.test(pv), 'long path is relative: ' + pv);
    const icons = await page.$$eval('li.job .kind-icon', (els) => els.map((e) => e.dataset.kind));
    check(icons.length > 0 && icons.includes('other') && icons.includes('archive'), 'file-type icons per job: ' + [...new Set(icons)].join(', '));
    await page.setViewportSize({ width: 390, height: 900 });
    await sleep(300);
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
    check(!(await page.isVisible(firstRow + ' button[data-act^="clear"]')), 'phone: row actions are tucked under ⋯');
    await page.click(firstRow + ' .more-btn');
    check(await page.isVisible('#finished li.job.compact.open button[data-act^="clear"]'), 'phone: ⋯ (an icon button with an aria-label) shows Move… / Why here? / Clear');
    const badOpen = await page.evaluate(overflowing);
    check(badOpen.length === 0, 'phone: an opened row does not overflow' + (badOpen.length ? ': ' + badOpen.slice(0, 5).join('; ') : ''));
    await page.click('#finished li.job.compact.open .more-btn');
    await page.focus(firstRow + ' .more-btn');
    await page.keyboard.press('Enter');
    const kb1 = await page.evaluate(() => ({ open: !!document.querySelector('#finished li.job.compact.open'), focus: document.activeElement.classList.contains('more-btn'),
      expanded: document.activeElement.getAttribute('aria-expanded'), label: document.activeElement.getAttribute('aria-label') || '' }));
    await page.keyboard.press('Tab');
    const kb2 = await page.evaluate(() => ({ text: document.activeElement.textContent, ring: getComputedStyle(document.activeElement).boxShadow }));
    await page.keyboard.press('Escape');
    const kb3 = await page.evaluate(() => ({ open: !!document.querySelector('#finished li.job.compact.open'), focus: document.activeElement.classList.contains('more-btn'), expanded: document.activeElement.getAttribute('aria-expanded') }));
    check(kb1.open && kb1.focus && kb1.expanded === 'true' && /^Actions for /.test(kb1.label), 'keyboard: Enter on "⋯" (aria-label "' + kb1.label + '") opens the row, focus stays');
    check(/Move|Why here/.test(kb2.text) && kb2.ring !== 'none', 'keyboard: Tab reaches "' + kb2.text + '" with a visible focus ring');
    check(!kb3.open && kb3.focus && kb3.expanded === 'false', 'keyboard: Escape closes the row and returns focus to "⋯"');
    await page.setViewportSize({ width: 1280, height: 860 });
    await sleep(300);
    const wide = await page.evaluate(paths);
    check(wide.filter((x) => x.title === longDir).every((x) => !x.text.startsWith('…')) && wide.every((x) => x.ok),
      'back at 1280 px the paths are shown whole again (re-fitted on resize)');
  }

  log('theme tokens: --accent in theme.css drives buttons and progress');
  {
    const before = await page.evaluate(() => getComputedStyle(document.getElementById('check-btn')).backgroundColor);
    const navBefore = await page.evaluate(() => getComputedStyle(document.querySelector('.nav-item[aria-current="page"]')).color);
    rdl('add', big + '/file.bin?theme=1', '--to', path.join(root, 'College'), '--name', 'theme-test.bin');
    await page.waitForSelector('#queue .bar.running > span', { timeout: 20000 });
    const t = await page.evaluate(async () => {
      const sheet = [...document.styleSheets].find((s) => /theme\.css$/.test(s.href || ''));
      const i = sheet.insertRule(':root:root { --accent: rgb(192, 61, 104); }', sheet.cssRules.length);
      await new Promise((r) => setTimeout(r, 500)); // let the colour transitions finish
      const span = document.querySelector('#queue .bar.running > span');
      const out = { btn: getComputedStyle(document.getElementById('check-btn')).backgroundColor, bar: span ? getComputedStyle(span).backgroundColor : 'no running bar',
        nav: getComputedStyle(document.querySelector('.nav-item[aria-current="page"]')).color };
      sheet.deleteRule(i);
      return out;
    });
    rdl('cancel', jobId('theme-test.bin'));
    check(t.btn === 'rgb(192, 61, 104)' && t.bar === 'rgb(192, 61, 104)' && t.btn !== before, 'changing --accent recolours the primary button and the progress bar (' + t.btn + ', ' + t.bar + ')');
    check(t.nav !== navBefore, 'and the derived tokens (active nav text ' + t.nav + ')');
    // The accent picker still works (it sets --accent on the page).
    await page.click('#settings-btn');
    await page.click('#swatches button[aria-label="Rose"]');
    await sleep(500);
    const rose = await page.evaluate(() => getComputedStyle(document.getElementById('check-btn')).backgroundColor);
    await page.click('#swatches button[aria-label="System accent"]');
    await page.click('#settings-dialog button[value="cancel"]');
    check(rose === 'rgb(192, 61, 104)', 'the accent picker still changes the accent (' + rose + ')');
  }

  log('layout: no overflow at 1440 / 1280 / 1024 / 853 / 640 / 390 px');
  for (const w of [1440, 1280, 1024, 853, 640, 390]) {
    await page.setViewportSize({ width: w, height: 900 });
    for (const v of w > 760 ? ['downloads', 'finished', 'folders'] : ['downloads', 'folders']) {
      await view(page, v);
      await sleep(150);
      const bad = await page.evaluate(overflowing);
      check(bad.length === 0, `no overflow at ${w}px (${v})` + (bad.length ? ': ' + bad.slice(0, 5).join('; ') : ''));
    }
    await view(page, 'downloads');
  }
  await page.setViewportSize({ width: 1280, height: 860 });

  log('phone: collapsible sections, remembered');
  {
    const pc = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
    await pc.addCookies(cookies);
    const pp = await pc.newPage();
    watch(pp, 'phone');
    await pp.addInitScript(cspWatch);
    await pp.goto(origin + '/');
    await pp.waitForSelector('li.job', { state: 'attached' });
    const lay = await pp.evaluate(() => ({ top: !!document.querySelector('.topbar').offsetParent, bottom: getComputedStyle(document.querySelector('.side')).position,
      both: !!document.getElementById('sec-queue').offsetParent && !!document.getElementById('sec-finished').offsetParent }));
    check(lay.top && lay.bottom === 'fixed' && lay.both, 'phone: a compact top bar, bottom navigation, Queue and Finished stacked');
    await pp.tap('#sec-queue .group-toggle');
    await sleep(500);
    const col = await pp.evaluate(() => ({ exp: document.querySelector('#sec-queue .group-toggle').getAttribute('aria-expanded'), vis: !!document.getElementById('queue-body').offsetParent }));
    check(col.exp === 'false' && !col.vis, 'phone: tapping "Queue" collapses it');
    await pp.reload();
    await pp.waitForSelector('#sec-finished li.job');
    const after = await pp.evaluate(() => ({ exp: document.querySelector('#sec-queue .group-toggle').getAttribute('aria-expanded'), vis: !!document.getElementById('queue-body').offsetParent, fin: !!document.getElementById('finished-body').offsetParent }));
    check(after.exp === 'false' && !after.vis && after.fin, 'phone: still collapsed after a reload (Finished stays open)');
    await pp.tap('#sec-queue .group-toggle');
    const mid = await pp.evaluate(() => document.getElementById('queue-body').getAnimations().length);
    await sleep(500);
    const open = await pp.evaluate(() => !!document.getElementById('queue-body').offsetParent && document.querySelector('#sec-queue .group-toggle').getAttribute('aria-expanded') === 'true');
    check(open && mid > 0, 'phone: tapping again expands it, with a height animation');
    const bad = await pp.evaluate(overflowing);
    check(bad.length === 0, 'phone: no overflow' + (bad.length ? ': ' + bad.slice(0, 5).join('; ') : ''));
    const v = await pp.evaluate(() => window.__csp || []);
    check(v.length === 0, 'phone: no CSP violations' + (v.length ? ': ' + v.join(', ') : ''));
    await pc.close();
  }

  log('reduced motion: nothing moves');
  {
    const rc = await browser.newContext({ viewport: { width: 1280, height: 860 }, reducedMotion: 'reduce' });
    await rc.addCookies(cookies);
    const rp = await rc.newPage();
    watch(rp, 'reduced');
    await rp.goto(origin + '/');
    await rp.waitForSelector('li.job', { state: 'attached' });
    await rp.evaluate(() => { window.__entered = []; new MutationObserver((rs) => { for (const r of rs) for (const n of r.addedNodes) if (n.nodeType === 1 && n.classList.contains('enter')) window.__entered.push(n.id); }).observe(document.getElementById('queue'), { childList: true }); });
    rdl('add', big + '/file.bin?rm=1', '--to', path.join(root, 'College'), '--name', 'reduced-motion.bin');
    await rp.waitForSelector('#queue li.job .bar.running', { timeout: 20000 });
    await sleep(400);
    const r = await rp.evaluate(() => ({
      stripes: [...document.querySelectorAll('.bar > span')].map((s) => getComputedStyle(s).animationName),
      anims: document.getAnimations().length, entered: window.__entered.length,
      transition: getComputedStyle(document.querySelector('.btn')).transitionDuration,
    }));
    check(r.stripes.length > 0 && r.stripes.every((n) => n === 'none'), 'reduced motion: no moving stripes (animation-name: ' + [...new Set(r.stripes)].join(', ') + ')');
    check(r.anims === 0 && r.entered === 0, 'reduced motion: no running animations (' + r.anims + '), no enter animation');
    check(/^0s/.test(r.transition), 'reduced motion: no transitions (' + r.transition + ')');
    rdl('cancel', jobId('reduced-motion.bin'));
    await rc.close();
  }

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
    await page.waitForSelector('li.job .job-name[title^="xxxxxxxxxx"]', { state: 'attached', timeout: 20000 });
    await page.waitForSelector('#finished li.job:has(.job-name[title^="xxxxxxxxxx"]) .pill.done', { state: 'attached', timeout: 60000 });
    // The parent picker lists the hostile folder name as text.
    await view(page, 'folders');
    await page.waitForSelector('#folders li button:has-text("Browse")');
    await page.click('#folders li:has(.tag:has-text("save folder")) button:has-text("Browse")');
    await page.waitForSelector('#picker-dialog[open] .browse li button');
    await page.click('#picker-dialog .browse li button:has-text("Projects")');
    await page.waitForSelector('#picker-dialog .browse li button:has-text("onerror")');
    const ev = await page.evaluate(() => ({
      // The app's own images are the icon and the Lint logo; anything else
      // would come from a name.
      imgs: [...document.images].filter((i) => !/\/(icon|lint)\.png$/.test(i.src)).length,
      xss: window.__xss === 1,
      text: document.body.innerText.includes('src=x onerror'),
    }));
    check(ev.imgs === 0 && !ev.xss && ev.text, 'hostile folder and file names render as plain text (no <img>, no script)');
    const badPicker = await page.evaluate(overflowing);
    check(badPicker.length === 0, 'picker with a hostile name does not overflow' + (badPicker.length ? ': ' + badPicker.slice(0, 5).join('; ') : ''));
    await page.click('#picker-dialog button[value="cancel"]');
    for (const w of [1280, 390]) {
      await page.setViewportSize({ width: w, height: 900 });
      for (const v of w > 760 ? ['downloads', 'finished'] : ['downloads']) {
        await view(page, v);
        await sleep(200);
        const bad = await page.evaluate(overflowing);
        check(bad.length === 0, `a 200-character name and a hostile path don't overflow at ${w}px (${v})` + (bad.length ? ': ' + bad.slice(0, 5).join('; ') : ''));
      }
    }
    await page.setViewportSize({ width: 1280, height: 860 });
    check(await page.evaluate(() => [...document.images].filter((i) => !/\/(icon|lint)\.png$/.test(i.src)).length === 0 && window.__xss !== 1), 'no injected element in the lists either');
    // Clean up so later screenshots stay as they were (Clear collapses the row).
    await view(page, 'finished');
    let b = await page.$('#finished li.job:has(.job-name[title^="xxxxxxxxxx"]) button[data-act="cleardone"]');
    if (b) { await b.click(); await page.waitForSelector('li.job:has(.job-name[title^="xxxxxxxxxx"])', { state: 'detached', timeout: 10000 }); }
    await view(page, 'downloads');
    b = await page.$('#queue li.job:has(.job-name[title="missing"]) button[data-act="clear"]');
    if (b) { await b.click(); await page.waitForSelector('li.job:has(.job-name[title="missing"])', { state: 'detached', timeout: 10000 }); }
    check(true, 'Clear collapses the row away');
    // Remove the hostile folder too, so it doesn't show up as "Projects ▸ (last: …)" in later screenshots.
    fs.rmSync(evilDir, { recursive: true, force: true });
    errors.splice(errsBefore, errors.length, ...errors.slice(errsBefore).filter((e) => !/404/.test(e)));
  }

  log('folders view');
  await view(page, 'folders');
  await page.waitForSelector('#folders li .tag');
  const fv = await page.textContent('#folders');
  check(fv.includes('Downloads') && fv.includes('parent'), 'folders view lists the save folder and the parent');
  check(/free of/.test(await page.textContent('#disks')), 'free space shown');
  await view(page, 'downloads');

  const v = await page.evaluate(() => window.__csp || []);
  check(v.length === 0, 'no CSP violations' + (v.length ? ': ' + v.join(', ') : ''));

  log('desktop: section titles are not a no-op toggle');
  {
    const t = await page.evaluate(() => [...document.querySelectorAll('.group-toggle')].map((b) => ({ tab: b.tabIndex, exp: b.getAttribute('aria-expanded') })));
    check(t.every((x) => x.tab === -1 && x.exp === null), 'desktop: Queue / Finished titles are no tab stop and carry no aria-expanded (they only fold on a phone)');
  }

  log('text contrast >= 4.5:1, light and dark');
  for (const scheme of ['light', 'dark']) {
    for (const vp of [{ width: 1280, height: 860 }, { width: 390, height: 844, isMobile: true, hasTouch: true }]) {
      const cc = await browser.newContext(Object.assign({ viewport: { width: vp.width, height: vp.height }, colorScheme: scheme }, vp.isMobile ? { isMobile: true, hasTouch: true } : {}));
      await cc.addCookies(cookies);
      const cp = await cc.newPage();
      watch(cp, 'contrast');
      await cp.goto(origin + '/');
      await cp.waitForSelector('li.job', { state: 'attached' });
      await sleep(800);
      const low = [];
      for (const v of vp.width > 760 ? ['downloads', 'finished', 'folders'] : ['downloads', 'folders']) {
        await view(cp, v);
        if (v === 'folders') await cp.waitForSelector('#folders li').catch(() => {});
        await sleep(400);
        low.push(...(await cp.evaluate(lowContrastText)).map((x) => v + ': ' + x));
      }
      check(low.length === 0, `text contrast >= 4.5:1 (${scheme}, ${vp.width}px)` + (low.length ? ': ' + [...new Set(low)].slice(0, 8).join('; ') : ''));
      await cc.close();
    }
  }

  log('idle: no animation loop and no busy timer when nothing moves');
  {
    for (const j of JSON.parse(rdl('list', '--json'))) if (/running|queued|verifying|retrying/.test(j.state)) rdl('cancel', j.id);
    await sleep(1500);
    const ic = await browser.newContext({ viewport: { width: 1280, height: 860 } });
    await ic.addCookies(cookies);
    const ip = await ic.newPage();
    watch(ip, 'idle');
    await ip.addInitScript(() => {
      window.__raf = 0;
      const raf = window.requestAnimationFrame.bind(window);
      window.requestAnimationFrame = (f) => { window.__raf++; return raf(f); };
      window.__intervals = 0;
      const si = window.setInterval.bind(window);
      window.setInterval = (f, ms, ...a) => { window.__intervals++; return si(f, ms, ...a); };
    });
    await ip.goto(origin + '/');
    await ip.waitForSelector('li.job', { state: 'attached' });
    await sleep(1500);
    const r0 = await ip.evaluate(() => window.__raf);
    await sleep(2000);
    const r = await ip.evaluate((r0) => ({ raf: window.__raf - r0, intervals: window.__intervals,
      running: document.getAnimations().filter((a) => a.playState === 'running').length }), r0);
    check(r.raf === 0 && r.running === 0 && r.intervals <= 1, 'idle: no requestAnimationFrame loop (' + r.raf + ' calls in 2 s), no running animation (' + r.running + '), ' + r.intervals + ' interval (the retry countdown tick)');
    await ic.close();
  }

  log('the desktop window: a link ending in #app connects with no click');
  const appLink = execFileSync(rdlBin, ['web', 'link'], { env }).toString().split('\n')[0].trim();
  const actx = await browser.newContext();
  const ap2 = await actx.newPage();
  watch(ap2, 'desktop window');
  await ap2.goto(appLink + '#app');
  await ap2.waitForURL(origin + '/');
  check(true, '#app link connects by itself');
  await actx.close();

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
  await pp.waitForSelector('li.job', { state: 'attached' });
  check(true, 'password sign-in works');
  await pctx.close();

  if (process.env.SHOTS) {
    log('screenshots');
    // A few jobs in every state, the running ones on the big (slow) file.
    for (const id of JSON.parse(rdl('list', '--json')).filter((j) => /running|queued/.test(j.state)).map((j) => j.id)) rdl('cancel', id);
    await sleep(1500); // cancelling takes a moment
    for (const j of JSON.parse(rdl('list', '--json'))) if (j.state === 'cancelled' || /long|pause-me/.test(j.name)) { try { rdl('remove', j.id); } catch (e) { /* still stopping */ } }
    rdl('add', big + '/file.bin?shot=flux', '--to', path.join(root, 'Models'), '--name', 'flux1-dev-fp8.safetensors');
    rdl('add', big + '/file.bin?shot=video', '--to', path.join(root, 'College'), '--name', 'lecture-01.mp4');
    rdl('add', base + '/file.bin?shot=doc', '--to', path.join(root, 'College'), '--name', 'syllabus.pdf');
    await sleep(6000);
    const shoot = async (name, opts, prep, full) => {
      const c = await browser.newContext(Object.assign({ deviceScaleFactor: 2 }, opts));
      await c.addCookies(cookies);
      const p = await c.newPage();
      watch(p, name);
      await p.goto(origin + '/' + (opts.hash || ''));
      await p.waitForSelector(opts.hash === '#folders' ? '#folders li' : 'li.job:visible');
      await sleep(700);
      if (prep) await prep(p);
      await p.evaluate(() => { document.getElementById('toast').hidden = true; });
      if (full !== false) {
        // Grow the window to the page, so fixed bars sit where they belong.
        const hh = await p.evaluate(() => document.documentElement.scrollHeight);
        await p.setViewportSize({ width: opts.viewport.width, height: Math.max(opts.viewport.height, hh) });
        await sleep(300);
      }
      await p.screenshot({ path: path.join(shotsDir, name) });
      await c.close();
    };
    const desk = { width: 1280, height: 860 };
    const phone = { width: 390, height: 844 };
    await shoot('desktop-light.png', { viewport: desk });
    await shoot('desktop-dark.png', { viewport: desk, colorScheme: 'dark' });
    await shoot('desktop-finished-light.png', { viewport: desk, hash: '#finished' });
    await shoot('desktop-add-light.png', { viewport: desk }, async (p) => {
      await p.fill('#link', base + '/model.safetensors?shot=1');
      await p.click('#check-btn');
      await p.waitForSelector('#probe .choice');
      await sleep(500);
    });
    await shoot('desktop-folders-light.png', { viewport: desk, hash: '#folders' }, async (p) => { await p.waitForSelector('#disks li'); });
    await shoot('phone-light.png', { viewport: phone, isMobile: true, hasTouch: true });
    await shoot('phone-dark.png', { viewport: phone, isMobile: true, hasTouch: true, colorScheme: 'dark' });
    await shoot('phone-add-light.png', { viewport: phone, isMobile: true, hasTouch: true }, async (p) => {
      await p.fill('#link', base + '/file.bin?phone=1');
      await p.click('#check-btn');
      await p.waitForSelector('#probe .choice');
      await sleep(400);
    });

    log('demo video');
    for (const id of JSON.parse(rdl('list', '--json')).filter((j) => /running|queued|paused/.test(j.state)).map((j) => j.id)) rdl('cancel', id);
    await sleep(500);
    const vdir = path.join(tmp, 'video');
    const vc = await browser.newContext({ viewport: { width: 1100, height: 680 }, recordVideo: { dir: vdir, size: { width: 1100, height: 680 } } });
    await vc.addCookies(cookies);
    const vp = await vc.newPage();
    watch(vp, 'video');
    await vp.goto(origin + '/');
    await vp.waitForSelector('li.job', { state: 'attached' });
    await sleep(1000);
    await vp.click('#link');
    await vp.keyboard.type(base + '/file.bin?demo=1', { delay: 8 });
    await sleep(300);
    await vp.click('#check-btn');
    await vp.waitForSelector('#probe .choice');
    await sleep(1400);
    await vp.click('#probe .choice:has-text("College")');
    await sleep(500);
    await vp.click('#download-btn');
    const demo = 'job-' + await (async () => { for (let i = 0; i < 50; i++) { const j = JSON.parse(rdl('list', '--json')).find((x) => (x.url || '').includes('demo=1')); if (j) return j.id; await sleep(100); } return ''; })();
    await vp.waitForSelector('#' + demo + ' .pill.running', { timeout: 20000 });
    await sleep(1200);
    await vp.hover('#' + demo + ' button[data-act="pause"]');
    await sleep(700);
    await vp.click('#' + demo + ' button[data-act="pause"]');
    await vp.waitForSelector('#' + demo + ' .pill.paused');
    await sleep(1600);
    await vp.click('#' + demo + ' button[data-act="resume"]');
    await vp.mouse.move(600, 640);
    await vp.waitForSelector('#finished > #' + demo + ' .pill.done', { state: 'attached', timeout: 60000 });
    await sleep(900);
    await vp.click('.nav-item[data-view="finished"]');
    await sleep(1600);
    await vp.click('.nav-item[data-view="downloads"]');
    await sleep(500);
    rdl('add', big + '/file.bin?demo=cancel', '--to', path.join(root, 'Models'), '--name', 'big-model.safetensors');
    const cj = 'job-' + jobId('big-model.safetensors');
    await vp.waitForSelector('#' + cj + ' .pill.running', { timeout: 20000 });
    await sleep(1500);
    await vp.hover('#' + cj + ' button[data-act="cancel"]');
    await sleep(800);
    await vp.click('#' + cj + ' button[data-act="cancel"]');
    await sleep(1800);
    const vpath = await vp.video().path();
    await vc.close();
    fs.copyFileSync(vpath, path.join(taskDir, 'demo.webm'));
    const mb = fs.statSync(path.join(taskDir, 'demo.webm')).size / 1e6;
    check(mb < 5, 'demo video saved (' + mb.toFixed(2) + ' MB)');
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
    if (el.closest('.leaving, .enter, .sr-only')) continue; // mid-animation, or visually hidden on purpose
    const p = el.parentElement;
    if (!p || p === document.body) continue;
    const ps = getComputedStyle(p);
    if (ps.overflowX !== 'visible' || ps.display === 'contents') continue;
    const r = el.getBoundingClientRect();
    const pr = p.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (r.right > pr.right + 1 || r.left < pr.left - 1) {
      out.push((el.id || el.className.baseVal || el.className || el.tagName) + ' in ' + (p.id || p.className.baseVal || p.className || p.tagName) + ` (${Math.round(r.left)}..${Math.round(r.right)} vs ${Math.round(pr.left)}..${Math.round(pr.right)})`);
    }
  }
  // Text cut off without an ellipsis.
  for (const el of document.querySelectorAll('body *')) {
    if (!el.offsetParent || el.closest('.sr-only')) continue;
    const s = getComputedStyle(el);
    if ((s.overflowX === 'hidden' || s.overflowX === 'clip') && s.textOverflow !== 'ellipsis' && el.scrollWidth > el.clientWidth + 1 && el.children.length === 0) {
      out.push('clipped text: ' + el.textContent.slice(0, 40));
    }
  }
  return out;
}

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

// Visible buttons in the app: icon, name, tooltip, Cancel's colours.
function buttons() {
  const rgb = (c) => {
    const m = c.match(/[\d.]+/g);
    if (!m) return null;
    let v = m.map(Number);
    if (/^color\(/.test(c)) v = [v[0] * 255, v[1] * 255, v[2] * 255, v.length > 3 ? v[3] : 1];
    return { r: v[0], g: v[1], b: v[2], a: v.length > 3 ? v[3] : 1 };
  };
  const lum = (c) => { const f = (x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b); };
  const ratio = (a, b) => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const out = { count: 0, noIcon: [], noName: [], noTip: [], kinds: [], icons: {}, cancel: [], gradientButtons: [], heights: [] };
  const hs = new Set();
  for (const b of document.querySelectorAll('.btn')) {
    if (!b.offsetParent) continue;
    out.count++;
    const label = (b.textContent || '').trim() || b.getAttribute('aria-label') || b.id;
    if (!b.querySelector('svg')) out.noIcon.push(label);
    if (!(b.textContent || '').trim() && !b.getAttribute('aria-label')) out.noName.push(b.outerHTML.slice(0, 60));
    const tip = b.getAttribute('data-tip') || '';
    if (!tip || !(b.getAttribute('aria-label') || '').toLowerCase().includes(tip.slice(0, 10).toLowerCase())) out.noTip.push(label);
    const s = getComputedStyle(b);
    if (/gradient/.test(s.backgroundImage)) out.gradientButtons.push(label);
    const k = b.dataset.act;
    if (k) {
      const kk = k === 'cleardone' ? 'clear' : k;
      if (!out.kinds.includes(kk)) out.kinds.push(kk);
      const ic = b.querySelector('svg[data-icon]');
      if (ic) out.icons[kk] = ic.getAttribute('data-icon');
      if (b.closest('#queue li.job:not(.compact)')) hs.add(Math.round(b.getBoundingClientRect().height) + ' px');
    }
    if (k === 'cancel') {
      const bg = rgb(s.backgroundColor);
      const fg = rgb(s.color);
      const bd = rgb(s.borderTopColor);
      // Tinted like Resume / Retry, but red: red text and ×, a light red
      // tint (not a solid fill), a red border.
      out.cancel.push({ bg: s.backgroundColor, fg: s.color, border: s.borderTopColor,
        redText: fg.r > 140 && fg.g < 90 && fg.b < 90, tint: bg.a > 0.9 && lum(bg) > 0.6 && bg.r > bg.g + 4 && bg.r > bg.b + 4,
        redBorder: bd.r > bd.g + 40 && bd.r > bd.b + 40, ratio: ratio(bg, fg) });
    }
  }
  out.heights = [...hs];
  return out;
}

// Visible text whose colour is below 4.5:1 against what is behind it
// (translucent backgrounds composited up to the first opaque one). Disabled
// controls are exempt (WCAG), and so is text inside a faded element.
function lowContrastText() {
  // Any CSS colour (rgb(), color(srgb …), and the oklch()/oklab() the theme
  // computes to) through a 1x1 canvas, which converts it to sRGB.
  const cx = Object.assign(document.createElement('canvas'), { width: 1, height: 1 }).getContext('2d', { willReadFrequently: true });
  const parse = (c) => {
    if (!c) return null;
    cx.clearRect(0, 0, 1, 1);
    cx.fillStyle = 'rgba(0, 0, 0, 0)';
    cx.fillStyle = c;
    cx.fillRect(0, 0, 1, 1);
    const d = cx.getImageData(0, 0, 1, 1).data;
    return { r: d[0], g: d[1], b: d[2], a: d[3] / 255 };
  };
  const over = (top, under) => ({ r: top.r * top.a + under.r * (1 - top.a), g: top.g * top.a + under.g * (1 - top.a), b: top.b * top.a + under.b * (1 - top.a), a: 1 });
  const lum = (c) => { const f = (x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b); };
  const ratio = (a, b) => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const behind = (el) => {
    const layers = [];
    for (let e = el; e; e = e.parentElement) {
      const c = parse(getComputedStyle(e).backgroundColor);
      if (c && c.a > 0) { layers.push(c); if (c.a >= 1) break; }
    }
    let bg = { r: 255, g: 255, b: 255, a: 1 };
    for (let i = layers.length - 1; i >= 0; i--) bg = layers[i].a >= 1 ? layers[i] : over(layers[i], bg);
    return bg;
  };
  const out = [];
  for (const el of document.querySelectorAll('body *')) {
    if (!el.offsetParent || el.closest('.sr-only, [hidden], :disabled, .leaving, .enter, svg')) continue;
    if (![...el.childNodes].some((n) => n.nodeType === 3 && n.nodeValue.trim())) continue;
    let faded = false;
    for (let e = el; e; e = e.parentElement) if (parseFloat(getComputedStyle(e).opacity) < 1) { faded = true; break; }
    if (faded) continue;
    const fg = parse(getComputedStyle(el).color);
    const bg = behind(el);
    const r = ratio(fg.a < 1 ? over(fg, bg) : fg, bg);
    if (r < 4.5) out.push(JSON.stringify(el.textContent.trim().slice(0, 30)) + ' ' + r.toFixed(2));
  }
  // The link bar's placeholder is text people read too.
  const inp = document.getElementById('link');
  if (inp && inp.offsetParent) {
    const ph = parse(getComputedStyle(inp, '::placeholder').color);
    const r = ratio(ph, behind(inp));
    if (r < 4.5) out.push('placeholder ' + r.toFixed(2));
  }
  return out;
}

function pills() {
  const rgb = (c) => {
    const m = c.match(/[\d.]+/g);
    if (!m) return null;
    let v = m.map(Number);
    if (/^color\(/.test(c)) v = [v[0] * 255, v[1] * 255, v[2] * 255, v.length > 3 ? v[3] : 1];
    return { r: v[0], g: v[1], b: v[2], a: v.length > 3 ? v[3] : 1 };
  };
  const lum = (c) => { const f = (x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b); };
  const ratio = (a, b) => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const out = { pills: 0, samePill: [], lowContrast: [] };
  for (const p of document.querySelectorAll('li.job .pill')) {
    if (!p.offsetParent) continue;
    out.pills++;
    const bg = getComputedStyle(p).backgroundColor;
    const card = getComputedStyle(p.closest('.group')).backgroundColor;
    const b = rgb(bg);
    if (!b || b.a === 0 || bg === card) out.samePill.push(p.textContent);
    const fg = rgb(getComputedStyle(p).color);
    if (b && fg && ratio(fg, b) < 4.5) out.lowContrast.push(p.textContent + ' ' + ratio(fg, b).toFixed(2));
  }
  return out;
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
