'use strict';
// Unit tests of the extension's logic: node --test extension/test
const test = require('node:test');
const assert = require('node:assert');
const RDL = require('../src/lib.js');

const MB = 1024 * 1024;
const item = (o) => Object.assign({ url: 'https://example.com/f.zip', finalUrl: 'https://cdn.example.com/f.zip', referrer: 'https://example.com/', totalBytes: 5 * MB, state: 'in_progress' }, o);

test('capture decisions', () => {
  const s = RDL.DEFAULTS;
  assert.equal(RDL.shouldCapture(item(), s).capture, true);
  assert.equal(RDL.shouldCapture(item(), Object.assign({}, s, { capture: false })).capture, false);
  // Size threshold: smaller files stay; unknown size is captured.
  assert.equal(RDL.shouldCapture(item({ totalBytes: 100 * 1024 }), s).capture, false);
  assert.equal(RDL.shouldCapture(item({ totalBytes: -1 }), s).capture, true);
  assert.equal(RDL.shouldCapture(item({ totalBytes: 0 }), s).capture, true);
  assert.equal(RDL.shouldCapture(item({ totalBytes: 100 * 1024 }), Object.assign({}, s, { minMB: 0 })).capture, true);
  // Excluded sites: the link, the final link or the page; subdomains too.
  for (const ex of ['example.com', 'https://www.example.com/x', 'cdn.example.com', '*.example.com']) {
    assert.equal(RDL.shouldCapture(item(), Object.assign({}, s, { excluded: [ex] })).capture, false, ex);
  }
  assert.equal(RDL.shouldCapture(item(), Object.assign({}, s, { excluded: ['ample.com', 'other.org'] })).capture, true);
  // Not http(s), already finished, the browser was asked, Alt held.
  assert.equal(RDL.shouldCapture(item({ url: 'blob:https://example.com/1' }), s).capture, false);
  assert.equal(RDL.shouldCapture(item({ url: 'data:text/plain,hi' }), s).capture, false);
  assert.equal(RDL.shouldCapture(item({ state: 'complete' }), s).capture, false);
  assert.equal(RDL.shouldCapture(item(), s, { bypass: true }).capture, false);
  assert.equal(RDL.shouldCapture(item({ byExtensionId: 'me' }), s, { selfId: 'me' }).capture, false);
  assert.equal(RDL.shouldCapture(item(), s, { alt: true }).capture, true, 'Alt only counts when the setting is on');
  assert.equal(RDL.shouldCapture(item(), Object.assign({}, s, { altSkip: true }), { alt: true }).capture, false);
});

test('Hugging Face resolve links are captured', () => {
  const hf = item({ url: 'https://huggingface.co/Comfy-Org/flux/resolve/main/flux.safetensors?download=true',
    finalUrl: 'https://cas-bridge.xethub.hf.co/xet-bridge/abc?X-Amz-Signature=s', referrer: 'https://huggingface.co/Comfy-Org/flux/blob/main/flux.safetensors', totalBytes: 12 * 1024 * MB });
  assert.equal(RDL.shouldCapture(hf, RDL.DEFAULTS).capture, true);
  assert.equal(RDL.shouldCapture(hf, Object.assign({}, RDL.DEFAULTS, { excluded: ['hf.co'] })).capture, false);
});

test('site names', () => {
  assert.equal(RDL.normalizeSite(' WWW.Example.COM:8080/path '), 'example.com');
  assert.equal(RDL.normalizeSite('https://a.b.c/x'), 'a.b.c');
  assert.equal(RDL.normalizeSite('not a site'), '');
  assert.equal(RDL.normalizeSite(''), '');
  assert.equal(RDL.hostMatches('dl.example.com', 'example.com'), true);
  assert.equal(RDL.hostMatches('badexample.com', 'example.com'), false);
});

test('GitHub "Download raw file"', () => {
  assert.equal(RDL.githubRawUrl('/o/r/blob/main/docs/a%20b.md'), 'https://github.com/o/r/raw/main/docs/a%20b.md');
  for (const p of ['/o/r', '/o/r/tree/main/docs', '/o/r/blob/main', '/settings/r/blob/main/a']) assert.equal(RDL.githubRawUrl(p), '', p);
  assert.equal(RDL.interceptRaw({}, false), true);
  assert.equal(RDL.interceptRaw({ capture: false }, false), false);
  assert.equal(RDL.interceptRaw({ excluded: ['github.com'] }, false), false);
  assert.equal(RDL.interceptRaw({ altSkip: true }, true), false);
  const v = (url, from) => RDL.validateMessage({ type: 'github-file', url }, { id: 'x', url: from || 'https://github.com/o/r/blob/main/a' }, 'x', 'chrome-extension://x/');
  assert.equal(v('https://github.com/o/r/raw/main/a').url, 'https://github.com/o/r/raw/main/a');
  for (const u of ['https://github.com/o/r/blob/main/a', 'https://evil.test/o/r/raw/main/a', 'https://github.com/o/r/raw/main/a?token=1']) assert.equal(v(u), null, u);
  assert.equal(v('https://github.com/o/r/raw/main/a', 'https://evil.test/'), null);
});

test('GitHub repository pages', () => {
  assert.deepEqual(RDL.githubRepo('/octocat/Hello-World'), { owner: 'octocat', repo: 'Hello-World', ref: '', url: 'https://github.com/octocat/Hello-World' });
  assert.equal(RDL.githubRepo('/octocat/Hello-World/').url, 'https://github.com/octocat/Hello-World');
  assert.equal(RDL.githubRepo('/octocat/Hello-World.git').repo, 'Hello-World');
  assert.equal(RDL.githubRepo('/octocat/Hello-World/tree/dev').url, 'https://github.com/octocat/Hello-World/tree/dev');
  assert.equal(RDL.githubRepo('/o/r/tree/feature%2Fx/docs').ref, 'feature/x');
  for (const p of ['/', '/octocat', '/octocat/Hello-World/issues', '/octocat/Hello-World/blob/main/README', '/settings/profile',
    '/orgs/x', '/marketplace/actions', '/o/r/tree', '/o/r/tree/%3Cscript%3E', '/o/..']) {
    assert.equal(RDL.githubRepo(p), null, p);
  }
});

test('background accepts only expected messages', () => {
  const id = 'abc';
  const base = 'chrome-extension://abc/';
  const gh = { id, url: 'https://github.com/octocat/Hello-World', tab: { id: 1 } };
  const page = { id, url: base + 'pick.html?url=x', tab: { id: 2 } };
  const v = (m, s) => RDL.validateMessage(m, s, id, base);
  assert.deepEqual(v({ type: 'github-repo', url: 'https://github.com/octocat/Hello-World' }, gh), { type: 'github-repo', url: 'https://github.com/octocat/Hello-World' });
  // Wrong sender, extra keys, other hosts, non-repo pages, query strings.
  assert.equal(v({ type: 'github-repo', url: 'https://github.com/octocat/Hello-World' }, { id: 'other', url: gh.url }), null);
  assert.equal(v({ type: 'github-repo', url: 'https://github.com/octocat/Hello-World' }, { id, url: 'https://evil.test/' }), null);
  assert.equal(v({ type: 'github-repo', url: 'https://github.com/octocat/Hello-World' }, page), null);
  assert.equal(v({ type: 'github-repo', url: 'https://github.com/octocat/Hello-World', cookies: 'x' }, gh), null);
  assert.equal(v({ type: 'github-repo', url: 'https://evil.test/octocat/Hello-World' }, gh), null);
  assert.equal(v({ type: 'github-repo', url: 'http://github.com/octocat/Hello-World' }, gh), null);
  assert.equal(v({ type: 'github-repo', url: 'https://github.com/octocat/Hello-World?x=1' }, gh), null);
  assert.equal(v({ type: 'github-repo', url: 'https://github.com/settings/profile' }, gh), null);
  assert.equal(v({ type: 'github-repo', url: 42 }, gh), null);
  // Only extension pages may start a browser download or refresh the badge.
  assert.deepEqual(v({ type: 'browser-download', url: 'https://example.com/f.zip' }, page), { type: 'browser-download', url: 'https://example.com/f.zip' });
  assert.equal(v({ type: 'browser-download', url: 'https://example.com/f.zip' }, gh), null);
  assert.equal(v({ type: 'browser-download', url: 'file:///etc/passwd' }, page), null);
  assert.equal(v({ type: 'browser-download', url: 'javascript:alert(1)' }, page), null);
  assert.deepEqual(v({ type: 'jobs-changed' }, page), { type: 'jobs-changed' });
  assert.equal(v({ type: 'jobs-changed' }, gh), null);
  assert.deepEqual(v({ type: 'alt-click', url: 'https://example.com/f.zip' }, { id, url: 'https://example.com/' }), { type: 'alt-click', url: 'https://example.com/f.zip' });
  assert.equal(v({ type: 'rdl', cmd: 'parent' }, page), null);
  assert.equal(v(null, page), null);
  assert.equal(v('x', page), null);
});

test('helpers', () => {
  assert.equal(RDL.activeCount([{ state: 'running' }, { state: 'queued' }, { state: 'done' }, { state: 'paused' }, { state: 'retrying' }]), 3);
  assert.equal(RDL.bytes(5 * MB), '5.0 MB');
  assert.equal(RDL.bytes(-1), 'unknown size');
  assert.equal(RDL.baseName('C:\\Users\\me\\Downloads\\a.zip'), 'a.zip');
  assert.equal(RDL.baseName('/home/me/a.zip'), 'a.zip');
  const q = new URLSearchParams(RDL.pickQuery({ url: 'https://x.test/a b?c=1&d=2', size: 5, name: '', source: 'capture' }));
  assert.equal(q.get('url'), 'https://x.test/a b?c=1&d=2');
  assert.equal(q.has('name'), false);
  assert.match(RDL.hostError('Specified native messaging host not found.'), /rdl browser install/);
  assert.match(RDL.hostError('Access to the specified native messaging host is forbidden.'), /extension-id/);
});

test('popup list: deleted files are not shown as done, finished can be hidden', () => {
  const jobs = [
    { id: 'a', state: 'done', created_at: '2026-01-01' },
    { id: 'b', state: 'done', file_missing: true, created_at: '2026-01-02' },
    { id: 'c', state: 'running', created_at: '2026-01-03' },
    { id: 'd', state: 'failed', created_at: '2026-01-04' },
  ];
  const ids = (s) => RDL.listedJobs(jobs, s).map((j) => j.id);
  assert.deepEqual(ids({}), ['c', 'd', 'a'], 'defaults: running first, the deleted file hidden');
  assert.deepEqual(ids({ hideDeleted: false }), ['c', 'd', 'b', 'a']);
  assert.deepEqual(ids({ showFinished: false }), ['c', 'd'], 'finished downloads hidden');
  assert.deepEqual(RDL.clearable(jobs).map((j) => j.id), ['a', 'b', 'd'], 'a running job is never cleared');
  assert.equal(RDL.DEFAULTS.hideDeleted, true);
});
