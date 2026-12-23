/* vitrine comments: the threads in a document's margin, for both kinds of
   document: a markdown page (web/md.js) and a live document's editor
   (web/live.js). Each says where text is; this draws the rest.

   The viewer around the frame (web/static/shell.js) holds the threads and
   talks to the server; the frame has no network, so they speak over
   postMessage (__vitrine_c). A thread shows as a highlight on its words and
   a card in the margin, or on a narrow screen the open thread in a sheet at
   the bottom. Resolved threads stay hidden unless the reader asks for them. */
(function () {
  'use strict';
  // VComments draws a page's threads. P, the page:
  //   doc: the document's element
  //   pick(): the selection as words to comment on, or null: {quote, add},
  //     add: what the server takes with them; where() reads it too (the draft)
  //   where(xs): where each thread (or draft) of xs is now: {range, at, gone,
  //     changed}. range: its words; else at: where they were, if they are gone.
  //     null: not now (the page is behind), they stay as they were drawn
  //   saved(cb): optional: cb() once the page's own edits reached the server,
  //     cb(message) if not
  // It returns {repaint}: to call when the text's nodes change.
  window.VComments = function (P) {
    var doc = P.doc;
    // shown: the threads on screen; done: resolved ones are shown too; edit: {id, text} of a comment being changed
    var C = { list: null, me: '', name: '', mod: false, active: '', draft: null, sel: null, shown: [], done: false, edit: null };
    var layer, addBtn, resBtn, draftCard = null, cards = new Map(), refs = {}, refN = 0, busy = false, rafT = 0;
    var ICON = {
      add: '<path d="M4 5h16v11H9l-5 4zM12 8v5M9.5 10.5h5"/>',
      note: '<path d="M4 5h16v11H9l-5 4z"/>',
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
      // a click on highlighted words opens their thread, again the next one
      // on them (on a narrow screen only one shows); anywhere else closes it.
      // On a link there, it opens the next thread, not the link, unless the
      // last of theirs is open (review round 16) or the click is modified
      // (first, so the page's own link handlers see it prevented)
      document.addEventListener('click', function (e) {
        if (layer.contains(e.target) || !getSelection().isCollapsed) return;
        var hits = C.shown.filter(function (t) { return t.range && within(t.range, e.clientX, e.clientY); }).map(function (t) { return t.root.id; });
        var hit = hits.length ? hits[(hits.indexOf(C.active) + 1) % hits.length] : '';
        var link = !e.metaKey && !e.ctrlKey && e.target.closest && e.target.closest('a[href]');
        if (link && hits.length && hits.indexOf(C.active) === hits.length - 1) return;
        if (link && hit) e.preventDefault();
        if (hit !== C.active) activate(hit);
      }, true);
      document.addEventListener('keydown', function (e) {
        if (e.key === 'Escape' && C.active) activate('');
        // not AltGr+M (Ctrl+Alt on Windows), nor with no words: that is typing
        else if ((e.metaKey || e.ctrlKey) && e.altKey && e.code === 'KeyM' && !e.getModifierState('AltGraph') && P.pick()) { e.preventDefault(); offer(); startDraft(); }
      });
      new ResizeObserver(later).observe(doc);
      window.addEventListener('resize', later);
      setTimeout(offer, 0); // words selected before the threads came
    }
    function later() { if (C.list && !rafT) rafT = requestAnimationFrame(function () { rafT = 0; paint(); }); }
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
      var a = !C.draft && P.pick();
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
      var a = C.sel || P.pick();
      if (!a || C.draft) return;
      C.draft = a; C.sel = null; C.active = ''; addBtn.hidden = true;
      getSelection().removeAllRanges();
      draftCard = el('div', 'vc-card on vc-draft', [head(C.me, C.name), composer('Add a comment…', 'Comment', function (body, done) {
        (P.saved || function (f) { f(); })(function (err) {
          if (C.draft !== a) return; // cancelled meanwhile
          if (err) return done({ error: err });
          send(Object.assign({ t: 'add', body: body }, a.add), function (m) {
            done(m);
            if (m.error) return;
            if (C.draft === a) endDraft(); // not a newer one
            if (m.comment) { keep(m.comment); if (!C.draft) C.active = m.comment.id; }
            render();
          });
        });
      }, function () { endDraft(); render(); })]);
      layer.appendChild(draftCard);
      setBusy(); render();
      draftCard.querySelector('textarea').focus({ preventScroll: true });
      if (C.draft.range) reveal(C.draft.range, draftCard);
    }
    // keep adds a comment just made, unless a list that came meanwhile has it
    function keep(c) { if (!C.list.some(function (x) { return x.id === c.id; })) C.list.push(c); }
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
      if (t.gone) box.appendChild(el('div', 'vc-note', 'The text this was on was removed: “' + clip(r.quote) + '”'));
      else if (t.changed) box.appendChild(el('div', 'vc-note', 'The text changed since. It was: “' + clip(r.quote) + '”'));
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
              if (!m.error && m.comment) { keep(m.comment); render(); }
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
          // on a narrow screen, a thread with no words to tap (gone) is opened by a pin where they were
          c.pin = iconBtn('note', 'Open the comment', function () { activate(id); });
          c.pin.classList.add('vc-pin'); c.pin.hidden = true;
          layer.append(c.el, c.pin); cards.set(id, c);
        }
        c.el.classList.toggle('on', C.active === id);
        c.el.classList.toggle('vc-done', !!t.root.resolved);
      });
      cards.forEach(function (c, id) { if (!by[id]) { c.el.remove(); c.pin.remove(); cards.delete(id); } });
      paint();
      setBusy(); // after paint: it fills the cards, an editor no longer wanted goes
    }

    // paint: where each thread is now, its card's words, the highlights, and the cards' places
    function paint() {
      if (!C.list) return;
      var hl = [], done = [], on = [], xs = C.shown.map(function (t) { return t.root; });
      if (C.draft) xs.push(C.draft);
      var ws = P.where(xs);
      if (!ws) return; // the page can't say now: as drawn last
      C.shown.forEach(function (t, i) {
        var w = ws[i] || {};
        t.range = w.range || null; t.at = w.at || null; t.gone = !!w.gone; t.changed = !!w.changed;
        if (t.range) (t.root.id === C.active ? on : t.root.resolved ? done : hl).push(t.range);
        var c = cards.get(t.root.id), key = JSON.stringify([t.root, t.replies, C.me, C.mod, C.edit && C.edit.id, Math.floor(Date.now() / 60000), t.gone, t.changed]);
        if (c && c.key !== key) { c.key = key; fill(c.body, t); }
      });
      if (C.draft) { C.draft.range = (ws[xs.length - 1] || {}).range || null; if (C.draft.range) on.push(C.draft.range); }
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
      var top0 = d.top + scrollY + parseFloat(getComputedStyle(doc).paddingTop), want = C.draft ? 'draft' : C.active;
      function y(r) { // where r is on the page, if it is to be seen (not in a closed <details>)
        var b = r && r.getBoundingClientRect();
        return b && (b.width || b.height) ? b.top + scrollY : null;
      }
      var pins = [];
      C.shown.forEach(function (t) {
        var p = cards.get(t.root.id).pin;
        p.hidden = !sheet || y(t.range) !== null;
        if (!p.hidden) pins.push({ el: p, y: y(t.at) === null ? top0 : y(t.at) });
      });
      pins.sort(function (a, b) { return a.y - b.y; }).forEach(function (p, i) {
        p.top = i ? Math.max(p.y, pins[i - 1].top + 34) : p.y;
        p.el.style.top = p.top + 'px'; p.el.style.left = (innerWidth - 42 + scrollX) + 'px';
      });
      if (sheet) return;
      var items = C.shown.map(function (t) { return { el: cards.get(t.root.id).el, r: t.range, at: t.at, id: t.root.id }; });
      if (C.draft) items.push({ el: draftCard, r: C.draft.range, id: 'draft' });
      items.forEach(function (it) {
        var v = y(it.r);
        if (v === null) v = y(it.at); // its words hidden or gone: beside where they are
        it.y = v === null ? top0 : v; // nowhere to be seen: at the top
        it.h = it.el.offsetHeight;
      });
      items.sort(function (a, b) { return a.y - b.y; });
      var ai = 0, i;
      items.forEach(function (it, j) { if (it.id === want) ai = j; });
      if (!items.length) return;
      items[ai].top = items[ai].y;
      for (i = ai + 1; i < items.length; i++) items[i].top = Math.max(items[i].y, items[i - 1].top + items[i - 1].h + 8);
      for (i = ai - 1; i >= 0; i--) items[i].top = Math.min(items[i].y, items[i + 1].top - items[i].h - 8);
      // none above the document's top, out of reach: from there they go down, the open one too
      for (i = 0; i < items.length; i++) items[i].top = Math.max(items[i].top, i ? items[i - 1].top + items[i - 1].h + 8 : d.top + scrollY);
      items.forEach(function (it) { it.el.style.top = it.top + 'px'; it.el.style.left = (d.right + scrollX) + 'px'; });
    }
    return { repaint: later };
  };
})();
