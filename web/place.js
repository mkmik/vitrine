/* vitrine's comments where the page wants them, the frame's part
   (docs/src/internals/placed-comments.md). <live-comments></live-comments>
   in a page is an empty place: this says where it is, how much room it has
   and how it is styled, and the viewer (web/static/shell.js) draws the
   threads over it, in its own page. So the words of a comment never come in
   here, where the page's scripts run, and a comment is still written where
   they can't reach. All that is sent from here is a hint: the page could
   post it too.

   The other way, the viewer says how many threads there are, whether one is
   open, and how high they are. They go on the element as data-count and
   data-active, for the page's CSS, and into a spacer in it that holds the
   room for them. */
(function () {
  'use strict';
  var W = window, P = W.parent, D = document;
  if (!P || P === W) return;
  var V = +(new URLSearchParams(location.search).get('v') || location.pathname.split('/')[3]) || 0; // (as in pick.js)
  var els = D.getElementsByTagName('live-comments');
  var S = { seq: 0, count: 0, active: false, h: 0 }, space = null, said = '', until = 0, raf = 0;
  var MIN_W = 180, MIN_H = 60;
  var css = D.createElement('style');
  css.textContent = '@layer live-comments { live-comments { display: block; } }' +
    // nothing to show: no empty box, whatever the page's rules say
    'live-comments:not([data-count], [data-active]) { display: none !important; }' +
    'live-comments { overflow: clip !important; }' +
    // the spacer also turns the page's --comment-… into plain values to read
    'live-comments > vitrine-space { all: initial !important; display: block !important; visibility: hidden !important; box-sizing: border-box !important; flex: none !important;' +
    ' width: 300px !important; min-width: 100% !important; max-width: 100% !important; height: var(--vitrine-space) !important;' +
    ' background-color: var(--comment-background, transparent) !important; color: var(--comment-color, transparent) !important;' +
    ' border: 0 solid var(--comment-border, transparent) !important; outline-color: var(--comment-accent, transparent) !important;' +
    ' border-radius: var(--comment-radius, 10px) !important; column-gap: var(--comment-gap, 10px) !important; }';
  (D.head || D.documentElement).appendChild(css);
  function send(m) { m.__vitrine_pick = 1; m.v = V; try { P.postMessage(m, '*'); } catch (e) { } }
  function sect(a, b) { return { l: Math.max(a.l, b.l), t: Math.max(a.t, b.t), r: Math.min(a.r, b.r), b: Math.min(a.b, b.b) }; }
  function px(s) { return parseFloat(s) || 0; }
  function solid(c) { var m = /^rgba?\(.*?([\d.]+)\)$/.exec(c); return c !== 'transparent' && !(m && c.indexOf('rgba') === 0 && +m[1] < .5) && !/\/ 0?\.[0-4]\d*\)$|\/ 0\)$/.test(c); }
  // the first colour behind e
  function behind(e) {
    for (; e; e = e.parentElement) { var c = getComputedStyle(e).backgroundColor; if (solid(c)) return c; }
    return 'rgb(255, 255, 255)';
  }
  // the element that hides the place at x, y: something of the page drawn over
  // it (a dialog, a bar that stays at the top), not one that is only in the way
  function cover(host, x, y) {
    var e = D.elementFromPoint(x, y);
    for (; e && !e.contains(host) && !host.contains(e); e = e.parentElement) {
      if (/^vitrine-/.test(e.localName)) return null;
      var cs = getComputedStyle(e);
      if (solid(cs.backgroundColor) || cs.backgroundImage !== 'none' || e.localName === 'img' || e.localName === 'canvas') return e;
    }
    return null;
  }
  // where host's comments go: r, all their room, and c, the part of it in sight
  function measure(host) {
    if (host.checkVisibility && !host.checkVisibility({ visibilityProperty: true })) return null;
    if (!space) space = D.createElement('vitrine-space');
    if (space.parentNode !== host) host.appendChild(space);
    var h = (S.h || MIN_H) + 'px';
    if (space.style.getPropertyValue('--vitrine-space') !== h) space.style.setProperty('--vitrine-space', h);
    var cs = getComputedStyle(host), b = host.getBoundingClientRect(), s = space.getBoundingClientRect();
    var bottom = b.bottom - px(cs.borderBottomWidth) - px(cs.paddingBottom), lim = s.bottom > bottom + 1;
    if (s.width < MIN_W || bottom - s.top < Math.min(MIN_H, s.height)) return null; // no room to read in
    var c = sect({ l: s.left, t: s.top, r: s.right, b: bottom }, { l: 0, t: 0, r: innerWidth, b: innerHeight });
    for (var e = host, fixed = cs.position === 'fixed'; !fixed && (e = e.parentElement) && e !== D.body && e !== D.documentElement;) {
      var x = getComputedStyle(e);
      if (x.overflowX !== 'visible' || x.overflowY !== 'visible') { var q = e.getBoundingClientRect(); c = sect(c, { l: q.left, t: q.top, r: q.right, b: q.bottom }); }
      fixed = x.position === 'fixed';
    }
    for (var i = 0, o; i < 3 && c.b - c.t > 2 && c.r - c.l > 2; i++) {
      var mid = (c.l + c.r) / 2;
      if (o = cover(host, mid, c.t + 1)) c.t = Math.max(c.t + 1, o.getBoundingClientRect().bottom);
      else if (o = cover(host, mid, c.b - 1)) c.b = Math.min(c.b - 1, o.getBoundingClientRect().top);
      else break;
    }
    if (c.b - c.t > 2 && cover(host, (c.l + c.r) / 2, (c.t + c.b) / 2)) c.b = c.t;
    return { el: host, x: s.left, y: s.top, w: s.width, h: bottom - s.top, lim: lim, c: [c.l, c.t, Math.max(0, c.r - c.l), Math.max(0, c.b - c.t)] };
  }
  var styleAt = 0, style = null, styleOf = null, topsAt = 0, tops = null;
  function look(host) {
    var cs = getComputedStyle(host), x = getComputedStyle(space);
    return { page: behind(host), color: cs.color, font: cs.fontFamily.slice(0, 300), size: px(cs.fontSize), bg: x.backgroundColor, fg: x.color, line: x.borderTopColor,
      accent: x.outlineColor, radius: px(x.borderTopLeftRadius), gap: px(x.columnGap) };
  }
  // how far down the place each thread's words or element are, by its id ('': the one being written)
  function places(y) {
    var o = {};
    (W.__vitrine_where || []).forEach(function (fn) { fn(function (id, top) { o[id] = Math.round(top - y); }); });
    return o;
  }
  function tick() {
    raf = 0;
    var now = performance.now(), p = null, i;
    for (i = 0; i < els.length; i++) {
      var on = [S.count ? String(S.count) : null, S.active ? '' : null];
      ['data-count', 'data-active'].forEach(function (k, j) {
        if (els[i].getAttribute(k) !== on[j]) { if (on[j] === null) els[i].removeAttribute(k); else els[i].setAttribute(k, on[j]); }
      });
    }
    if (S.count || S.active) for (i = 0; i < els.length && !p; i++) p = measure(els[i]);
    var m = { t: 'place', seq: S.seq, has: els.length > 0, box: null };
    if (p) {
      var host = p.el, r = function (n) { return Math.round(n * 2) / 2; };
      if (styleOf !== host || now - styleAt > 400) { style = look(host); styleOf = host; styleAt = now; }
      m.layout = host.getAttribute('layout') || ''; m.box = [r(p.x), r(p.y), r(p.w), r(p.h)]; m.clip = p.c.map(r); m.lim = p.lim; m.style = style;
      if (m.layout === 'margin') {
        if (!tops || now - topsAt > 250) { tops = places(p.y); topsAt = now; }
        m.tops = tops;
      }
    }
    var k = JSON.stringify(m);
    if (k !== said) { said = k; until = now + 500; send(m); }
    if (now < until) soon();
  }
  function soon() { if (!raf) raf = requestAnimationFrame(tick); }
  // it follows every frame for a moment after anything that may move it, and looks now and then
  function kick() { if (els.length || said) { until = performance.now() + 500; soon(); } }
  ['scroll', 'resize', 'transitionrun', 'animationstart', 'click', 'input', 'load'].forEach(function (t) { W.addEventListener(t, kick, true); });
  setInterval(function () { if (els.length || said) soon(); }, 400);

  // a click beside the comments closes the open one (the viewer leaves one that is being written)
  W.addEventListener('click', function (e) { if (S.active && e.isTrusted) send({ t: 'away' }); });
  // the wheel over a comment that has nothing to scroll: the page's turn
  function scroll(dx, dy) {
    for (var e = space && space.parentNode; e && e !== D.body && e !== D.documentElement; e = e.parentElement) {
      var cs = getComputedStyle(e);
      if (/auto|scroll/.test(cs.overflowY) && dy && (dy < 0 ? e.scrollTop > 0 : e.scrollTop + e.clientHeight < e.scrollHeight - 1)) { e.scrollBy({ left: dx, top: dy, behavior: 'instant' }); return; }
      if (cs.position === 'fixed') return;
    }
    W.scrollBy({ left: dx, top: dy, behavior: 'instant' });
  }
  W.addEventListener('message', function (e) {
    var m = e.data;
    if (e.source !== P || !m || m.__vitrine_pick !== 1) return;
    if (m.t === 'scroll') return scroll(+m.dx || 0, +m.dy || 0);
    if (m.t === 'marks') topsAt = 0;
    if (m.t !== 'place') return;
    S = { seq: m.seq, count: m.count | 0, active: !!m.active, h: +m.h || 0 };
    topsAt = 0; kick();
  });
  if (D.readyState === 'loading') D.addEventListener('DOMContentLoaded', kick); else kick();
})();
