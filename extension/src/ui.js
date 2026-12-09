'use strict';
// DOM helpers for the extension pages. Text from rdl, links and file names
// only ever go in with textContent or text nodes, never as HTML.
(function (root) {
  const $ = (s, el) => (el || document).querySelector(s);

  // h('div', {class: 'x', onclick: fn, title: 't'}, child, 'text', ...)
  function h(tag, attrs, ...kids) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === undefined || v === null || v === false) continue;
      if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
      else if (k === 'class') el.className = v;
      else if (k === 'text') el.textContent = v;
      else el.setAttribute(k, v === true ? '' : String(v));
    }
    for (const c of kids.flat()) {
      if (c === undefined || c === null || c === false) continue;
      el.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
    return el;
  }
  const fill = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));
  const ell = (text, cls, tag) => h(tag || 'span', { class: 'ellipsis ' + (cls || ''), title: text }, text);

  const NS = 'http://www.w3.org/2000/svg';
  function svg(viewBox, cls, ...paths) {
    const s = document.createElementNS(NS, 'svg');
    s.setAttribute('viewBox', viewBox);
    s.setAttribute('aria-hidden', 'true');
    if (cls) s.setAttribute('class', cls);
    for (const d of paths) {
      const p = document.createElementNS(NS, 'path');
      p.setAttribute('d', d);
      s.append(p);
    }
    return s;
  }
  const logo = () => h('span', { class: 'logo' }, svg('0 0 32 32', '', 'M16 7v13m0 0-5.5-5.5M16 20l5.5-5.5M9 24.5h14'));
  const folderIcon = () => svg('0 0 20 20', 'folder-icon', 'M2.5 5.5a1.5 1.5 0 0 1 1.5-1.5h3.6l1.8 2h6.6a1.5 1.5 0 0 1 1.5 1.5v7a1.5 1.5 0 0 1-1.5 1.5H4a1.5 1.5 0 0 1-1.5-1.5z');

  const KIND_PATHS = {
    model: ['M12 3l8 4.5v9L12 21l-8-4.5v-9z', 'M12 12l8-4.5M12 12v9M12 12L4 7.5'],
    repository: ['M6 3v12', 'M18 9a3 3 0 1 0 0-.01', 'M6 21a3 3 0 1 0 0-.01', 'M18 12c0 4-6 3-12 6'],
    archive: ['M4 7h16v13H4z', 'M3 3h18v4H3z', 'M10 11h4'],
    video: ['M3 6h13v12H3z', 'M16 10l5-3v10l-5-3'],
    audio: ['M9 18V5l11-2v13', 'M9 18a3 3 0 1 1-.01 0', 'M20 16a3 3 0 1 1-.01 0'],
    image: ['M3 4h18v16H3z', 'M3 16l5-5 4 4 3-3 6 6', 'M15 9a1.5 1.5 0 1 0-.01 0'],
    document: ['M6 2h9l5 5v15H6z', 'M14 2v6h6', 'M9 13h7M9 17h7'],
    other: ['M6 2h9l5 5v15H6z', 'M14 2v6h6'],
  };
  function kindIcon(kind) {
    const k = KIND_PATHS[kind] ? kind : (kind === 'program' || kind === 'folder' ? 'other' : 'other');
    return h('span', { class: 'kind-icon' }, svg('0 0 24 24', '', ...KIND_PATHS[k]));
  }
  // kindOf maps rdl's probe type to an icon name.
  function kindOf(t, name) {
    const k = (t && t.kind) || '';
    if (KIND_PATHS[k]) return k;
    if (/\.(safetensors|gguf|ckpt|pt|pth|onnx|bin)$/i.test(name || '')) return 'model';
    if (/\.(zip|7z|rar|tar|gz|xz|zst|tgz)$/i.test(name || '')) return 'archive';
    if (/\.(pdf|docx?|txt|md|epub)$/i.test(name || '')) return 'document';
    return 'other';
  }

  const sepOf = (p) => (/^[A-Za-z]:\\|^\\\\/.test(p) ? '\\' : '/');
  const join = (p, name) => (p.endsWith(sepOf(p)) ? p + name : p + sepOf(p) + name);
  const base = (p) => { const parts = String(p).split(/[\\/]+/).filter(Boolean); return parts.length ? parts[parts.length - 1] : p; };

  root.UI = { $, h, fill, ell, svg, logo, folderIcon, kindIcon, kindOf, join, base };
})(globalThis);
