/* vitrine live documents: the editor, inside the sandboxed frame.

   The text itself, the edits and the talk with the server are in
   web/live_core.js. This is the page around them: the one editor, its
   toolbar, others' cursors, comments and embeds. */
(function () {
  'use strict';
  var PM = window.PM, LM = window.LiveModel;
  var docEl = document.getElementById('doc'), bar = document.getElementById('lbar');
  var core = LiveCore({
    init: makeBar,
    show: function () { if (view) refresh(); else { core.rebase(); startEditor(); } },
    may: function () { if (view) view.setProps({}); paintBar(); },
    status: setStatus, warn: warn, peers: setPeers, joined: runEmbeds,
    selection: function () { return view && view.state.selection; },
    gone: function () { warn('This document was deleted.'); }
  });
  var sync = core.sync, schema = core.schema, N = schema.nodes, cmd = core.cmd;
  window.__live = { sync: sync, view: function () { return view; },
    hash: function () { return core.send({ op: 'live.hash', rev: sync.rev, hash: LM.hash(sync.conf) }); } };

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
      state: PM.EditorState.create({ doc: core.build(LM.blocks(sync.local)), plugins: plugins() }),
      editable: function () { return sync.canEdit && sync.ready; },
      dispatchTransaction: dispatch,
      nodeViews: { code_block: embedView },
      transformPasted: function (sl) { return ownEmbeds(core.pasted(sl)); },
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
    sync.toks = core.modelTokens(LM.blocks(sync.local));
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
    if (tr.docChanged && !tr.getMeta('live') && !core.edit(tr, st.doc)) render(true);
    if (tr.docChanged || tr.selectionSet) core.cursorSoon();
    // every change to the editor, others' cursors too, may redraw the text the highlights are on,
    // or none (a word replaced by the same word): where the threads are is worked out again
    if (notes) notes.repaint();
    paintBar();
  }

  // refresh shows local as it is now; render, only changing the editor (core.redraw)
  function refresh() {
    if (view.composing) { stale = true; return; }
    stale = false;
    core.rebase();
    render();
  }
  function render(all) {
    if (view.composing) { stale = true; return; }
    view.dispatch(core.redraw(view.state, all).setMeta(cursorKey, sync.peers)); // positions of others' cursors move too
  }

  // ---------------- others' cursors ----------------
  // ponytail: rebuilt on every change, O(document); cache by doc and peers if big documents lag
  function cursorDecos(doc, peers) {
    if (!peers || !peers.length || !sync.local) return PM.DecorationSet.empty;
    var ix = core.tokenIndex(), decos = [], max = doc.content.size;
    peers.forEach(function (p) {
      var a = core.posAfter(p.a, ix), h = core.posAfter(p.h, ix);
      if (a === null || h === null) return;
      a = Math.min(a, max); h = Math.min(h, max);
      var color = core.colorOf(p.peer), from = Math.min(a, h), to = Math.max(a, h);
      if (from < to) decos.push(PM.Decoration.inline(from, to, { 'class': 'rsel', style: 'background-color:' + color.replace(')', ' / 0.18)') }));
      decos.push(PM.Decoration.widget(h, function () { return core.caret(p, color); }, { key: 'c' + p.peer + (p.name || '') + color, side: 1, ignoreSelection: true }));
    });
    return PM.DecorationSet.create(doc, decos);
  }
  function setPeers(peers) {
    sync.peers = peers;
    if (!view) return;
    if (view.composing) stale = true;
    else view.dispatch(view.state.tr.setMeta(cursorKey, sync.peers).setMeta('live', true));
  }

  // ---------------- comments (web/comments.js draws them) ----------------
  // A thread is on its words' first and last character (a, b). Characters
  // keep their ids for good, so it follows its words wherever edits move
  // them. Its words are what lies between the two now: text typed in between
  // is in them, deleted text is not, and with none left they are gone.
  var notes = null;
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
    if (!xs.length) { sync.threads = []; return []; } // nothing to place: no index built (review round 3)
    var ix = core.tokenIndex(), ends = [];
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
    sync.threads = ends;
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

  // ---------------- the editor's parts ----------------
  function plugins() {
    return [
      core.rules(),
      core.keys({
        'Mod-k': function () { linkBox(); return true; },
        'ArrowUp': PM.chainCommands(intoEmbed('up', -1), outOfEmbed('up', -1)), 'ArrowLeft': PM.chainCommands(intoEmbed('left', -1), outOfEmbed('left', -1)),
        'ArrowDown': PM.chainCommands(intoEmbed('down', 1), outOfEmbed('down', 1)), 'ArrowRight': PM.chainCommands(intoEmbed('right', 1), outOfEmbed('right', 1))
      }),
      PM.keymap(baseKeys()),
      PM.history(), PM.dropCursor(), PM.gapCursor(),
      new PM.Plugin({ props: { decorations: function (state) { return core.listDecos(state.doc); } } }),
      new PM.Plugin({ props: { decorations: embedDecos } }),
      core.nesting(),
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
      if (!core.setLink(view.state, view.dispatch, linkIn.value)) { linkIn.setCustomValidity('An http, https or mailto link'); linkIn.reportValidity(); return; }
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
    linkIn.value = core.linkAt(view.state); linkIn.hidden = false; linkIn.focus(); linkIn.select();
  }
  function paintBar() {
    bar.hidden = !sync.canEdit;
    if (!view || bar.hidden) return;
    var st = view.state, node = st.selection.$from.parent, on = core.kinds(st);
    on.embed = isEmbed(node) && node.attrs.lang === 'embed';
    on.codeblock = on.codeblock && !on.embed;
    for (var k in on) btns[k].classList.toggle('on', on[k]);
    btns.undo.disabled = !PM.undoDepth(st); btns.redo.disabled = !PM.redoDepth(st);
  }
  function setStatus() {
    if (!status) return;
    var n = sync.pending.length;
    status.textContent = !sync.connected ? (n ? 'Offline · ' + n + ' unsent, ' + (sync.kept ? 'kept on this device' : 'NOT kept on this device (no room)') : 'Offline') : n ? 'Saving…' : 'Saved';
    status.className = 'status' + (sync.connected ? '' : ' off');
  }
  function warn(msg) { if (status) { status.textContent = msg; status.className = 'status off'; } }

  // where the reader is, as md.js says it: the shell's "current view" for a thumbnail
  var posT = 0;
  addEventListener('scroll', function () {
    if (!posT) posT = setTimeout(function () { posT = 0; parent.postMessage({ __vitrine_md: 1, y: Math.round(scrollY), a: '', i: 0, o: 0 }, '*'); }, 200);
  });

  core.start();
})();
