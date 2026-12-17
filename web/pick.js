/* vitrine comments on a page's elements, the frame's part: picking an element
   to comment on, like a browser's element inspector, and marking the elements
   that have threads. The viewer (web/static/shell.js) holds the threads and
   draws them in its panel; this only says which element, by the ordinal the
   server gave each one in the page's source (data-vitrine-at, htmlanchor.go).
   The page's own scripts run here too and can post the same messages: the
   viewer takes them as hints, and the person still writes the comment there. */
(function () {
  'use strict';
  var W = window, P = W.parent, D = document;
  if (!P || P === W) return;
  // the version this page is (/c/<id>/<n>), read before the page's scripts run: the viewer
  // takes ordinals only from the page it asked for, not the one still there while it loads
  var V = +location.pathname.split('/')[3] || 0;
  var AT = 'data-vitrine-at', layer = null, box = null, picking = false, marks = [], tick = 0;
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
  // the element under the pointer that the source has, or the nearest one around it
  function target(e) {
    var t = e.target;
    if (!t || t.nodeType !== 1 || (layer && layer.contains(t))) return null;
    for (t = t.closest('[' + AT + ']'); t && only(t.getAttribute(AT)) !== t; t = t.parentElement && t.parentElement.closest('[' + AT + ']'));
    return t;
  }
  function place(el, r) { el.style.left = r.left + 'px'; el.style.top = r.top + 'px'; el.style.width = r.width + 'px'; el.style.height = r.height + 'px'; }
  function hover(e) {
    var t = picking && target(e);
    if (!t) return;
    ensure();
    var r = t.getBoundingClientRect(), cls = typeof t.className === 'string' && t.className.trim().split(/\s+/)[0];
    place(box, r);
    box.style.display = 'block';
    box.firstChild.textContent = t.tagName.toLowerCase() + (t.id ? '#' + t.id : cls ? '.' + cls : '');
    box.firstChild.style.bottom = r.top < 22 ? 'auto' : '100%'; box.firstChild.style.top = r.top < 22 ? '100%' : 'auto';
  }
  function words(t) {
    var s = (t.innerText || t.textContent || '').replace(/\s+/g, ' ').trim();
    if (!s) s = t.getAttribute('aria-label') || t.getAttribute('alt') || t.getAttribute('title') || '<' + t.tagName.toLowerCase() + '>';
    return s.slice(0, 1000);
  }
  var cursor = null; // the page's own cursor on <html>, while picking sets its own
  function stop(on) {
    if (on && !picking) { cursor = D.documentElement.style.cursor; D.documentElement.style.cursor = 'crosshair'; }
    else if (!on && picking) D.documentElement.style.cursor = cursor || '';
    picking = on;
    if (box) box.style.display = 'none';
  }
  // first in line: this runs before the page's scripts, so while picking the page never sees the click
  ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click', 'dblclick', 'contextmenu'].forEach(function (k) {
    W.addEventListener(k, function (e) {
      if (!picking) return;
      e.preventDefault(); e.stopImmediatePropagation();
      if (k !== 'click') return;
      var t = target(e);
      if (!t) return;
      stop(false);
      send({ t: 'picked', v: V, at: +t.getAttribute(AT), quote: words(t) });
    }, true);
  });
  // a tap: the page doesn't see it either, and the page still scrolls
  ['touchstart', 'touchend'].forEach(function (k) {
    W.addEventListener(k, function (e) { if (picking) e.stopImmediatePropagation(); }, { capture: true, passive: true });
  });
  W.addEventListener('pointermove', hover, true);
  W.addEventListener('keydown', function (e) {
    if (picking && e.key === 'Escape') { e.preventDefault(); e.stopImmediatePropagation(); stop(false); send({ t: 'cancel' }); }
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
      n.textContent = String(m.n || 1);
      n.title = 'Open the comment';
      n.addEventListener('click', function (e) { e.stopPropagation(); send({ t: 'open', id: String(m.id) }); });
      b.appendChild(n);
      if (marks.length) { ensure(); layer.appendChild(b); }
      return { m: m, box: b };
    });
    paint();
  }
  // ponytail: an element clipped by a scrolled box of the page still has its mark, outside the box
  function paint() {
    if (shown.length) ensure();
    shown.forEach(function (x) {
      // not on an element hidden in place (a deck's other slides): its badge would take the clicks there
      var t = only(x.m.at), r = t && t.getBoundingClientRect();
      var on = !!(r && (r.width || r.height)) && (!t.checkVisibility || t.checkVisibility({ opacityProperty: true, visibilityProperty: true }));
      if (on) place(x.box, r);
      if (x.box.style.display !== (on ? 'block' : 'none')) x.box.style.display = on ? 'block' : 'none';
    });
  }
  function repaint() { if (!tick) tick = requestAnimationFrame(function () { tick = 0; paint(); }); }
  W.addEventListener('scroll', repaint, true);
  W.addEventListener('resize', repaint);
  setInterval(function () { if (shown.length) repaint(); }, 700); // the page's scripts move things too

  W.addEventListener('message', function (e) {
    var m = e.data;
    if (e.source !== P || !m || m.__vitrine_pick !== 1) return;
    if (m.t === 'pick') stop(!!m.on);
    else if (m.t === 'marks' && Array.isArray(m.marks)) { marks = m.marks; build(); }
    else if (m.t === 'reveal') {
      var t = only(m.at);
      if (t) t.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  });
  // n: elements with ordinals (none: the server gave the page none)
  function ready() { send({ t: 'ready', v: V, n: D.querySelectorAll('[' + AT + ']').length }); }
  if (D.readyState === 'loading') D.addEventListener('DOMContentLoaded', ready);
  else ready();
})();
