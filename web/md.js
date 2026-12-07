/* vitrine markdown renderer: progressive touches on the server-rendered document. */
(function () {
  'use strict';
  var doc = document.getElementById('doc');
  // pinned, and checked against these hashes before they run
  var LIBS = {
    mermaid: ['https://cdn.jsdelivr.net/npm/mermaid@11.17.2/dist/mermaid.min.js',
      'sha384-EOXBFmc3gx5mb+vn0vPvvGqACToJD24hhacX5Yx+8NUUQrHIle/Qi5Bg9o3zKwW2'],
    hljs: ['https://cdn.jsdelivr.net/npm/@highlightjs/cdn-assets@11.12.0/highlight.min.js',
      'sha384-wjfDDhOPPdjtva8vWBhWeVprSpmxisEu5aYT3q1JyACqXpdKpo3PWZTMVq24MBix']
  };
  function lib(name) {
    return new Promise(function (res, rej) {
      if (window[name]) return res(window[name]);
      var s = document.createElement('script');
      s.src = LIBS[name][0]; s.integrity = LIBS[name][1]; s.crossOrigin = 'anonymous';
      s.onload = function () { window[name] ? res(window[name]) : rej(new Error(name)); };
      s.onerror = rej;
      document.head.appendChild(s);
    });
  }
  var dark = window.matchMedia && matchMedia('(prefers-color-scheme: dark)').matches;
  var repaint = function () { }; // comments: their highlights after the text's nodes change

  // links open in a new tab through the viewer around this frame (the
  // sandbox has no popups); in-page anchors stay
  document.addEventListener('click', function (e) {
    if (e.defaultPrevented || e.button !== 0 || !e.target.closest) return;
    var a = e.target.closest('a[href]');
    if (!a) return;
    var h = a.getAttribute('href');
    if (!h || h.charAt(0) === '#') return;
    e.preventDefault();
    try { parent.postMessage({ __vitrine_open: 1, url: a.href }, '*'); } catch (x) { }
  });

  // wide tables scroll on their own instead of widening the page
  doc.querySelectorAll('table').forEach(function (t) {
    if (t.parentNode.classList && t.parentNode.classList.contains('table-wrap')) return;
    var w = document.createElement('div'); w.className = 'table-wrap';
    t.parentNode.insertBefore(w, t); w.appendChild(t);
  });

  // heading anchors + contents
  var heads = [].slice.call(doc.querySelectorAll('h1[id], h2[id], h3[id], h4[id]'));
  heads.forEach(function (h) {
    var a = document.createElement('a'); a.className = 'anchor'; a.href = '#' + h.id; a.textContent = '#';
    a.setAttribute('data-vskip', ''); // not the document's text (see textIndex)
    a.setAttribute('aria-label', 'Link to this section');
    h.insertBefore(a, h.firstChild);
  });
  var tocHeads = heads.filter(function (h) { return h.tagName === 'H2' || h.tagName === 'H3'; });
  if (tocHeads.length >= 3) {
    var toc = document.getElementById('toc');
    var b = document.createElement('b'); b.textContent = 'Contents'; toc.appendChild(b);
    var links = new Map();
    tocHeads.forEach(function (h) {
      var a = document.createElement('a'); a.href = '#' + h.id; a.className = h.tagName === 'H3' ? 'l3' : 'l2';
      a.textContent = h.textContent.replace(/^#/, '').trim();
      toc.appendChild(a); links.set(h, a);
    });
    toc.hidden = false; document.body.classList.add('has-toc');
    var cur = null;
    var mark = function () {
      var y = window.scrollY + 80, on = tocHeads[0];
      for (var i = 0; i < tocHeads.length; i++) { if (tocHeads[i].offsetTop <= y) on = tocHeads[i]; else break; }
      if (on !== cur) { if (cur) links.get(cur).classList.remove('on'); cur = on; links.get(on).classList.add('on'); }
    };
    window.addEventListener('scroll', mark, { passive: true }); mark();
  }

  // keep the reader's place across live reloads. The shell hands back
  // ?va=<heading id>&vi=<blocks after it>&vo=<px into that block>&vy=<y>:
  // the block at the top of the viewport, located from the nearest heading
  // so edits elsewhere don't move it. The browser's scroll anchoring then
  // absorbs diagrams that grow after load.
  var top = function (el) { return el.getBoundingClientRect().top + window.scrollY; };
  var isHead = function (el) { return /^H[1-6]$/.test(el.tagName) && el.id; };
  var q = new URLSearchParams(location.search);
  if (q.has('vy') && !location.hash) {
    var target = function () {
      var el = q.get('va') && document.getElementById(q.get('va'));
      if (!el || el.parentNode !== doc) return +q.get('vy');
      for (var n = +q.get('vi') || 0; n > 0 && el.nextElementSibling; n--) el = el.nextElementSibling;
      return top(el) + (+q.get('vo') || 0);
    };
    var go = function () { window.scrollTo(0, Math.max(0, Math.round(target()))); };
    go(); window.addEventListener('load', go);
  }
  var postT = 0;
  window.addEventListener('scroll', function () {
    if (postT) return;
    postT = setTimeout(function () {
      postT = 0;
      var y = window.scrollY, b = doc.firstElementChild;
      while (b && b.nextElementSibling && top(b) + b.offsetHeight <= y) b = b.nextElementSibling;
      var msg = { __vitrine_md: 1, y: Math.round(y), a: '', i: 0, o: 0 };
      if (b) {
        var h = b, i = 0;
        while (h && !isHead(h)) { h = h.previousElementSibling; i++; }
        if (h) { msg.a = h.id; msg.i = i; msg.o = Math.round(y - top(b)); }
      }
      try { parent.postMessage(msg, '*'); } catch (e) { }
    }, 150);
  }, { passive: true });

  // diagrams
  var mer = [].slice.call(doc.querySelectorAll('pre > code.language-mermaid'));
  if (mer.length) {
    var nodes = mer.map(function (c) {
      var d = document.createElement('div'); d.className = 'mermaid'; d.textContent = c.textContent; d.setAttribute('data-vskip', '');
      d._pre = c.parentNode; c.parentNode.replaceWith(d); return d;
    });
    lib('mermaid').then(function (mermaid) {
      mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: dark ? 'dark' : 'default' });
      return mermaid.run({ nodes: nodes, suppressErrors: true });
    }).catch(function () {
      nodes.forEach(function (d) { if (!d.querySelector('svg')) d.replaceWith(d._pre); });
    }).then(function () { repaint(); });
  }

  // code highlighting
  var code = [].slice.call(doc.querySelectorAll('pre > code[class*="language-"]'));
  if (code.length) {
    lib('hljs').then(function (hljs) {
      hljs.configure({ ignoreUnescapedHTML: true });
      code.forEach(function (c) {
        var lang = (/language-([\w+#-]+)/.exec(c.className) || [])[1];
        if (lang && hljs.getLanguage(lang)) hljs.highlightElement(c);
      });
      repaint();
    }).catch(function () { });
  }

  if (parent !== window) comments();

  // ---------------- comments ----------------
  // The viewer around this frame (web/static/shell.js) holds the threads and
  // talks to the server; this frame has no network, so they speak over
  // postMessage. The server places each thread as a span of this version's
  // text (docMap in doctext.go, which must match textIndex here to the
  // UTF-16 unit). This draws them: a highlight on the words and a card in the
  // margin, or on a narrow screen the open thread in a sheet at the bottom.
  // Resolved threads stay hidden unless the reader asks for them.
  function comments() {
    // shown: the threads on screen; done: resolved ones are shown too; edit: {id, text} of a comment being changed
    var C = { list: null, me: '', name: '', mod: false, active: '', draft: null, sel: null, shown: [], done: false, edit: null };
    var layer, addBtn, resBtn, draftCard = null, cards = new Map(), refs = {}, refN = 0, busy = false, rafT = 0;
    var ICON = {
      add: '<path d="M4 5h16v11H9l-5 4zM12 8v5M9.5 10.5h5"/>',
      resolve: '<path d="M5 12.5l4.5 4.5L19 7.5"/>',
      reopen: '<path d="M4 12a8 8 0 1 0 2.34-5.66M4 4v5h5"/>',
      edit: '<path d="M4 20h4L19 9l-4-4L4 16v4zM14 6l4 4"/>',
      trash: '<path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13"/>',
      close: '<path d="M6 6l12 12M18 6L6 18"/>'
    };
    function svg(n) {
      return '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">' + ICON[n] + '</svg>';
    }
    function el(tag, cls, kids) {
      var e = document.createElement(tag);
      if (cls) e.className = cls;
      if (typeof kids === 'string') e.textContent = kids;
      else (kids || []).forEach(function (k) { if (k) e.appendChild(k); });
      return e;
    }
    function send(m, cb) {
      m.__vitrine_c = 1;
      if (cb) { m.ref = ++refN; refs[m.ref] = cb; }
      try { parent.postMessage(m, '*'); } catch (e) { }
    }
    window.addEventListener('message', function (e) {
      var m = e.data;
      if (e.source !== parent || !m || m.__vitrine_c !== 1) return;
      if (m.t === 'comments' && Array.isArray(m.list)) {
        if (!C.list) { setup(); C.done = !!m.resolved; }
        C.list = m.list; C.me = m.me.id; C.name = m.me.name; C.mod = !!m.mod;
        render();
      } else if (m.t === 'done' && refs[m.ref]) {
        var cb = refs[m.ref]; delete refs[m.ref]; cb(m);
      }
    });
    send({ t: 'ready' });

    // The document's text, as docText builds it on the server: text nodes in
    // order (minus what this script added and diagram sources), each run of
    // HTML whitespace one space, none at either end. at[i] / ni[i]: where
    // character i of text is (offset, index into nodes).
    function textIndex() {
      var nodes = [], starts = [], at = [], ni = [], text = '', sp = true;
      var w = document.createTreeWalker(doc, NodeFilter.SHOW_TEXT, { acceptNode: function (n) {
        return n.parentElement.closest('[data-vskip], code.language-mermaid') ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT;
      } });
      for (var n; (n = w.nextNode());) {
        var k = nodes.length, d = n.data, out = '';
        nodes.push(n); starts.push(text.length);
        for (var i = 0; i < d.length; i++) {
          var c = d.charCodeAt(i);
          if (c === 32 || c === 9 || c === 10 || c === 12 || c === 13) {
            if (sp) continue;
            out += ' '; sp = true;
          } else { out += d.charAt(i); sp = false; }
          at.push(i); ni.push(k);
        }
        text += out;
      }
      if (sp && text) { text = text.slice(0, -1); at.pop(); ni.pop(); }
      return { text: text, nodes: nodes, starts: starts, at: at, ni: ni };
    }
    // offsetOf: where a DOM boundary falls in the text
    function offsetOf(ix, node, off) {
      var k = ix.nodes.indexOf(node);
      if (k < 0) { // an element's boundary, or text left out: the first text after it
        var r = document.createRange(); r.setStart(node, off);
        for (k = 0; k < ix.nodes.length && r.comparePoint(ix.nodes[k], 0) < 0; k++);
        off = 0;
      }
      var j = k < ix.nodes.length ? ix.starts[k] : ix.text.length;
      while (j < ix.text.length && ix.ni[j] === k && ix.at[j] < off) j++;
      return j;
    }
    function rangeOf(ix, s, e) {
      if (!(s >= 0 && e > s && e <= ix.text.length)) return null;
      var r = document.createRange();
      r.setStart(ix.nodes[ix.ni[s]], ix.at[s]);
      r.setEnd(ix.nodes[ix.ni[e - 1]], ix.at[e - 1] + 1);
      return r;
    }
    function fromSelection() {
      var s = getSelection(), r = s.rangeCount && s.getRangeAt(0);
      if (!r || r.collapsed || !doc.contains(r.commonAncestorContainer)) return null;
      var ix = textIndex(), a = offsetOf(ix, r.startContainer, r.startOffset), b = offsetOf(ix, r.endContainer, r.endOffset);
      while (a < b && ix.text.charAt(a) === ' ') a++;
      while (b > a && ix.text.charAt(b - 1) === ' ') b--;
      return b > a ? { start: a, end: b, quote: ix.text.slice(a, b) } : null;
    }

    function setup() {
      layer = el('div'); layer.id = 'vc';
      addBtn = el('button', 'vc-add'); addBtn.type = 'button'; addBtn.hidden = true;
      addBtn.innerHTML = svg('add') + '<span>Comment</span>';
      addBtn.title = 'Comment on the selected text (' + (/Mac|iP/.test(navigator.platform) ? '⌘⌥M' : 'Ctrl+Alt+M') + ')';
      addBtn.addEventListener('mousedown', function (e) { e.preventDefault(); }); // keep the selection
      addBtn.addEventListener('click', startDraft);
      // show or hide resolved threads; the viewer remembers the choice for the next versions
      resBtn = el('button', 'vc-res'); resBtn.type = 'button'; resBtn.hidden = true;
      resBtn.innerHTML = svg('resolve') + '<span></span>';
      resBtn.addEventListener('click', function () { C.done = !C.done; send({ t: 'show', resolved: C.done }); render(); });
      layer.append(addBtn, resBtn);
      document.body.appendChild(layer);
      var down = false, selT = 0;
      document.addEventListener('pointerdown', function (e) { if (!layer.contains(e.target)) down = true; });
      document.addEventListener('pointerup', function () { down = false; clearTimeout(selT); selT = setTimeout(offer, 10); });
      document.addEventListener('selectionchange', function () {
        clearTimeout(selT); selT = setTimeout(function () { if (!down) offer(); }, 200);
      });
      // a click on highlighted words opens their thread; anywhere else closes it
      document.addEventListener('click', function (e) {
        if (layer.contains(e.target) || !getSelection().isCollapsed) return;
        var hit = '';
        C.shown.forEach(function (t) { if (!hit && t.range && within(t.range, e.clientX, e.clientY)) hit = t.root.id; });
        if (hit !== C.active) activate(hit);
      });
      document.addEventListener('keydown', function (e) {
        if (e.key === 'Escape' && C.active) activate('');
        else if ((e.metaKey || e.ctrlKey) && e.altKey && e.code === 'KeyM') { e.preventDefault(); offer(); startDraft(); }
      });
      repaint = later;
      new ResizeObserver(later).observe(doc);
      window.addEventListener('resize', later);
    }
    function later() { if (!rafT) rafT = requestAnimationFrame(function () { rafT = 0; paint(); }); }
    function within(r, x, y) {
      return [].some.call(r.getClientRects(), function (b) { return x >= b.left && x <= b.right && y >= b.top && y <= b.bottom; });
    }
    function activate(id) {
      C.active = id; render();
      var t = C.shown.filter(function (t) { return t.root.id === id; })[0];
      if (t && t.range) reveal(t.range, cards.get(id).el);
    }
    // on a narrow screen the thread covers the bottom of the page: keep its words above it
    function reveal(r, card) {
      if (!document.body.classList.contains('vc-sheet')) return;
      var b = r.getBoundingClientRect(), room = innerHeight - card.offsetHeight - 16;
      if (b.bottom > room || b.top < 0) window.scrollBy(0, b.top < 0 ? b.top - 16 : b.bottom - room);
    }

    // the "Comment" button: in the margin beside the selection, or under it where there is no margin
    function offer() {
      var a = !C.draft && fromSelection();
      C.sel = a || null;
      var rs = a && getSelection().getRangeAt(0).getClientRects();
      if (!rs || !rs.length) { addBtn.hidden = true; return; }
      addBtn.hidden = false;
      var d = doc.getBoundingClientRect(), first = rs[0], last = rs[rs.length - 1], x, y;
      if (d.right + addBtn.offsetWidth + 16 <= innerWidth && !matchMedia('(pointer: coarse)').matches) { x = d.right; y = first.top; }
      else { x = last.right - addBtn.offsetWidth / 2; y = last.bottom + 8; }
      addBtn.style.left = (Math.max(8, Math.min(x, innerWidth - addBtn.offsetWidth - 8)) + scrollX) + 'px';
      addBtn.style.top = (y + scrollY) + 'px';
    }
    function startDraft() {
      var a = C.sel || fromSelection();
      if (!a || C.draft) return;
      C.draft = a; C.sel = null; C.active = ''; addBtn.hidden = true;
      getSelection().removeAllRanges();
      draftCard = el('div', 'vc-card on vc-draft', [head(C.me, C.name), composer('Add a comment…', 'Comment', function (body, done) {
        send({ t: 'add', body: body, start: a.start, end: a.end, quote: a.quote }, function (m) {
          done(m);
          if (m.error) return;
          endDraft();
          if (m.comment) { C.list.push(m.comment); C.active = m.comment.id; }
          render();
        });
      }, function () { endDraft(); render(); })]);
      layer.appendChild(draftCard);
      setBusy(); render();
      draftCard.querySelector('textarea').focus({ preventScroll: true });
      if (C.draft.range) reveal(C.draft.range, draftCard);
    }
    function endDraft() { C.draft = null; if (draftCard) draftCard.remove(); draftCard = null; setBusy(); }
    // busy: the viewer holds back a new version while someone is writing here
    function setBusy() {
      var b = !!C.draft || !!C.edit || [].some.call(layer.querySelectorAll('textarea'), function (t) { return t.value.trim() !== ''; });
      if (b !== busy) { busy = b; send({ t: 'busy', on: b }); }
    }

    function composer(hint, label, submit, cancel) {
      var ta = el('textarea'), err = el('div', 'vc-err'), ok = el('button', 'pri', label), no = el('button', '', 'Cancel');
      ta.placeholder = hint; ta.rows = 2; ta.setAttribute('aria-label', hint);
      ok.type = no.type = 'button';
      function go() {
        var v = ta.value.trim();
        if (!v || ok.disabled) return;
        ok.disabled = true; err.textContent = '';
        submit(v, function (m) {
          ok.disabled = false;
          if (m.error) { err.textContent = m.error; return; }
          ta.value = ''; setBusy();
        });
      }
      ok.addEventListener('click', go);
      no.addEventListener('click', function (e) { e.stopPropagation(); ta.value = ''; err.textContent = ''; setBusy(); cancel(); });
      ta.addEventListener('input', setBusy);
      ta.addEventListener('keydown', function (e) {
        if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); go(); }
        else if (e.key === 'Escape') { e.stopPropagation(); no.click(); }
      });
      return el('div', 'vc-compose', [ta, err, el('div', 'vc-btns', [no, ok])]);
    }
    function head(id, name, when, acts) {
      var av = el('span', 'vc-av', (String(name).match(/\b\w/g) || ['?']).slice(0, 2).join('').toUpperCase());
      var h = 0;
      for (var i = 0; i < id.length; i++) h = (h * 31 + id.charCodeAt(i)) % 360;
      av.style.background = 'hsl(' + h + ',52%,46%)';
      var t = null;
      if (when) { t = el('time', '', ago(when)); t.title = new Date(when * 1000).toLocaleString(); }
      return el('div', 'vc-h', [av, el('b', '', name), t, acts]);
    }
    function ago(t) {
      var s = Date.now() / 1000 - t;
      if (s < 60) return 'Now';
      if (s < 3600) return Math.floor(s / 60) + 'm';
      if (s < 86400) return Math.floor(s / 3600) + 'h';
      return new Date(t * 1000).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
    }
    function iconBtn(name, label, fn) {
      var b = el('button', 'vc-i'); b.type = 'button'; b.title = label; b.setAttribute('aria-label', label);
      b.innerHTML = svg(name);
      b.addEventListener('click', function (e) { e.stopPropagation(); fn(b); });
      return b;
    }
    // resolve, reopen or delete: done here at once, the viewer's next list confirms it
    function act(t, id) {
      send({ t: t, id: id }, function (m) {
        if (m.error) return toast(m.error);
        if (t === 'delete') C.list = C.list.filter(function (c) { return c.id !== id && c.parent !== id; });
        else C.list.forEach(function (c) { if (c.id === id) c.resolved = t === 'resolve' ? Date.now() / 1000 : 0; });
        render();
      });
    }
    // changing a comment's words: the card shows an editor in place of them,
    // the same one each time the card is filled again, so typing goes on
    function startEdit(c) {
      C.edit = { id: c.id };
      activate(c.parent || c.id);
      var ta = layer.querySelector('.vc-edit textarea');
      if (ta) { ta.focus({ preventScroll: true }); ta.setSelectionRange(ta.value.length, ta.value.length); }
    }
    function editor(c) {
      function stop() { C.edit = null; render(); }
      var box = composer('Edit the comment…', 'Save', function (body, done) {
        if (body === c.body) return stop();
        send({ t: 'edit', id: c.id, body: body }, function (m) {
          done(m);
          if (m.error) return;
          C.list.forEach(function (x) { if (x.id === c.id) { x.body = m.comment.body; x.edited = m.comment.edited; } });
          stop();
        });
      }, stop);
      box.classList.add('vc-edit');
      var ta = box.querySelector('textarea');
      ta.value = c.body;
      return box;
    }
    function toast(msg) {
      var t = el('div', 'vc-toast', msg);
      document.body.appendChild(t);
      setTimeout(function () { t.remove(); }, 4000);
    }
    function clip(s) { s = s.replace(/\s+/g, ' ').trim(); return s.length > 140 ? s.slice(0, 140) + '…' : s; }
    function item(c, root) {
      var mine = c.author_id === C.me || C.mod, acts = el('span', 'vc-acts');
      if (c.author_id === C.me) acts.appendChild(iconBtn('edit', 'Edit', function () { startEdit(c); }));
      if (root && mine) acts.appendChild(c.resolved ? iconBtn('reopen', 'Reopen', function () { act('reopen', c.id); })
        : iconBtn('resolve', 'Resolve', function () { act('resolve', c.id); }));
      // the frame has no confirm(): a delete takes a second click
      if (mine) acts.appendChild(iconBtn('trash', root ? 'Delete thread' : 'Delete', function (b) {
        if (b.classList.contains('arm')) return act('delete', c.id);
        b.classList.add('arm'); b.title = 'Click again to delete';
        setTimeout(function () { b.classList.remove('arm'); b.title = root ? 'Delete thread' : 'Delete'; }, 3000);
      }));
      var words = el('div', 'vc-t', c.body);
      if (c.edited) { var ed = el('span', 'vc-ed', ' (edited)'); ed.title = new Date(c.edited * 1000).toLocaleString(); words.appendChild(ed); }
      return el('div', 'vc-c', [head(c.author_id, c.author, c.created_at, acts), C.edit && C.edit.id === c.id ? C.edit.box || (C.edit.box = editor(c)) : words]);
    }
    function fill(box, t) {
      var typing = box.contains(document.activeElement); // in the editor, which goes back in below
      box.textContent = '';
      var r = t.root;
      if (r.resolved) box.appendChild(el('div', 'vc-note', 'Resolved'));
      if (r.gone || !r.span) box.appendChild(el('div', 'vc-note', 'The text this was on was removed: “' + clip(r.quote) + '”'));
      else if (r.changed) box.appendChild(el('div', 'vc-note', 'The text changed since. It was: “' + clip(r.quote) + '”'));
      box.appendChild(item(r, true));
      t.replies.forEach(function (c) { box.appendChild(item(c, false)); });
      var ta = typing && box.querySelector('.vc-edit textarea');
      if (ta) ta.focus({ preventScroll: true });
    }

    // render: one card per thread shown, kept across updates so a reply being typed survives them
    function render() {
      var by = {}, shown = [], nDone = 0;
      C.list.forEach(function (c) {
        if (c.parent) return;
        if (c.resolved) nDone++;
        if (!c.resolved || C.done) { by[c.id] = { root: c, replies: [] }; shown.push(by[c.id]); }
      });
      C.list.forEach(function (c) { if (c.parent && by[c.parent]) by[c.parent].replies.push(c); });
      C.shown = shown;
      if (C.active && !by[C.active]) C.active = '';
      if (C.edit && !C.list.some(function (c) { return c.id === C.edit.id && by[c.parent || c.id]; })) C.edit = null;
      resBtn.hidden = !nDone;
      resBtn.lastChild.textContent = C.done ? 'Hide resolved' : 'Show ' + nDone + ' resolved';
      resBtn.setAttribute('aria-pressed', String(C.done));
      shown.forEach(function (t) {
        var id = t.root.id, c = cards.get(id);
        if (!c) {
          c = { el: el('div', 'vc-card'), body: el('div') };
          var reply = composer('Reply…', 'Reply', function (body, done) {
            send({ t: 'add', parent: id, body: body }, function (m) {
              done(m);
              if (!m.error && m.comment) { C.list.push(m.comment); render(); }
            });
          }, function () { });
          reply.classList.add('vc-reply');
          var x = iconBtn('close', 'Close', function () { activate(''); });
          x.classList.add('vc-close'); // on a narrow screen, where the thread covers the page
          c.el.append(x, c.body, reply);
          c.el.addEventListener('click', function () { if (C.active !== id) activate(id); });
          c.el.tabIndex = 0; // keyboard: Tab to a thread, Enter opens it
          c.el.addEventListener('keydown', function (e) {
            if (e.target === c.el && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); activate(id); }
          });
          layer.appendChild(c.el); cards.set(id, c);
        }
        var key = JSON.stringify([t.root, t.replies, C.me, C.mod, C.edit && C.edit.id, Math.floor(Date.now() / 60000)]);
        if (c.key !== key) { c.key = key; fill(c.body, t); }
        c.el.classList.toggle('on', C.active === id);
        c.el.classList.toggle('vc-done', !!t.root.resolved);
      });
      cards.forEach(function (c, id) { if (!by[id]) { c.el.remove(); cards.delete(id); } });
      setBusy();
      paint();
    }

    function paint() {
      if (!C.list) return;
      var ix = textIndex(), hl = [], done = [], on = [];
      C.shown.forEach(function (t) {
        var sp = t.root.span, n = ix.text.length;
        t.range = sp ? rangeOf(ix, sp[0], sp[1]) : null;
        // words gone: the card stays where they were, beside the text that follows
        t.at = sp && !t.range && n ? rangeOf(ix, Math.min(sp[0], n - 1), Math.min(sp[0], n - 1) + 1) : null;
        if (t.range) (t.root.id === C.active ? on : t.root.resolved ? done : hl).push(t.range);
      });
      if (C.draft) { C.draft.range = rangeOf(ix, C.draft.start, C.draft.end); if (C.draft.range) on.push(C.draft.range); }
      if (window.CSS && CSS.highlights && window.Highlight) {
        [['vc-done', done, 0], ['vc', hl, 1], ['vc-on', on, 2]].forEach(function (x) {
          var h = new Highlight(); h.priority = x[2];
          x[1].forEach(function (r) { h.add(r); });
          CSS.highlights.set(x[0], h);
        });
      }
      place();
    }
    // place: cards beside their words, pushed apart where they would overlap;
    // the open one sits exactly beside its words and the others make way
    function place() {
      document.body.classList.toggle('vc-room', C.shown.length > 0 || !!C.draft);
      var d = doc.getBoundingClientRect(), sheet = d.right + 292 > innerWidth;
      document.body.classList.toggle('vc-sheet', sheet);
      document.body.classList.toggle('vc-open', sheet && !!(C.active || C.draft));
      if (sheet) return;
      var top0 = d.top + scrollY + parseFloat(getComputedStyle(doc).paddingTop), want = C.draft ? 'draft' : C.active;
      var items = C.shown.map(function (t) { return { el: cards.get(t.root.id).el, r: t.range || t.at, id: t.root.id }; });
      if (C.draft) items.push({ el: draftCard, r: C.draft.range, id: 'draft' });
      items.forEach(function (it) {
        var b = it.r && it.r.getBoundingClientRect();
        it.y = b && (b.width || b.height) ? b.top + scrollY : top0; // nowhere to be seen (in a closed <details>): at the top
        it.h = it.el.offsetHeight;
      });
      items.sort(function (a, b) { return a.y - b.y; });
      var ai = 0, i;
      items.forEach(function (it, j) { if (it.id === want) ai = j; });
      if (!items.length) return;
      items[ai].top = items[ai].y;
      for (i = ai + 1; i < items.length; i++) items[i].top = Math.max(items[i].y, items[i - 1].top + items[i - 1].h + 8);
      for (i = ai - 1; i >= 0; i--) items[i].top = Math.min(items[i].y, items[i + 1].top - items[i].h - 8);
      items.forEach(function (it) { it.el.style.top = it.top + 'px'; it.el.style.left = (d.right + scrollX) + 'px'; });
    }
  }
})();
