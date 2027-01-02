/* vitrine flows: live text in the boxes of a page (docs/src/internals/flows.md).

   <live-text flow="story"></live-text> anywhere in a page is a box. Boxes
   with the same flow name are a chain, in page order: the text fills the
   first, goes on in the next, and so on. The server adds this script to
   pages with such boxes (views.go), and the words as the version shown has
   them (__vitrine_flows): where no viewer is around the page, or it shows an
   older version, those are all there is.

   How:
   - One flow is one live text (web/live_core.js) and one editor state
     (ProseMirror). Each box has an editor view of that same state, which
     shows only its slice [from, to) and hides the rest.
   - Where a slice ends is measured, never stored: each box is a CSS column
     container with one column, so text that doesn't fit goes to a second
     column, out of sight; the first character out there is where the next
     box begins. The browser does the line breaking, so fonts, floats,
     shapes, columns and rotation in the page's CSS all just work.
   - So breaks differ per screen, and nobody's copy of the document knows.

   The page's own scripts run here too. They can read the flows, and edit
   them as the viewer may: the server treats what comes from here as the
   page's. Comments are written in the viewer around the frame (shell.js);
   this only says which words are selected, and marks those with threads. */
(function () {
  'use strict';
  var PM = window.PM, LM = window.LiveModel;
  var FIRST = window.__vitrine_flows || {}, framed = parent !== window;
  var flows = Object.create(null); // by name, from their first box on

  // The element's own styles sit in a layer: any rule of the page beats them,
  // except the few that make the fitting work (!important).
  var CSS_TEXT = '@layer live-text {' +
    'live-text { display: block; position: relative; column-count: 1; column-gap: 4000px; orphans: 2; widows: 2; }' +
    'live-text > .lt { outline: none; min-height: 1lh; white-space: pre-wrap; overflow-wrap: normal; } live-text .lt-long { overflow-wrap: break-word; }' +
    'live-text h1, live-text h2, live-text h3, live-text h4 { break-inside: avoid; break-after: avoid; }' +
    'live-text pre { white-space: pre-wrap; }' +
    'live-text .lm-check { display: inline-block; box-sizing: border-box; width: .95em; height: .95em; padding: 0; margin-left: -1.25em; top: .3em; border: 1.5px solid; border-radius: 3px; opacity: .7; }' +
    'live-text [contenteditable=true] .lm-check { cursor: pointer; } live-text .li-check.done { opacity: .6; text-decoration: line-through; }' +
    'live-text .lm-check.on::after { content: ""; position: absolute; left: .24em; top: .02em; width: .24em; height: .5em; border: solid; border-width: 0 2px 2px 0; transform: rotate(45deg); }' +
    'live-text .hr { padding: .8em 0; } live-text .hr hr { margin: 0; }' +
    'live-text .pending { margin: 0 0 1em; padding: .7em .9em; border: 1px dashed; border-radius: 6px; opacity: .6; font-style: italic; } live-text .pending::before { content: attr(data-intent); }' +
    'live-text .lt-hint::before { content: "Write here…"; position: absolute; opacity: .5; pointer-events: none; }' +
    'live-text .rcaret { position: relative; margin: 0 -1px; border-left: 2px solid; pointer-events: none; }' +
    'live-text .rname { position: absolute; left: -2px; bottom: 100%; padding: 1px 5px; border-radius: 4px 4px 4px 0; color: #fff; font: 600 11px/1.4 system-ui, sans-serif; letter-spacing: 0; text-transform: none; white-space: nowrap; user-select: none; } live-text .rname::after { content: attr(data-name); }' +
    'live-text[open] > .over { display: none; }' +
    'live-text .over { position: absolute; right: 4px; bottom: 4px; padding: 3px 8px; border: 0; border-radius: 99px; background: #c4320a; color: #fff; font: 600 12px/1.4 system-ui, sans-serif; cursor: pointer; }' +
    '}' +
    // lists are paragraphs with a class: not in the layer, or the page's `p { margin: 0 }` would take their indent
    'live-text .li { position: relative; padding-left: 1.4em; } live-text .li[data-depth="1"] { padding-left: 2.8em; } live-text .li[data-depth="2"] { padding-left: 4.2em; }' +
    'live-text .lm { position: absolute; margin-left: -1.4em; width: 1.4em; padding-right: .45em; text-align: right; text-indent: 0; user-select: none; white-space: nowrap; }' +
    'live-text { column-fill: auto !important; overflow: clip !important; }' +
    'live-text[loose] { column-fill: balance !important; }' + // its text ends before it is full: columns of one height
    'live-text .lt-off, live-text .lt-hide, live-text [data-cont] > .lm { display: none !important; }' +
    // what the editor adds next to line breaks would be one more line
    'live-text [data-cut] > .ProseMirror-trailingBreak, live-text .ProseMirror-separator:has(+ .lt-hide) { display: none !important; }' +
    // a paragraph's second part: no space above, no indent, no drop cap
    'live-text .lt-first { margin-top: 0 !important; } live-text .li, live-text [data-cont] { text-indent: 0 !important; }' +
    'live-text [data-cont]::first-letter { all: unset !important; }' +
    // open: someone is at text that fits nowhere, so the box scrolls, in its own place, for as long as they are there
    'live-text[open] { column-count: auto !important; column-width: auto !important; overflow: hidden auto !important; outline: 1px dashed; outline-offset: 2px; }' +
    'live-text > .over { position: absolute !important; left: auto !important; top: auto !important; float: none !important; }' +
    // cut in the middle: its last line here is not the paragraph's last
    'live-text [data-cut].lt-just { text-align-last: justify !important; }' +
    'live-text .lt-fence { all: initial !important; width: 0 !important; height: 0 !important; }' +
    '::highlight(lt-sel) { background: color-mix(in srgb, Highlight 60%, transparent); }' +
    '::highlight(lt-note) { background: rgb(255 200 0 / .32); } ::highlight(lt-note-on) { background: rgb(255 170 0 / .62); }';

  var hl = {}; // highlights are per document; every flow adds its ranges
  function highlight(owner, name, ranges) {
    if (!window.Highlight || !CSS.highlights) return;
    var h = hl[name] || (hl[name] = new Map());
    h.set(owner, ranges);
    var all = [];
    h.forEach(function (rs) { all = all.concat(rs); });
    CSS.highlights.set(name, new (Function.prototype.bind.apply(Highlight, [null].concat(all)))());
  }

  // ================= one box =================
  function Box(flow, el) {
    var box = this;
    this.flow = flow; this.el = el; this.from = this.to = 0; this.cache = {}; this.gone = new AbortController();
    bare(el);
    this.host = document.createElement('div');
    this.host.className = 'lt';
    el.appendChild(this.host);
    // typing is no business of the page's own keys: slides must not turn at an arrow or a space
    ['keydown', 'keypress', 'keyup'].forEach(function (t) { box.host.addEventListener(t, function (e) { e.stopPropagation(); }); });
    // beside or below the text is still the box: the caret goes to the words nearest
    el.addEventListener('mousedown', function (e) {
      if (e.target !== el || e.button !== 0 || !flow.editable()) return;
      e.preventDefault();
      var r = box.host.getBoundingClientRect(), R = el.getBoundingClientRect(), near = function (x, a, b) { return Math.max(a + 1, Math.min(b - 1, x)); };
      var hit = box.view.posAtCoords({ left: near(e.clientX, R.left, Math.min(r.right, R.right)), top: near(e.clientY, r.top, Math.min(r.bottom, R.bottom)) });
      var to = hit ? Math.max(box.from, Math.min(box.to, hit.pos)) : box.to;
      flow.select(e.shiftKey ? flow.state.selection.anchor : to, to, false, box);
    }, { signal: box.gone.signal });
    // for each kind of block: a cheap stand-in while the block is not in this box
    var nv = {};
    Object.keys(flow.core.schema.nodes).forEach(function (k) {
      var t = flow.core.schema.nodes[k];
      if (t.isBlock && k !== 'doc') nv[k] = function (node, view, getPos, decos) { return off(decos) ? standIn(node) : null; };
    });
    this.view = new PM.EditorView({ mount: this.host }, {
      state: flow.state, nodeViews: nv,
      // (who may only read has the browser's own selection, over all the boxes: to ProseMirror
      // a view that is editable, and never has the focus, has none to look after. See may())
      decorations: function (st) { return box.decos(st.doc); },
      dispatchTransaction: function (tr) { flow.dispatch(tr, box); },
      handleKeyDown: function (v, e) { return flow.key(box, e); },
      handleKeyPress: function (v, e) { return flow.typeOver(box, e); },
      transformPasted: flow.core.pasted,
      handleScrollToSelection: function () { return true; }, // the flow scrolls, once it knows which box has the caret
      handleDOMEvents: {
        mousedown: function (v, e) { return !flow.editable() || flow.press(box, e); },
        focus: function () { flow.active = box; flow.focused = true; flow.core.cursorSoon(); flow.changed(); setTimeout(function () { flow.peek(); }, 0); return false; },
        blur: function () { setTimeout(function () { if (box.el.isConnected && !(flow.active && flow.active.view.hasFocus())) flow.focused = false; flow.peek(); flow.core.cursorSoon(); flow.changed(); }, 0); return false; },
        beforeinput: function (v, e) { return flow.input(box, e); },
        // a selection over several boxes goes before the first letter: the browser would replace only this box's part, or too much.
        // The boxes keep their places till the input method is done, or the caret would leave this one
        compositionstart: function () { if (flow.wider(box)) { flow.held = true; flow.dispatch(flow.state.tr.deleteSelection(), box); flow.held = false; } return false; },
        dragstart: function () { flow.dragBox = box; return false; },
        drop: function (v) { var f = flow.dragBox; if (f && f !== box && f.view.dragging) v.dragging = f.view.dragging; flow.dragBox = null; return false; }, // moves, as within one box
        compositionend: function () { setTimeout(function () { flow.refresh(); }, 0); return false; },
        // a click on a link puts the caret there; with ⌘ or Ctrl, or for who only reads, it is the page's (harden.js opens it)
        click: function (v, e) {
          if (flow.editable() && !e.metaKey && !e.ctrlKey && e.target.closest && e.target.closest('a[href]')) e.preventDefault();
          flow.hit(box, e);
          return false;
        }
      }
    });
    flow.may(box);
  }
  // bare takes out what a box puts in its element. A new element may have it too:
  // `parent.innerHTML += …` writes the old boxes out and reads them in again as the page's own
  function bare(el) {
    ['overset', 'open', 'empty', 'loose'].forEach(function (a) { el.removeAttribute(a); });
    el.querySelectorAll(':scope > .lt, :scope > button.over').forEach(function (x) { x.remove(); });
  }
  function off(decos) { return decos.some(function (d) { return d.spec.off; }); }
  function standIn(node) {
    var spec = node.type.spec.toDOM(node), d = document.createElement(typeof spec[0] === 'string' ? spec[0] : 'div');
    d.className = 'lt-off'; // the real tag: the page's h2 + p and :first-child still mean the whole text
    return { dom: d, update: function (n, decos) { return off(decos); }, ignoreMutation: function () { return true; } };
  }
  Box.prototype.drawn = function () {
    if (!this.el.isConnected || !this.el.getClientRects().length) return false;
    var r = this.el.getBoundingClientRect(), w = this.el.offsetWidth, h = this.el.offsetHeight;
    if (w && r.width + r.height < (w + h) / 50) { this.flow.again(); return false; } // shrunk to nothing, as an animation's first frame: can't be measured yet
    return true;
  };
  // decos hides what is not this box's, and draws others' carets that are
  Box.prototype.decos = function (doc) {
    var c = this.cache, a = this.from, b = this.to, peers = this.flow.peers, just = this.just, wide = this.wide;
    var may = this.flow.editable(), hint = may && doc.childCount === 1 && doc.firstChild.isTextblock && !doc.firstChild.content.size;
    if (c.doc === doc && c.a === a && c.b === b && c.peers === peers && c.toks === this.flow.sync.toks && c.may === may && c.just === just && c.wide === wide) return c.set;
    var out = [], first = true;
    doc.forEach(function (n, pos) {
      var end = pos + n.nodeSize;
      if (end <= a || pos >= b) { out.push(PM.Decoration.node(pos, end, { 'class': 'lt-off' }, { off: true })); return; }
      var at = {}, cls = [];
      if (first) { cls.push('lt-first'); first = false; }
      if (pos < a) { at['data-cont'] = ''; if (a > pos + 1) out.push(PM.Decoration.inline(pos + 1, a, { 'class': 'lt-hide' }), PM.Decoration.widget(a, fence, { side: -1, key: 'fence', ignoreSelection: true })); }
      if (end > b) { at['data-cut'] = ''; if (b < end - 1) out.push(PM.Decoration.inline(b, end - 1, { 'class': 'lt-hide' })); }
      if (just) cls.push('lt-just');
      if (hint) cls.push('lt-hint');
      if (long(n, wide)) cls.push('lt-long');
      if (cls.length) at['class'] = cls.join(' ');
      if (cls.length || pos < a || end > b) out.push(PM.Decoration.node(pos, end, at));
    });
    this.flow.carets(doc, a, b, out);
    this.cache = { doc: doc, a: a, b: b, peers: peers, toks: this.flow.sync.toks, may: may, just: just, wide: wide, set: PM.DecorationSet.create(doc, out) };
    return this.cache.set;
  };
  function fence() { var i = document.createElement('img'); i.className = 'lt-fence'; i.alt = ''; return i; }
  // long: could a word (with what no-break spaces join to it) be wider than the box? Only then may
  // words be cut: else a browser cuts them to use the narrow top of a circle ("o", "dd shapes").
  function long(n, wide) {
    if (!n.isTextblock) return false;
    return new RegExp('[\\S\\u00a0\\u2007\\u202f]{' + (Math.floor(wide / (n.type.name === 'heading' ? 1.4 : 0.62)) + 1) + '}').test(n.textContent);
  }
  Box.prototype.show = function (from, to) {
    if (from === this.from && to === this.to && this.view.state === this.flow.state && this.cache.just === this.just && this.cache.wide === this.wide) return;
    this.from = from; this.to = to;
    this.view.setProps({ state: this.flow.state }); // new decorations
  };
  // at: where the character at pos is. Safari gives ProseMirror nothing for right-to-left letters: measure the letter then
  // A line break has no place of its own (Chrome: it is where it would be had the box no end): that of the letter before it, `more` lines down
  function at(b, pos, side) {
    var view = b.view, d = view.state.doc, p = pos, more = 0;
    function brk(q, back) { var $q = d.resolve(q), n = back ? $q.nodeBefore : $q.nodeAfter; return n && n.type.name === 'hard_break'; }
    if (brk(pos, side < 0)) {
      while (p > b.from && brk(p, true)) p--;
      more = pos - p;
      if (p <= b.from || !d.resolve(p).parentOffset) { // no letter before it: count from the paragraph's top
        var el = view.nodeDOM(d.resolve(pos).before()), t = el.getClientRects()[0] || el.getBoundingClientRect();
        return { left: t.left, right: t.left, top: t.top, bottom: t.top + parseFloat(getComputedStyle(el).fontSize) * 1.2, more: more };
      }
      pos = p; side = -1;
    }
    var c = view.coordsAtPos(pos, side); c.more = more;
    if (c.left || c.top || c.bottom) return c;
    var x = view.domAtPos(pos, side || 1), n = x.node, o = x.offset - (side < 0 ? 1 : 0), r = document.createRange();
    if (n.nodeType !== 3 || o < 0 || o >= n.length) return c;
    r.setStart(n, o); r.setEnd(n, o + 1); r = r.getBoundingClientRect();
    return { left: side < 0 ? r.left : r.right, right: side < 0 ? r.left : r.right, top: r.top, bottom: r.bottom, more: more };
  }
  // inside: is the character at pos drawn within the box? Text that doesn't
  // fit is in a column to its side. By centers, so tall glyphs and a small
  // rotation don't matter.
  Box.prototype.inside = function (pos, side) {
    var r = at(this, pos, side || 1), R = this.rect, x = (r.left + r.right) / 2, y = (r.top + r.bottom) / 2 + (r.more || 0) * (r.bottom - r.top) * 1.2;
    return x >= R.left - 1 && x <= R.right + 1 && y >= R.top - 1 && y <= R.bottom + 1;
  };
  Box.prototype.fits = function (node, pos) { // a whole block
    if (node.isTextblock && node.content.size) return this.inside(pos + node.nodeSize - 1, -1);
    var d = this.view.nodeDOM(pos), r = d && d.getBoundingClientRect(), R = this.rect;
    return !r || r.left <= R.right + 1 && r.left >= R.left - 1 && r.bottom <= R.bottom + 1;
  };
  // fill shows the text from `from` on, and returns where the box is full
  Box.prototype.fill = function (from) {
    var doc = this.flow.state.doc, size = doc.content.size, cs = getComputedStyle(this.el);
    var cols = parseInt(cs.columnCount) || 1;
    this.loose = false;
    this.el.removeAttribute('loose');
    this.just = cs.textAlign === 'justify';
    this.wide = (parseFloat(cs.columnWidth) || this.el.clientWidth / cols) / parseFloat(cs.fontSize); // in ems
    this.rect = this.el.getBoundingClientRect();
    // a first guess of how much could fit: what did last time and some more
    var guess = Math.ceil(Math.max(600, (this.to - this.from) * 1.3 + 200));
    for (;;) {
      var lim = Math.min(size, from + guess);
      if (lim < size) { var $l = doc.resolve(lim); lim = $l.depth ? $l.after(1) : lim; }
      this.show(from, lim);
      this.rect = this.el.getBoundingClientRect(); // a box without a height grows with its text
      var q = this.full(doc, from, lim);
      if (q < lim || lim === size) { if (cols > 1 && (this.loose || q === size)) { this.show(from, q); this.el.setAttribute('loose', ''); } return q; }
      guess *= 3;
    }
  };
  Box.prototype.full = function (doc, from, lim) {
    var $f = doc.resolve(from), i = $f.index(0), pos = $f.depth ? $f.before(1) : from, blocks = [], q = lim;
    for (; i < doc.childCount && pos < lim; i++) { blocks.push({ n: doc.child(i), pos: pos }); pos += doc.child(i).nodeSize; }
    var lo = 0, hi = blocks.length; // the first block that doesn't fit whole
    while (lo < hi) { var mid = (lo + hi) >> 1; if (this.fits(blocks[mid].n, blocks[mid].pos)) lo = mid + 1; else hi = mid; }
    // the page's own rule: `h2 { break-before: page }` starts a box, `h1 { break-after: page }` ends one
    for (var j = 1; j < blocks.length && j <= lo; j++) if (forced(this, blocks[j].pos, 'breakBefore') || forced(this, blocks[j - 1].pos, 'breakAfter')) { this.loose = true; return blocks[j].pos; }
    if (lo === blocks.length) return lim;
    var b = blocks[lo];
    q = b.pos;
    if (b.n.isTextblock && b.n.content.size) {
      var a = Math.max(b.pos + 1, from), z = b.pos + b.n.nodeSize - 1, start = a; // the first character out of sight
      while (a < z) { var m = (a + z) >> 1; if (this.inside(m)) a = m + 1; else z = m; }
      if (a > start) { q = word(b.n, a - b.pos - 1) + b.pos + 1; if (q <= start) q = a; return q; }
      if (start > b.pos + 1) return from; // not one line of it
    }
    // between blocks: a heading goes with what follows it
    while (lo > 0 && blocks[lo - 1].n.type.name === 'heading' && blocks[lo - 1].pos > from) q = blocks[--lo].pos;
    return Math.max(q, from);
  };
  // (`page` is the one value every browser keeps; Firefox knows no `column` here)
  function forced(b, pos, side) { var d = b.view.nodeDOM(pos); return d && d.nodeType === 1 && /^(page|column|always|left|right)$/.test(getComputedStyle(d)[side]); }
  var WORD = /(?!\p{Script=Han}|\p{Script=Hiragana}|\p{Script=Katakana}|\p{Script=Thai}|\p{Script=Lao}|\p{Script=Khmer}|\p{Script=Myanmar})[\p{L}\p{N}]/u; // (those have no spaces: any line may end anywhere)
  // word: never half a word (a hyphenated one goes on whole in the next box)
  function word(node, off) {
    var t = node.textBetween(0, node.content.size, null, '\n'), k = off;
    while (k > 0 && WORD.test(t[k - 1]) && WORD.test(t[k] || ' ')) k--;
    return k > 0 && off - k < 40 ? k : off;
  }

  // ================= one flow =================
  function Flow(name, state) {
    var flow = this;
    this.name = name; this.parked = false; this.want = null;
    this.boxes = []; this.peers = []; this.active = null; this.focused = false; this.over = 0; this.breaks = []; this.looks = 0;
    this.stats = { layouts: 0, ms: 0, last: 0, boxes: 0 };
    this.core = LiveCore({
      flow: name,
      init: function () { }, status: uiSoon, warn: warn,
      show: function () { flow.refresh(); },
      may: function () { flow.boxes.forEach(function (b) { flow.may(b); }); flow.changed(); },
      joined: function () { if (flow.want) flow.goTo(flow.want); },
      // (a caret in a text is an element in it: ranges over that text, highlights', are cut there)
      peers: function (ps) { flow.peers = ps; flow.boxes.forEach(function (b) { if (!b.view.composing) b.view.setProps({}); }); flow.paintSel(); flow.changed(); },
      selection: function () { return flow.focused && flow.active ? flow.state.selection : null; },
      gone: function () { console.warn('<live-text flow="' + name + '">: the HTML of this page has no such flow, so nothing here is saved.'); }
    });
    this.sync = this.core.sync;
    this.sync.conf = state ? LM.load(state) : LM.create(); // what the page came with: the server's copy takes its place (its letters have other ids)
    this.core.rebase();
    var bs = LM.blocks(this.sync.local);
    this.sync.toks = this.core.modelTokens(bs);
    this.state = PM.EditorState.create({ doc: this.core.build(bs), plugins: this.plugins() });
    // the box's size, and its text's: a page may change the font, or a picture in the box may arrive
    this.ro = new ResizeObserver(function (es) {
      var box = false, text = false;
      es.forEach(function (e) {
        var b = flow.boxes.find(function (x) { return x.el === e.target || x.host === e.target; }), w = e.contentRect;
        if (b && e.target === b.host) text = text || Math.abs(b.th - b.host.offsetHeight) > 1;
        else if (b) box = box || Math.abs(b.w - w.width) > .5 || Math.abs(b.h - w.height) > .5;
      });
      if (box) flow.layout(0); else if (text) flow.later(); // (a layout changes what is watched here: not from within)
    });
    // Safari keeps a column box's old height when its style loses one, and reports no resize: look again
    this.mo = new MutationObserver(function () { flow.soon(); });
    addEventListener('resize', function () { flow.soon(); });
    if (document.fonts) document.fonts.addEventListener('loadingdone', function () { flow.soon(); });
    if (framed) this.core.start(); // answered if the viewer shows the page as it is now
  }
  Flow.prototype.plugins = function () {
    var c = this.core, f = this;
    return [c.rules(), c.keys({
      'Mod-k': function () { linkBox(f); return true; },
      'Mod-Alt-m': function () { note(f); return true; }
    }), PM.keymap(PM.baseKeymap), PM.history(), c.nesting(), new PM.Plugin({ props: { decorations: function (st) { return c.listDecos(st.doc); } } })];
  };
  Flow.prototype.editable = function () { var S = this.sync; return S.canEdit && S.ready && !this.parked; };
  // may makes a box a text field for who may write in it, and plain text for others
  Flow.prototype.may = function (b) {
    var on = this.editable(), h = b.host;
    if (h.contentEditable !== String(on)) h.contentEditable = String(on);
    if (on) { h.setAttribute('role', 'textbox'); h.setAttribute('aria-multiline', 'true'); } else { h.removeAttribute('role'); h.removeAttribute('aria-multiline'); }
    b.view.setProps({}); // its hint
    this.label();
  };
  Flow.prototype.label = function () {
    var on = this.editable(), n = this.boxes.length;
    this.boxes.forEach(function (x, i) {
      if (on) x.host.setAttribute('aria-label', 'Text “' + this.name + '”' + (n > 1 ? ', part ' + (i + 1) + ' of ' + n : '')); else x.host.removeAttribute('aria-label');
    }, this);
  };

  // ---------------- boxes come and go with the page ----------------
  Flow.prototype.attach = function (el) {
    if (this.boxes.some(function (b) { return b.el === el; })) return;
    // Safari tells of new boxes before it tells that the old ones are gone: those have no place in the page to sort by
    this.boxes.filter(function (x) { return !x.el.isConnected; }).forEach(function (x) { this.detach(x.el); }, this);
    var b = new Box(this, el);
    this.boxes.push(b);
    this.boxes.sort(function (x, y) {
      var o = (+x.el.getAttribute('order') || 0) - (+y.el.getAttribute('order') || 0);
      return o || (x.el.compareDocumentPosition(y.el) & 4 ? -1 : 1);
    });
    this.ro.observe(el); this.ro.observe(b.host); this.added = true; this.mo.observe(el, { attributes: true, attributeFilter: ['style', 'class'] });
    this.soon();
  };
  Flow.prototype.detach = function (el) {
    var i = this.boxes.findIndex(function (b) { return b.el === el; });
    if (i < 0) return;
    var b = this.boxes.splice(i, 1)[0], f = this;
    if (this.active === b) { this.active = null; this.lost = this.focused; } // a new layout: the caret goes on in it
    if (this.opened === b) this.opened = null;
    this.ro.unobserve(el); this.ro.unobserve(b.host); this.mo.disconnect(); this.boxes.forEach(function (x) { f.mo.observe(x.el, { attributes: true, attributeFilter: ['style', 'class'] }); }); b.gone.abort(); b.view.destroy(); bare(el);
    this.soon();
  };
  Flow.prototype.later = function () { var f = this; if (!f.frame) f.frame = requestAnimationFrame(function () { f.frame = 0; f.layout(0); }); };
  // again: no event tells when a shrunk box grows. Look at once, then less and less often: the page may keep it so
  Flow.prototype.again = function () {
    var f = this;
    f.small = true;
    if (!f.look) f.look = setTimeout(function () { f.look = 0; f.layout(0); }, Math.min(1000, 16 * Math.pow(1.2, f.looks++)));
  };
  Flow.prototype.soon = function () { // once, for all the boxes one change of the page brought
    var f = this;
    if (!f.wait) f.wait = Promise.resolve().then(function () { f.wait = null; f.layout(0); });
  };

  // ---------------- the layout: which box shows what ----------------
  // layout fills the boxes from box `start` on. until: a position after which
  // the text is as it was: a box past it that ends where it ended before
  // leaves the rest as they are.
  Flow.prototype.layout = function (start, until) {
    if (this.held || this.boxes.some(function (b) { return b.view.composing; })) { this.late = true; return; } // an input method is at work: refresh comes back here once it is done
    if (this.opened) { // measured closed, always
      var o = this.boxes.indexOf(this.opened);
      this.opened.el.removeAttribute('open'); this.opened.el.scrollTop = 0; this.opened = null; until = undefined;
      if (o >= 0) start = Math.min(start || 0, o);
    }
    var t0 = performance.now(), bs = this.boxes, size = this.state.doc.content.size, p = start > 0 ? bs[start - 1].to : 0, n = 0;
    this.small = false;
    // an empty text still needs a place to type
    for (var i = start || 0; i < bs.length; i++) {
      var b = bs[i], was = b.to;
      if (p < size || i === 0) b.el.removeAttribute('empty'); // the page may hide empty boxes: this one might not stay so
      if (p >= size && i > 0) { b.show(size, size); }
      else if (!b.drawn()) { b.show(p, p); } // a box the page doesn't draw takes no text
      else { var q = b.fill(p); b.show(p, q); p = q; n++; }
      var cs = getComputedStyle(b.el);
      b.w = b.el.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight); b.h = b.el.clientHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom);
      b.th = b.host.offsetHeight;
      b.el.toggleAttribute('empty', b.from >= b.to);
      if (until !== undefined && b.from >= until && b.to === was && i + 1 < bs.length && bs[i + 1].from === was) {
        for (i++; i < bs.length; i++) bs[i].show(bs[i].from, bs[i].to);
        p = Math.max.apply(null, bs.map(function (x) { return x.to; }));
        break;
      }
    }
    this.breaks = bs.map(function (x) { return x.to; });
    this.label();
    this.end = p; this.rest = size - p; // (an empty paragraph is a rest too, of no words)
    var grew = this.added;
    this.added = false;
    this.overset(size - p, grew);
    var to = this.lost && bs.length && document.activeElement === document.body && this.boxOf(this.state.selection.head);
    if (bs.length) this.lost = false;
    if (to) { this.active = to; focus(to); }
    if (this.beyond()) this.open();
    this.settle();
    if (!this.small) this.looks = 0;
    var ms = performance.now() - t0;
    this.stats.layouts++; this.stats.ms += ms; this.stats.last = ms; this.stats.boxes = n;
    this.changed();
  };
  // beyond: is someone at text that fits in no box? Then the last box scrolls
  // for as long as they are there: nobody types blind. (If the page draws a box at all.)
  Flow.prototype.beyond = function () {
    var a = this.active;
    return !!(this.rest && (this.pinned || a && (a.view.hasFocus() || ui.linking === this) && this.state.selection.head > this.end)) && this.boxes.some(function (b) { return b.drawn(); });
  };
  Flow.prototype.open = function () {
    var b = this.boxes.filter(function (x) { return x.drawn(); }).pop();
    if (!b) return;
    b.el.setAttribute('open', ''); this.opened = b; b.show(b.from, this.state.doc.content.size); b.th = b.host.offsetHeight;
    // Safari would go on writing where the text ended before
    if (b.view.hasFocus()) { getSelection().removeAllRanges(); focus(b); }
  };
  Flow.prototype.peek = function () { if (this.beyond() !== !!this.opened) this.layout(this.boxes.length - 1); };
  // overset: text that fits in no box. It is never lost, nor hidden without
  // a word: the last box says so, and a click goes to it.
  Flow.prototype.overset = function (left, grew) {
    var last = null, f = this;
    this.boxes.forEach(function (b) { if (b.drawn()) last = b; });
    this.boxes.forEach(function (b) { if (b !== last && b.badge) { b.badge.remove(); b.badge = null; b.el.removeAttribute('overset'); } });
    var was = this.over;
    this.over = left > 0 && last ? words(this.state.doc.textBetween(Math.min(last.to, this.state.doc.content.size), this.state.doc.content.size, ' ')) : 0;
    if (!last) { this.over = was; return; }
    if (this.over) {
      if (!last.badge) {
        last.badge = document.createElement('button'); last.badge.type = 'button'; last.badge.className = 'over';
        last.badge.title = 'This text does not fit in the boxes. Click to go to it.';
        last.badge.addEventListener('mousedown', function (e) { e.preventDefault(); });
        last.badge.addEventListener('click', function () { if (f.editable()) f.select(f.end + 1, f.end + 1, true); else f.pin(); });
        last.el.appendChild(last.badge);
      }
      last.badge.textContent = '+ ' + this.over + (this.over === 1 ? ' word' : ' words');
      last.el.setAttribute('overset', this.over);
    } else if (last.badge) { last.badge.remove(); last.badge = null; last.el.removeAttribute('overset'); }
    if (was !== this.over) this.tries = 0;
    // again when a box more changed nothing, but not for ever: it may have no room
    if (was !== this.over || this.over && grew && ++this.tries < 20) last.el.dispatchEvent(new CustomEvent('overset', { bubbles: true, detail: { flow: this.name, words: this.over } }));
  };
  function words(s) { var m = s.match(/\S+/g); return m ? m.length : 0; }
  // pin opens the text that fits nowhere for someone without a caret in it, until they click elsewhere
  Flow.prototype.pin = function () {
    var f = this;
    if (f.pinned) return;
    f.pinned = true; f.peek();
    addEventListener('pointerdown', function shut(e) { if (f.opened && f.opened.el.contains(e.target)) return; removeEventListener('pointerdown', shut, true); f.pinned = false; f.peek(); }, true);
  };

  // ---------------- the caret: one, in the box that shows it ----------------
  Flow.prototype.boxOf = function (pos, prefer) {
    if (prefer && prefer.from < prefer.to && pos >= prefer.from && pos <= prefer.to) return prefer;
    return this.boxes.find(function (b) { return pos >= b.from && pos < b.to; }) || this.boxes.filter(function (b) { return b.from < b.to || !b.from; }).pop() || null;
  };
  Flow.prototype.settle = function () {
    var a = this.active;
    if (this.beyond() !== !!this.opened) return this.peek(); // (the layout comes back here)
    if (a && a.view.hasFocus()) {
      var h = this.boxOf(this.state.selection.head, a);
      if (h && h !== a) { this.active = h; focus(h); }
    }
    this.paintSel();
  };
  Flow.prototype.reveal = function () {
    var b = this.active, r;
    if (!b || !b.view.hasFocus()) return;
    try { r = at(b, this.state.selection.head); } catch (e) { return; }
    // every scrolling element around the box, then the window
    for (var e = b.el; e; e = e.parentElement) {
      var top = e === document.scrollingElement, R = top ? { top: 0, bottom: innerHeight } : e.getBoundingClientRect(), pad = Math.min(80, (R.bottom - R.top) / 4);
      if (!top && (e.scrollHeight <= e.clientHeight + 1 || !/auto|scroll/.test(getComputedStyle(e).overflowY))) continue;
      var by = r.top < R.top + pad ? r.top - R.top - pad : r.bottom > R.bottom - pad ? r.bottom - R.bottom + pad : 0, was = e.scrollTop;
      if (by) { e.scrollTop += by; was -= e.scrollTop; r = { top: r.top + was, bottom: r.bottom + was }; }
    }
  };
  // the browser shows the selection in the box with the focus; in the others it is drawn as a highlight
  Flow.prototype.range = function (b, from, to) {
    from = Math.max(from, b.from); to = Math.min(to, b.to);
    if (from >= to) return null;
    try { var x = b.view.domAtPos(from, 1), y = b.view.domAtPos(to, -1), r = document.createRange(); r.setStart(x.node, x.offset); r.setEnd(y.node, y.offset); return r; } catch (e) { return null; }
  };
  Flow.prototype.ranges = function (from, to, skip) {
    var f = this;
    return this.boxes.map(function (b) { return b === skip ? null : f.range(b, from, to); }).filter(Boolean);
  };
  Flow.prototype.paintSel = function () {
    var s = this.state.selection, a = this.active, has = a && a.view.hasFocus();
    highlight(this, 'lt-sel', !s.empty && (has || ui.linking === this) ? this.ranges(s.from, s.to, has ? a : null) : []);
  };
  // In Safari a selection set along with the focus has no start: the next Shift+arrow would move either end.
  function focus(b) {
    b.view.focus();
    var g = getSelection();
    if (g.direction === 'none' && !g.isCollapsed) g.setBaseAndExtent(g.anchorNode, g.anchorOffset, g.focusNode, g.focusOffset);
  }
  Flow.prototype.select = function (anchor, head, scroll, box) { // box: the one to show the caret, where two could
    var d = this.state.doc, tr = this.state.tr.setSelection(PM.TextSelection.between(d.resolve(anchor), d.resolve(head)));
    this.apply(tr);
    var b = this.boxOf(this.state.selection.head, box);
    if (b) { this.active = b; focus(b); }
    this.peek(); this.paintSel();
    if (scroll) this.reveal();
    this.changed();
  };
  function lastPos(doc, b) { var $p = doc.resolve(b.to); return $p.depth ? b.to : PM.Selection.near($p, -1).to; }
  // lineEnd is where the letters of a box's last line end: before the line break it was cut at, if there is one
  function lineEnd(doc, b) { var l = lastPos(doc, b), $l = doc.resolve(l), o = $l.parentOffset; return o && $l.parent.isTextblock && $l.parent.textBetween(o - 1, o, null, '\n') === '\n' ? l - 1 : l; }
  function firstPos(doc, b) { var $p = doc.resolve(b.from); return $p.depth ? b.from : PM.Selection.near($p, 1).from; }
  // key moves the caret from box to box, which the browser can't: to it each box is an editor of its own
  Flow.prototype.key = function (b, e) {
    var s = this.state.selection, d = this.state.doc, h = s.head, k = e.key, me = this, i = this.boxes.indexOf(b), dir, to = null;
    if (b.view.composing || i < 0) return false;
    var mod = e.metaKey || e.ctrlKey, word = e.altKey || !MAC && e.ctrlKey;
    this.far = e.shiftKey && /^(Arrow|Home|End|Page)/.test(k) && !s.empty && (s.anchor < b.from || s.anchor > b.to); // (keepAnchor)
    // Safari says nothing of a Delete with nothing after the caret, in this box
    if ((k === 'Delete' || MAC && e.ctrlKey && k === 'd') && !e.metaKey && !e.shiftKey && h >= lineEnd(d, b) && this.erase(b, false, k === 'Delete' && word)) { e.preventDefault(); return true; }
    if (mod && !e.altKey && (k === 'End' || k === 'Home' || e.metaKey && (k === 'ArrowDown' || k === 'ArrowUp'))) {
      to = k === 'End' || k === 'ArrowDown' ? PM.Selection.atEnd(d).to : PM.Selection.atStart(d).from;
      e.preventDefault(); this.select(e.shiftKey ? s.anchor : to, to, true); return true;
    }
    if (mod && !(word && /^Arrow(Left|Right)$/.test(k))) return false;
    if (!s.empty && !e.shiftKey && this.wider(b) && /^Arrow/.test(k)) { // out of a selection over boxes: to its start or end
      to = k === 'ArrowLeft' || k === 'ArrowUp' ? s.from : s.to;
      e.preventDefault(); this.select(to, to, true); return true;
    }
    var first = firstPos(d, b), last = lastPos(d, b), $h = d.resolve(h), goes = null;
    if ((k === 'ArrowRight' || k === 'ArrowLeft') && (s.empty || e.shiftKey)) {
      dir = (k === 'ArrowRight') === (getComputedStyle(b.host).direction !== 'rtl') ? 1 : -1;
      to = step($h, dir, word);
      if (dir > 0 ? h < last && to <= last : h > first && to >= first) return false; // within the box (a word at its edge may go on in the other)
    } else if (!e.altKey && (k === 'ArrowDown' || k === 'ArrowUp')) {
      dir = k === 'ArrowDown' ? 1 : -1;
      var c = at(b, h), edge = at(b, dir > 0 ? last : first, dir > 0 ? -1 : 1);
      // is there another line of this box that way? (by the letters, as it may have columns, or be tilted)
      for (var l = h, y = c; dir > 0 ? l < last : l > first; ) {
        l += dir;
        var z = d.resolve(l).depth ? at(b, l, dir > 0 && l >= last ? -1 : 1) : null;
        if (!z || Math.abs(z.top - y.top) > (y.bottom - y.top) * .6 || Math.abs(z.left - y.left) > b.el.offsetWidth / 3) return false;
        y = z;
      }
      for (var j = i + dir; j >= 0 && j < this.boxes.length; j += dir) {
        var n = this.boxes[j];
        if (n.from >= n.to) continue;
        // the place in its first (last) line as far from the box's side as the caret was
        var want = n.el.getBoundingClientRect().left + c.left - b.el.getBoundingClientRect().left, end = dir > 0 ? lastPos(d, n) : firstPos(d, n), best = Infinity, x0 = null, way = 0;
        for (var q = dir > 0 ? firstPos(d, n) : lastPos(d, n); dir > 0 ? q <= end : q >= end; q += dir) {
          var x = at(n, q, dir > 0 ? 1 : -1).left, by = x0 === null ? 0 : x - x0;
          if (way && by * way < -5 || d.resolve(q).depth !== 1) break; // the line's end
          if (!way && Math.abs(by) > 0.5) way = by > 0 ? 1 : -1;
          if (Math.abs(x - want) < best) { best = Math.abs(x - want); to = q; }
          x0 = x;
        }
        if (to === null) { var past = PM.Selection.findFrom(d.resolve(dir > 0 ? n.from : n.to), dir, true); if (past) to = dir > 0 ? past.from : past.to; } // a rule is there: over it
        goes = n;
        break;
      }
    }
    if (to === null) return false;
    e.preventDefault();
    me.select(e.shiftKey ? s.anchor : to, to, true, goes);
    return true;
  };
  function step($p, dir, word) { // one character (or word) on, or into the next block
    if (dir > 0 ? $p.parentOffset < $p.parent.content.size : $p.parentOffset > 0) {
      if (word) return $p.pos + dir * (dir > 0 ? /^\s*\S*/ : /\S*\s*$/).exec($p.parent.textBetween(dir > 0 ? $p.parentOffset : 0, dir > 0 ? $p.parent.content.size : $p.parentOffset, null, '\n'))[0].length;
      var t = $p.parent.textBetween(0, $p.parent.content.size, null, '\n'), o = $p.parentOffset, c = GRAPHEMES ? GRAPHEMES.segment(t).containing(dir > 0 ? o : o - 1) : { index: dir > 0 ? o : o - 1, segment: ' ' }; // (an emoji may be many)
      return $p.pos + (dir > 0 ? c.index + c.segment.length : c.index) - o;
    }
    var s = PM.Selection.findFrom($p.doc.resolve(dir > 0 ? $p.after(1) : $p.before(1)), dir, true);
    return s ? (dir > 0 ? s.from : s.to) : null;
  }
  var GRAPHEMES = window.Intl && Intl.Segmenter ? new Intl.Segmenter() : null;
  // erase deletes the character (word) before or after the caret, if it is at an end of the box or goes over it.
  // (Browsers: Firefox takes the cut line's break along, Safari does nothing.)
  Flow.prototype.erase = function (b, back, word) {
    var s = this.state.selection, d = this.state.doc, $h = s.$head, to;
    if (!s.empty || !$h.parent.isTextblock || $h.parentOffset === (back ? 0 : $h.parent.content.size)) return false; // (between paragraphs it is the keymap's)
    to = step($h, back ? -1 : 1, word);
    if (Math.min($h.pos, to) > firstPos(d, b) && Math.max($h.pos, to) < lineEnd(d, b)) return false;
    this.dispatch(this.state.tr.delete(Math.min($h.pos, to), Math.max($h.pos, to)).scrollIntoView(), b);
    return true;
  };
  // wider: does the selection go over the box's ends? The browser knows only its part.
  Flow.prototype.wider = function (b) { var s = this.state.selection; return !s.empty && (s.from < b.from || s.to > b.to); };
  // input: every other way to change text, from phone keyboards, dictation, menus and Backspace alike.
  // The box's own editor does it, unless letters of another box are part of it.
  Flow.prototype.input = function (b, e) {
    var t = e.inputType, s = this.state.selection, del = /^delete/.test(t), tr = this.state.tr;
    if (b.view.composing || t === 'insertCompositionText' || !e.cancelable) return false;
    if (this.wider(b)) {
      if (del) tr.deleteSelection(); else if (t === 'insertText' || t === 'insertReplacementText') tr.insertText(e.data || e.dataTransfer && e.dataTransfer.getData('text/plain') || ''); else return false;
    } else if (/^(deleteContent|deleteWord)(Back|For)ward$/.test(t) && this.erase(b, /Backward$/.test(t), /Word/.test(t))) { e.preventDefault(); return true; }
    // at a line cut off from the next: Firefox would write over a code line's break, and after a break others write at the text's end
    else if (t === 'insertText' && e.data && s.empty && s.head >= lineEnd(this.state.doc, b) + (s.$head.parent.type.spec.code ? 0 : 1)) tr.insertText(e.data);
    else return false;
    e.preventDefault(); this.dispatch(tr.scrollIntoView(), b); return true;
  };
  // typing over a selection that goes over several boxes: the browser would replace only its part
  Flow.prototype.typeOver = function (b, e) {
    var s = this.state.selection;
    if (s.empty || s.from >= b.from && s.to <= b.to || !e.charCode || e.ctrlKey || e.metaKey) return false;
    this.dispatch(this.state.tr.insertText(String.fromCharCode(e.charCode)).scrollIntoView(), b);
    e.preventDefault();
    return true;
  };
  // press: a selection dragged (or shift-clicked) from one box into another
  Flow.prototype.press = function (b, e) {
    var f = this, s = this.state.selection;
    this.far = false;
    if (e.button !== 0) return false;
    if (e.shiftKey && this.active && this.active !== b) {
      var hit = b.view.posAtCoords({ left: e.clientX, top: e.clientY });
      if (!hit) return false;
      e.preventDefault(); this.select(s.anchor, clamp(hit.pos, b), false, b); return true;
    }
    var start = b.view.posAtCoords({ left: e.clientX, top: e.clientY }), over = null;
    function clamp(p, x) { return Math.max(x.from, Math.min(x.to, p)); }
    function move(ev) {
      if (!(ev.buttons & 1)) return up();
      var el = document.elementFromPoint(ev.clientX, ev.clientY), x = el && f.boxes.find(function (y) { return y.el.contains(el); });
      if (!start || !x || x === b && !over) return;
      if (x === b) { over = null; f.dragging = null; return; } // back where it began: the browser's again
      over = x; f.dragging = b;
      var hit = x.view.posAtCoords({ left: ev.clientX, top: ev.clientY });
      if (!hit) return;
      f.apply(f.state.tr.setSelection(PM.TextSelection.between(f.state.doc.resolve(clamp(start.pos, b)), f.state.doc.resolve(clamp(hit.pos, x)))));
      f.paintSel();
    }
    function up() {
      removeEventListener('mousemove', move, true); removeEventListener('mouseup', up, true);
      if (!over) return;
      var sel = f.state.selection;
      setTimeout(function () { f.dragging = null; f.select(sel.anchor, sel.head, false, over); }, 0);
    }
    addEventListener('mousemove', move, true); addEventListener('mouseup', up, true);
    return false;
  };

  // ---------------- edits, from here and from the others ----------------
  // apply: a new state, in every box, before any of it is measured. next: as applyTransaction made it
  Flow.prototype.apply = function (tr, next) {
    next = next || this.state.applyTransaction(tr);
    this.state = next.state;
    var size = this.state.doc.content.size, at = this.boxes.find(function (b) { return b.view.composing; }); // what an input method writes at the start of a box shows there, not in the one before
    next.transactions.forEach(function (t) {
      if (!t.docChanged) return;
      var start = at ? at.from : -1;
      this.boxes.forEach(function (b) { b.from = t.mapping.map(b.from, b.from && b !== at ? 1 : -1); b.to = t.mapping.map(b.to, b !== at && b.to === start ? -1 : 1); });
    }, this);
    this.boxes.forEach(function (b) { b.from = Math.min(size, b.from); b.to = Math.min(size, b.to); b.view.updateState(this.state); }, this);
  };
  Flow.prototype.dispatch = function (tr, b) {
    var c = this.core, mine = tr.docChanged && !tr.getMeta('live');
    if (mine && !this.editable()) return; // (a drop, a check box, the page's scripts)
    if (this.dragging && !tr.docChanged) return this.apply(this.state.tr); // the browser's own idea of a drag that left its box
    if (!tr.docChanged && tr.selectionSet && b && b.view.hasFocus()) tr = this.keepAnchor(tr, b);
    var next = this.state.applyTransaction(tr), ok = !mine || c.edit(tr, next.state.doc);
    var range = tr.docChanged && c.changedRange(tr);
    if (next.transactions.length > 1) range = { from: range.from, to: Infinity }; // the plugins changed more (nesting), after it
    this.apply(tr, next);
    if (!ok) this.render(true);
    if (tr.docChanged) this.relayout(range);
    else this.settle();
    if (tr.scrolledIntoView) this.reveal();
    if (tr.docChanged || tr.selectionSet) c.cursorSoon();
    this.changed();
  };
  // relayout starts a little before the change: a word fewer in one box may pull one back into the box before
  Flow.prototype.relayout = function (range) {
    var i = this.boxes.findIndex(function (b) { return b.to >= range.from; }), n = 0;
    if (range.from > range.to || i < 0) i = range.from > range.to ? 0 : Math.max(0, this.boxes.length - 1); // no range known: all. (No boxes: the page is changing)
    while (i > 0 && n < 2) { i--; if (this.boxes[i].from < this.boxes[i].to) n++; } // two that hold something
    this.layout(i, range.from > range.to ? undefined : range.to);
  };
  // the start of a selection made over several boxes is hidden in the box with
  // the focus, where the browser may report it a little off, or (far: by a key) at any place: it stays as it was
  Flow.prototype.keepAnchor = function (tr, b) {
    var was = this.state.selection.anchor, s = tr.selection;
    if (!this.far && (s.empty || was >= b.from && was <= b.to || s.anchor > b.from && s.anchor < b.to)) return tr;
    return tr.setSelection(PM.TextSelection.between(tr.doc.resolve(was), tr.doc.resolve(s.head)));
  };
  // refresh shows the text as it is now (core.redraw), once no input method is at work
  Flow.prototype.refresh = function () {
    if (this.boxes.some(function (b) { return b.view.composing; })) return;

    this.core.rebase(); this.render();
    if (this.late) { this.late = false; this.layout(0); }
  };
  Flow.prototype.render = function (all) {
    var tr = this.core.redraw(this.state, all);
    this.apply(tr);
    if (tr.docChanged) this.relayout(this.core.changedRange(tr)); else this.paintSel();
    this.changed();
  };
  Flow.prototype.index = function () { var S = this.sync; if (this.ixOf !== S.toks) { this.ix = this.core.tokenIndex(); this.ixOf = S.toks; } return this.ix; };
  Flow.prototype.carets = function (doc, a, b, out) { // others' carets within [a, b)
    var c = this.core, ix = this.index(), max = doc.content.size, last = b >= max;
    this.peers.forEach(function (p) {
      var x = c.posAfter(p.a, ix), h = c.posAfter(p.h, ix), color = c.colorOf(p.peer);
      if (x === null || h === null || x > max || h > max) return;
      var from = Math.max(a, Math.min(x, h)), to = Math.min(b, Math.max(x, h));
      if (from < to) out.push(PM.Decoration.inline(from, to, { style: 'background-color: ' + color.replace(')', ' / 0.2)') }));
      if (h >= a && (h < b || last)) out.push(PM.Decoration.widget(h, function () { return c.caret(p, color); }, { key: 'c' + p.peer + (p.name || '') + color, side: 1, ignoreSelection: true }));
    });
  };
  // goTo puts the caret where it was on the page before this one (shell.js), once the server's copy is in
  Flow.prototype.goTo = function (m) {
    this.want = this.sync.ready ? null : m;
    if (this.want || !this.editable() || !this.boxes.length) return;
    var a = this.core.posAfter(m.a, this.index()), h = this.core.posAfter(m.h, this.index());
    if (a === null || h === null) return;
    this.select(a, h, true);
    // Safari: the page can't take the focus until it is drawn as the one shown
    var f = this, b = this.active, n = 0;
    (function again() { if (b && !b.view.hasFocus() && f.active === b && n++ < 20) { b.view.focus(); setTimeout(again, 25); } })();
  };

  // ---------------- comments: on characters, so on whichever box shows them ----------------
  Flow.prototype.picked = function () { // the selection: the editor's, or for who only reads the browser's
    if (this.editable()) return this.focused || ui.linking === this ? this.state.selection : null;
    var s = getSelection(), r = s.rangeCount && s.getRangeAt(0);
    if (!r || r.collapsed) return null;
    var ps = this.boxes.filter(function (b) { return r.intersectsNode(b.host) && b.from < b.to; }).map(function (b) {
      try {
        return [b.host.contains(r.startContainer) ? Math.max(b.from, b.view.posAtDOM(r.startContainer, r.startOffset, 1)) : b.from,
          b.host.contains(r.endContainer) ? Math.min(b.to, b.view.posAtDOM(r.endContainer, r.endOffset, -1)) : b.to];
      } catch (e) { return [0, 0]; }
    }).filter(function (p) { return p[0] < p[1]; });
    return ps.length ? { from: Math.min.apply(null, ps.map(function (p) { return p[0]; })), to: Math.max.apply(null, ps.map(function (p) { return p[1]; })), empty: false } : null;
  };
  Flow.prototype.pick = function () { // as a thread's place: its first and last letter
    var s = this.picked(), S = this.sync;
    if (!s || s.empty) return null;
    var t = S.toks.filter(function (x) { return x.k === 'c' && x.pos >= s.from && x.end <= s.to; });
    while (t.length && /\s/.test(t[0].ch)) t.shift();
    while (t.length && /\s/.test(t[t.length - 1].ch)) t.pop();
    return t.length ? { a: t[0].id, b: t[t.length - 1].id, quote: LM.span(S.local, t[0].id, t[t.length - 1].id).text } : null;
  };
  // the threads on this flow, as the viewer has them: {id, flow, a, b, done, on}
  Flow.prototype.notes = function () { return notes.list.filter(function (n) { return n.flow === this.name; }, this); };
  Flow.prototype.where = function (n) { // a thread now: its words, and where they show
    var sp = LM.span(this.sync.local, n.a, n.b), ix = this.index();
    if (!sp || sp.first === null || !ix[sp.first] || !ix[sp.last]) return { gone: true, ranges: [] };
    var from = ix[sp.first].pos, to = ix[sp.last].end;
    return { first: sp.first, last: sp.last, from: from, to: to, text: sp.text, ranges: this.ranges(from, to) };
  };
  // ponytail: each thread reads the text from the start, on every change; an index of ids if many threads on a long text lag
  Flow.prototype.paintNotes = function () {
    var f = this, a = [], on = [], ends = [];
    this.notes().forEach(function (n) {
      var w = f.where(n);
      if (w.gone) return;
      if (!n.done) ends.push({ a: w.first, b: w.last });
      if (notes.show) (n.on ? on : a).push.apply(n.on ? on : a, w.ranges);
    });
    this.sync.threads = ends;
    highlight(this, 'lt-note', a); highlight(this, 'lt-note-on', on);
  };
  // hit: a click on words with a thread opens it, while the threads show; again, the next one on them
  Flow.prototype.hit = function (b, e) {
    var at = notes.show && getSelection().isCollapsed && b.view.posAtCoords({ left: e.clientX, top: e.clientY }), f = this;
    if (!at) return;
    var ns = this.notes().filter(function (n) { var w = f.where(n); return !w.gone && at.pos >= w.from && at.pos <= w.to; });
    if (ns.length) say({ t: 'open', id: ns[(ns.findIndex(function (n) { return n.on; }) + 1) % ns.length].id });
  };
  Flow.prototype.showNote = function (n, near) {
    var w = this.where(n);
    if (w.gone) return;
    if (!w.ranges.length && w.from >= this.end) { this.pin(); w = this.where(n); } // in text that fits nowhere
    var r = w.ranges[0], e = r && (r.startContainer.nodeType === 1 ? r.startContainer : r.startContainer.parentElement);
    if (e) e.scrollIntoView({ block: near ? 'nearest' : 'center', behavior: 'smooth' });
  };
  Flow.prototype.run = function (name) { // a command of the bar
    var f = this, b = this.active;
    if (!b || !this.editable()) return;
    this.core.cmd[name](this.state, function (tr) { f.dispatch(tr, b); }, b.view);
    b.view.focus();
  };
  Flow.prototype.changed = function () {
    var f = this;
    uiSoon();
    if (!this.tick) this.tick = requestAnimationFrame(function () { f.tick = 0; f.paintNotes(); });
  };

  // ================= the viewer around the frame =================
  var notes = { list: [], show: false };
  function all(fn) { return Object.keys(flows).map(function (k) { return fn(flows[k]); }); }
  function say(m) { m.__vitrine_l = 1; parent.postMessage(m, '*'); }
  addEventListener('message', function (e) {
    var m = e.data;
    if (!framed || e.source !== parent || !m || m.__vitrine_l !== 1 || m.t === 'ev' || m.t === 're') return; // (a flow's own: live_core.js)
    if (m.t === 'notes') { notes = { list: m.list, show: m.show }; all(function (f) { f.changed(); }); }
    else if (m.t === 'reveal') notes.list.forEach(function (n) { if (n.id === m.id && flows[n.flow]) flows[n.flow].showNote(n, m.near); });
    else if (m.t === 'park') park();
    else if (m.t === 'unpark') unpark();
    else if (m.t === 'caret' && flows[m.at]) flows[m.at].goTo(m);
  });
  // where the threads' words are, for those drawn beside them (place.js)
  (window.__vitrine_where = window.__vitrine_where || []).push(function (fn) {
    notes.list.forEach(function (n) {
      var w = flows[n.flow] && flows[n.flow].where(n);
      if (w && w.ranges.length) fn(n.id, w.ranges[0].getBoundingClientRect().top);
    });
  });
  // park: a new version of the page is ready to take this one's place. Not
  // while an edit is on its way to the server, or someone is typing: the
  // viewer asks again. Else nothing is written here any more, and it is told
  // where the caret is.
  function park() {
    var m = { t: 'parked', ok: true };
    all(function (f) {
      var S = f.sync, s = f.state.selection;
      if (S.pending.length || Date.now() - S.edited < 1200 || f.boxes.some(function (b) { return b.view.composing; })) m.ok = false;
      if (f.focused && f.active) { m.at = f.name; m.a = f.core.idBefore(s.anchor); m.h = f.core.idBefore(s.head); }
    });
    if (m.ok) all(function (f) { f.parked = true; f.had = f.focused; f.boxes.forEach(function (b) { f.may(b); }); });
    say(m);
  }
  function unpark() { // that version won't be shown after all
    all(function (f) {
      if (!f.parked) return;
      f.parked = false; f.boxes.forEach(function (b) { f.may(b); });
      if (f.had && f.active) f.active.view.focus();
    });
  }

  // ================= the bar over a selection, and messages =================
  // In an element of its own with a shadow root, so the page's styles and this bar's stay apart.
  var ui = { el: null, bar: null, link: null, msg: null, btns: {}, linking: null, down: false, said: '', saidT: 0 }, uiTick = 0;
  function uiSoon() { if (!uiTick) uiTick = requestAnimationFrame(function () { uiTick = 0; paintUI(); }); }
  var BUTTONS = [['strong', 'B', 'Bold (⌘B)'], ['em', 'I', 'Italic (⌘I)'], ['strike', 'S', 'Strikethrough'], ['code', '<>', 'Code (⌘E)'], ['link', '🔗', 'Link (⌘K)'], null,
    ['p', '¶', 'Text'], ['h1', 'H1', 'Heading 1'], ['h2', 'H2', 'Heading 2'], ['h3', 'H3', 'Heading 3'], null,
    ['bullet', '•', 'Bulleted list'], ['ordered', '1.', 'Numbered list'], ['check', '☑', 'Task list'], ['quote', '❝', 'Quote'], null,
    ['note', 'Comment', 'Comment on the selected text']];
  var MAC = /Mac|iP/.test(navigator.platform);
  function makeUI() {
    var el = ui.el = document.createElement('vitrine-bar'), root = el.attachShadow({ mode: 'open' });
    el.style.cssText = 'all: initial; position: fixed; inset: 0; z-index: 2147483646; pointer-events: none;';
    root.innerHTML = '<style>' +
      '.bar, .msg { position: absolute; pointer-events: auto; background: #1f2328; color: #fff; border-radius: 8px; box-shadow: 0 4px 18px rgb(0 0 0 / .3); font: 13px/1.4 system-ui, sans-serif; }' +
      '.bar { display: flex; flex-wrap: wrap; align-items: center; gap: 1px; padding: 4px; max-width: calc(100vw - 16px); box-sizing: border-box; }' +
      '[hidden] { display: none !important; }' +
      'button { min-width: 28px; height: 28px; padding: 0 6px; border: 0; border-radius: 5px; background: none; color: inherit; font: 600 13px/1 system-ui, sans-serif; cursor: pointer; }' +
      'button:hover { background: rgb(255 255 255 / .16); } button:focus-visible, input:focus-visible { outline: 2px solid #6cb6ff; outline-offset: -2px; } button[aria-pressed=true] { background: #2f6fed; }' +
      '.b-em { font-style: italic; } .b-strike { text-decoration: line-through; } .b-code { font-family: ui-monospace, Menlo, monospace; }' +
      'i { width: 1px; height: 18px; margin: 0 4px; background: rgb(255 255 255 / .25); }' +
      'input { width: 260px; height: 28px; box-sizing: border-box; padding: 0 8px; border: 0; border-radius: 5px; background: #fff; color: #000; font: 13px system-ui, sans-serif; }' +
      '.msg { left: 50%; bottom: 14px; transform: translateX(-50%); padding: 8px 14px; max-width: 80vw; }' +
      '@media (pointer: coarse) { button { min-width: 38px; height: 38px; } } @media print { .bar, .msg { display: none; } }' +
      '</style><div class="bar" role="toolbar" aria-label="Format the text" hidden></div><div class="msg" role="status" hidden></div>';
    ui.bar = root.querySelector('.bar'); ui.msg = root.querySelector('.msg');
    // the selection stays where it is while the bar is pressed
    ui.bar.addEventListener('mousedown', function (e) { if (e.target !== ui.link) e.preventDefault(); });
    ['keydown', 'keypress', 'keyup'].forEach(function (t) { el.addEventListener(t, function (e) { e.stopPropagation(); }); }); // no more the page's than a box's (Box)
    BUTTONS.forEach(function (b) {
      if (!b) return ui.bar.appendChild(document.createElement('i'));
      var x = ui.btns[b[0]] = document.createElement('button');
      x.type = 'button'; x.textContent = b[1]; x.title = MAC ? b[2] : b[2].replace('⌘', 'Ctrl+'); x.setAttribute('aria-label', x.title); x.className = 'b-' + b[0];
      x.addEventListener('click', function () {
        var f = ui.flow;
        if (!f) return;
        if (b[0] === 'note') note(f); else if (b[0] === 'link') linkBox(f); else f.run(b[0]);
      });
      ui.bar.appendChild(x);
    });
    var inp = ui.link = document.createElement('input');
    inp.type = 'url'; inp.placeholder = 'https://… (empty: no link)'; inp.setAttribute('aria-label', 'Link to'); inp.hidden = true;
    inp.addEventListener('keydown', function (e) {
      var f = ui.linking;
      if (!f || e.key !== 'Enter' && e.key !== 'Escape') return;
      e.preventDefault();
      if (e.key === 'Enter' && !f.core.setLink(f.state, function (tr) { f.dispatch(tr, f.active); }, inp.value)) { inp.setCustomValidity('An http, https or mailto link'); inp.reportValidity(); return; }
      ui.linking = null;
      if (f.active) f.active.view.focus();
      uiSoon();
    });
    inp.addEventListener('input', function () { inp.setCustomValidity(''); });
    inp.addEventListener('blur', function () { if (ui.linking) { var f = ui.linking; ui.linking = null; f.peek(); f.paintSel(); uiSoon(); } });
    ui.bar.appendChild(inp);
    document.documentElement.appendChild(el);
  }
  function linkBox(f) {
    if (!f.editable() || f.state.selection.empty) return;
    ui.flow = f; ui.linking = f;
    paintUI();
    ui.link.value = f.core.linkAt(f.state); ui.link.focus(); ui.link.select();
    f.paintSel();
  }
  // note: the viewer asks for the words of a comment, in its own page, where this page's scripts can't write them
  function note(f) {
    var p = mayNote(f) && f.pick();
    if (p) say({ t: 'note', at: f.name, a: p.a, b: p.b, quote: p.quote });
  }
  function mayNote(f) { return !!f.sync.me && f.sync.ready && f.sync.level !== 'view'; }
  function warn(msg) { ui.said = msg; clearTimeout(ui.saidT); ui.saidT = setTimeout(function () { ui.said = ''; uiSoon(); }, 8000); uiSoon(); }
  // the bar shows over selected words, for who may do something with them
  function paintUI() {
    var f = null, s = null, unsent = 0, kept = true;
    all(function (x) {
      var p = x.picked();
      if (!f && p && !p.empty && (x.editable() || mayNote(x))) { f = x; s = p; }
      if (!x.sync.connected) { unsent += x.sync.pending.length; kept = kept && x.sync.kept; }
    });
    var msg = unsent ? 'Offline: ' + (unsent === 1 ? 'an edit is' : unsent + ' edits are') + ' not sent yet, ' + (kept ? 'and kept on this device' : 'and NOT kept on this device (no room)') : ui.said;
    ui.flow = f;
    var rs = f && !ui.down && !ui.drag && (ui.linking || !f.dragging) ? f.ranges(s.from, s.to) : [], rect = null;
    rs.forEach(function (r) {
      var b = r.getBoundingClientRect(); // of the box with the caret, else the first one in sight
      if ((b.width || b.height) && b.bottom > 0 && b.top < innerHeight && (!rect || f.active && f.active.host.contains(r.startContainer))) rect = b;
    });
    if (!ui.el) { if (!rect && !msg) return; makeUI(); }
    else if (!ui.el.isConnected) document.documentElement.appendChild(ui.el); // the page emptied the document
    if (ui.msg.textContent !== msg) ui.msg.textContent = msg;
    ui.msg.hidden = !msg;
    ui.bar.hidden = !rect;
    if (!rect) return;
    var edit = f.editable(), on = edit ? f.core.kinds(f.state) : {}, linking = ui.linking === f;
    [].forEach.call(ui.bar.children, function (x) { if (x !== ui.link) x.hidden = linking || !edit; });
    BUTTONS.forEach(function (b) { if (b && b[0] in on) ui.btns[b[0]].setAttribute('aria-pressed', String(on[b[0]])); });
    ui.btns.note.hidden = linking || !mayNote(f);
    ui.link.hidden = !linking;
    var w = ui.bar.offsetWidth, h = ui.bar.offsetHeight, below = matchMedia('(pointer: coarse)').matches; // (a phone's own menu is above)
    var top = below || rect.top - h - 8 < 4 ? rect.bottom + (below ? 28 : 8) : rect.top - h - 8;
    ui.bar.style.left = Math.max(8, Math.min(innerWidth - w - 8, rect.left + rect.width / 2 - w / 2)) + 'px';
    ui.bar.style.top = Math.max(8, Math.min(innerHeight - h - 8, top)) + 'px';
  }
  addEventListener('pointerdown', function (e) { if (e.target !== ui.el) { ui.down = true; uiSoon(); } }, true);
  ['pointerup', 'pointercancel'].forEach(function (t) { addEventListener(t, function () { ui.down = false; setTimeout(uiSoon, 0); }, true); });
  // (words being dragged may be dropped on what the bar would cover)
  [['dragstart', true], ['dragend', false], ['drop', false], ['pointerdown', false]].forEach(function (x) { addEventListener(x[0], function () { ui.drag = x[1]; uiSoon(); }, true); });
  document.addEventListener('selectionchange', function () { if (!ui.linking) uiSoon(); });
  addEventListener('scroll', function () { if (ui.el) uiSoon(); }, true);
  addEventListener('resize', function () { if (ui.el) uiSoon(); });

  // ================= the element =================
  class LiveText extends HTMLElement {
    static get observedAttributes() { return ['flow', 'order']; }
    connectedCallback() {
      var name = this.getAttribute('flow') || 'text';
      this._flow = flows[name] || (flows[name] = new Flow(name, Object.hasOwn(FIRST, name) ? FIRST[name] : null));
      this._flow.attach(this);
    }
    disconnectedCallback() { if (this._flow) { this._flow.detach(this); this._flow = null; } }
    attributeChangedCallback() { if (this._flow) { this.disconnectedCallback(); this.connectedCallback(); } }
  }
  window.__flows = flows; // for tests
  var st = document.createElement('style'); st.textContent = CSS_TEXT; document.head.prepend(st);
  // once the page is read whole: a box's own elements come before its text, and are in by then
  function define() { customElements.define('live-text', LiveText); }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', define); else define();
})();
