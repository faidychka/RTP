// Apple emoji on every device: emoji in page text become <img> from /emoji
// (emoji-datasource-apple, 64px).
// Inputs, textareas and editable areas keep the system font: images can't live there.
(() => {
  const one = '(?:\\p{Emoji_Presentation}|\\p{Extended_Pictographic}\\uFE0F)(?:\\p{EMod}|[\\u{E0020}-\\u{E007F}]+)?';
  const zwj = '(?:\\u200D\\p{Extended_Pictographic}\\uFE0F?\\p{EMod}?)*';
  const src = `\\p{RI}\\p{RI}|[#*0-9]\\uFE0F?\\u20E3|${one}${zwj}`;
  const re = new RegExp(src, 'gu'), has = new RegExp(src, 'u');
  const SKIP = new Set(['SCRIPT', 'STYLE', 'TEXTAREA', 'INPUT', 'SELECT', 'OPTION', 'NOSCRIPT', 'svg']);

  // This server first (static/emoji, names without FE0F), then the CDN, where some names keep it.
  const CDN = 'https://cdn.jsdelivr.net/npm/emoji-datasource-apple@16.0.0/img/apple/64/';
  const hex = e => [...e].map(c => c.codePointAt(0).toString(16).padStart(4, '0'));
  const found = {}; // emoji -> the address that worked

  const img = e => {
    const full = hex(e).join('-'), bare = hex(e).filter(c => c !== 'fe0f').join('-');
    const list = found[e] ? [found[e]] : [...new Set(['emoji/' + bare, CDN + full, CDN + bare, CDN + bare + '-fe0f'])].map(n => n + '.png');
    const i = document.createElement('img');
    i.className = 'emoji'; i.alt = e; i.draggable = false; i.decoding = 'async';
    let n = 0;
    i.onload = () => { found[e] = list[n]; };
    i.onerror = () => { if (++n < list.length) i.src = list[n]; else i.replaceWith(e); }; // not in the set: show it as text
    i.src = list[0];
    return i;
  };

  const skip = n => {
    for (let p = n.parentNode; p && p !== document.body; p = p.parentNode)
      if (SKIP.has(p.nodeName) || p.isContentEditable || p.classList?.contains('ms') || p.classList?.contains('no-emoji')) return true;
    return false;
  };

  const swap = t => {
    const s = t.nodeValue;
    if (!s || !has.test(s) || skip(t)) return;
    const f = document.createDocumentFragment();
    let last = 0;
    for (const m of s.matchAll(re)) {
      if (m.index > last) f.append(s.slice(last, m.index));
      f.append(img(m[0]));
      last = m.index + m[0].length;
    }
    if (last < s.length) f.append(s.slice(last));
    t.replaceWith(f);
  };

  const scan = root => {
    if (root.nodeType === 3) return swap(root);
    if (root.nodeType !== 1 || SKIP.has(root.nodeName)) return;
    const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT), list = [];
    while (w.nextNode()) list.push(w.currentNode);
    list.forEach(swap);
  };

  const start = () => {
    scan(document.body);
    new MutationObserver(ms => {
      for (const m of ms) {
        if (m.type === 'characterData') swap(m.target);
        else m.addedNodes.forEach(scan);
      }
    }).observe(document.body, { childList: true, subtree: true, characterData: true });
  };
  document.readyState === 'loading' ? document.addEventListener('DOMContentLoaded', start) : start();
})();
