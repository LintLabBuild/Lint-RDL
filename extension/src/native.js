'use strict';
// One native messaging connection to rdl ("rdl native-host"), with
// answers matched to requests by ID. Used by the background and by pages.
(function (root) {
  const api = root.browser || root.chrome;

  // The browser's name decides the rdl identity ("browser:<name>").
  function browserName() {
    const ua = (root.navigator && root.navigator.userAgent) || '';
    if (/Firefox\//.test(ua)) return 'firefox';
    const brands = ((root.navigator && root.navigator.userAgentData && root.navigator.userAgentData.brands) || []).map((b) => b.brand);
    if (brands.includes('Microsoft Edge') || /Edg\//.test(ua)) return 'edge';
    if (brands.includes('Brave') || (root.navigator && root.navigator.brave)) return 'brave';
    if (brands.includes('Opera') || /OPR\//.test(ua)) return 'opera';
    if (brands.includes('Google Chrome')) return 'chrome';
    if (brands.includes('Chromium')) return 'chromium';
    return 'chrome';
  }

  class Native {
    constructor() {
      this.port = null;
      this.next = 1;
      this.pending = new Map();
      this.browser = browserName();
      // Set by the background: onEvent(name) gets messages the host pushes
      // without a request (e.g. "changed"); onDisconnect() runs when the
      // port ends without close() being called.
      this.onEvent = null;
      this.onDisconnect = null;
    }

    connect() {
      if (this.port) return this.port;
      const port = api.runtime.connectNative(root.RDL.HOST_NAME);
      port.onMessage.addListener((m) => {
        if (m && m.event) {
          if (this.onEvent) this.onEvent(String(m.event));
          return;
        }
        const p = m && this.pending.get(m.id);
        if (!p) return;
        this.pending.delete(m.id);
        clearTimeout(p.timer);
        p.resolve({ ok: !!m.ok, message: String(m.message || ''), data: m.data });
      });
      port.onDisconnect.addListener((p) => {
        const err = (p && p.error && p.error.message) || (api.runtime.lastError && api.runtime.lastError.message) || '';
        const lost = this.port === port;
        if (lost) this.port = null;
        const msg = root.RDL.hostError(err);
        for (const [id, w] of this.pending) {
          clearTimeout(w.timer);
          w.resolve({ ok: false, message: msg, disconnected: true });
          this.pending.delete(id);
        }
        if (lost && this.onDisconnect) this.onDisconnect();
      });
      this.port = port;
      return port;
    }

    // call runs one rdl command; it never throws.
    call(cmd, args, flags, timeoutMs) {
      return new Promise((resolve) => {
        let port;
        try { port = this.connect(); } catch (e) { resolve({ ok: false, message: root.RDL.hostError(e && e.message) }); return; }
        const id = this.next++;
        const timer = setTimeout(() => {
          if (this.pending.delete(id)) resolve({ ok: false, message: 'rdl took too long to answer.' });
        }, timeoutMs || 90000);
        this.pending.set(id, { resolve, timer });
        const msg = { id, browser: this.browser, cmd };
        if (args && args.length) msg.args = args.map(String);
        if (flags) {
          const f = {};
          for (const [k, v] of Object.entries(flags)) if (v !== undefined && v !== null && v !== '') f[k] = String(v);
          if (Object.keys(f).length) msg.flags = f;
        }
        try { port.postMessage(msg); } catch (e) {
          this.pending.delete(id);
          clearTimeout(timer);
          resolve({ ok: false, message: root.RDL.hostError(e && e.message) });
        }
      });
    }

    close() {
      if (this.port) { try { this.port.disconnect(); } catch (e) { /* already gone */ } }
      this.port = null;
    }
  }

  root.RDLNative = Native;
})(globalThis);
