/* vitrine comments on a page's elements, the frame's part: picking an element
   to comment on, like a browser's element inspector, and marking the elements
   that have threads. The viewer (web/static/shell.js) holds the threads and
   draws them in its panel; this only says which element, by the ordinal the
   server gave each one in the page's source (data-vitrine-at, htmlanchor.go),
   and for an element the page's script made, the way to it from the nearest
   one with an ordinal (a CSS selector). A script can name what it draws for
   one item (data-vitrine-key): picking takes the item, all its pieces, and
   its thread follows the name however the script draws it next time.
   The page's own scripts run here too and can post the same messages: the
   viewer takes them as hints, and the person still writes the comment there. */
(function () {
  'use strict';
  var W = window, P = W.parent, D = document;
  if (!P || P === W) return;
  // the version this page is (/c/<id>/<n>, or ?v=<n> in the folder of its files), read before the page's scripts run: the viewer
  // takes ordinals only from the page it asked for, not the one still there while it loads
  var V = +(new URLSearchParams(location.search).get('v') || location.pathname.split('/')[3]) || 0;
  var AT = 'data-vitrine-at', KEY = 'data-vitrine-key', layer = null, box = null, picking = false, marks = [], tick = 0;
  function send(m) { m.__vitrine_pick = 1; try { P.postMessage(m, '*'); } catch (e) { } }
  // the overlay: its own element names, so the page's styles for div don't reach it;
  // all:initial would let it take the pointer, so each part says it doesn't
  function mk(tag, css) { var e = D.createElement(tag); e.style.cssText = 'all:initial;position:fixed;box-sizing:border-box;pointer-events:none;' + css; return e; }
  function ensure() {
    if (layer && layer.isConnected) return;
    var old = layer;
    layer = mk('vitrine-marks', 'inset:0;pointer-events:none;z-index:2147483647;');
    box = mk('vitrine-pick', 'display:none;border:2px solid #2f6fed;background:rgba(47,111,237,.12);border-radius:3px;');
    box.appendChild(mk('vitrine-tag', 'position:absolute;left:-2px;bottom:100%;background:#2f6fed;color:#fff;font:12px/1.6 system-ui,sans-serif;padding:0 6px;border-radius:3px 3px 0 0;white-space:nowrap;'));
    layer.appendChild(box);
    D.documentElement.appendChild(layer);
    if (old) shown.forEach(function (x) { layer.appendChild(x.box); }); // the page emptied the document: the marks come along
  }
  // the element an ordinal names, if one alone has it: copies of an element
  // (cloneNode, a template's rows, innerHTML reused) all have its ordinal
  function only(n) {
    var all = D.querySelectorAll('[' + AT + '="' + (n | 0) + '"]');
    return all.length === 1 ? all[0] : null;
  }
  // where element t is: the nearest element around it (or t) that alone has
  // its ordinal, and the way down from there (a, "" for that element itself);
  // null when none is around it (the source has no <body>, and the script made t)
  function anchor(t) {
    for (var a = []; t; t = t.parentElement) {
      var n = t.getAttribute(AT);
      if (n !== null && only(n) === t) return { at: +n, a: a.join(' > ') };
      var i = 1;
      for (var s = t.previousElementSibling; s; s = s.previousElementSibling) i++;
      a.unshift((/^[a-z][a-z0-9-]*$/i.test(t.localName) ? t.localName : '*') + ':nth-child(' + i + ')');
    }
    return null;
  }
  // the pieces of the item named k: the outermost elements with that name
  function keyed(k) {
    var all = [].filter.call(D.querySelectorAll('[' + KEY + ']'), function (e) { return e.getAttribute(KEY) === k; });
    return all.filter(function (e) { return !all.some(function (o) { return o !== e && o.contains(e); }); });
  }
  // the elements a thread is on (m: k, at, a, q), and ok: they are what it was
  // written on. Its item if the page has it; else the element its way leads to,
  // if that shows the same words; else the element with the ordinal: the
  // script drew something else there this time (or has not yet).
  function find(m) {
    var ks = m.k ? keyed(m.k) : [];
    if (ks.length) return { els: ks, ok: true };
    var t = only(m.at), x = null;
    if (!t) return null;
    if (!m.a && !m.k) return { els: [t], ok: true };
    if (m.a) try { x = t.querySelector(':scope > ' + m.a); } catch (e) { }
    return x && same(words(x), m.q) ? { els: [x], ok: true } : { els: [t], ok: false };
  }
  // the server keeps 300 characters of the words, and an ellipsis
  function same(w, q) {
    q = String(q || '');
    return q.slice(-1) === '…' ? w.indexOf(q.slice(0, -1)) === 0 : w === q;
  }
  // like a browser's inspector: the element under the pointer (hov), or the
  // one up steps around it (the arrow keys). Over an item it starts there.
  var hov = null, up = 0, taken = null; // taken: what was picked last
  function under(e) {
    var t = e.target;
    if (!t || t.nodeType !== 1 || layer && layer.contains(t)) return null;
    var b = t.closest('live-text > .lt'); // live text (flow.js): its box; its words have comments of their own
    return b ? b.parentElement : t;
  }
  function cur() {
    for (var t = hov, i = 0; t && i < up && t.parentElement; i++) t = t.parentElement;
    return t && t.isConnected && anchor(t) ? t : null;
  }
  // what picking t takes: the item it names, all its pieces, or t alone
  function unit(t) {
    var k = t.getAttribute(KEY);
    return k ? { els: keyed(k), k: k, label: k } : { els: [t], k: '', label: name(t) };
  }
  // the box around the shown ones of els
  function around(els) {
    var r = null;
    els.forEach(function (e) {
      var b = e.getBoundingClientRect();
      if (!(b.width || b.height) || e.checkVisibility && !e.checkVisibility({ opacityProperty: true, visibilityProperty: true })) return;
      r = r ? { left: Math.min(r.left, b.left), top: Math.min(r.top, b.top), right: Math.max(r.right, b.right), bottom: Math.max(r.bottom, b.bottom) } : { left: b.left, top: b.top, right: b.right, bottom: b.bottom };
    });
    if (r) { r.width = r.right - r.left; r.height = r.bottom - r.top; }
    return r;
  }
  // as an inspector names it: tag#id or tag.class
  function name(t) {
    var cls = (t.getAttribute('class') || '').trim().split(/\s+/)[0]; // svg's className is no string
    return t.localName + (t.id ? '#' + t.id : cls ? '.' + cls : '');
  }
  function place(el, r) { el.style.left = r.left + 'px'; el.style.top = r.top + 'px'; el.style.width = r.width + 'px'; el.style.height = r.height + 'px'; }
  function show() {
    var t = picking && cur(), u = t && unit(t), r = u && around(u.els);
    if (!r) { if (box) box.style.display = 'none'; return; }
    ensure();
    place(box, r);
    box.style.display = 'block';
    box.firstChild.textContent = u.label;
    box.firstChild.style.bottom = r.top < 22 ? 'auto' : '100%'; box.firstChild.style.top = r.top < 22 ? '100%' : 'auto';
  }
  function hover(e) {
    var t = picking && under(e);
    if (!t) return;
    if (t !== hov) over(t);
    show();
  }
  function over(t) {
    hov = t; up = 0;
    for (var k = t && t.closest('[' + KEY + ']'), x = t; k && x !== k; x = x.parentElement) up++;
  }
  // the element around the one outlined, or back toward the one under the pointer
  function climb(d) {
    if (d > 0 ? cur() && cur().parentElement : up > 0) { up += d; show(); }
  }
  function text(t) {
    var s = typeof t.innerText === 'string' ? t.innerText : '';
    if (!s) { // svg: its texts, apart
      for (var w = D.createTreeWalker(t, 4), x = [], n; (n = w.nextNode()) && x.length < 200;) x.push(n.data);
      s = x.join(' ');
    }
    return s.replace(/\s+/g, ' ').trim();
  }
  function words(t) {
    var s = text(t) || t.getAttribute('aria-label') || t.getAttribute('alt') || t.getAttribute('title') || '<' + name(t) + '>';
    return s.slice(0, 1000);
  }
  var cursor = null; // the page's own cursor on <html>, while picking sets its own
  function stop(on) {
    if (on && !picking) { cursor = D.documentElement.style.cursor; D.documentElement.style.cursor = 'crosshair'; }
    else if (!on && picking) D.documentElement.style.cursor = cursor || '';
    picking = on; hov = null; up = 0;
    if (box) box.style.display = 'none';
  }
  // first in line: this runs before the page's scripts, so while picking the page never sees the click
  ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click', 'dblclick', 'contextmenu'].forEach(function (k) {
    W.addEventListener(k, function (e) {
      if (!picking) return;
      e.preventDefault(); e.stopImmediatePropagation();
      if (k !== 'click') return;
      var t = under(e);
      if (t !== hov) over(t); // a tap: no pointer went over it first
      t = cur();
      if (!t) return;
      var p = anchor(t), u = unit(t);
      stop(false); taken = u.els[0];
      send({ t: 'picked', v: V, at: p.at, a: p.a, k: u.k, quote: u.k ? u.els.map(text).filter(Boolean).join(' ').slice(0, 1000) || u.k : words(t) });
    }, true);
  });
  // a tap: the page doesn't see it either, and the page still scrolls
  ['touchstart', 'touchend'].forEach(function (k) {
    W.addEventListener(k, function (e) { if (picking) e.stopImmediatePropagation(); }, { capture: true, passive: true });
  });
  W.addEventListener('pointermove', hover, true);
  W.addEventListener('keydown', function (e) {
    if (!picking) return;
    if (e.key === 'Escape') { e.preventDefault(); e.stopImmediatePropagation(); stop(false); send({ t: 'cancel' }); }
    else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') { e.preventDefault(); e.stopImmediatePropagation(); climb(e.key === 'ArrowUp' ? 1 : -1); }
  }, true);

  // the marks: a box on each element with threads, and a badge to open them.
  // Made when the threads change, and only moved after: a badge made again
  // under a press would lose its click, and the page's observers would see it all.
  var shown = []; // {m, box}
  function build() {
    var old = shown;
    shown = []; // before ensure() runs below: it brings shown's boxes along
    old.forEach(function (x) { x.box.remove(); });
    shown = marks.map(function (m) {
      var b = mk('vitrine-mark', 'display:none;border:2px ' + (m.on ? 'solid #e8a400' : 'dashed rgba(232,164,0,.8)') + ';background:' + (m.on ? 'rgba(255,196,0,.12)' : 'transparent') + ';border-radius:3px;');
      var n = mk('vitrine-badge', 'position:absolute;right:-10px;top:-10px;min-width:20px;height:20px;border-radius:10px;background:#e8a400;color:#000;font:600 12px/20px system-ui,sans-serif;text-align:center;padding:0 5px;cursor:pointer;pointer-events:auto;box-shadow:0 1px 3px rgba(0,0,0,.3);');
      n.textContent = String(m.n || ''); // the threads' numbers, as on their cards
      n.title = 'Open the comment';
      n.addEventListener('click', function (e) { e.stopPropagation(); send({ t: 'open', id: String(m.id) }); });
      b.appendChild(n);
      if (marks.length) { ensure(); layer.appendChild(b); }
      return { m: m, box: b };
    });
    paint();
  }
  // ponytail: an element clipped by a scrolled box of the page still has its mark, outside the box
  var moved = '';
  function paint() {
    if (shown.length) ensure();
    var mv = [];
    shown.forEach(function (x) {
      // not on an element hidden in place (a deck's other slides): its badge would take the clicks there
      var f = find(x.m), r = f && around(f.els);
      if (r) place(x.box, r);
      if (x.box.style.display !== (r ? 'block' : 'none')) x.box.style.display = r ? 'block' : 'none';
      if (f && !f.ok) mv = mv.concat(x.m.ids || []);
    });
    // the viewer says which threads may have moved, once the page's scripts have drawn
    var k = JSON.stringify(mv);
    if (k !== moved && D.readyState === 'complete') { moved = k; send({ t: 'moved', ids: mv }); }
  }
  function repaint() { if (!tick) tick = requestAnimationFrame(function () { tick = 0; paint(); }); }
  W.addEventListener('scroll', repaint, true);
  W.addEventListener('resize', repaint);
  setInterval(function () { if (shown.length) repaint(); }, 700); // the page's scripts move things too

  W.addEventListener('message', function (e) {
    var m = e.data;
    if (e.source !== P || !m || m.__vitrine_pick !== 1) return;
    if (m.t === 'pick') stop(!!m.on);
    else if (m.t === 'climb') climb(m.d > 0 ? 1 : -1);
    else if (m.t === 'marks' && Array.isArray(m.marks)) { marks = m.marks; build(); }
    else if (m.t === 'reveal') {
      var f = find(m), t = f && f.els[0];
      if (t) t.scrollIntoView({ block: m.near ? 'nearest' : 'center', behavior: 'smooth' });
    }
  });
  // where the threads are, for those drawn beside them (place.js): fn(id, top), '' for the one being written
  (W.__vitrine_where = W.__vitrine_where || []).push(function (fn) {
    if (taken && taken.isConnected) fn('', taken.getBoundingClientRect().top);
    marks.forEach(function (m) {
      var f = find(m), r = f && around(f.els);
      if (r) (m.ids || []).forEach(function (id) { fn(id, r.top); });
    });
  });
  // n: elements with ordinals (none: the server gave the page none)
  function ready() { send({ t: 'ready', v: V, n: D.querySelectorAll('[' + AT + ']').length }); }
  if (D.readyState === 'loading') D.addEventListener('DOMContentLoaded', ready);
  else ready();
})();
