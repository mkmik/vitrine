/* Live documents, the data, in the browser: the same sequence of items and
   the same four operations as live_model.go, which this file must match
   exactly (testdata/live_vectors.json checks both). See docs/src/internals/live.md.

   A run is {s, c, t, b, m, d}: session, first counter, text (an array of
   characters, null for a marker), marker attributes, marks, deleted. Runs,
   their t arrays and their b/m objects are never changed in place once
   another model may share them (clone shares them). */
(function (root) {
  'use strict';
  var ROOT = '0', MAX_DEPTH = 8, MAX_COUNTER = 2147483647;
  var SESS_RE = /^[a-z0-9]{6,16}$/;
  var BLOCK_TYPES = { p: 1, h: 1, code: 1, quote: 1, hr: 1, pending: 1 };
  var LIST_KINDS = { bullet: 1, ordered: 1, check: 1 };
  var LANG_RE = /^[A-Za-z0-9+#._-]{0,32}$/;

  function idStr(s, c) { return s + '.' + c; }
  function parseId(x) {
    if (typeof x !== 'string') return null;
    var k = x.lastIndexOf('.');
    if (k <= 0 || k === x.length - 1 || x.length - k - 1 > 10) return null;
    var cs = x.slice(k + 1);
    if (!/^[0-9]+$/.test(cs)) return null;
    var c = +cs, s = x.slice(0, k);
    if (c > MAX_COUNTER || (s !== ROOT && !SESS_RE.test(s))) return null;
    return { s: s, c: c };
  }
  function size(it) { return it.b ? 1 : chars(it.t || '').length; }
  function chars(str) { return Array.from(str); } // characters, not UTF-16 units: Go counts runes
  function n(r) { return r.b ? 1 : r.t.length; }
  function copy(a) { if (!a) return null; var b = {}; for (var k in a) b[k] = a[k]; return b; }
  function keys(a) { return a ? Object.keys(a) : []; }
  function sameMarks(a, b) {
    var ka = keys(a), kb = keys(b);
    if (ka.length !== kb.length) return false;
    for (var i = 0; i < ka.length; i++) if (!b || !(ka[i] in b) || b[ka[i]] !== a[ka[i]]) return false;
    return true;
  }
  function isInt(v) { return typeof v === 'number' && Math.floor(v) === v && isFinite(v); }

  function create() { return { runs: [{ s: ROOT, c: 0, t: null, b: { type: 'p' }, m: null, d: false }] }; }
  function clone(m) {
    return { runs: m.runs.map(function (r) { return { s: r.s, c: r.c, t: r.t, b: r.b, m: r.m, d: r.d }; }) };
  }
  // load reads the server's state: [session, counter, text, attrs, marks, deleted] per run.
  function load(rows) {
    var m = { runs: [] };
    rows.forEach(function (row) {
      var r = { s: row[0], c: row[1], t: row[3] ? null : chars(row[2] || ''), b: row[3] || null, m: row[4] || null, d: row[5] === 1 };
      if (!r.b && !r.t.length) return;
      m.runs.push(r);
    });
    if (!m.runs.length || m.runs[0].s !== ROOT || m.runs[0].c !== 0 || !m.runs[0].b) throw new Error('state does not start with the root block');
    return m;
  }
  // hide: without what deleted runs said, as redacted in live_model.go
  function state(m, hide) {
    return m.runs.map(function (r) {
      if (hide && r.d) return [r.s, r.c, r.b ? '' : 'x'.repeat(r.t.length), r.b ? { type: 'p' } : null, null, 1];
      return [r.s, r.c, r.b ? '' : r.t.join(''), r.b || null, r.m || null, r.d ? 1 : 0];
    });
  }

  function find(m, s, c) {
    for (var i = 0; i < m.runs.length; i++) {
      var r = m.runs[i];
      if (r.s === s && c >= r.c && c < r.c + n(r)) return [i, c - r.c];
    }
    return [-1, 0];
  }
  function used(m, s, from, to) {
    return m.runs.some(function (r) { return r.s === s && r.c < to && from < r.c + n(r); });
  }
  function split(m, i, off) {
    var r = m.runs[i];
    var r2 = { s: r.s, c: r.c + off, t: r.t.slice(off), b: null, m: r.m, d: r.d };
    m.runs[i] = { s: r.s, c: r.c, t: r.t.slice(0, off), b: null, m: r.m, d: r.d };
    m.runs.splice(i + 1, 0, r2);
  }
  // eachIn calls f on every run inside the spans, cutting runs at their ends,
  // in one pass over the runs however many spans there are; f returns the
  // run to put in its place (or nothing to keep it). As live_model.go.
  function eachIn(m, spans, f) {
    var by = Object.create(null); // per session, sorted, overlaps merged
    spans.forEach(function (sp) { (by[sp[0]] = by[sp[0]] || []).push([sp[1], sp[2]]); });
    Object.keys(by).forEach(function (k) {
      var l = by[k].sort(function (a, b) { return a[0] - b[0]; }), u = [l[0]];
      for (var i = 1; i < l.length; i++) {
        var last = u[u.length - 1];
        if (l[i][0] <= last[1]) last[1] = Math.max(last[1], l[i][1]); else u.push(l[i]);
      }
      by[k] = u;
    });
    var out = [];
    m.runs.forEach(function (r) {
      var l = by[r.s] || [], end = r.c + n(r), lo = 0, hi = l.length;
      while (lo < hi) { var mid = (lo + hi) >> 1; if (l[mid][1] > r.c) hi = mid; else lo = mid + 1; }
      var cur = r.c;
      for (var k = lo; k < l.length && l[k][0] < end; k++) {
        var a = Math.max(l[k][0], cur), b = Math.min(l[k][1], end);
        if (a > cur) out.push(part(r, cur, a));
        var p = part(r, a, b);
        out.push(f(p) || p);
        cur = b;
      }
      if (cur < end) out.push(part(r, cur, end));
    });
    m.runs = out;
  }
  function part(r, a, b) {
    if (a === r.c && b === r.c + n(r)) return r;
    return { s: r.s, c: a, t: r.t.slice(a - r.c, b - r.c), b: null, m: r.m, d: r.d };
  }
  function normalize(m) {
    // runs that join are joined in one pass, into a new array (a clone may share theirs)
    var out = [m.runs[0]], join = [], end = 0;
    function close() {
      if (join.length < 2) return;
      var p = out[out.length - 1], t = [];
      join.forEach(function (x) { for (var k = 0; k < x.length; k++) t.push(x[k]); });
      out[out.length - 1] = { s: p.s, c: p.c, t: t, b: null, m: p.m, d: p.d };
    }
    for (var i = 1; i < m.runs.length; i++) {
      var r = m.runs[i], p = out[out.length - 1];
      if (!p.b && !r.b && p.s === r.s && (join.length ? end : p.c + p.t.length) === r.c && p.d === r.d && sameMarks(p.m, r.m)) {
        if (!join.length) join.push(p.t);
        join.push(r.t); end = r.c + r.t.length;
        continue;
      }
      close(); join = [];
      out.push(r);
    }
    close();
    m.runs = out;
  }
  function withRun(r, k, v) { var x = { s: r.s, c: r.c, t: r.t, b: r.b, m: r.m, d: r.d }; x[k] = v; return x; }

  // apply changes m by one (valid) operation and reports whether it changed
  // anything; like the server, it never fails.
  function apply(m, op) {
    var changed = false;
    if (op.op === 'ins') {
      var id = parseId(op.id), after = parseId(op.after);
      if (!id || !after || id.s === ROOT) return false;
      var total = 0;
      (op.items || []).forEach(function (it) { total += size(it); });
      if (!total || used(m, id.s, id.c, id.c + total)) return false;
      var at = find(m, after.s, after.c), i = at[0];
      if (i < 0) return false;
      if (at[1] + 1 < n(m.runs[i])) split(m, i, at[1] + 1);
      var add = [], c = id.c;
      op.items.forEach(function (it) {
        if (it.b) add.push({ s: id.s, c: c, t: null, b: copy(it.b), m: null, d: false });
        else if (it.t) add.push({ s: id.s, c: c, t: chars(it.t), b: null, m: it.m && keys(it.m).length ? copy(it.m) : null, d: false });
        c += size(it);
      });
      m.runs.splice.apply(m.runs, [i + 1, 0].concat(add));
      changed = true;
    } else if (op.op === 'del') {
      eachIn(m, op.spans, function (r) {
        if (!(r.s === ROOT && r.c === 0) && !r.d) { changed = true; return withRun(r, 'd', true); }
      });
    } else if (op.op === 'fmt') {
      var val = op.val === false || op.val === undefined ? null : op.val;
      eachIn(m, op.spans, function (r) {
        if (r.b) return;
        if (val === null) {
          if (r.m && op.mark in r.m) {
            var nm = copy(r.m); delete nm[op.mark];
            changed = true; return withRun(r, 'm', keys(nm).length ? nm : null);
          }
        } else if (!r.m || r.m[op.mark] !== val) {
          var nm2 = copy(r.m) || {}; nm2[op.mark] = val;
          changed = true; return withRun(r, 'm', nm2);
        }
      });
    } else if (op.op === 'set') {
      var sid = parseId(op.id);
      if (!sid) return false;
      var k = find(m, sid.s, sid.c)[0];
      if (k < 0 || !m.runs[k].b) return false;
      var b = copy(m.runs[k].b);
      for (var a in op.attrs) { if (op.attrs[a] === null) delete b[a]; else b[a] = op.attrs[a]; }
      m.runs[k] = withRun(m.runs[k], 'b', b);
      changed = true;
    }
    if (changed || op.op === 'del' || op.op === 'fmt') normalize(m); // eachIn cut runs even if nothing changed
    return changed;
  }

  // effAttrs: how a block is shown (see live_model.go).
  function effAttrs(raw, hasText, prevDepth) {
    var t = typeof raw.type === 'string' && BLOCK_TYPES[raw.type] ? raw.type : 'p';
    var list = typeof raw.list === 'string' && LIST_KINDS[raw.list] ? raw.list : '';
    if ((t === 'hr' || t === 'pending') && (hasText || list) || t === 'quote' && list) t = 'p';
    if (list === 'check' && t !== 'p') list = 'bullet';
    var at = { type: t };
    if (t === 'h') at.level = isInt(raw.level) && raw.level >= 1 && raw.level <= 6 ? raw.level : 1;
    else if (t === 'code') { if (typeof raw.lang === 'string' && raw.lang && LANG_RE.test(raw.lang)) at.lang = raw.lang; }
    else if (t === 'pending') { if (typeof raw.intent === 'string' && raw.intent) at.intent = raw.intent; }
    if (list) {
      var d = isInt(raw.depth) && raw.depth >= 0 ? raw.depth : 0;
      at.list = list; at.depth = Math.min(d, MAX_DEPTH, prevDepth + 1);
      if (list === 'check' && raw.checked === true) at.checked = true;
    }
    return at;
  }

  // blocks lists the visible blocks: {id, raw, at, chars: [{id, ch, m}]}.
  function blocks(m) {
    var out = [];
    m.runs.forEach(function (r) {
      if (r.d) return;
      if (r.b) { out.push({ id: idStr(r.s, r.c), raw: r.b, at: null, chars: [] }); return; }
      var b = out[out.length - 1];
      for (var k = 0; k < r.t.length; k++) b.chars.push({ id: idStr(r.s, r.c + k), ch: r.t[k], m: r.m });
    });
    var prev = -1;
    out.forEach(function (b) {
      b.at = effAttrs(b.raw, b.chars.length > 0, prev);
      prev = 'depth' in b.at ? b.at.depth : -1;
      b.chars.forEach(function (c) { if (b.at.type === 'code' || c.ch === '\n') c.m = null; });
    });
    return out;
  }

  function canon(a) {
    var s = '{';
    keys(a).sort().forEach(function (k) {
      var v = a[k];
      s += k + '=' + (v === true ? '1' : v === false ? '0' : String(v).replace(/[\\;]/g, '\\$&')) + ';'; // as Go's canonEsc
    });
    return s + '}';
  }
  // fnv32 is FNV-1a over the UTF-8 of what add is given, a piece at a time.
  function fnv32() {
    var h = 0x811c9dc5, buf = '', enc = new TextEncoder();
    function flush() {
      var bytes = enc.encode(buf);
      for (var i = 0; i < bytes.length; i++) { h ^= bytes[i]; h = Math.imul(h, 16777619) >>> 0; }
      buf = '';
    }
    return {
      add: function (s) { buf += s; if (buf.length > 65536) flush(); },
      sum: function () { flush(); return ('0000000' + h.toString(16)).slice(-8); }
    };
  }
  // hash identifies the visible document, ids included, as the server
  // computes it. A character's marks are written only where they differ
  // from the character's before ('=' otherwise): a long link costs once.
  function hash(m) {
    var f = fnv32(), prev = null;
    m.runs.forEach(function (r) {
      if (r.d) return;
      if (r.b) { f.add('M' + idStr(r.s, r.c) + canon(r.b)); prev = null; return; }
      var cm = prev && sameMarks(prev.m, r.m) ? '=' : canon(r.m);
      for (var k = 0; k < r.t.length; k++) f.add('C' + idStr(r.s, r.c + k) + r.t[k] + (k ? '=' : cm));
      prev = r;
    });
    return f.sum();
  }

  function visibleChars(m) { return counts(m).chars; }
  // okHref is validHref in live_model.go: an http or https URL with a host, or
  // mailto with an address, that Go's url.Parse takes (so no bad % escapes).
  function okHref(h) {
    if (typeof h !== 'string' || /[\u0000-\u001f\u007f\\]|^ | $/.test(h) || /%(?![0-9a-fA-F]{2})/.test(h)) return false; // URL reads \ as / and drops edge spaces, Go doesn't
    if (/^[a-z]+:\/\/[^\/?#]*[@%<>{}`^|" ]/i.test(h)) return false; // URL decodes a host's escapes, Go refuses them; a user before the host only misleads
    if (typeof TextEncoder !== 'undefined' && new TextEncoder().encode(h).length > 2048) return false;
    try { var u = new URL(h); } catch (e) { return false; }
    return (u.protocol === 'http:' || u.protocol === 'https:') && /^https?:\/\/[^\/?#]/i.test(h) || u.protocol === 'mailto:' && /^mailto:[^\/?#]/i.test(h);
  }
  // counts is what the server caps: visible items, all items, runs.
  function counts(m) {
    var c = { chars: 0, items: 0, runs: m.runs.length };
    m.runs.forEach(function (r) { c.items += n(r); if (!r.d) c.chars += n(r); });
    return c;
  }
  // visibleAt returns id if its item is visible, else the nearest visible item
  // before it (where a cursor next to a deleted item goes), or null if m has no such item.
  function visibleAt(m, id) {
    var p = parseId(id);
    if (!p) return null;
    var at = find(m, p.s, p.c), i = at[0];
    if (i < 0) return null;
    if (!m.runs[i].d) return id;
    for (i--; i >= 0; i--) {
      var r = m.runs[i];
      if (!r.d) return idStr(r.s, r.c + n(r) - 1);
    }
    return idStr(ROOT, 0);
  }
  // span is what lies from item a to item b, both included, in the
  // document's order: its first and last visible character (null if none is
  // left) and its text, as span in live_model.go reads it (a line break where
  // blocks part). null if m has no a, or no b at or after it.
  function span(m, a, b) {
    var pa = parseId(a), pb = parseId(b), on = false, brk = 0, first = null, last = null, text = ''; // brk: blocks begun since the last character, a line break each
    if (!pa || !pb) return null;
    for (var i = 0; i < m.runs.length; i++) {
      var r = m.runs[i], k0 = 0, k1 = n(r);
      if (!on) {
        if (r.s !== pa.s || pa.c < r.c || pa.c >= r.c + n(r)) continue;
        on = true; k0 = pa.c - r.c;
      }
      var end = r.s === pb.s && pb.c >= r.c && pb.c < r.c + n(r);
      if (end) {
        if (pb.c - r.c < k0) return null;
        k1 = pb.c - r.c + 1;
      }
      if (r.d) { /* gone */ }
      else if (r.b) { if (text !== '') brk++; }
      else {
        text += '\n'.repeat(brk); brk = 0;
        text += r.t.slice(k0, k1).join('');
        if (first === null) first = idStr(r.s, r.c + k0);
        last = idStr(r.s, r.c + k1 - 1);
      }
      if (end) return { first: first, last: last, text: text };
    }
    return null;
  }
  // spansOf compresses ids ("s.c") into [s, from, to] spans of consecutive counters.
  function spansOf(ids) {
    var out = [];
    ids.forEach(function (x) {
      var p = parseId(x), l = out[out.length - 1];
      if (l && l[0] === p.s && l[2] === p.c) l[2]++;
      else out.push([p.s, p.c, p.c + 1]);
    });
    return out;
  }

  var api = { ROOT: ROOT, MAX_DEPTH: MAX_DEPTH, create: create, clone: clone, load: load, state: state, apply: apply, blocks: blocks,
    effAttrs: effAttrs, canon: canon, hash: hash, visibleChars: visibleChars, counts: counts, okHref: okHref, visibleAt: visibleAt, span: span, spansOf: spansOf,
    parseId: parseId, idStr: idStr, size: size, chars: chars, sameMarks: sameMarks };
  if (typeof module === 'object' && module.exports) module.exports = api;
  else root.LiveModel = api;
})(this);
