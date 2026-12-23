/* vitrine live documents: the editor, inside the sandboxed frame.

   The document is the server's sequence of items (web/live_model.js). This
   page keeps two copies of it: conf, as the server last confirmed it (rev),
   and local = conf plus this browser's operations the server has not
   confirmed yet (pending). ProseMirror shows local. A local edit becomes
   operations by comparing the editor's new content with local's items;
   operations from the server go on conf, and local is rebuilt on top.

   The frame has no network and no storage of its own: everything goes
   through the shell (shell.js), over postMessage, as __vitrine_l messages. */
(function () {
  'use strict';
  var PM = window.PM, LM = window.LiveModel;
  var docEl = document.getElementById('doc'), bar = document.getElementById('lbar');

  // ---------------- schema: one node per block, lists flat ----------------
  function listAttrs(extra) {
    var a = { list: { default: null }, depth: { default: 0 }, checked: { default: false } };
    for (var k in extra || {}) a[k] = extra[k];
    return a;
  }
  function listDOM(node, base) {
    var a = base || {};
    if (node.attrs.list) {
      a['class'] = 'li li-' + node.attrs.list + (node.attrs.list === 'check' && node.attrs.checked ? ' done' : '');
      a['data-depth'] = String(node.attrs.depth);
    }
    return a;
  }
  var okHref = LM.okHref;
  // ownAttrs reads back what listDOM wrote: the editor's own copy and paste
  function ownAttrs(d, extra) {
    var a = {}, c = d.classList;
    ['bullet', 'ordered', 'check'].forEach(function (k) { if (c.contains('li-' + k)) a.list = k; });
    if (a.list) { a.depth = Math.max(0, Math.min(LM.MAX_DEPTH, parseInt(d.getAttribute('data-depth'), 10) || 0)); a.checked = a.list === 'check' && c.contains('done'); }
    for (var k in extra || {}) a[k] = extra[k];
    return a;
  }
  var NO_INTENT = 'Something is being written here';
  function intentOf(d) { // as the server takes one (checkAttr)
    var s = (d.getAttribute('data-intent') || '').replace(/[\u0000-\u001f\u007f]/g, ' ').replace(/\?>/g, '? >').trim();
    return s === NO_INTENT ? '' : Array.from(s).slice(0, 500).join('').trim();
  }
  function liAttrs(dom) {
    var depth = -1;
    for (var p = dom.parentElement; p; p = p.parentElement) if (p.tagName === 'UL' || p.tagName === 'OL') depth++;
    var box = null; // its own, not a nested item's
    [].forEach.call(dom.querySelectorAll('input[type=checkbox]'), function (b) { if (!box && b.closest('li') === dom) box = b; });
    return { list: box ? 'check' : dom.parentElement && dom.parentElement.tagName === 'OL' ? 'ordered' : 'bullet',
      depth: Math.max(0, Math.min(LM.MAX_DEPTH, depth)), checked: !!(box && box.checked) };
  }
  var schema = new PM.Schema({
    nodes: {
      doc: { content: 'block+' },
      paragraph: { group: 'block', content: 'inline*', attrs: listAttrs(), parseDOM: [{ tag: 'p', getAttrs: function (d) { return ownAttrs(d); } }, { tag: 'li', getAttrs: liAttrs }],
        toDOM: function (n) { return ['p', listDOM(n), 0]; } },
      heading: { group: 'block', content: 'inline*', defining: true, attrs: listAttrs({ level: { default: 1 } }),
        parseDOM: [1, 2, 3, 4, 5, 6].map(function (l) { return { tag: 'h' + l, getAttrs: function (d) { return ownAttrs(d, { level: l }); } }; }),
        toDOM: function (n) { return ['h' + n.attrs.level, listDOM(n), 0]; } },
      code_block: { group: 'block', content: 'text*', marks: '', code: true, defining: true, attrs: listAttrs({ lang: { default: '' } }),
        parseDOM: [{ tag: 'pre', preserveWhitespace: 'full', getAttrs: function (d) { var l = d.getAttribute('data-lang') || ''; return ownAttrs(d, { lang: /^[A-Za-z0-9+#._-]{0,32}$/.test(l) ? l : '' }); } }],
        toDOM: function (n) { return ['pre', listDOM(n, n.attrs.lang ? { 'data-lang': n.attrs.lang } : {}), ['code', 0]]; } },
      quote: { group: 'block', content: 'inline*', defining: true, parseDOM: [{ tag: 'blockquote' }], toDOM: function () { return ['blockquote', 0]; } },
      hr: { group: 'block', parseDOM: [{ tag: 'hr' }], toDOM: function () { return ['div', { 'class': 'hr' }, ['hr']]; } },
      pending: { group: 'block', atom: true, attrs: { intent: { default: '' } },
        parseDOM: [{ tag: 'div.pending', getAttrs: function (d) { return { intent: intentOf(d) }; } }],
        toDOM: function (n) { return ['div', { 'class': 'pending', 'data-intent': n.attrs.intent || NO_INTENT }]; } },
      text: { group: 'inline' },
      hard_break: { inline: true, group: 'inline', selectable: false, parseDOM: [{ tag: 'br' }], toDOM: function () { return ['br']; } }
    },
    marks: {
      link: { attrs: { href: {} }, inclusive: false,
        parseDOM: [{ tag: 'a[href]', getAttrs: function (d) { var h = d.getAttribute('href').trim(); return okHref(h) ? { href: h } : false; } }], // as a browser follows it
        toDOM: function (m) { return ['a', { href: m.attrs.href, title: m.attrs.href }, 0]; } },
      strong: { parseDOM: [{ tag: 'strong' }, { tag: 'b' }], toDOM: function () { return ['strong', 0]; } },
      em: { parseDOM: [{ tag: 'em' }, { tag: 'i' }], toDOM: function () { return ['em', 0]; } },
      strike: { parseDOM: [{ tag: 's' }, { tag: 'del' }, { tag: 'strike' }], toDOM: function () { return ['s', 0]; } },
      code: { parseDOM: [{ tag: 'code' }], toDOM: function () { return ['code', 0]; } }
    }
  });
  var N = schema.nodes, MARKS = ['link', 'strong', 'em', 'strike', 'code'];

  // ---------------- the model's blocks as editor content ----------------
  function markSet(m) {
    if (!m) return PM.Mark.none;
    var out = [];
    MARKS.forEach(function (k) { if (k in m) out.push(k === 'link' ? schema.marks.link.create({ href: m.link }) : schema.marks[k].create()); });
    return PM.Mark.setFrom(out);
  }
  function inline(chars, code) {
    var out = [], buf = '', bm = null;
    function flush() { if (buf) out.push(schema.text(buf, markSet(bm))); buf = ''; }
    chars.forEach(function (c) {
      if (c.ch === '\n' && !code) { flush(); out.push(N.hard_break.create()); return; }
      if (buf && !LM.sameMarks(c.m, bm)) flush();
      bm = c.m; buf += c.ch;
    });
    flush();
    return out;
  }
  function blockNode(b) {
    var at = b.at, l = at.list ? { list: at.list, depth: at.depth, checked: !!at.checked } : {};
    switch (at.type) {
      case 'h': return N.heading.create(Object.assign({ level: at.level }, l), inline(b.chars));
      case 'code': return N.code_block.create(Object.assign({ lang: at.lang || '' }, l), inline(b.chars, true));
      case 'quote': return N.quote.create(null, inline(b.chars));
      case 'hr': return N.hr.create();
      case 'pending': return N.pending.create({ intent: at.intent || '' });
    }
    return N.paragraph.create(l, inline(b.chars));
  }
  function build(bs) { return N.doc.create(null, bs.map(blockNode)); }

  // ---------------- tokens: one per block marker or character ----------------
  // A token is {k: 'b' | 'c', key, pos, end} (+ id for the model's, at/ch/m).
  // key compares what readers see: a block's attributes, a character and its marks.
  function bkey(at) { return 'b' + LM.canon(at); }
  function ckey(ch, m) { return 'c' + ch + LM.canon(m); }
  function modelTokens(bs) {
    var toks = [], pos = 0;
    bs.forEach(function (b) {
      toks.push({ k: 'b', id: b.id, raw: b.raw, at: b.at, key: bkey(b.at), pos: pos, end: pos + 1 });
      if (b.at.type === 'hr' || b.at.type === 'pending') { pos += 1; return; }
      var p = pos + 1;
      b.chars.forEach(function (c) {
        toks.push({ k: 'c', id: c.id, ch: c.ch, m: c.m, key: ckey(c.ch, c.m), pos: p, end: p + c.ch.length });
        p += c.ch.length;
      });
      pos = p + 1;
    });
    return toks;
  }
  var LANG_RE = /^[A-Za-z0-9+#._-]{1,32}$/;
  function attrsOf(node) {
    var a = node.attrs, at;
    switch (node.type.name) {
      case 'heading': at = { type: 'h', level: a.level }; break;
      case 'code_block': at = { type: 'code' }; if (a.lang && LANG_RE.test(a.lang)) at.lang = a.lang; break;
      case 'quote': return { type: 'quote' };
      case 'hr': return { type: 'hr' };
      case 'pending': return a.intent ? { type: 'pending', intent: a.intent } : { type: 'pending' };
      default: at = { type: 'p' };
    }
    if (a.list) { at.list = a.list; at.depth = a.depth; if (a.list === 'check' && a.checked) at.checked = true; }
    return at;
  }
  function marksOf(marks) {
    if (!marks.length) return null;
    var m = {};
    marks.forEach(function (mk) { m[mk.type.name] = mk.type.name === 'link' ? mk.attrs.href : true; });
    return m;
  }
  function docTokens(doc) {
    var toks = [];
    doc.forEach(function (node, off) {
      var at = attrsOf(node);
      toks.push({ k: 'b', at: at, key: bkey(at), pos: off, end: off + 1 });
      if (node.isLeaf) return;
      var code = !!node.type.spec.code;
      node.forEach(function (ch, coff) {
        var p = off + 1 + coff;
        if (!ch.isText) { toks.push({ k: 'c', ch: '\n', m: null, key: ckey('\n', null), pos: p, end: p + 1 }); return; }
        var m = code ? null : marksOf(ch.marks);
        LM.chars(ch.text).forEach(function (c) {
          var mm = c === '\n' ? null : m;
          toks.push({ k: 'c', ch: c, m: mm, key: ckey(c, mm), pos: p, end: p + c.length });
          p += c.length;
        });
      });
    });
    return toks;
  }
  function sameTokens(a, b) {
    if (a.length !== b.length) return false;
    for (var i = 0; i < a.length; i++) if (a[i].key !== b[i].key) return false;
    return true;
  }

  // ---------------- a local edit as operations ----------------
  // changedRange is where a transaction changed the document, in the new
  // document's positions: unchanged tokens outside it pair up by position,
  // which keeps ids where they belong when the same text repeats.
  function changedRange(tr) {
    var from = Infinity, to = -Infinity, open = false;
    tr.steps.forEach(function (step, i) {
      var map = tr.mapping.maps[i], any = false;
      if (from <= to) { from = map.map(from, -1); to = map.map(to, 1); }
      map.forEach(function (os, oe, ns, ne) { from = Math.min(from, ns); to = Math.max(to, ne); any = true; });
      if (!any) {
        var f = step.pos != null ? step.pos : step.from, t = step.pos != null ? step.pos + 1 : step.to;
        if (f == null) open = true;
        else { from = Math.min(from, f); to = Math.max(to, t); }
      }
    });
    return open ? { from: Infinity, to: -Infinity } : { from: from, to: to };
  }
  var BAD_CHAR = /[\u0000-\u0008\u000b-\u001f\u007f﷐-﷯￾￿]/;
  function attrPatch(a, b) {
    var p = {}, n = 0;
    for (var k in b) if (!a || a[k] !== b[k]) { p[k] = b[k]; n++; }
    for (var k2 in a || {}) if (!(k2 in b)) { p[k2] = null; n++; }
    return n ? p : null;
  }
  // diffOps turns the editor's new tokens (t1) into operations on the
  // model's (t0): an unchanged start and end, pairs that only changed
  // attributes or marks, and the rest deleted and inserted.
  function diffOps(t0, t1, range) {
    var ops = [], fmts = {};
    function pair(a, b) {
      if (a.key === b.key) return;
      if (a.k === 'b') {
        var p = attrPatch(a.raw, b.at);
        if (p) ops.push({ op: 'set', id: a.id, attrs: p });
        return;
      }
      var names = {};
      for (var k in a.m || {}) names[k] = 1;
      for (var k2 in b.m || {}) names[k2] = 1;
      for (var name in names) {
        var was = a.m && name in a.m ? a.m[name] : null, now = b.m && name in b.m ? b.m[name] : null;
        if (was === now) continue;
        var g = name + '\u0000' + (now === null ? '' : now);
        (fmts[g] = fmts[g] || { mark: name, val: now, ids: [] }).ids.push(a.id);
      }
    }
    function loose(a, b) { return a.k === b.k && (a.k === 'b' || a.ch === b.ch); }
    pair(t0[0], t1[0]); // the first block's marker stays first
    var n0 = t0.length, n1 = t1.length, p = 1, s = 0;
    while (p < n0 && p < n1 && t0[p].key === t1[p].key && t1[p].end <= range.from) p++;
    while (s < n0 - p && s < n1 - p && t0[n0 - 1 - s].key === t1[n1 - 1 - s].key && t1[n1 - 1 - s].pos >= range.to) s++;
    // what stays in between: kept, so an edit in two places (a heading's
    // line breaks) leaves someone else's change to the text between alone
    var o = t0.slice(p, n0 - s), nw = t1.slice(p, n1 - s), dead = [], i = 0, j = 0, after = t0[p - 1].id;
    var work = 4e6, ps = anchored(o, nw, p, p); // work: the threads' searches, about their text in all (live_diff.go's diffWork)
    // a thread's words that the new text holds once, as they are: kept there,
    // and what is on either side of them compared on its own, as the server does;
    // one that goes on past either end keeps its words here if the new text has them at that end
    function anchored(o, nw, po, pn) {
      var at = {}, best = null, ns = null, os = null;
      o.forEach(function (t, k) { at[t.id] = k; });
      noteThreads.forEach(function (x) {
        var a = at[x.a], b = at[x.b], pre = a === undefined, post = b === undefined;
        if (pre && post) return;
        if (pre) a = 0;
        if (post) b = o.length - 1;
        var l = b - a + 1;
        if (l < 1 || best && l <= best.l) return;
        if (ns === null) { ns = itemStr(nw); os = itemStr(o); }
        if ((work -= ns.length + os.length + l) < 0) return;
        // words the old text has twice may be either one the new text has (live_diff.go's onceBoth)
        // whole words as they are in the document: the selection may begin inside one (review round 18)
        var q = itemStr(o.slice(a, b + 1)), whole = edge(t0, po + a) && edge(t0, po + b + 1);
        var ko = pre || post ? 0 : onceAt(os, q, whole, [outer(t0, po - 1), outer(t0, po + o.length)]);
        if (ko < 0 || !pre && !post && Array.from(os.slice(0, ko)).length !== a) return;
        var k = pre ? (ns.startsWith(q) ? 0 : -1) : post ? (ns.endsWith(q) ? ns.length - q.length : -1) : onceAt(ns, q, whole, [outer(t1, pn - 1), outer(t1, pn + nw.length)]);
        if (k >= 0) best = { i: a, j: Array.from(ns.slice(0, k)).length, l: l };
      });
      if (!best) return align(o, nw, po, pn);
      var bi = best.i + best.l, bj = best.j + best.l, out = anchored(o.slice(0, best.i), nw.slice(0, best.j), po, pn);
      for (var k = 0; k < best.l; k++) out.push([best.i + k, best.j + k]);
      anchored(o.slice(bi), nw.slice(bj), po + bi, pn + bj).forEach(function (q) { out.push([q[0] + bi, q[1] + bj]); });
      return out;
    }
    // where q is in s once, or -1: once as whole words if it was whole words, else once at all;
    // out: the characters around s (live_diff.go's onceAt)
    function onceAt(s, q, whole, out) {
      var at = -1, n = 0, wat = -1, wn = 0;
      for (var k = s.indexOf(q); k >= 0; k = s.indexOf(q, k + 1)) {
        if ((work -= q.length) < 0 || !whole && n) return -1;
        n++; at = k;
        if (whole && sEdge(s, k, out) && sEdge(s, k + q.length, out)) { wn++; wat = k; }
      }
      return wn === 1 ? wat : n === 1 ? at : -1;
    }
    function sEdge(s, k, out) { // whole characters either side, not halves of a pair (review round 16)
      var w = /^[\p{L}\p{N}]$/u;
      return !w.test(k ? Array.from(s.slice(Math.max(0, k - 2), k)).pop() : out[0]) || !w.test(k < s.length ? Array.from(s.slice(k, k + 2))[0] : out[1]);
    }
    function outer(ts, i) { var t = ts[i]; return t && t.k !== 'b' ? t.ch : ''; }
    function align(o, nw, po, pn) {
      // whole words in both, as the server keeps them (live_diff.go): o and nw are within t0 and t1 at po and pn
      function words(x, y, x2, y2) {
        for (var k = x; k <= y && !isWord(o[k]); k++);
        return k <= y && edge(t0, po + x) && edge(t0, po + y + 1) && edge(t1, pn + x2) && edge(t1, pn + y2 + 1);
      }
      var ps = notChance(o, words, match(o, nw, loose) || ends(o, nw, loose)), e = 0;
      // or the end first, if that keeps more, or the old text in fewer pieces
      // ("Get Go" pasted over "Go"), as the server does
      while (e < o.length && e < nw.length && loose(o[o.length - 1 - e], nw[nw.length - 1 - e])) e++;
      if (e) {
        var head = match(o.slice(0, o.length - e), nw.slice(0, nw.length - e), loose) || [];
        for (var k = e; k > 0; k--) head.push([o.length - k, nw.length - k]);
        head = notChance(o, words, head);
        if (head.length > ps.length || head.length === ps.length && splits(o, head) < splits(o, ps)) ps = head;
      }
      // or all of the shorter, where the longer holds it once ("Get ready and Go now" pasted
      // over "Go", or the other way), if the pairs keep less or keep it in pieces ("every
      // week, every day and some day"), as the server does
      var swap = nw.length < o.length, short = swap ? nw : o, long = swap ? o : nw;
      var ss = (ps.length < short.length || splits(o, ps) > 0) && itemStr(short), ls = ss && itemStr(long), at = ss ? ls.indexOf(ss) : -1;
      if (at >= 0 && at === ls.lastIndexOf(ss)) {
        at = Array.from(ls.slice(0, at)).length;
        var all = notChance(o, words, short.map(function (t, k) { return swap ? [at + k, k] : [k, at + k]; }));
        if (all.length === short.length) ps = all;
      }
      // or, where the ends meet in the shorter, the whole words around where they do, if the
      // longer holds them once between the ends ("from New York are" pasted over "from New
      // Jersey, New York and Old York are", or the other way), as the server does
      var L = short.length, a = 0, z = 0;
      while (a < L && loose(o[a], nw[a])) a++;
      while (z < L - a && loose(o[o.length - 1 - z], nw[nw.length - 1 - z])) z++;
      if (a && z && a + z === L && !(ps.length === L && !splits(o, ps))) {
        var b = a;
        while (a > 0 && short[a - 1].k !== 'b' && !isWord(short[a - 1])) a--;
        while (a > 0 && isWord(short[a - 1])) a--;
        while (b < L && short[b].k !== 'b' && !isWord(short[b])) b++;
        while (b < L && isWord(short[b])) b++;
        var sw = itemStr(short.slice(a, b)), lw = itemStr(long.slice(a, long.length - (L - b))), x = lw.indexOf(sw);
        if (x >= 0 && x === lw.lastIndexOf(sw)) {
          x = a + Array.from(lw.slice(0, x)).length;
          var join = [];
          for (var q = 0; q < L; q++) {
            var y = q < a ? q : q >= b ? long.length - (L - q) : x + q - a;
            join.push(swap ? [y, q] : [q, y]);
          }
          join = notChance(o, words, join); // those words stay, and the ends around them that aren't chance (a "." alone)
          if (join.some(function (q) { return q[swap ? 1 : 0] === a; })) ps = join;
        }
      }
      return ps;
    }
    ps.concat([[o.length, nw.length]]).forEach(function (q) {
      if (j < q[1]) insOps(after, nw.slice(j, q[1])).forEach(function (op) { ops.push(op); }); // inserts first: if the server refuses one (a cap), the rest of the edit goes with it (pushOp.g)
      for (; i < q[0]; i++) dead.push(o[i]);
      if (q[0] < o.length) { pair(o[q[0]], nw[q[1]]); after = o[q[0]].id; }
      i = q[0] + 1; j = q[1] + 1;
    });
    Object.keys(fmts).forEach(function (g) {
      var f = fmts[g];
      chunks(LM.spansOf(f.ids)).forEach(function (sp) {
        var op = { op: 'fmt', spans: sp, mark: f.mark };
        if (f.val !== null) op.val = f.val;
        ops.push(op);
      });
    });
    if (dead.length) chunks(LM.spansOf(dead.map(function (t) { return t.id; }))).forEach(function (sp) { ops.push({ op: 'del', spans: sp }); });
    return ops;
  }
  // itemStr is tokens' text, with a marker as a NUL, which text never holds
  function itemStr(ts) { return ts.map(function (t) { return t.k === 'b' ? '\u0000' : t.ch; }).join(''); }
  // splits counts where characters kept one after the other are apart, in the old text or the new
  function splits(o, ps) {
    var n = 0;
    for (var k = 1; k < ps.length; k++) if ((ps[k][0] !== ps[k - 1][0] + 1 || ps[k][1] !== ps[k - 1][1] + 1) && o[ps[k][0]].k !== 'b' && o[ps[k - 1][0]].k !== 'b') n++;
    return n;
  }
  function isWord(t) { return !!t && t.k !== 'b' && /[\p{L}\p{N}]/u.test(t.ch); }
  function edge(ts, i) { return !isWord(ts[i - 1]) || !isWord(ts[i]); } // no word goes on across ts[i-1] and ts[i]
  // notChance keeps of the pairs ps (of old items o) more than chance, as
  // the server does (live_diff.go): markers, and characters alike in a row
  // that are at least 4 long, or all of o's text between its ends and
  // markers, or whole words in both (words(x, y, x2, y2)): "Go" between line
  // breaks made spaces. Words typed over others are new, even if their first
  // letter was there, and "Stop." pasted over "Ship." keeps no "S" or "p."
  function notChance(o, words, ps) {
    var out = [];
    for (var i = 0; i < ps.length;) {
      if (o[ps[i][0]].k === 'b') { out.push(ps[i++]); continue; }
      var j = i + 1;
      while (j < ps.length && ps[j][0] === ps[j - 1][0] + 1 && ps[j][1] === ps[j - 1][1] + 1 && o[ps[j][0]].k !== 'b') j++;
      var x = ps[i][0], y = ps[j - 1][0];
      if (j - i >= 4 || (x === 0 || o[x - 1].k === 'b') && (y === o.length - 1 || o[y + 1].k === 'b') || words(x, y, ps[i][1], ps[j - 1][1])) for (; i < j; i++) out.push(ps[i]);
      i = j;
    }
    return out;
  }
  // match pairs the items of a and b that stay, in order (Myers' diff with
  // eq): null if they differ in more than 200 places or are long
  function match(a, b, eq) {
    var N = a.length, M = b.length, D = 200, off = D + 1, v = new Int32Array(2 * D + 3), trace = [];
    if (N + M > 20000) return null;
    for (var d = 0; d <= D; d++) {
      trace.push(v.slice());
      for (var k = -d; k <= d; k += 2) {
        var x = k === -d || (k !== d && v[off + k - 1] < v[off + k + 1]) ? v[off + k + 1] : v[off + k - 1] + 1, y = x - k;
        while (x < N && y < M && eq(a[x], b[y])) { x++; y++; }
        v[off + k] = x;
        if (x < N || y < M) continue;
        var out = [];
        for (var e = d; e > 0; e--) {
          var w = trace[e], c = x - y, pk = c === -e || (c !== e && w[off + c - 1] < w[off + c + 1]) ? c + 1 : c - 1, px = w[off + pk], py = px - pk;
          while (x > px && y > py) out.push([--x, --y]);
          x = px; y = py;
        }
        while (x > 0 && y > 0) out.push([--x, --y]);
        return out.reverse();
      }
    }
    return null;
  }
  // ends pairs the items a and b share at the start and at the end, or, as
  // long as each other, those alike in place (a long heading's line breaks)
  function ends(a, b, eq) {
    var out = [], i = 0, j = 0;
    if (a.length === b.length) {
      for (; i < a.length; i++) if (eq(a[i], b[i])) out.push([i, i]);
      return out;
    }
    while (i < a.length && i < b.length && eq(a[i], b[i])) { out.push([i, i]); i++; }
    while (j < a.length - i && j < b.length - i && eq(a[a.length - 1 - j], b[b.length - 1 - j])) j++;
    for (; j > 0; j--) out.push([a.length - j, b.length - j]);
    return out;
  }
  // chunks splits a list of spans into the most one operation may name (the server's maxOpSpans).
  function chunks(spans) {
    var out = [];
    for (var i = 0; i < spans.length; i += 20000) out.push(spans.slice(i, i + 20000));
    return out;
  }
  // insOps writes new tokens as inserts, each after the last: at most 10000
  // items and about 200 KB each, so a batch of them fits a WebSocket message.
  function insOps(after, toks) {
    var ops = [], items = [], n = 0, bytes = 0, last = null;
    function flush() {
      if (!items.length) return;
      var id = LM.idStr(sync.sess, sync.next);
      ops.push({ op: 'ins', id: id, after: after, items: items });
      sync.next += n;
      after = LM.idStr(sync.sess, sync.next - 1);
      items = []; n = 0; bytes = 0; last = null;
    }
    toks.forEach(function (t) {
      if (t.k === 'b') { items.push({ b: t.at }); n++; bytes += 100 + 6 * JSON.stringify(t.at).length; last = null; } // a placeholder's intent can be long
      else {
        if (BAD_CHAR.test(t.ch)) return;
        if (last && LM.sameMarks(last.m, t.m)) last.t += t.ch;
        else { last = { t: t.ch }; if (t.m) last.m = t.m; items.push(last); bytes += 50 + (t.m && t.m.link ? t.m.link.length * 3 : 0); }
        n++; bytes += 6; // a UTF-16 unit is at most 3 bytes of UTF-8, or 6 escaped in JSON
      }
      if (n >= 10000 || bytes >= 200000) flush();
    });
    flush();
    return ops;
  }

  // ---------------- state ----------------
  var sync = {
    sess: randSess(), next: 0, seq: 0,
    conf: null, rev: -1,      // the server's document as last confirmed, and its rev
    pending: [],              // {sess, seq, op, sent}: this browser's, not confirmed yet
    local: null, toks: [],    // conf + pending, and its tokens as the editor shows them
    canEdit: false, connected: false, ready: false, joining: false, inflight: false,
    held: [], hashAt: 0, me: null, peers: [],
    max: null, kept: true,    // the server's caps (from join); whether the last save reached the device's storage
    heals: 0, resyncs: 0      // times the editor had to be corrected, and the copy loaded again (tests read them)
  };
  window.__live = { sync: sync, view: function () { return view; },
    hash: function () { return send({ op: 'live.hash', rev: sync.rev, hash: LM.hash(sync.conf) }); } };
  function randSess() {
    var a = new Uint8Array(10), s = '';
    crypto.getRandomValues(a);
    for (var i = 0; i < a.length; i++) s += 'abcdefghijklmnopqrstuvwxyz0123456789'[a[i] % 36];
    return s;
  }

  // ---------------- the editor ----------------
  var cursorKey = new PM.PluginKey('cursors');
  // stale: local is behind conf + pending, or the editor behind local. Both
  // wait while an input method is composing: the editor must keep showing
  // exactly local, or the next comparison would undo what changed.
  var view = null, stale = false;
  function startEditor() {
    setTimeout(function () { if (!sync.connected) runEmbeds(); }, 3000); // offline: the copy this browser kept is all there is
    docEl.textContent = '';
    view = new PM.EditorView({ mount: docEl }, {
      state: PM.EditorState.create({ doc: build(LM.blocks(sync.local)), plugins: plugins() }),
      editable: function () { return sync.canEdit && sync.ready; },
      dispatchTransaction: dispatch,
      nodeViews: { code_block: embedView },
      // a pasted list's first item stays an item, instead of joining the
      // paragraph it lands in; words from one item are words
      transformPasted: function (sl) {
        var f = sl.content.firstChild;
        return ownEmbeds(sl.openStart && sl.content.childCount > 1 && f && f.attrs.list ? new PM.Slice(sl.content, 0, sl.openEnd) : sl);
      },
      handleDOMEvents: {
        compositionend: function () { if (stale) setTimeout(refresh, 0); return false; },
        copy: copiedEmbeds, cut: copiedEmbeds, dragstart: copiedEmbeds,
        mousedown: embedClick,
        click: function (v, e) {
          var a = !e.defaultPrevented && e.target.closest && e.target.closest('a[href]');
          if (a && (e.metaKey || e.ctrlKey || !v.editable)) { e.preventDefault(); parent.postMessage({ __vitrine_open: 1, url: a.getAttribute('href') }, '*'); return true; }
          return false;
        }
      }
    });
    sync.toks = modelTokens(LM.blocks(sync.local));
    paintBar();
    startNotes();
  }

  // ---------------- embeds: a code block in "embed" runs as HTML ----------------
  // The HTML runs in a frame of /c/embed (the pages' CSP, an origin of its
  // own): the editor sends it there, the frame sends back its height. The
  // source shows while the cursor is in it, or by the button. A "mermaid"
  // block is drawn the same way, as the markdown viewer draws it.
  // ponytail: mermaid loads from jsdelivr, so it needs that CDN in the
  // allowlist; each diagram loads it in its own frame (cached, parsed each time)
  var MERMAID = '<script src="https://cdn.jsdelivr.net/npm/mermaid@11.17.2/dist/mermaid.min.js" integrity="sha384-EOXBFmc3gx5mb+vn0vPvvGqACToJD24hhacX5Yx+8NUUQrHIle/Qi5Bg9o3zKwW2" crossorigin="anonymous"></' + 'script>' +
    '<pre class="mermaid">%s</pre><script>mermaid.initialize({ startOnLoad: true, theme: matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "default" });</' + 'script>';
  // (not in a list: an item shows as code, with its marker)
  // (nor with embeds=0 in the address, which the shell passes on: the way to fix one that hangs the document)
  var NOEMBED = /[?&]embeds=0(&|$)/.test(location.search);
  function embedBlock(n) { return n.type === N.code_block && !n.attrs.list && (n.attrs.lang === 'embed' || n.attrs.lang === 'mermaid'); }
  function isEmbed(n) { return !NOEMBED && embedBlock(n); }
  function embedView(node) {
    if (!isEmbed(node)) return null;
    var dom = document.createElement('div'), box = document.createElement('div'), pre = document.createElement('pre'),
      code = document.createElement('code'), btn = document.createElement('button'), frame = null, src = null, t = 0, h = 60, gone = false;
    dom.className = 'embed'; box.className = 'embed-box'; box.contentEditable = 'false';
    btn.type = 'button'; btn.className = 'embed-src'; btn.textContent = '</>'; btn.title = 'Show the source';
    btn.addEventListener('click', function () { dom.classList.toggle('show'); });
    pre.appendChild(code); box.appendChild(btn); dom.appendChild(box); dom.appendChild(pre);
    function render() {
      if (frame) frame.remove(); // a new frame, not a new src: that would add to the tab's history
      var f = frame = document.createElement('iframe');
      f.src = '/c/embed'; f.title = 'Embedded HTML'; f.style.height = h + 'px';
      f.setAttribute('sandbox', 'allow-scripts allow-forms allow-downloads');
      var html = node.attrs.lang !== 'mermaid' ? src : MERMAID.replace('%s', function () { return src.replace(/&/g, '&amp;').replace(/</g, '&lt;'); });
      // the page asks for its HTML when it starts (again if it reloads itself)
      f._key = crypto.getRandomValues(new Uint32Array(4)).join('.');
      f._ready = function () { f.contentWindow.postMessage({ __vitrine_embed: 1, html: html, key: f._key }, '*'); };
      f._height = function (n) { h = Math.max(20, Math.min(4000, n)); f.style.height = h + 'px'; };
      box.appendChild(f);
    }
    function set(n) {
      if (n.textContent === src) return;
      var first = src === null;
      src = n.textContent;
      clearTimeout(t);
      if (first) whenSynced(function () { if (!gone) render(); }); // (it renders the src of then)
      else if (frame) t = setTimeout(render, 600);
    }
    set(node);
    return {
      dom: dom, contentDOM: code,
      update: function (n) { if (!isEmbed(n) || n.attrs.lang !== node.attrs.lang) return false; set(n); return true; },
      ignoreMutation: function (m) { return m.type !== 'selection' && !code.contains(m.target); },
      stopEvent: function (e) { return box.contains(e.target); },
      destroy: function () { clearTimeout(t); gone = true; }
    };
  }
  // embeds run once the server's copy is in (or after 3s, offline): one this
  // browser kept from before, since removed or fixed, doesn't run (and hang it) first
  var embedWait = [];
  function whenSynced(fn) { if (embedWait) embedWait.push(fn); else fn(); }
  function runEmbeds() { var w = embedWait; embedWait = null; if (w) w.forEach(function (fn) { fn(); }); }
  // what makes an embed's focus the reader's: a press in it (its page says
  // so, with the key only it was given; before the focus moves) or Tab into
  // it. One that takes it itself gives it back, and opens no links on a click
  // or key made elsewhere (the shell's check). Any press, key or focus here ends it.
  var mine = null, lastKey = '';
  document.addEventListener('keydown', function (e) { mine = null; lastKey = e.defaultPrevented ? '' : e.key; }); // after the editor's (Tab indents)
  document.addEventListener('pointerdown', function () { mine = null; lastKey = ''; }, true);
  function moved(t) { if (t !== mine) mine = t.tagName === 'IFRAME' && lastKey === 'Tab' ? t : null; lastKey = ''; }
  document.addEventListener('focusin', function (e) { moved(e.target); }, true);
  function theirs(f) { return document.activeElement === f && mine === f; }
  // from the editor, a comment box or the link field (Chromium sends no focusin for a frame)
  document.addEventListener('focusout', function (e) {
    var was = e.target;
    setTimeout(function () {
      var a = document.activeElement;
      if (!a || a.tagName !== 'IFRAME' || !docEl.contains(a)) return;
      moved(a);
      if (!theirs(a)) { if (was === docEl && view) view.focus(); else if (was.focus) was.focus(); }
    }, 0);
  }, true);
  window.addEventListener('message', function (e) {
    var m = e.data;
    if (!m || (m.__vitrine_embed_ready !== 1 && typeof m.__vitrine_embed_h !== 'number' && m.__vitrine_open !== 1 && typeof m.__vitrine_embed_press !== 'string')) return;
    [].some.call(docEl.querySelectorAll('.embed iframe'), function (f) {
      if (f.contentWindow !== e.source) return false;
      if (m.__vitrine_embed_ready === 1) f._ready();
      else if (typeof m.__vitrine_embed_press === 'string') { if (m.__vitrine_embed_press === f._key) mine = f; }
      else if (m.__vitrine_open !== 1) f._height(m.__vitrine_embed_h);
      // its links, as the shell opens ours: only while its focus is the
      // reader's, so the click or key was in it (the shell sees any in the tab as one)
      else if (typeof m.url === 'string' && document.hasFocus() && theirs(f)) parent.postMessage({ __vitrine_open: 1, url: m.url }, '*');
      return true;
    });
  });
  // the arrows step into the source of an embed next to the cursor: hidden
  // until the cursor is in it, the browser's own caret would pass it by
  function intoEmbed(key, dir) {
    return function (state, dispatch, v) {
      var $c = state.selection.$cursor;
      if (!$c || $c.depth !== 1 || !v || !v.endOfTextblock(key)) return false;
      var i = $c.index(0) + dir, n = i >= 0 && i < state.doc.childCount ? state.doc.child(i) : null;
      if (!n || !isEmbed(n)) return false;
      var pos = dir > 0 ? $c.after(1) + 1 : $c.before(1) - 1; // its first or last character
      if (dispatch) dispatch(state.tr.setSelection(PM.TextSelection.create(state.doc, pos)).scrollIntoView());
      return true;
    };
  }
  // and past the first or last block, when that is an embed: a new
  // paragraph there, as a click below the last one makes (embedClick)
  function outOfEmbed(key, dir) {
    return function (state, dispatch, v) {
      var $c = state.selection.$cursor;
      if (!$c || $c.depth !== 1 || !isEmbed($c.parent) || !v || !v.endOfTextblock(key)) return false;
      if ($c.index(0) !== (dir > 0 ? state.doc.childCount - 1 : 0)) return false;
      if (dispatch) dispatch(paraAt(state.tr, dir > 0 ? state.doc.content.size : 0));
      return true;
    };
  }
  // Backspace and Delete don't join words into an embed's code, nor its code
  // into words (the code hides): they step into it or out of it, and take
  // only an empty block beside it
  function embedJoin(dir) {
    return function (state, dispatch) {
      var $c = state.selection.$cursor;
      if (!$c || $c.depth !== 1 || $c.parentOffset !== (dir < 0 ? 0 : $c.parent.content.size)) return false;
      var i = $c.index(0) + dir, n = i >= 0 && i < state.doc.childCount ? state.doc.child(i) : null, here = $c.parent;
      if (!n || !n.isTextblock || !(isEmbed(n) || isEmbed(here) && here.content.size)) return false;
      var tr = state.tr, pos = dir < 0 ? $c.before(1) - 1 : $c.after(1) + 1; // the end of the one before, the start of the one after
      if (!here.content.size) { tr.delete($c.before(1), $c.after(1)); if (dir > 0) pos = $c.before(1) + 1; } // an empty one goes, an empty embed too
      if (dispatch) dispatch(tr.setSelection(PM.TextSelection.create(tr.doc, pos)).scrollIntoView());
      return true;
    };
  }
  // the base keymap, its every way to join (Ctrl-H, Alt-Backspace... on a Mac) through embedJoin first
  function baseKeys() {
    var k = {};
    Object.keys(PM.baseKeymap).forEach(function (key) {
      var f = PM.baseKeymap[key];
      k[key] = f === PM.baseKeymap.Backspace ? PM.chainCommands(embedJoin(-1), f) : f === PM.baseKeymap.Delete ? PM.chainCommands(embedJoin(1), f) : f;
    });
    return k;
  }
  // An embed pasted or dropped in stays one only if it was copied (or cut,
  // dragged) here: HTML copied from another page can hold one, unseen, which
  // would run for every reader. Others come in as code, a ⧉ away.
  var copied = {};
  function copiedEmbeds(v) {
    var s = v.state.selection;
    v.state.doc.nodesBetween(s.from, s.to, function (n) { if (embedBlock(n)) copied[n.textContent] = 1; });
    return false;
  }
  function ownEmbeds(sl) {
    var out = [], changed = false;
    sl.content.forEach(function (n) {
      if (n.type === N.code_block && n.attrs.lang === 'embed' && !copied[n.textContent]) { n = n.type.create(Object.assign({}, n.attrs, { lang: '' }), n.content); changed = true; }
      out.push(n);
    });
    return changed ? new PM.Slice(PM.Fragment.from(out), sl.openStart, sl.openEnd) : sl;
  }
  function paraAt(tr, at) {
    tr.insert(at, N.paragraph.create());
    return tr.setSelection(PM.TextSelection.create(tr.doc, at + 1)).scrollIntoView();
  }
  function embedClick(v, e) {
    var last = v.state.doc.lastChild, dom = v.editable && isEmbed(last) && v.nodeDOM(v.state.doc.content.size - last.nodeSize);
    if (!dom || e.button !== 0 || e.clientY <= dom.getBoundingClientRect().bottom) return false;
    e.preventDefault();
    v.dispatch(paraAt(v.state.tr, v.state.doc.content.size));
    v.focus();
    return true;
  }
  function embedDecos(state) { // the source shows while the cursor is in it
    var $f = state.selection.$from, n = $f.depth ? $f.node(1) : null;
    if (!n || !isEmbed(n)) return null;
    return PM.DecorationSet.create(state.doc, [PM.Decoration.node($f.before(1), $f.after(1), { 'class': 'open' })]);
  }

  function dispatch(tr) {
    var st = view.state.apply(tr);
    view.updateState(st);
    if (tr.docChanged && !tr.getMeta('live')) {
      var ops = diffOps(sync.toks, docTokens(st.doc), changedRange(tr)), was = LM.counts(sync.local);
      ops.forEach(function (op) { LM.apply(sync.local, op); });
      if (overCap(was, LM.counts(sync.local))) {
        // the server would take part of it (a replacement's delete, not its insert): take none
        rebase(); render(true); paintBar();
        return warn('The document is at its size limit: copy it into a new document to add more.');
      }
      var g = ops.length > 1 ? sync.seq + 1 : 0; // an edit of several operations: the seq of its first
      ops.forEach(function (op) { queue(op, g); });
      var bs = LM.blocks(sync.local);
      sync.toks = modelTokens(bs);
      if (!sameTokens(sync.toks, docTokens(view.state.doc))) { sync.heals++; render(true); } // the model shows it differently (a list depth, say)
    }
    if (tr.docChanged || tr.selectionSet) cursorSoon();
    // every change to the editor, others' cursors too, may redraw the text the highlights are on,
    // or none (a word replaced by the same word): where the threads are is worked out again
    if (notes) notes.repaint();
    paintBar();
  }

  // selIds names the selection's ends by the item right before each.
  function idBefore(pos) {
    var t = sync.toks, lo = 0, hi = t.length - 1, best = 0;
    while (lo <= hi) {
      var mid = (lo + hi) >> 1;
      if (t[mid].pos < pos) { best = mid; lo = mid + 1; } else hi = mid - 1;
    }
    return t[best].id;
  }
  function posAfter(id, index) {
    var vid = LM.visibleAt(sync.local, id);
    if (vid === null) return null;
    var t = index[vid];
    return t ? (t.k === 'b' ? t.pos + 1 : t.end) : null;
  }
  function tokenIndex() { var x = {}; sync.toks.forEach(function (t) { x[t.id] = t; }); return x; }

  // render shows local in the editor, changing only what differs and
  // keeping the selection next to the same items. What differs is found by
  // the items' ids, so text someone else typed lands where they typed it,
  // even next to the same text, and undo history maps through it. heal: the
  // editor's document differs from the tokens (the model shows an edit
  // differently), so only its content can be compared.
  function refresh() {
    if (view && view.composing) { stale = true; return; }
    stale = false;
    rebase();
    render();
  }
  function render(heal) {
    if (!view) return;
    if (view.composing) { stale = true; return; }
    var sel = view.state.selection, a = idBefore(sel.anchor), h = idBefore(sel.head);
    var bs = LM.blocks(sync.local), doc = build(bs), old = view.state.doc, t0 = sync.toks;
    sync.toks = modelTokens(bs);
    var tr = view.state.tr, rs = heal ? contentRanges(old, doc) : idRanges(recode(tr, t0, sync.toks), sync.toks, old, doc);
    if (rs.length) {
      for (var k = rs.length - 1; k >= 0; k--) { // last first: earlier positions hold
        var r = rs[k];
        if (r.marks) r.marks.forEach(function (x) {
          tr.removeMark(x.from, x.to, null);
          markSet(x.m).forEach(function (mk) { tr.addMark(x.from, x.to, mk); });
        });
        else tr.replace(r.from, r.a, doc.slice(r.bfrom, r.b));
      }
      if (!tr.doc.eq(doc)) tr = view.state.tr.replaceWith(0, old.content.size, doc.content); // not expected: all of it then
      var ix = tokenIndex(), pa = posAfter(a, ix), ph = posAfter(h, ix);
      if (pa !== null && ph !== null) {
        try { tr.setSelection(PM.TextSelection.between(tr.doc.resolve(pa), tr.doc.resolve(ph))); } catch (e) { }
      }
    }
    tr.setMeta('live', true).setMeta('addToHistory', false);
    tr.setMeta(cursorKey, sync.peers); // positions of others' cursors move too
    view.dispatch(tr);
  }
  // idRanges are the stretches where tokens t0 (document a) and t1 (b)
  // differ, by id and content, each {from, a, bfrom, b}: from..a in a is
  // bfrom..b in b. Items never move, so the ids both have come in the same
  // order; untouched text between two changes stays out of every range. A
  // stretch where only characters' marks changed also has marks: [{from,
  // to, m}] in a, to change as marks (a replace would lose undo's place).
  function idRanges(t0, t1, a, b) {
    var n0 = t0.length, n1 = t1.length, in0 = {}, in1 = {}, out = [], cur = null, i = 0, j = 0;
    t0.forEach(function (t) { in0[t.id] = 1; });
    t1.forEach(function (t) { in1[t.id] = 1; });
    function close() {
      out.push({ from: cur.i ? t0[cur.i - 1].end : 0, a: i < n0 ? t0[i].pos : a.content.size,
        bfrom: cur.j ? t1[cur.j - 1].end : 0, b: j < n1 ? t1[j].pos : b.content.size, marks: cur.marks });
      cur = null;
    }
    while (i < n0 || j < n1) {
      var same = i < n0 && j < n1 && t0[i].id === t1[j].id;
      if (same && t0[i].key === t1[j].key) { if (cur) close(); i++; j++; continue; }
      var restyle = same && t0[i].k === 'c'; // the same character, other marks
      if (cur && !cur.marks !== !restyle) close(); // marks and text in stretches of their own
      if (!cur) cur = { i: i, j: j, marks: restyle ? [] : null };
      if (restyle) {
        var l = cur.marks[cur.marks.length - 1];
        if (l && l.to === t0[i].pos && LM.sameMarks(l.m, t1[j].m)) l.to = t0[i].end;
        else cur.marks.push({ from: t0[i].pos, to: t0[i].end, m: t1[j].m });
        i++; j++; continue;
      }
      if (same) { i++; j++; }                     // a block's attributes changed
      else if (i < n0 && !in1[t0[i].id]) i++;     // gone
      else if (j < n1 && !in0[t1[j].id]) j++;     // new
      else { i = n0; j = n1; }                    // out of order: not expected, the rest is one range
    }
    if (cur) close();
    return out;
  }
  // recode turns blocks of t0 (in tr) that became code, or stopped being code, in t1 into
  // their new kind in place: line breaks become characters or the other way round, and code
  // has no marks. Every position stays, so undo keeps its place in them. It returns t0 as
  // tr now shows it.
  function recode(tr, t0, t1) {
    var at1 = {}, out = t0.slice(), text = function (a) { return a.type !== 'hr' && a.type !== 'pending'; };
    t1.forEach(function (t) { if (t.k === 'b') at1[t.id] = t.at; });
    for (var i = 0; i < out.length; i++) {
      var t = out[i], at = t.k === 'b' && at1[t.id];
      if (!at || (t.at.type === 'code') === (at.type === 'code') || !text(t.at) || !text(at)) continue;
      var code = at.type === 'code', nn = blockNode({ at: at, chars: [] }), k, end = t.end;
      out[i] = Object.assign({}, t, { at: at, key: bkey(at) });
      for (k = i + 1; k < out.length && out[k].k === 'c'; k++) {
        out[k] = Object.assign({}, out[k], { m: null, key: ckey(out[k].ch, null) });
        end = out[k].end;
      }
      if (!code) tr.setNodeMarkup(t.pos, nn.type, nn.attrs); // a paragraph takes code's text as it is
      else tr.removeMark(t.end, end, null);
      for (k = i + 1; k < out.length && out[k].k === 'c'; k++) {
        if (out[k].ch === '\n') tr.replaceWith(out[k].pos, out[k].end, code ? schema.text('\n') : N.hard_break.create());
      }
      if (code) tr.setNodeMarkup(t.pos, nn.type, nn.attrs);
    }
    return out;
  }
  function contentRanges(a, b) {
    var start = a.content.findDiffStart(b.content);
    if (start == null) return [];
    var end = a.content.findDiffEnd(b.content), over = start - Math.min(end.a, end.b);
    if (over > 0) { end.a += over; end.b += over; }
    return [{ from: start, a: end.a, bfrom: start, b: end.b }];
  }

  // ---------------- others' cursors ----------------
  function colorOf(s) { var h = 0; for (var i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) % 360; return 'hsl(' + h + ' 70% 45%)'; }
  // ponytail: rebuilt on every change, O(document); cache by doc and peers if big documents lag
  function cursorDecos(doc, peers) {
    if (!peers || !peers.length || !sync.local) return PM.DecorationSet.empty;
    var ix = tokenIndex(), decos = [], max = doc.content.size;
    peers.forEach(function (p) {
      var a = posAfter(p.a, ix), h = posAfter(p.h, ix);
      if (a === null || h === null) return;
      a = Math.min(a, max); h = Math.min(h, max);
      var color = colorOf(p.peer), from = Math.min(a, h), to = Math.max(a, h);
      if (from < to) decos.push(PM.Decoration.inline(from, to, { 'class': 'rsel', style: 'background-color:' + color.replace(')', ' / 0.18)') }));
      decos.push(PM.Decoration.widget(h, function () {
        var c = document.createElement('span'), n = document.createElement('span');
        c.className = 'rcaret' + (p.agent ? ' agent' : ''); c.style.borderColor = color;
        n.className = 'rname'; n.textContent = p.name || 'Someone'; n.style.background = color;
        c.appendChild(n);
        return c;
      }, { key: 'c' + p.peer + (p.name || '') + color, side: 1, ignoreSelection: true }));
    });
    return PM.DecorationSet.create(doc, decos);
  }
  function setPeers(peers) {
    sync.peers = peers || [];
    if (!view) return;
    if (view.composing) stale = true;
    else view.dispatch(view.state.tr.setMeta(cursorKey, sync.peers).setMeta('live', true));
  }
  var lastSent = '', cursorT = 0;
  function cursorSoon() {
    if (cursorT) return;
    cursorT = setTimeout(function () {
      cursorT = 0;
      if (!view || !sync.canEdit || !sync.connected || !sync.ready) return;
      var s = view.state.selection, a = idBefore(s.anchor), h = idBefore(s.head);
      if (a + ' ' + h === lastSent) return;
      lastSent = a + ' ' + h;
      send({ op: 'live.cursor', a: a, h: h }).catch(function () { lastSent = ''; });
    }, 120);
  }

  // ---------------- comments (web/comments.js draws them) ----------------
  // A thread is on its words' first and last character (a, b). Characters
  // keep their ids for good, so it follows its words wherever edits move
  // them. Its words are what lies between the two now: text typed in between
  // is in them, deleted text is not, and with none left they are gone.
  var notes = null, noteThreads = []; // the threads, as notesWhere last had them
  function startNotes() {
    if (notes || !window.VComments) return;
    notes = VComments({ doc: docEl, pick: notesPick, where: notesWhere, saved: notesSaved });
  }
  // the first token at or after pos
  function tokAt(pos) {
    var t = sync.toks, lo = 0, hi = t.length;
    while (lo < hi) { var mid = (lo + hi) >> 1; if (t[mid].pos < pos) lo = mid + 1; else hi = mid; }
    return lo;
  }
  // the selection's characters, without blank ones at either end
  function notesPick() {
    var s = getSelection(), r = s.rangeCount && s.getRangeAt(0), from, to;
    if (!view || stale || !r || r.collapsed || !view.dom.contains(r.commonAncestorContainer)) return null;
    try { from = view.posAtDOM(r.startContainer, r.startOffset, 1); to = view.posAtDOM(r.endContainer, r.endOffset, -1); } catch (e) { return null; }
    // not in an embed's code, which hides when the draft takes the focus, nor
    // across one: its hidden code would be in the quote (shown as code or not)
    var hit = false;
    view.state.doc.nodesBetween(Math.min(from, to), Math.max(from, to), function (n) { hit = hit || embedBlock(n); return !hit; });
    if (hit) return null;
    var t = sync.toks, i = tokAt(from), j = tokAt(to) - 1;
    function blank(k) { return t[k].k !== 'c' || /^\s$/.test(t[k].ch); }
    while (i <= j && blank(i)) i++;
    while (j >= i && blank(j)) j--;
    if (i > j) return null;
    var a = t[i].id, b = t[j].id;
    return { a: a, b: b, quote: LM.span(sync.local, a, b).text, add: { a: a, b: b } };
  }
  // words in an embed's code (made one after the comment): beside its widget
  // while the code is hidden
  function widgetOf(r) {
    var e = r && r.commonAncestorContainer;
    if (!e || !(e = (e.nodeType === 1 ? e : e.parentNode).closest('.embed'))) return null;
    var w = document.createRange(); w.selectNode(e.firstChild);
    return w;
  }
  function domRange(from, to) {
    try {
      var x = view.domAtPos(from, 1), y = view.domAtPos(to, -1), r = document.createRange();
      r.setStart(x.node, x.offset); r.setEnd(y.node, y.offset);
      return r;
    } catch (e) { return null; }
  }
  // ponytail: each thread reads the model from the start, on every change; an index of ids if many threads on a long document lag
  function notesWhere(xs) {
    if (!view || stale) return null; // the editor is behind: the threads stay where they were drawn
    if (!xs.length) { noteThreads = []; return []; } // nothing to place: no index built (review round 3)
    var ix = tokenIndex(), ends = [];
    var out = xs.map(function (x) {
      var sp = LM.span(sync.local, x.a, x.b);
      if (!sp) return {}; // not in this copy (yet): its words may still be on their way
      if (sp.first !== null && !x.resolved) ends.push({ a: sp.first, b: sp.last }); // open ones, as the server (review round 20)
      if (sp.first === null) { // gone: beside where they were (the character before, or the block)
        var v = LM.visibleAt(sync.local, x.a), t = v && ix[v], at = null, el;
        if (t && t.k === 'c') at = domRange(t.pos, t.end);
        else if (t && (el = view.nodeDOM(t.pos))) { at = document.createRange(); at.selectNode(el); }
        return { gone: true, at: widgetOf(at) || at };
      }
      var f = ix[sp.first], l = ix[sp.last], r = f && l ? domRange(f.pos, l.end) : null;
      return { range: r, at: widgetOf(r), changed: sp.text !== x.quote };
    });
    noteThreads = ends; // their words' first and last characters there: edits that hold them keep those first (diffOps)
    return out;
  }
  // a new thread names its words by their ids: the server must have them, so this page's edits go first
  function notesSaved(cb) {
    var t0 = Date.now();
    (function wait() {
      if (!sync.pending.length) return cb();
      if (Date.now() - t0 > 5000) return cb(sync.connected ? 'Your last edits are still being saved: try again in a moment.' : 'You are offline: comment once your edits are saved.');
      setTimeout(wait, 100);
    })();
  }

  // ---------------- lists: bullets, numbers and check boxes ----------------
  // Numbering follows the markdown (blockMD in live_md.go).
  function listDecos(doc) {
    var decos = [], lists = [];
    doc.forEach(function (node, pos) {
      var l = node.attrs.list;
      if (!l || node.isLeaf) { lists = []; return; }
      var d = Math.min(node.attrs.depth, lists.length); // as the model clamps it (a fresh Tab may not be yet)
      if (lists.length > d + 1) lists.length = d + 1;
      if (lists.length === d + 1 && (lists[d].kind === l || lists[d].kind !== 'ordered' && l !== 'ordered')) { lists[d].n++; lists[d].kind = l; }
      else { lists.length = Math.min(lists.length, d); lists.push({ kind: l, n: 1 }); }
      var label = l === 'ordered' ? lists[d].n + '.' : l === 'check' ? '' : ['•', '◦', '▪'][d % 3], checked = !!node.attrs.checked;
      decos.push(PM.Decoration.widget(pos + 1, function (v) {
        var s = document.createElement('span');
        s.className = 'lm lm-' + l + (checked ? ' on' : '');
        s.contentEditable = 'false';
        s.textContent = label;
        if (l === 'check') {
          s.setAttribute('role', 'checkbox'); s.setAttribute('aria-checked', String(checked));
          s.addEventListener('mousedown', function (e) {
            e.preventDefault();
            if (!v.editable) return;
            var at = v.state.doc.resolve(v.posAtDOM(s, 0)), start = at.before(1), n = v.state.doc.nodeAt(start);
            if (n && n.attrs.list === 'check') v.dispatch(v.state.tr.setNodeMarkup(start, null, Object.assign({}, n.attrs, { checked: !n.attrs.checked })));
          });
        }
        return s;
      }, { side: -1, key: 'l' + l + label + checked, ignoreSelection: true, stopEvent: function () { return true; } }));
    });
    return PM.DecorationSet.create(doc, decos);
  }

  // ---------------- commands ----------------
  function eachBlock(state, f) {
    var r = state.selection, seen = {};
    state.doc.nodesBetween(r.from, r.to, function (node, pos) {
      if (node.isBlock && !seen[pos]) { seen[pos] = 1; f(node, pos); }
      return false;
    });
  }
  function blockKind(name, attrs) {
    return function (state, dispatch) {
      var tr = state.tr, type = N[name];
      eachBlock(state, function (node, pos) {
        if (node.isLeaf) return;
        // a task is a paragraph: as a heading or code it stays in its list as a bullet (effAttrs)
        var l = node.attrs.list, keep = name !== 'quote' && l ? { list: l === 'check' && name !== 'paragraph' ? 'bullet' : l, depth: node.attrs.depth, checked: node.attrs.checked } : {};
        var a = Object.assign({}, keep, attrs || {});
        if (name === 'heading') { // markdown has no line breaks in headings
          node.forEach(function (ch, off) {
            if (ch.type === N.hard_break) tr.replaceWith(pos + 1 + off, pos + 2 + off, schema.text(' '));
            else if (ch.isText) for (var i = ch.text.indexOf('\n'); i >= 0; i = ch.text.indexOf('\n', i + 1)) tr.insertText(' ', pos + 1 + off + i, pos + 2 + off + i); // code's
          });
        }
        if (name === 'code_block' && node.type !== N.code_block) {
          // code has no marks and no line break nodes
          tr.removeMark(pos + 1, pos + node.nodeSize - 1);
          node.forEach(function (ch, off) { if (ch.type === N.hard_break) tr.replaceWith(pos + 1 + off, pos + 2 + off, schema.text('\n')); });
        }
        tr.setNodeMarkup(pos, type, a);
      });
      if (dispatch) dispatch(tr.scrollIntoView());
      return true;
    };
  }
  function toggleList(kind) {
    return function (state, dispatch) {
      var all = true, tr = state.tr;
      eachBlock(state, function (node) { if (node.attrs.list !== kind) all = false; });
      eachBlock(state, function (node, pos) {
        if (node.isLeaf) return;
        var type = node.type === N.quote || kind === 'check' ? N.paragraph : node.type; // tasks are paragraphs
        if (all) tr.setNodeMarkup(pos, type, Object.assign({}, node.attrs, { list: null, depth: 0, checked: false }));
        else tr.setNodeMarkup(pos, type, Object.assign({}, node.type === N.quote ? {} : node.attrs, { list: kind, depth: node.attrs.list ? node.attrs.depth : 0, checked: false }));
      });
      if (dispatch) dispatch(tr);
      return true;
    };
  }
  function indent(by) {
    return function (state, dispatch) {
      var tr = state.tr, any = false;
      eachBlock(state, function (node, pos) {
        if (!node.attrs.list) return;
        any = true;
        // at most one deeper than the item before (the model's rule)
        var prev = tr.doc.resolve(pos).nodeBefore, cap = prev && prev.attrs.list ? prev.attrs.depth + 1 : 0;
        tr.setNodeMarkup(pos, null, Object.assign({}, node.attrs, { depth: Math.max(0, Math.min(LM.MAX_DEPTH, cap, node.attrs.depth + by)) }));
      });
      if (any && dispatch) dispatch(tr);
      return any;
    };
  }
  // at the start of a list item or a heading, Backspace undoes the kind first
  function backspaceKind(state, dispatch) {
    var s = state.selection;
    if (!s.empty || s.$from.parentOffset !== 0) return false;
    var node = s.$from.parent, pos = s.$from.before();
    if (node.attrs.list) {
      if (dispatch) dispatch(state.tr.setNodeMarkup(pos, null, Object.assign({}, node.attrs, node.attrs.depth > 0 ? { depth: node.attrs.depth - 1 } : { list: null, depth: 0, checked: false })));
      return true;
    }
    if (node.type === N.heading || node.type === N.quote) {
      if (dispatch) dispatch(state.tr.setNodeMarkup(pos, N.paragraph, {}));
      return true;
    }
    return false;
  }
  // Enter in an empty list item leaves the list (one level at a time)
  function enterEmptyItem(state, dispatch) {
    var s = state.selection, node = s.$from.parent;
    if (!s.empty || !node.attrs.list || node.content.size) return false;
    return backspaceKind(state, dispatch);
  }
  var split = PM.splitBlockAs(function (node, atEnd) {
    if (node.attrs.list) return { type: atEnd && node.type === N.heading ? N.paragraph : node.type, attrs: Object.assign({}, node.attrs, { checked: false }) };
    if (atEnd && (node.type === N.heading)) return { type: N.paragraph };
    return null;
  });
  function insertHr(state, dispatch) {
    var $to = state.selection.$to, at = $to.after(1);
    if (dispatch) {
      var tr = state.tr.insert(at, [N.hr.create(), N.paragraph.create()]);
      tr.setSelection(PM.TextSelection.near(tr.doc.resolve(at + 2)));
      dispatch(tr.scrollIntoView());
    }
    return true;
  }
  function insertTab(state, dispatch) {
    if (!state.selection.$from.parent.type.spec.code) return false;
    if (dispatch) dispatch(state.tr.insertText('\t'));
    return true;
  }
  var cmd = {
    strong: PM.toggleMark(schema.marks.strong), em: PM.toggleMark(schema.marks.em),
    strike: PM.toggleMark(schema.marks.strike), code: PM.toggleMark(schema.marks.code),
    p: blockKind('paragraph'), h1: blockKind('heading', { level: 1 }), h2: blockKind('heading', { level: 2 }), h3: blockKind('heading', { level: 3 }),
    quote: blockKind('quote'), codeblock: blockKind('code_block'), embed: blockKind('code_block', { lang: 'embed', list: null, depth: 0, checked: false }),
    bullet: toggleList('bullet'), ordered: toggleList('ordered'), check: toggleList('check'),
    hr: insertHr, undo: PM.undo, redo: PM.redo
  };
  function rules() {
    function listRule(re, kind) {
      return new PM.InputRule(re, function (state, m, start, end) {
        var $s = state.doc.resolve(start), node = $s.parent;
        if (node.type !== N.paragraph || node.attrs.list) return null;
        return state.tr.delete(start, end).setNodeMarkup($s.before(), null, { list: kind, depth: 0, checked: kind === 'check' && /x/i.test(m[0]) });
      });
    }
    return PM.inputRules({ rules: [
      PM.textblockTypeInputRule(/^(#{1,6})\s$/, N.heading, function (m) { return { level: m[1].length }; }),
      PM.textblockTypeInputRule(/^>\s$/, N.quote),
      PM.textblockTypeInputRule(/^```$/, N.code_block),
      listRule(/^\s*\[([ xX]?)\]\s$/, 'check'), listRule(/^\s*[-*+]\s$/, 'bullet'), listRule(/^\s*1[.)]\s$/, 'ordered'),
      new PM.InputRule(/^---$/, function (state, m, start, end) {
        var $s = state.doc.resolve(start);
        if ($s.parent.type !== N.paragraph || $s.parent.content.size !== end - start - 1 + 1) return null;
        var tr = state.tr.replaceRangeWith($s.before(), $s.after(), N.hr.create());
        var at = tr.mapping.map($s.after());
        tr.insert(at, N.paragraph.create());
        return tr.setSelection(PM.TextSelection.near(tr.doc.resolve(at + 1)));
      })
    ] });
  }
  function plugins() {
    return [
      rules(),
      PM.keymap({
        'Mod-b': cmd.strong, 'Mod-i': cmd.em, 'Mod-e': cmd.code, 'Mod-Shift-s': cmd.strike, 'Mod-Shift-x': cmd.strike,
        'Mod-z': PM.undo, 'Mod-y': PM.redo, 'Shift-Mod-z': PM.redo,
        'Mod-Alt-0': cmd.p, 'Mod-Alt-1': cmd.h1, 'Mod-Alt-2': cmd.h2, 'Mod-Alt-3': cmd.h3,
        'Mod-Shift-7': cmd.ordered, 'Mod-Shift-8': cmd.bullet, 'Mod-Shift-9': cmd.check,
        'Mod-k': function () { linkBox(); return true; },
        'Tab': PM.chainCommands(insertTab, indent(1), function () { return true; }),
        'Shift-Tab': PM.chainCommands(indent(-1), function () { return true; }),
        'Enter': PM.chainCommands(PM.newlineInCode, enterEmptyItem, split),
        'Shift-Enter': PM.chainCommands(PM.exitCode, function (state, dispatch) {
          if (state.selection.$from.parent.type === N.heading) return true; // markdown has no line breaks in headings
          if (dispatch) dispatch(state.tr.replaceSelectionWith(N.hard_break.create()).scrollIntoView());
          return true;
        }),
        'Backspace': backspaceKind,
        'ArrowUp': PM.chainCommands(intoEmbed('up', -1), outOfEmbed('up', -1)), 'ArrowLeft': PM.chainCommands(intoEmbed('left', -1), outOfEmbed('left', -1)),
        'ArrowDown': PM.chainCommands(intoEmbed('down', 1), outOfEmbed('down', 1)), 'ArrowRight': PM.chainCommands(intoEmbed('right', 1), outOfEmbed('right', 1))
      }),
      PM.keymap(baseKeys()),
      PM.history(), PM.dropCursor(), PM.gapCursor(),
      new PM.Plugin({ props: { decorations: function (state) { return listDecos(state.doc); } } }),
      new PM.Plugin({ props: { decorations: embedDecos } }),
      // an item nests at most one level under the one before it, as the model shows it (effAttrs):
      // after a local edit took that one away (Delete joined it into a paragraph), it moves out here too
      new PM.Plugin({ appendTransaction: function (trs, old, state) {
        if (!trs.some(function (t) { return t.docChanged && !t.getMeta('live'); })) return null;
        var tr = state.tr, prev = -1;
        state.doc.forEach(function (node, pos) {
          if (!node.attrs.list || node.isLeaf) { prev = -1; return; }
          var d = Math.min(node.attrs.depth, prev + 1);
          if (d !== node.attrs.depth) tr.setNodeMarkup(pos, null, Object.assign({}, node.attrs, { depth: d }));
          prev = d;
        });
        return tr.docChanged ? tr : null;
      } }),
      new PM.Plugin({
        key: cursorKey,
        state: { init: function () { return []; }, apply: function (tr, v) { var x = tr.getMeta(cursorKey); return x === undefined ? v : x; } },
        props: { decorations: function (state) { return cursorDecos(state.doc, cursorKey.getState(state)); } }
      }),
      new PM.Plugin({ props: { decorations: function (state) {
        var d = state.doc;
        if (d.childCount !== 1 || d.firstChild.type !== N.paragraph || d.firstChild.content.size || !sync.canEdit) return null;
        return PM.DecorationSet.create(d, [PM.Decoration.node(0, d.firstChild.nodeSize, { 'class': 'empty', 'data-hint': 'Start writing…' })]);
      } } })
    ];
  }

  // ---------------- the toolbar ----------------
  var BUTTONS = [
    ['strong', 'B', 'Bold (⌘B)'], ['em', 'I', 'Italic (⌘I)'], ['strike', 'S', 'Strikethrough'], ['code', '<>', 'Code (⌘E)'], ['link', '🔗', 'Link (⌘K)'], null,
    ['p', '¶', 'Text'], ['h1', 'H1', 'Heading 1'], ['h2', 'H2', 'Heading 2'], ['h3', 'H3', 'Heading 3'], null,
    ['bullet', '•', 'Bulleted list'], ['ordered', '1.', 'Numbered list'], ['check', '☑', 'Task list'], null,
    ['quote', '❝', 'Quote'], ['codeblock', '{ }', 'Code block'], ['embed', '⧉', 'HTML embed: the code runs as a live widget'], ['hr', '—', 'Divider'], null,
    ['undo', '↶', 'Undo (⌘Z)'], ['redo', '↷', 'Redo']
  ];
  var btns = {}, status = null, linkIn = null;
  function makeBar() {
    bar.textContent = '';
    BUTTONS.forEach(function (b) {
      if (!b) { bar.appendChild(document.createElement('i')); return; }
      var e = document.createElement('button');
      e.type = 'button'; e.textContent = b[1]; e.title = b[2]; e.setAttribute('aria-label', b[2]); e.className = 'b-' + b[0];
      e.addEventListener('mousedown', function (ev) { ev.preventDefault(); });
      e.addEventListener('click', function () {
        if (!view) return;
        if (b[0] === 'link') return linkBox();
        cmd[b[0]](view.state, view.dispatch);
        view.focus();
      });
      btns[b[0]] = e;
      bar.appendChild(e);
    });
    linkIn = document.createElement('input');
    linkIn.type = 'url'; linkIn.placeholder = 'https://… (Enter to apply, empty to remove)'; linkIn.className = 'linkin'; linkIn.hidden = true;
    linkIn.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') { linkIn.hidden = true; view.focus(); }
      if (e.key !== 'Enter') return;
      e.preventDefault();
      var h = linkIn.value.trim(), s = view.state.selection, tr = view.state.tr;
      if (h && !okHref(h) && okHref('https://' + h)) h = 'https://' + h;
      if (h && !okHref(h)) { linkIn.setCustomValidity('An http, https or mailto link'); linkIn.reportValidity(); return; }
      tr.removeMark(s.from, s.to, schema.marks.link);
      if (h) tr.addMark(s.from, s.to, schema.marks.link.create({ href: h }));
      view.dispatch(tr);
      linkIn.hidden = true; view.focus();
    });
    linkIn.addEventListener('input', function () { linkIn.setCustomValidity(''); });
    bar.appendChild(linkIn);
    status = document.createElement('span');
    status.className = 'status';
    bar.appendChild(status);
  }
  function linkBox() {
    if (!view || !sync.canEdit || view.state.selection.empty) return;
    var cur = null, s = view.state.selection;
    view.state.doc.nodesBetween(s.from, s.to, function (n) { n.marks.forEach(function (m) { if (m.type.name === 'link') cur = m.attrs.href; }); });
    linkIn.value = cur || ''; linkIn.hidden = false; linkIn.focus(); linkIn.select();
  }
  function paintBar() {
    bar.hidden = !sync.canEdit;
    if (!view || bar.hidden) return;
    var st = view.state, s = st.selection, marks = s.empty ? (st.storedMarks || s.$from.marks()) : null;
    ['strong', 'em', 'strike', 'code'].forEach(function (k) {
      var t = schema.marks[k], on = marks ? !!t.isInSet(marks) : st.doc.rangeHasMark(s.from, s.to, t);
      btns[k].classList.toggle('on', on);
    });
    var node = s.$from.parent, name = node.type.name;
    btns.p.classList.toggle('on', name === 'paragraph' && !node.attrs.list);
    [1, 2, 3].forEach(function (l) { btns['h' + l].classList.toggle('on', name === 'heading' && node.attrs.level === l); });
    btns.quote.classList.toggle('on', name === 'quote');
    var embed = isEmbed(node) && node.attrs.lang === 'embed';
    btns.codeblock.classList.toggle('on', name === 'code_block' && !embed);
    btns.embed.classList.toggle('on', embed);
    ['bullet', 'ordered', 'check'].forEach(function (k) { btns[k].classList.toggle('on', node.attrs.list === k); });
    btns.undo.disabled = !PM.undoDepth(st); btns.redo.disabled = !PM.redoDepth(st);
  }
  function setStatus() {
    if (!status) return;
    var n = sync.pending.length;
    status.textContent = !sync.connected ? (n ? 'Offline · ' + n + ' unsent, ' + (sync.kept ? 'kept on this device' : 'NOT kept on this device (no room)') : 'Offline') : n ? 'Saving…' : 'Saved';
    status.className = 'status' + (sync.connected ? '' : ' off');
  }
  function warn(msg) { if (status) { status.textContent = msg; status.className = 'status off'; } }
  // overCap: an edit took the document from counts a to b past what the server takes
  function overCap(a, b) {
    var x = sync.max;
    return !!x && (b.chars > x.chars && b.chars > a.chars || b.items > x.items && b.items > a.items || b.runs > x.runs && b.runs > a.runs);
  }

  // ---------------- talking to the server, through the shell ----------------
  var waits = {}, reqN = 0;
  function toShell(m) { m.__vitrine_l = 1; parent.postMessage(m, '*'); }
  // where the reader is, as md.js says it: the shell's "current view" for a thumbnail
  var posT = 0;
  addEventListener('scroll', function () {
    if (!posT) posT = setTimeout(function () { posT = 0; parent.postMessage({ __vitrine_md: 1, y: Math.round(scrollY), a: '', i: 0, o: 0 }, '*'); }, 200);
  });
  function send(msg) {
    return new Promise(function (res, rej) {
      var id = ++reqN;
      waits[id] = { res: res, rej: rej };
      toShell({ t: 'send', id: id, msg: msg });
    });
  }
  window.addEventListener('message', function (e) {
    var m = e.data;
    if (e.source !== parent || !m || m.__vitrine_l !== 1) return;
    if (m.t === 're') {
      var w = waits[m.id];
      if (w) { delete waits[m.id]; if (m.error) w.rej(m.error); else w.res(m.result); }
    } else if (m.t === 'init') init(m);
    else if (m.t === 'conn') conn(m.connected);
    else if (m.t === 'kept') { sync.kept = !!m.ok; setStatus(); }
    else if (m.t === 'ev') event(m.m);
  });

  function init(m) {
    makeBar();
    sync.me = m.user;
    sync.canEdit = !!m.user && (m.level === 'edit' || m.level === 'owner');
    // what this browser kept from earlier visits: the newest state, and every unconfirmed operation
    var best = null, seen = {};
    // the newest, while their edits name at most 1023 sessions (a join names
    // at most 1024, this page's own included); the rest wait for a later visit
    var names = {}, nsess = 1;
    m.saved = (m.saved || []).sort(function (a, b) { return (b.at || 0) - (a.at || 0); }).slice(0, 60).filter(function (r) {
      var add = {};
      (r.pending || []).forEach(function (p) { if (!names[p.sess]) add[p.sess] = 1; });
      var k = Object.keys(add).length;
      if (nsess + k > 1024) return false;
      Object.assign(names, add); nsess += k;
      return true;
    });
    m.saved.forEach(function (r) {
      if (!best || r.rev > best.rev) best = r;
      if (sync.canEdit) (r.pending || []).forEach(function (p) { // one who can't send them sees the document as it is
        var k = p.sess + '.' + p.seq;
        if (!seen[k]) { seen[k] = 1; sync.pending.push({ sess: p.sess, seq: p.seq, op: p.op, sent: false, wire: true, g: p.g }); }
      });
    });
    // dropped once adopted, if unchanged since; kept for a later visit by one
    // who can't send them now, unless they hold no edits (this page's record has the document)
    sync.oldSessions = m.saved.filter(function (r) { return sync.canEdit || !(r.pending || []).length; }).map(function (r) { return { sess: r.sess, at: r.at }; });
    if (best) {
      try { sync.conf = LM.load(best.state); sync.rev = best.rev; } catch (x) { sync.conf = null; sync.rev = -1; }
    }
    if (sync.conf) { rebase(); startEditor(); } // what was here before: readable, editable once the server answers
    paintBar();
    conn(m.connected);
  }
  function conn(on) {
    sync.connected = on;
    if (on) join();
    else { sync.inflight = false; sync.pending.forEach(function (p) { p.sent = false; }); }
    setStatus();
  }
  function join() {
    if (sync.joining) return;
    sync.joining = true;
    var sessions = [];
    sync.pending.forEach(function (p) { if (sessions.indexOf(p.sess) < 0) sessions.push(p.sess); });
    var msg = { op: 'live.join', sessions: sessions };
    if (sync.conf) msg.since = sync.rev;
    send(msg).then(function (r) {
      // a reset came while this was on its way: the answer is of a copy that went
      if (sync.rejoin) { sync.rejoin = sync.joining = false; return join(); }
      sync.max = r.max || null;
      if (r.state) { sync.conf = LM.load(r.state); sync.rev = r.rev; }
      else (r.ops || []).forEach(take);
      sync.pending = sync.pending.filter(function (p) { return p.seq > ((r.seqs || {})[p.sess] || 0); });
      sync.pending.forEach(function (p) { p.sent = false; });
      sync.joining = false; sync.ready = true;
      if (!view) { rebase(); startEditor(); } else { refresh(); view.setProps({}); }
      runEmbeds();
      setPeers(r.cursors);
      if (sync.oldSessions && sync.oldSessions.length) {
        // their unconfirmed edits are in this page's record now: the shell writes it and forgets theirs at once
        saveNow(sync.oldSessions.filter(function (o) { return o.sess !== sync.sess; }));
        sync.oldSessions = null;
      }
      var held = sync.held; sync.held = [];
      held.forEach(event);
      flush(); saveSoon(); setStatus();
    }, function (e) {
      sync.joining = sync.rejoin = false;
      if (e && e.code === 'not_found') return warn('This document was deleted.');
      if (sync.connected) setTimeout(join, 2000);
    });
  }
  // take applies one confirmed operation from the server.
  function take(l) {
    if (l.rev <= sync.rev) return true;
    if (l.rev !== sync.rev + 1) return false; // a gap: load again
    LM.apply(sync.conf, l.op);
    sync.rev = l.rev;
    // a session's ops apply in seq order, so one of its lower seqs still
    // pending was refused (to another tab that sent it) or will be skipped
    sync.pending = sync.pending.filter(function (p) { return !(p.sess === l.sess && p.seq <= l.seq); });
    return true;
  }
  function rebase() {
    sync.local = LM.clone(sync.conf);
    sync.pending.forEach(function (p) { LM.apply(sync.local, p.op); });
  }
  function resync() {
    sync.resyncs++;
    sync.conf = null; sync.rev = -1; sync.ready = false;
    if (sync.joining) sync.rejoin = true; // join again once the one under way answers
    else if (sync.connected) join();
  }
  function event(m) {
    if (sync.joining || !sync.ready) { if (m.ev !== 'live.reset') sync.held.push(m); else resync(); return; }
    if (m.ev === 'live.ops') {
      if (!m.ops.every(take)) return resync();
      refresh(); setStatus(); saveSoon(); checkSoon();
    } else if (m.ev === 'live.cursors') setPeers(m.peers);
    else if (m.ev === 'live.reject') { // the rest of its edit goes too; the kept copy forgets it
      var r = sync.pending.find(function (p) { return p.sess === m.sess && p.seq === m.seq; }), g = r && r.g;
      sync.pending = sync.pending.filter(function (p) { return !(p.sess === m.sess && (p.seq === m.seq || g && p.g === g)); });
      refresh(); setStatus(); saveSoon();
      warn('An edit was not saved: ' + m.error);
    } else if (m.ev === 'live.reset') resync();
  }

  // queue keeps a local operation until the server confirms it. Typing
  // makes one insert per key: consecutive ones never sent become one. Once
  // sent (wire), an operation never changes: the server may have it already.
  function queue(op, g) {
    var last = sync.pending[sync.pending.length - 1];
    if (!g && op.op === 'ins' && last && !last.wire && !last.g && last.sess === sync.sess && last.op.op === 'ins') {
      var lp = LM.parseId(last.op.id), np = LM.parseId(op.id), size = 0, add = 0;
      last.op.items.forEach(function (it) { size += LM.size(it); });
      op.items.forEach(function (it) { add += LM.size(it); });
      if (np.c === lp.c + size && op.after === LM.idStr(sync.sess, lp.c + size - 1) && size + add <= 5000) {
        op.items.forEach(function (it) {
          var tail = last.op.items[last.op.items.length - 1];
          if (it.t !== undefined && tail.t !== undefined && LM.sameMarks(tail.m, it.m)) tail.t += it.t;
          else last.op.items.push(it);
        });
        return afterQueue();
      }
    }
    var p = { sess: sync.sess, seq: ++sync.seq, op: op, sent: false };
    if (g) p.g = g;
    sync.pending.push(p);
    afterQueue();
  }
  function afterQueue() { setStatus(); saveSoon(); setTimeout(flush, 0); }
  function flush() {
    if (!sync.ready || !sync.connected || sync.inflight || !sync.canEdit) return;
    // a batch stays well under the server's 2 MiB message limit (bytes of UTF-8, not UTF-16 units)
    var batch = [], bytes = 0, enc = new TextEncoder();
    for (var i = 0; i < sync.pending.length && batch.length < 500; i++) { // the server takes 500
      var p = sync.pending[i];
      if (p.sent) continue;
      var b = enc.encode(JSON.stringify(p.op)).length + 60;
      if (batch.length && bytes + b > 1000000) break;
      batch.push(p); bytes += b;
    }
    // the server takes an edit whole only if it comes in one push: don't cut one, unless it alone is too big
    var nx = sync.pending[i], k = batch.length;
    while (nx && nx.g && k > 0 && batch[k - 1].g === nx.g && batch[k - 1].sess === nx.sess) k--;
    if (k > 0) batch.length = k;
    if (!batch.length) return;
    sync.inflight = true;
    batch.forEach(function (p) { p.sent = p.wire = true; });
    send({ op: 'live.push', ops: batch.map(function (p) { return { sess: p.sess, seq: p.seq, op: p.op, g: p.g }; }) }).then(function () {
      sync.inflight = false; flush();
    }, function (e) {
      sync.inflight = false;
      batch.forEach(function (p) { p.sent = false; });
      if (e && e.code === 'not_permitted') { sync.canEdit = false; if (view) view.setProps({}); paintBar(); return; }
      if (sync.connected) setTimeout(flush, e && e.code === 'resource_exhausted' ? 1500 : 3000);
    });
  }
  // the copy here and the server's must hash alike once nothing is pending
  var checkT = 0;
  function checkSoon() {
    if (checkT || Date.now() - sync.hashAt < 20000) return;
    checkT = setTimeout(function () {
      checkT = 0;
      if (!sync.ready || !sync.connected) return;
      sync.hashAt = Date.now();
      var rev = sync.rev;
      send({ op: 'live.hash', rev: rev, hash: LM.hash(sync.conf) }).then(function (r) {
        if (r && r.rev === rev && r.ok === false && sync.rev === rev) resync();
      }, function () { });
    }, 1500);
  }
  // saveNow keeps this page's copy in the shell's database; drop: sessions
  // whose records this one replaces
  var saveT = 0;
  function saveNow(drop) {
    clearTimeout(saveT); saveT = 0;
    if (!sync.conf || !sync.me) return;
    // saved, an operation never changes again: another tab may send it from the record
    sync.pending.forEach(function (p) { p.wire = true; });
    toShell({ t: 'save', drop: drop || [], rec: { sess: sync.sess, rev: sync.rev, state: LM.state(sync.conf),
      pending: sync.pending.map(function (p) { return { sess: p.sess, seq: p.seq, op: p.op, g: p.g }; }) } });
  }
  // ponytail: offline, edits of the last 250 ms can miss a tab's close (the
  // shell is going too); saving each keystroke would write the whole state each time
  function saveSoon() { if (!saveT) saveT = setTimeout(saveNow, sync.connected ? 1000 : 250); }
  addEventListener('pagehide', function () { if (saveT) saveNow(); });

  toShell({ t: 'init' });
})();
