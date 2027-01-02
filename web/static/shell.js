/* vitrine shell: chrome around one artifact, live reload, and the postMessage
   bridge that serves the page's claude.use() calls over one WebSocket. */
(function () {
  'use strict';
  var boot = JSON.parse(document.body.dataset.boot);
  var A = boot.artifact;
  // This page may be the service worker's saved copy (web/sw.js). When the
  // server's page has changed since, start over from the new copy, which the
  // worker has saved by then: a new version, a rename, or lost access.
  if (navigator.serviceWorker) {
    // not twice in a row, so a page that differs on every load can't loop
    var restarted = false;
    try { restarted = sessionStorage.getItem('vitrine.stale') === location.pathname; sessionStorage.removeItem('vitrine.stale'); } catch (x) { }
    navigator.serviceWorker.onmessage = function (e) {
      if (e.data !== 'stale' || restarted) return;
      var again = function () {
        try { sessionStorage.setItem('vitrine.stale', location.pathname); } catch (x) { }
        location.reload();
      };
      // a live document's editor shows it as it is now whatever the page says, and so do a page's flows,
      // which get a version whenever people stop typing (a newer page and access changes come by hello; no
      // access at all, by the socket's refusal below): only the session's token may be newer
      if ((A.kind === 'live' || A.flows) && A.follow && !A.pinned) return api('GET', '/api/me').then(function (j) {
        if ((j.user ? j.user.id : '') !== (boot.user ? boot.user.id : '')) again(); else boot.csrf = j.csrf;
      }, function () { });
      again();
    };
    navigator.serviceWorker.register('/sw.js').catch(function () { });
  }
  var $ = function (id) { return document.getElementById(id); };
  var frame = $('frame');
  // ?embeds=0: a live document with its embeds as code, to fix one that hangs it (docs/src/internals/live-embeds.md)
  var noEmbeds = /[?&]embeds=0(&|$)/.test(location.search);
  var LV = { none: 0, view: 1, interact: 2, edit: 3, owner: 4 };
  // page: the version whose html the head has: later ones changed only the words in it (flows.go)
  // flows: the live texts that html has boxes for
  var state = { head: A.head, page: A.head, flows: A.flows || [], shown: A.shown, follow: A.follow, level: A.level, pinned: A.pinned, title: A.title,
    caps: A.caps || [], capabilities: {}, peer: null, connected: false, gen: 0, nonce: null, pendingHead: 0, updated: A.updated_at };
  var auto = true, mdPos = null, phone = matchMedia('(max-width: 640px)'); // phones hide the toggle: auto-refresh is on there
  try { auto = localStorage.getItem('vitrine.auto') !== '0'; } catch (e) { }

  function api(method, path, body) {
    return fetch(path, { method: method, credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-CSRF': boot.csrf || '' },
      body: body ? JSON.stringify(body) : undefined }).then(readJSON);
  }
  // readJSON: the JSON body of an OK reply; an error reply, or an OK one whose body isn't
  // JSON (cut short on the way, say), rejects with the best message there is
  function readJSON(r) {
    return r.json().then(function (j) {
      if (!r.ok) { var e = new Error((j && j.error && (j.error.message || j.error)) || r.statusText); e.status = r.status; e.data = j; throw e; }
      return j;
    }, function () { throw new Error(r.ok ? 'the server sent an unreadable reply' : r.statusText || 'HTTP ' + r.status); });
  }
  function fmtTime(t) { return new Date(t * 1000).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }); }
  function el(tag, attrs, kids) {
    var e = document.createElement(tag);
    for (var k in attrs || {}) { if (k === 'text') e.textContent = attrs[k]; else if (k.slice(0, 2) === 'on') e.addEventListener(k.slice(2), attrs[k]); else e.setAttribute(k, attrs[k]); }
    (kids || []).forEach(function (c) { if (c) e.appendChild(typeof c === 'string' ? document.createTextNode(c) : c); });
    return e;
  }

  // ---------------- chrome ----------------
  function render() {
    $('titleText').textContent = state.title;
    document.title = state.title;
    var lv = LV[state.level] || 0;
    $('renameBtn').hidden = lv < LV.edit;
    $('dupBtn').hidden = !boot.can_create;
    $('thumbBtn').hidden = lv < LV.edit;
    $('delBtn').hidden = lv < LV.owner;
    $('edited').textContent = state.updated ? 'Edited ' + fmtTime(state.updated) : '';
    var label = 'v' + state.shown;
    if (liveNow()) label = 'Live';
    else if (state.pinned) label += ' · pinned';
    else if (state.shown !== state.head) label += ' of ' + state.head;
    $('ver').textContent = label;
    $('historyBtn').hidden = lv < LV.edit;
    $('notesBtn').hidden = !pageNotes();
    $('shareBtn').hidden = lv < LV.owner;
    $('copyBtn').hidden = lv >= LV.owner;
    $('autoWrap').hidden = !state.follow || A.kind === 'live';
    $('auto').checked = auto;
    $('raw').href = '/a/' + A.id + '/raw' + (state.follow ? '' : '/v/' + state.shown);
    $('src').href = '/a/' + A.id + '/source' + (state.follow ? '' : '/v/' + state.shown);
    $('src').title = A.kind === 'html' ? 'Page source' : 'Markdown source';
    $('rawItem').href = $('raw').href;
    $('srcItem').href = $('src').href;
    $('mdItem').hidden = A.kind === 'html';
    var b = $('badge');
    if (state.pendingHead && state.follow) { b.hidden = false; b.textContent = 'New version v' + state.pendingHead + ' — refresh'; }
    else if (!state.follow && !state.pinned && state.head > state.shown && lv >= LV.edit) { b.hidden = false; b.textContent = 'Latest is v' + state.head; }
    else b.hidden = true;
    $('conn').className = 'dot' + (state.connected ? ' on' : '');
    $('conn').title = state.connected ? 'Live' : 'Reconnecting…';
  }
  // A page can't navigate its frame elsewhere: this page's CSP allows frames
  // from /c/ only, and browsers check that for the frame's own navigations.
  // links and window.open from the page: http(s)/mailto only, on a real click only
  function openOut(url) {
    var u;
    try { u = new URL(url); } catch (e) { return; }
    if (!/^(https?|mailto):$/.test(u.protocol)) return;
    if (navigator.userActivation && !navigator.userActivation.isActive) return;
    window.open(u.href, '_blank', 'noopener,noreferrer');
  }
  function load(n) {
    closeMics();
    state.shown = n;
    state.pendingHead = 0;
    docReady = docBusy = false;
    dropNext();
    if (A.kind === 'html') { PN.frameV = n; pageLeft(); loadPageNotes(); } // the viewer asks, once: the page could post 'ready' in a loop
    if (frame.lives[''] && state.connected) wsSend({ op: 'live.leave' }).catch(function () { }); // (a page's flows are left by its hello)
    liveGone(frame);
    frame.lives = Object.create(null); // what the editor asked for, or is about to get, belongs to the page being left
    frame.flows = n >= state.page && n <= state.head ? state.flows : []; // (they are the newest HTML's)
    var src = frameSrc(n);
    // the page gets the address bar's #hash (see onHash); a URL that differs from the one shown
    // in its hash only would just scroll the page that is there: a reload gets a new URL
    if (location.hash && frame.src.split('#')[0] === new URL(src, location.href).href) src += '&r=' + Date.now();
    frame.src = src + location.hash;
    render();
  }
  function frameSrc(n) {
    // a refresh reopens where the reader was: documents at the same heading, pages at the same offset
    var at = '';
    if (mdPos && mdPos.y > 0) {
      at = '&vy=' + (mdPos.y | 0) + (mdPos.a ? '&va=' + encodeURIComponent(mdPos.a) + '&vi=' + (mdPos.i | 0) + '&vo=' + (mdPos.o | 0) : '');
    }
    // a live document's editor is version 0: the document as it is now
    return '/c/' + A.id + '/' + (liveNow() ? 0 : n) + '?k=' + A.frame_key + at + (noEmbeds ? '&embeds=0' : ''); // k: the browser keeps it, see handleFrame
  }

  // ---------------- a new version of a page with flows ----------------
  // Someone may be typing in it. The new version loads in a frame of its own
  // over the old one, unseen, and takes its place once its texts are the
  // server's and nobody has typed for a moment (flow.js, park); the caret
  // moves along. Only its live texts are served before that: what else it
  // says (hello, its hash...) waits (held) until it is the page. One that never
  // says hello (hi) is no page of ours but the browser's error: it is tried again.
  var next = null, nextT = 0, keepLives = false, HOLD_MS = 60000;
  try { HOLD_MS = +localStorage.getItem('vitrine.holdMs') || HOLD_MS; } catch (e) { } // (for tests)
  function loadNext(n, tries) {
    dropNext();
    next = frame.cloneNode(false);
    next.removeAttribute('id'); next.inert = true; // no focus, no pointer
    next.style.opacity = 0;
    if (window.CSS && CSS.supports('-moz-appearance', 'none')) next.style.visibility = 'hidden'; // Firefox: inert doesn't keep a page's script from taking the focus
    next.v = n; next.lives = Object.create(null); next.flows = state.flows; next.held = []; next.hi = false; next.at = Date.now(); next.asked = 0; next.tries = tries || 0;
    next.addEventListener('load', function () { this.in = true; if (this === frame) onFrameLoad(); });
    next.src = frameSrc(n) + location.hash;
    frame.after(next);
    nextT = setInterval(tryNext, 250);
  }
  function dropNext() {
    clearInterval(nextT);
    if (next) { next.remove(); liveGone(next); leaveLives(next); if (next.asked) toPage({ t: 'unpark' }); }
    next = null;
  }
  // leaveLives: the socket stays when frame f goes: out of the texts the one shown has no box for
  function leaveLives(f) { Object.keys(f.lives).forEach(function (k) { if (!frame.lives[k]) wsSend({ op: 'live.leave', flow: k }).catch(function () { }); }); }
  function tryNext() {
    var age = Date.now() - next.at, late = age > 10000; // texts that never get there are shown as they are
    if (!next.hi) { // Firefox and Safari don't tell a failed load from one still on its way: over a slow line it gets longer each time
      if (age > (next.in ? 2000 : 10000) << next.tries) loadNext(state.head, Math.min(4, next.tries + 1));
      return;
    }
    if (docBusy || !state.connected || !late && !(next.in && Object.values(next.lives).every(function (l) { return l.joined; }))) return;
    if (!Object.keys(frame.lives).length) return showNext({});
    // a page that doesn't answer (its scripts are stuck) isn't waited for
    if (next.asked && Date.now() - next.asked > 5000) return showNext({});
    next.asked = next.asked || Date.now();
    toPage({ t: 'park' });
  }
  function showNext(m) {
    var old = frame, had = document.activeElement === old, held = next.held;
    clearInterval(nextT);
    frame = next; next = null;
    frame.inert = false; frame.style.opacity = frame.style.visibility = '';
    old.remove(); liveGone(old); leaveLives(old); frame.id = 'frame';
    state.pendingHead = 0;
    state.shown = state.page <= frame.v ? state.head : frame.v;
    PN.frameV = frame.v; pageLeft(); loadPageNotes();
    onFrameLoad();
    keepLives = true; // its hello starts everything afresh but the texts it has joined
    held.forEach(fromFrame);
    sendNotes();
    if (had) { frame.focus(); if (m.at) toPage({ t: 'caret', at: m.at, a: m.a, h: m.h }); }
    render();
  }
  // openHead shows the newest version
  function openHead() {
    if (next && state.page <= next.v) return; // on its way
    state.pendingHead = 0;
    if (Object.keys(frame.lives).length && state.connected) loadNext(state.head); else load(state.head);
  }
  function goVersion(n, follow) {
    state.follow = follow;
    history.replaceState(null, '', (follow ? '/a/' + A.id : '/a/' + A.id + '/v/' + n) + (noEmbeds ? '?embeds=0' : '') + location.hash);
    load(n);
  }
  $('auto').addEventListener('change', function (e) {
    auto = e.target.checked;
    try { localStorage.setItem('vitrine.auto', auto ? '1' : '0'); } catch (x) { }
    if (auto && state.pendingHead && !docBusy) openHead(); // else when the comment is done (onDoc)
    render();
  });
  $('reload').addEventListener('click', function () { load(state.follow ? state.head : state.shown); });
  $('badge').addEventListener('click', function () { if (state.pendingHead && next) load(state.head); else if (state.pendingHead) openHead(); else goVersion(state.head, true); });
  // the title menu's "Copy link": phones hide the bar's button, and a standalone app has no address bar
  $('copyItem').addEventListener('click', function () {
    var label = this.querySelector('span');
    if (!navigator.clipboard) return menu.hidePopover();
    navigator.clipboard.writeText(A.url + location.hash).then(function () {
      label.textContent = 'Copied';
      setTimeout(function () { menu.hidePopover(); label.textContent = 'Copy link'; }, 700);
    }, function () { menu.hidePopover(); });
  });
  // a document's markdown source, as stored. The fetch runs inside ClipboardItem so Safari keeps the click's permission.
  $('mdItem').addEventListener('click', function () {
    var label = this.querySelector('span');
    if (!navigator.clipboard || !window.ClipboardItem) return menu.hidePopover();
    var text = fetch($('src').href).then(function (r) { return r.ok ? r.text() : Promise.reject(new Error(r.statusText)); })
      .then(function (t) { return new Blob([t], { type: 'text/plain' }); });
    navigator.clipboard.write([new ClipboardItem({ 'text/plain': text })]).then(function () {
      label.textContent = 'Copied';
      setTimeout(function () { menu.hidePopover(); label.textContent = 'Copy as Markdown'; }, 700);
    }, function (e) { menu.hidePopover(); alert(e.message); });
  });
  $('copyBtn').addEventListener('click', function () {
    if (navigator.clipboard) navigator.clipboard.writeText(A.url + location.hash).then(function () { $('copyBtn').textContent = 'Copied'; setTimeout(function () { $('copyBtn').textContent = 'Copy link'; }, 1500); });
  });

  // title menu: rename, duplicate
  var menu = $('titleMenu'), titleEdit = $('titleEdit');
  menu.addEventListener('beforetoggle', function (e) {
    if (e.newState !== 'open') return;
    var r = $('title').getBoundingClientRect();
    menu.style.top = (r.bottom + 6) + 'px'; menu.style.left = r.left + 'px';
  });
  // clicks inside the artifact frame never reach this document; close on focus loss instead
  window.addEventListener('blur', function () { if (menu.matches(':popover-open')) menu.hidePopover(); });
  menu.addEventListener('click', function (e) { if (e.target.closest('a')) menu.hidePopover(); });
  $('renameBtn').addEventListener('click', function () {
    menu.hidePopover();
    titleEdit.value = state.title;
    $('title').hidden = true; titleEdit.hidden = false;
    titleEdit.focus(); titleEdit.select();
  });
  function endRename(save) {
    if (titleEdit.hidden) return;
    var v = titleEdit.value.trim(), old = state.title;
    titleEdit.hidden = true; $('title').hidden = false;
    if (!save || !v || v === old) return;
    state.title = v; render();
    api('POST', '/api/artifacts/' + A.id + '/meta', { title: v }).then(function () { state.updated = Date.now() / 1000; render(); },
      function (e) { state.title = old; render(); alert(e.message); });
  }
  titleEdit.addEventListener('keydown', function (e) {
    if (e.key === 'Enter') endRename(true); else if (e.key === 'Escape') endRename(false);
  });
  titleEdit.addEventListener('blur', function () { endRename(true); });
  $('dupBtn').addEventListener('click', function () {
    menu.hidePopover();
    api('POST', '/api/artifacts/' + A.id + '/duplicate', { version: state.follow ? 0 : state.shown })
      .then(function (j) { location.href = '/a/' + j.id; }, function (e) { alert(e.message); });
  });

  // a personal star, to find it again in the list's Starred tab
  var starBtn = $('starBtn');
  function paintStar() {
    starBtn.classList.toggle('on', !!A.starred);
    starBtn.title = A.starred ? 'Unstar' : 'Star';
    starBtn.setAttribute('aria-label', starBtn.title);
    starBtn.setAttribute('aria-pressed', !!A.starred);
  }
  starBtn.hidden = !boot.user;
  paintStar();
  starBtn.addEventListener('click', function () {
    var on = !A.starred;
    A.starred = on; paintStar();
    api('POST', '/api/artifacts/' + A.id + '/star', { starred: on }).then(null, function (e) { A.starred = !on; paintStar(); alert(e.message); });
  });

  $('delBtn').addEventListener('click', function () {
    menu.hidePopover();
    if (!confirm('Delete "' + state.title + '"? Its link stops working for everyone. This cannot be undone.')) return;
    api('DELETE', '/api/artifacts/' + A.id).then(function () { location.href = '/'; }, function (e) { alert(e.message); });
  });

  // thumbnail: the page at a scroll offset ("current view"), or an uploaded image
  var thumb = boot.thumb || { y: 0, img: 0 }, pick = null, previewURL = '';
  var snapping = 0, saving = false; // snapping: the id of the capture we wait for, 0 = none
  function syncSave() {
    var b = $('thumbSave');
    b.disabled = saving || !!snapping;
    b.textContent = saving ? 'Saving…' : snapping ? 'Capturing…' : 'Save';
  }
  function showThumb(p) {
    var box = $('thumbPrev'), paper = el('div', { class: 'paper' });
    if (previewURL) { URL.revokeObjectURL(previewURL); previewURL = ''; }
    box.textContent = ''; box.appendChild(paper);
    if (p.file) previewURL = URL.createObjectURL(p.file);
    if (p.file || p.img) paper.appendChild(el('img', { alt: '', src: p.file ? previewURL : '/a/' + A.id + '/thumb?v=' + p.img }));
    else paper.appendChild(el('iframe', { src: '/c/' + A.id + '/' + state.shown + '?raw=1&k=' + A.frame_key + (p.y ? '&vy=' + p.y : ''), tabindex: '-1', 'aria-hidden': 'true',
      sandbox: 'allow-scripts', referrerpolicy: 'no-referrer' }));
    box.style.setProperty('--s', paper.clientWidth / 1024);
  }
  function choose(p) { snapping = 0; pick = p; $('thumbErr').textContent = ''; showThumb(p); syncSave(); }
  $('thumbBtn').addEventListener('click', function () {
    menu.hidePopover();
    if (!saving) { pick = null; snapping = 0; $('thumbErr').textContent = ''; syncSave(); }
    $('thumbDlg').showModal();
    showThumb(pick || thumb);
  });
  // a document is rendered by vitrine, so its scroll position is enough; a page may show state
  // (db, form input, canvas) a fresh copy wouldn't have, so it draws itself as an image
  $('thumbView').addEventListener('click', function () {
    if (saving) return;
    $('thumbErr').textContent = '';
    if (A.kind !== 'html') return choose({ y: mdPos ? mdPos.y : 0 });
    autoSnap = 0;
    var paper = $('thumbPrev').querySelector('.paper'), id = snapping = Date.now();
    syncSave();
    toFrame({ t: 'snap', ratio: paper ? paper.clientHeight / paper.clientWidth : 0 });
    setTimeout(function () { if (snapping === id) gotSnap({ error: 'no answer' }); }, 15000);
  });
  function gotSnap(m) {
    if (!snapping) return; // cancelled: another choice, a save, or the dialog was reopened
    if (m.blob instanceof Blob) return choose({ file: m.blob });
    snapping = 0; syncSave();
    $('thumbErr').textContent = 'Could not capture this view (' + (m.error || 'no answer') + ').';
  }
  // The list shows an image, not the live page, when there is one: a few seconds after a page
  // renders, an editor's viewer takes one by itself, of the latest version, from the top. A page
  // with capabilities is taken as this editor sees it (their data, their name).
  var autoSnap = 0; // the version being captured, 0 = none
  function wantAutoThumb() {
    return A.kind === 'html' && (LV[state.level] || 0) >= LV.edit && state.follow && state.shown === state.head &&
      !phone.matches && document.visibilityState === 'visible' &&
      (!thumb.img || thumb.auto > 0 && thumb.auto < state.shown);
  }
  frame.addEventListener('load', onFrameLoad);
  function onFrameLoad() {
    var n = state.shown;
    setTimeout(function () {
      if (n !== state.shown || snapping || autoSnap || !wantAutoThumb()) return;
      autoSnap = n;
      toFrame({ t: 'snap', ratio: 0.68, top: true }); // a card's .paper: 91% of a 16:9 box's height by 76% of its width
      setTimeout(function () { if (autoSnap === n) autoSnap = 0; }, 15000);
    }, 3000);
  }
  function gotAutoSnap(m) {
    var n = autoSnap;
    autoSnap = 0;
    if (!(m.blob instanceof Blob)) return;
    fetch('/api/artifacts/' + A.id + '/thumb?auto=' + n, { method: 'POST', credentials: 'same-origin', body: m.blob,
      headers: { 'Content-Type': m.blob.type || 'application/octet-stream', 'X-CSRF': boot.csrf || '' } })
      .then(readJSON).then(function (j) { thumb = j; }, function () { });
  }
  $('thumbUp').addEventListener('click', function () { if (!saving) $('thumbFile').click(); });
  // a big photo is made thumbnail-sized before it goes up, so the upload stays small
  function shrink(f) {
    if (f.size <= 256 << 10 || !window.createImageBitmap) return Promise.resolve(f);
    return createImageBitmap(f).then(function (bm) {
      var s = Math.min(1, 1024 / bm.width), c = document.createElement('canvas');
      c.width = Math.max(1, Math.round(bm.width * s)); c.height = Math.max(1, Math.round(bm.height * s));
      c.getContext('2d').drawImage(bm, 0, 0, c.width, c.height); bm.close();
      return new Promise(function (res) { c.toBlob(function (b) { res(b && b.size < f.size ? b : f); }, 'image/webp', 0.85); });
    }, function () { return f; });
  }
  $('thumbFile').addEventListener('change', function () {
    var f = this.files[0]; this.value = '';
    if (!f || saving) return;
    snapping = 0; syncSave();
    shrink(f).then(function (f) {
      if (saving) return;
      if (f.size > 2 << 20) { $('thumbErr').textContent = 'Image too large (2 MB at most).'; return; }
      choose({ file: f });
    });
  });
  $('thumbSave').addEventListener('click', function () {
    if (saving || snapping) return;
    if (!pick) return $('thumbDlg').close();
    var body = pick.file || JSON.stringify({ y: pick.y });
    saving = true; syncSave(); $('thumbErr').textContent = '';
    fetch('/api/artifacts/' + A.id + '/thumb', { method: 'POST', credentials: 'same-origin', body: body,
      signal: window.AbortSignal && AbortSignal.timeout ? AbortSignal.timeout(60000) : undefined,
      headers: { 'Content-Type': pick.file ? pick.file.type || 'application/octet-stream' : 'application/json', 'X-CSRF': boot.csrf || '' } })
      .then(readJSON)
      .then(function (j) { thumb = j; pick = null; $('thumbDlg').close(); },
        function (e) { $('thumbErr').textContent = e.name === 'TimeoutError' ? 'Saving took too long; try again.' : e.message; })
      .then(function () { saving = false; syncSave(); });
  });

  // history panel
  function openHistory() {
    $('history').hidden = false;
    if (!$('notes').hidden) openNotes(false);
    var ol = $('versions'); ol.textContent = 'Loading…';
    api('GET', '/api/artifacts/' + A.id + '/history').then(function (j) {
      ol.textContent = '';
      // a live document's versions are saved copies, each opened as it was, the latest too; Live is the document now
      var live = A.kind === 'live', now = live && state.follow;
      if (live) ol.appendChild(el('li', { class: now ? 'cur' : '' }, [
        el('button', { class: 'link', text: 'Live', onclick: function () { goVersion(j.head, true); openHistory(); } }),
        el('span', { class: 'muted small', text: 'as it is now, with edits not saved as a version yet' })
      ]));
      j.versions.forEach(function (v) {
        ol.appendChild(el('li', { class: v.version === state.shown && !now ? 'cur' : '' }, [
          el('button', { class: 'link', text: 'v' + v.version + (v.version === j.head ? ' (latest)' : ''), onclick: function () { goVersion(v.version, v.version === state.head && !live); openHistory(); } }),
          el('span', { class: 'muted small', text: fmtTime(v.created_at) + ' · ' + (v.author || '') + (v.note ? ' · ' + v.note : '') + ' · ' + Math.ceil(v.size / 1024) + ' KB' }),
          v.version !== j.head || live ? el('button', { class: 'small', text: 'Restore', onclick: function () {
            if (!confirm('Make v' + v.version + ' the new latest version?')) return;
            api('POST', '/api/artifacts/' + A.id + '/restore', { version: v.version }).then(function (r) { onPage(r); state.head = Math.max(state.head, r.head); goVersion(r.head, true); setTimeout(openHistory, 300); }).catch(function (e) { alert(e.message); });
          } }) : null
        ]));
      });
      // live texts the page has no box for any more: they are kept, and show again when one with their name comes back
      (j.unplaced || []).forEach(function (f) {
        ol.appendChild(el('li', {}, [
          el('a', { href: '/a/' + A.id + '/source?flow=' + encodeURIComponent(f.flow), target: '_blank', rel: 'noopener', text: 'Text “' + f.flow + '”' }),
          el('span', { class: 'muted small', text: 'not on the page any more, but kept: ' + (f.starts || '') + (f.chars > 80 ? '…' : '') })
        ]));
      });
    }).catch(function (e) { ol.textContent = e.message; });
  }
  $('historyBtn').addEventListener('click', function () { if ($('history').hidden) openHistory(); else $('history').hidden = true; });
  document.querySelector('#history [data-close]').addEventListener('click', function () { $('history').hidden = true; });

  // share dialog
  var INTERACT = A.kind === 'markdown' || A.kind === 'live' ? 'Commenter' : 'Interactor'; // on a document, interacting is commenting
  $('lvl').options[1].textContent = INTERACT;
  if (A.kind === 'markdown') {
    $('lvlHint').textContent = 'Viewers only read the document; commenters can also read and add comments. A version other than “live” keeps showing that version, without comments.';
  }
  if (A.kind === 'live') {
    $('lvlHint').textContent = 'Viewers read it as it changes; commenters can also add comments; editors write in it too. A version other than “live” keeps showing that saved version, without comments.';
  }
  var ICON = {
    lock: 'M7 11V8a5 5 0 0 1 10 0v3M5 11h14v10H5z',
    org: 'M4 21V4h10v17M14 9h6v12M2 21h20M7 8h2M7 12h2M7 16h2',
    globe: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18'
  };
  function icon(name) {
    var ns = 'http://www.w3.org/2000/svg', s = document.createElementNS(ns, 'svg'), p = document.createElementNS(ns, 'path');
    s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('width', '18'); s.setAttribute('height', '18');
    p.setAttribute('d', ICON[name]); p.setAttribute('fill', 'none'); p.setAttribute('stroke', 'currentColor');
    p.setAttribute('stroke-width', '1.8'); p.setAttribute('stroke-linecap', 'round'); p.setAttribute('stroke-linejoin', 'round');
    s.appendChild(p);
    return el('span', { class: 'avatar' }, [s]);
  }
  function initials(s) { return (s.match(/\b\w/g) || ['?']).slice(0, 2).join('').toUpperCase(); }
  // sel builds a <select> from [value, label] pairs with value cur picked.
  function sel(opts, cur, onchange) {
    var s = el('select', { class: 'quiet', onchange: function () { onchange(s.value); } },
      opts.map(function (o) { return el('option', { value: o[0], text: o[1] }); }));
    s.value = String(cur);
    return s;
  }
  function verOpts(cur) {
    var o = [['0', 'Live']];
    for (var v = state.head; v >= 1 && v > state.head - 30; v--) o.push([String(v), 'v' + v]);
    if (cur > 0 && cur <= state.head - 30) o.push([String(cur), 'v' + cur]);
    return o;
  }
  function row(avatar, name, sub, controls) {
    return el('div', { class: 'grant' }, [avatar, el('div', { class: 'who' }, [name, sub && el('div', { class: 'muted small', text: sub })])].concat(controls));
  }
  function renderGrants(gs) {
    gs = gs || [];
    var me = boot.user || {}, people = $('people'), gen = $('general');
    people.textContent = ''; gen.textContent = '';
    people.appendChild(row(el('span', { class: 'avatar me', text: initials(me.name || me.email || '?') }),
      el('div', {}, [me.name || me.email || 'You', el('span', { class: 'muted', text: ' (you)' })]), me.name ? me.email : '',
      [el('span', { class: 'muted small', text: 'Owner' })]));
    gs.forEach(function (g) {
      if (g.audience.indexOf('email:') !== 0) return;
      var email = g.audience.slice(6);
      people.appendChild(row(el('span', { class: 'avatar', text: initials(email.split('@')[0]) }), el('div', { text: email }), '', [
        g.level === 'edit' ? null : sel(verOpts(g.pinned), g.pinned || 0, function (v) { share(email, g.level, +v); }),
        sel([['view', 'Viewer'], ['interact', INTERACT], ['edit', 'Editor'], ['none', 'Remove access']], g.level,
          function (l) { share(email, l, l === 'edit' ? 0 : g.pinned || 0); })
      ]));
    });
    // General access is one choice; public wins if an older setup left both grants.
    var by = {}; gs.forEach(function (g) { by[g.audience] = g; });
    var cur = by.public || by.users || by.link || null, aud = cur ? cur.audience : '';
    var org = boot.org ? 'Anyone at ' + boot.org : 'Anyone who can sign in';
    var hint = { '': 'Only the people above can open it.', users: 'Anyone who signs in here can open it, and it shows up in their list.', link: 'Anyone who signs in here and has the link can open it. It does not show up in their list.', public: boot.require_signin ? 'Anyone with the link, once they sign in here.' : 'Anyone with the link, no sign-in needed.' };
    var setAud = function (a) {
      var drop = function (x) { return by[x] && x !== a ? share(x, 'none', 0) : null; };
      var lvl = cur ? cur.level : 'view';
      if (a === 'public' && lvl === 'edit') lvl = 'interact';
      (a ? share(a, lvl, cur && lvl !== 'edit' ? cur.pinned || 0 : 0) : Promise.resolve())
        .then(function () { return drop('users'); }).then(function () { return drop('link'); }).then(function () { return drop('public'); }).catch(function () { });
    };
    var lvls = [['view', 'Viewer'], ['interact', INTERACT]].concat(aud === 'users' || aud === 'link' ? [['edit', 'Editor']] : []);
    var auds = [['', 'Restricted'], ['users', org], ['link', org + ' with the link']];
    if (boot.public_sharing) auds.push(['public', 'Anyone with the link']);
    else if (aud === 'public') { // made before public sharing was turned off: it opens nothing now
      auds.push(['public', 'Anyone with the link (off)']);
      hint.public = 'Public links are turned off on this server, so this opens nothing. Pick another option.';
    }
    gen.appendChild(row(icon(aud === 'public' ? 'globe' : aud ? 'org' : 'lock'),
      sel(auds, aud, setAud), hint[aud],
      cur && !(aud === 'public' && !boot.public_sharing) ? [
        cur.level === 'edit' ? null : sel(verOpts(cur.pinned), cur.pinned || 0, function (v) { share(aud, cur.level, +v); }),
        sel(lvls, cur.level, function (l) { share(aud, l, l === 'edit' ? 0 : cur.pinned || 0); })
      ] : []));
  }
  function share(who, level, version) {
    $('shareErr').textContent = '';
    return api('POST', '/api/artifacts/' + A.id + '/share', { who: who, level: level, version: version }).then(function (j) { renderGrants(j.grants); })
      .catch(function (e) { $('shareErr').textContent = e.message; throw e; });
  }
  $('shareBtn').addEventListener('click', function () {
    api('GET', '/api/artifacts/' + A.id).then(function (j) { renderGrants(j.grants); });
    $('share').showModal();
  });
  $('shareCopy').addEventListener('click', function () {
    var b = this;
    navigator.clipboard.writeText(A.url + location.hash).then(function () { b.textContent = 'Copied'; setTimeout(function () { b.textContent = 'Copy link'; }, 1500); });
  });
  $('grantBtn').addEventListener('click', function (e) {
    e.preventDefault();
    var who = $('who').value.trim();
    if (!who) return;
    share(who, $('lvl').value, 0).then(function () { $('who').value = ''; }, function () { });
  });

  // ---------------- live connection ----------------
  var ws = null, wsSeq = 0, wsWait = new Map(), queue = [], backoff = 500, retryT = 0;
  function wsSend(m) {
    return new Promise(function (res, rej) {
      m.id = ++wsSeq;
      wsWait.set(m.id, { res: res, rej: rej });
      var s = JSON.stringify(m);
      if (ws && ws.readyState === 1 && state.connected) ws.send(s); else queue.push(s);
    });
  }
  // the other people who have this artifact open, as initials in the bar
  function renderViewers(vs) {
    var box = $('viewers'); box.textContent = '';
    vs.filter(function (v) { return v.id !== state.uid; }).forEach(function (v) {
      var h = 0; for (var i = 0; i < v.id.length; i++) h = (h * 31 + v.id.charCodeAt(i)) % 360;
      var ini = v.name.split(/[\s._-]+/).filter(Boolean).slice(0, 2).map(function (w) { return w[0]; }).join('').toUpperCase();
      var b = el('span', { 'class': 'viewer', title: v.name + ' is viewing', text: ini });
      b.style.background = 'hsl(' + h + ' 55% 45%)'; // a property, not an attribute: the CSP refuses inline style attributes
      box.appendChild(b);
    });
  }
  function connect() {
    retryT = 0;
    var proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    ws = new WebSocket(proto + '//' + location.host + '/ws/' + A.id);
    ws.onopen = function () { backoff = 500; };
    ws.onmessage = function (ev) {
      var m; try { m = JSON.parse(ev.data); } catch (e) { return; }
      if (m.re) {
        var w = wsWait.get(m.re); if (!w) return; wsWait.delete(m.re);
        if (m.error) w.rej(m.error); else w.res(m.result);
        return;
      }
      switch (m.ev) {
        case 'hello':
          // signed in as someone else meanwhile (another tab), or access changed since the page
          // was made: start afresh before anything goes out, so nothing is sent as the wrong person
          if ((m.uid || '') !== (boot.user ? boot.user.id : '') || m.level !== state.level || (m.pinned || 0) !== (state.pinned || 0)) {
            ws.onclose = null; ws.close(); location.reload(); return;
          }
          state.connected = true; state.peer = m.peer; state.uid = m.uid; state.level = m.level; state.title = m.title || state.title; state.caps = m.caps || []; state.capabilities = m.capabilities || {};
          loadNotes(); // changes may have been missed before it (a drop, a late first connection)
          queue.splice(0).forEach(function (s) { ws.send(s); });
          onPage(m);
          if (m.head > state.head) onHead(m.head);
          render();
          pollSubs.clear(); clearTimeout(pollT); pollT = 0;
          if (helloInfoSent) toFrame({ t: 'ev', ev: 'conn', connected: true, peer: m.peer });
          else if (pendingHello) answerHello();
          eachLive(null, { t: 'conn', connected: true });
          break;
        case 'head':
          if (m.head > state.head) state.updated = Date.now() / 1000;
          if (m.anchor && takeAnchor(m.head)) break;
          onPage(m);
          state.title = m.title; state.caps = m.caps || state.caps; state.capabilities = m.capabilities || state.capabilities;
          onHead(m.head);
          break;
        case 'access':
          location.reload();
          break;
        case 'viewers':
          renderViewers(m.viewers || []);
          break;
        case 'comments':
          loadNotes();
          break;
        case 'deleted':
          dropNext(); closeMics(); frame.hidden = true; $('gone').hidden = false; $('gone').textContent = 'This artifact was deleted.';
          break;
        case 'db.snap':
          deliverSnap(m.sub, m.doc, m.docs, false);
          break;
        case 'live.ops': case 'live.cursors': case 'live.reject': case 'live.reset':
          eachLive(m.flow || '', { t: 'ev', m: m });
          break;
        case 'room.peers': case 'room.msg':
          toFrame({ t: 'ev', ev: m.ev, room: m.room, peers: m.peers, topic: m.topic, data: m.data, from: m.from });
          break;
      }
    };
    ws.onclose = function () {
      var was = state.connected;
      state.connected = false; render(); renderViewers([]);
      wsWait.forEach(function (w) { w.rej({ code: 'unavailable', message: 'connection lost' }); }); wsWait.clear();
      queue = [];
      if (was) toFrame({ t: 'ev', ev: 'conn', connected: false });
      if (was) eachLive(null, { t: 'conn', connected: false });
      activeSubs.forEach(function (x, k) { pollSubs.add(k); });
      if (pollSubs.size && !pollT) schedulePoll(POLL_MS);
      retryT = setTimeout(connect, backoff); backoff = Math.min(backoff * 2, 15000);
      // refused before any hello: signed out (the session ended), access taken away, or deleted?
      // the page says which (sign in, not found); offline, the fetch fails and the retries go on
      if (!was) fetch('/a/' + A.id, { redirect: 'manual', credentials: 'same-origin' }).then(function (r) {
        if (r.type === 'opaqueredirect' || r.status === 403 || r.status === 404) location.reload();
      }, function () { });
    };
  }
  // a hidden tab's retry timer can be held back a minute or more, and the wait
  // grows to 15 s: when the viewer comes back, or the network does, retry now
  function reconnectNow() {
    if (document.visibilityState !== 'visible' || !retryT) return;
    clearTimeout(retryT); retryT = 0; backoff = 500; connect();
  }
  document.addEventListener('visibilitychange', reconnectNow);
  addEventListener('online', reconnectNow);
  // an open socket keeps the page out of the back/forward cache; onclose reconnects when it is restored
  addEventListener('pagehide', function (e) { if (e.persisted && ws) ws.close(); });
  // onPage: which version the head's HTML is of, and its flows. Two heads close together may be told in the other order
  function onPage(m) { if (m.head >= state.head) { state.page = m.page; state.flows = m.flows || []; } }
  function onHead(n) {
    if (n > state.head) state.head = n;
    if (liveNow()) state.shown = state.head; // the editor shows changes as they come: a new version is only a checkpoint
    else if (state.follow && state.head > state.shown) {
      if (state.page <= state.shown) { // so do a page's flows: only words changed, and it shows them
        if (PN.listV === state.shown) PN.listV = state.head; // (as takeAnchor)
        state.shown = state.head; loadPageNotes(); // what threads say of their words may differ
      } else if (next && state.page <= next.v) return render(); // on its way
      else if ((auto || phone.matches) && !docBusy) openHead();
      else state.pendingHead = state.head;
    }
    render();
  }

  // ---------------- bridge ----------------
  var helloInfoSent = false, pendingHello = false;
  function toFrame(m) {
    if (!frame.contentWindow) return;
    m.__vitrine = 1;
    try { frame.contentWindow.postMessage(m, '*'); } catch (e) { }
  }
  function helloInfo() {
    return { caps: state.caps, capabilities: state.capabilities, level: state.level, peer: state.peer, connected: state.connected,
      user: boot.user ? { id: boot.user.id, name: boot.user.name, email: boot.user.email } : null, sample: !!(boot.user && boot.sample) };
  }
  function answerHello() { pendingHello = false; helloInfoSent = true; toFrame({ t: 'hello', info: helloInfo() }); }
  var OPS = { 'db.get': 1, 'db.query': 1, 'db.write': 1, 'db.acquire': 1, 'db.sub': 1, 'db.unsub': 1, 'room.join': 1, 'room.leave': 1, 'room.presence': 1, 'room.emit': 1, 'user.profiles': 1, 'user.search': 1 };
  var FIELDS = ['path', 'q', 'w', 'holder', 'ttlMs', 'data', 'room', 'topic', 'patch', 'ids', 'query'];
  var samplesInFlight = new Map(), sampleCache = new Map();
  var mics = new Map(); // the page's microphone streams, by its id (openMic)
  function closeMics() { mics.forEach(function (_, id) { closeMic(id); }); }

  // ---------------- db: saved snapshots and the HTTP fallback ----------------
  // activeSubs: the page's listeners (key "gen:sub"); pollSubs: those refreshed
  // over HTTP while the socket is down. Confirmed snapshots are saved in this
  // origin's IndexedDB (the sandboxed page has no durable storage) and served
  // first on the next visit, marked fromCache.
  var activeSubs = new Map(), pollSubs = new Set(), pollT = 0, POLL_MS = 30000;
  try { POLL_MS = +localStorage.getItem('vitrine.pollMs') || 30000; } catch (e) { }
  var idbP = null;
  function idb() {
    if (!boot.user || !window.indexedDB) return Promise.reject(new Error('no idb'));
    if (!idbP) idbP = new Promise(function (res, rej) {
      var r = indexedDB.open('vitrine', 2);
      r.onupgradeneeded = function () {
        var names = r.result.objectStoreNames;
        if (!names.contains('snaps')) r.result.createObjectStore('snaps', { keyPath: 'k' });
        if (!names.contains('live')) r.result.createObjectStore('live', { keyPath: 'k' }); // live documents' copies (onLive)
      };
      r.onsuccess = function () { r.result.onversionchange = function () { r.result.close(); idbP = null; }; res(r.result); };
      r.onerror = function () { rej(r.error); };
      r.onblocked = function () { idbP = null; rej(new Error('idb blocked')); }; // a tab of an older version holds it open
    });
    return idbP;
  }
  function cacheKey(sig) { return boot.user.id + '|' + A.id + '|' + sig; }
  function cacheGet(sig) {
    return idb().then(function (db) {
      return new Promise(function (res) {
        var q = db.transaction('snaps').objectStore('snaps').get(cacheKey(sig));
        q.onsuccess = function () { var v = q.result; res(v && Date.now() - v.at < 30 * 864e5 ? v : null); };
        q.onerror = function () { res(null); };
      });
    }).catch(function () { return null; });
  }
  function cachePut(sig, doc, docs) {
    var rec = { k: cacheKey(sig), at: Date.now(), doc: doc || null, docs: docs || null };
    try { if (JSON.stringify(rec).length > 1048576) return; } catch (e) { return; }
    idb().then(function (db) { db.transaction('snaps', 'readwrite').objectStore('snaps').put(rec); }).catch(function () { });
  }
  function deliverSnap(key, doc, docs, fromCache) {
    var pend = activeSubs.get(key);
    if (!fromCache && pend && pend.cached) {
      return pend.cached.then(function () { if (pend.cached) { pend.cached = null; } deliverSnap(key, doc, docs, false); });
    }
    var i = key.indexOf(':');
    if (+key.slice(0, i) !== state.gen) return;
    var s = activeSubs.get(key);
    if (s) {
      if (fromCache && s.real) return; // the store already answered
      if (!fromCache) { s.real = true; cachePut(s.sig, doc, docs); }
    }
    toFrame({ t: 'ev', ev: 'db.snap', sub: key.slice(i + 1), doc: doc, docs: docs, fromCache: fromCache });
  }
  function dbHTTP(msg) {
    return fetch('/api/db/' + A.id, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-CSRF': boot.csrf || '' },
      body: JSON.stringify(msg) }).then(function (r) {
      return r.json().then(function (j) { if (j.error) throw j.error; return j.result; }, function () { throw { code: 'unavailable', message: 'HTTP ' + r.status }; });
    }, function () { throw { code: 'unavailable', message: 'the store cannot be reached' }; });
  }
  function pollOne(key) {
    var s = activeSubs.get(key);
    if (!s) return Promise.resolve();
    return dbHTTP(s.q ? { op: 'db.query', q: s.q } : { op: 'db.get', path: s.path }).then(function (r) {
      if (!activeSubs.has(key) || state.connected) return;
      if (s.q) deliverSnap(key, null, (r && r.docs) || [], false); else deliverSnap(key, r, null, false);
    });
  }
  function schedulePoll(ms) { clearTimeout(pollT); pollT = setTimeout(pollTick, ms); }
  function pollTick() {
    pollT = 0;
    if (state.connected || !pollSubs.size) return;
    if (document.visibilityState === 'visible') pollSubs.forEach(function (k) { pollOne(k).catch(function () { }); });
    schedulePoll(POLL_MS);
  }
  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'visible' && !state.connected && pollSubs.size) schedulePoll(0);
  });
  function routeOp(msg) {
    var key = msg.sub;
    if (msg.op === 'db.sub') {
      var sub = { path: msg.path, q: msg.q, sig: JSON.stringify(msg.q || msg.path), real: false };
      activeSubs.set(key, sub);
      // the saved copy (if any) always goes first: live snapshots wait for this lookup
      sub.cached = cacheGet(sub.sig).then(function (v) { if (v) deliverSnap(key, v.doc, v.docs, true); });
    } else if (msg.op === 'db.unsub') {
      activeSubs.delete(key); pollSubs.delete(key);
    }
    if (state.connected || msg.op.indexOf('db.') !== 0) return wsSend(msg);
    // no live socket: db goes over plain HTTP
    if (msg.op === 'db.unsub') return Promise.resolve(true);
    if (msg.op === 'db.sub') {
      pollSubs.add(key);
      if (!pollT) schedulePoll(POLL_MS);
      return pollOne(key).then(function () { return true; }, function (e) {
        if (e && e.code === 'unavailable') return true; // keep retrying quietly, like the live path
        activeSubs.delete(key); pollSubs.delete(key);
        throw e;
      });
    }
    return dbHTTP(msg);
  }

  window.addEventListener('message', function (ev) {
    var f = ev.source === frame.contentWindow ? frame : next && ev.source === next.contentWindow ? next : null, m = ev.data;
    if (m && m.__vitrine_l === 1 && m.t === 'save') return liveSave(m); // (a page that is going has no source any more)
    if (!f || !m) return;
    if (m.__vitrine_l === 1) { if (A.kind !== 'markdown') onLive(m, f); }
    else if (f === frame) fromFrame(m);
    else {
      if (m.__vitrine === 1 && m.t === 'hello') { next.hi = true; next.contentWindow.postMessage({ __vitrine: 1, t: 'wait' }, '*'); } // it is answered when it is shown
      if (next.held.length < 1000 && m.__vitrine_open !== 1) next.held.push(m);
    }
  });
  function fromFrame(m) {
    if (m && m.__vitrine_md === 1) { if (typeof m.y === 'number') mdPos = m; return; }
    if (m && m.__vitrine_open === 1 && typeof m.url === 'string') { openOut(m.url); return; }
    if (m && m.__vitrine_hash === 1) { onHash(m.hash); return; }
    if (m && m.__vitrine_c === 1) { if (A.kind === 'markdown' || A.kind === 'live') onDoc(m); return; }
    if (m && m.__vitrine_pick === 1) { if (A.kind === 'html') onPick(m); return; }
    if (!m || m.__vitrine !== 1 || typeof m.nonce !== 'string') return;
    if (m.t === 'hello') {
      if (state.nonce === m.nonce) { if (helloInfoSent) answerHello(); return; }
      var first = state.nonce === null;
      state.nonce = m.nonce;
      state.gen++;
      samplesInFlight.forEach(function (c) { c.abort(); }); samplesInFlight.clear();
      closeMics();
      activeSubs.clear(); pollSubs.clear();
      helloInfoSent = false;
      // don't hold the page hostage to the socket: after 3 s it starts over HTTP
      var reply = function () {
        if (state.connected) return answerHello();
        pendingHello = true;
        setTimeout(function () { if (pendingHello) answerHello(); }, 3000);
      };
      if (first) reply();
      else wsSend({ op: 'frame.reset', keep: keepLives }).then(function (r) { if (r && r.peer) state.peer = r.peer; reply(); }, reply);
      keepLives = false;
      return;
    }
    if (m.nonce !== state.nonce) return;
    var gen = state.gen;
    if (m.t === 'op') {
      if (!OPS[m.op]) return toFrame({ t: 're', id: m.id, error: { code: 'invalid_argument', message: 'unknown op' } });
      var msg = { op: m.op };
      FIELDS.forEach(function (k) { if (m[k] !== undefined) msg[k] = m[k]; });
      if (m.sub) msg.sub = gen + ':' + m.sub;
      routeOp(msg).then(function (r) { if (gen === state.gen) toFrame({ t: 're', id: m.id, result: r }); },
        function (e) { if (gen === state.gen) toFrame({ t: 're', id: m.id, error: e }); });
    } else if (m.t === 'sample') {
      runSample(m.id, m.req || {}, gen);
    } else if (m.t === 'snap') {
      if (autoSnap && !snapping) gotAutoSnap(m); else gotSnap(m);
    } else if (m.t === 'sample.abort') {
      var c = samplesInFlight.get(gen + ':' + m.id); if (c) c.abort();
    } else if (m.t === 'mic') {
      openMic(m.id, m.want || {}, gen);
    } else if (m.t === 'mic.stop') {
      closeMic(m.id);
    }
  }

  // The page's #hash (web/harden.js) is kept in the address bar, so the link
  // and Copy link open the page where it is: a deck on its slide. A hash
  // typed or pasted there goes to the page. Not a new history entry: the
  // frame's own hash change already made one.
  function onHash(h) {
    if (typeof h !== 'string' || (h && h.charAt(0) !== '#') || h.length > 2048 || h === location.hash) return;
    history.replaceState(history.state, '', location.pathname + location.search + h);
  }
  window.addEventListener('hashchange', function () {
    if (frame.contentWindow) frame.contentWindow.postMessage({ __vitrine_hash: 1, hash: location.hash }, '*');
  });

  // ---------------- live documents, and the flows of pages ----------------
  // An editor (web/live_core.js) has no network or storage of its own: its
  // messages to the server, and the copy it keeps for the next visit (the
  // text and the edits the server has not confirmed), go through here.
  // A frame's lives are the live texts it shows, by flow ('' for a live
  // document): {f, flow, on: it was answered, joined, key}. An answer goes only
  // to the one that asked, if the frame still has it. Its flows are those the
  // page has boxes for: its scripts get no others, whoever is looking.
  frame.lives = Object.create(null); frame.flows = state.flows;
  var LIVE_OPS = { 'live.join': 1, 'live.push': 1, 'live.cursor': 1, 'live.hash': 1 };
  function liveNow() { return A.kind === 'live' && state.follow && !state.pinned; }
  function mayLive(flow, f) { // a page's flows are live only on the page as it is now
    return flow ? A.kind === 'html' && state.follow && !state.pinned && f.flows.indexOf(flow) >= 0 : liveNow();
  }
  function toLive(l, m) {
    if (!l.on || l.f.lives[l.flow] !== l) return;
    m = Object.assign({ __vitrine_l: 1 }, m);
    if (l.flow) m.flow = l.flow;
    try { l.f.contentWindow.postMessage(m, '*'); } catch (e) { }
  }
  function eachLive(flow, m) { // null: all
    [frame, next].forEach(function (f) { if (f) Object.values(f.lives).forEach(function (l) { if (flow === null || flow === l.flow) toLive(l, m); }); });
  }
  // toPage speaks to the page's boxes as a whole
  function toPage(m) { m.__vitrine_l = 1; try { frame.contentWindow.postMessage(m, '*'); } catch (e) { } }
  function liveKey(flow, sess) { return boot.user.id + '|' + A.id + (flow && '/' + flow) + '|' + sess; }
  function liveSaved(flow) {
    return idb().then(function (db) {
      return new Promise(function (res) {
        var q = db.transaction('live').objectStore('live').getAll(IDBKeyRange.bound(liveKey(flow, ''), liveKey(flow, '\uffff')));
        q.onsuccess = function () { res(q.result || []); };
        q.onerror = function () { res([]); };
      });
    }).catch(function () { return []; });
  }
  // liveSave keeps a live text's copy on the device. It may be the last of a page
  // that is gone (its l isn't the frame's any more), so it is known by the key it got.
  var liveKeys = new Map();
  function liveGone(f) { // its last copies come within moments (or, over a slow line, until the page after it is there)
    var ls = Object.values(f.lives);
    if (ls.length) setTimeout(function () { ls.forEach(function (l) { liveKeys.delete(l.key); }); }, 60000);
  }
  function mayKeep(flow) { return !flow || (LV[state.level] || 0) >= LV.edit; } // (a change of access loads all this again)
  function liveSave(m) {
    var l = liveKeys.get(m.key), flow = l && l.flow;
    if (!l || !m.rec || typeof m.rec.sess !== 'string' || !boot.user) return;
    if (!mayKeep(flow)) return toLive(l, { t: 'kept', ok: true });
    // One transaction: if the record can't be written, those it replaces stay.
    // A replaced record goes only if it is the one adopted (same at): its tab may have saved more since.
    var rec = Object.assign({}, m.rec, { k: liveKey(flow, m.rec.sess), at: Date.now() });
    var drop = (Array.isArray(m.drop) ? m.drop : []).filter(function (o) { return o && typeof o.sess === 'string'; });
    var kept = function (ok) { toLive(l, { t: 'kept', ok: ok }); };
    idb().then(function (db) {
      var tx = db.transaction('live', 'readwrite'), st = tx.objectStore('live');
      tx.oncomplete = function () { kept(true); };
      tx.onabort = function () { kept(false); };
      st.put(rec);
      drop.forEach(function (o) {
        st.get(liveKey(flow, o.sess)).onsuccess = function (e) { var r = e.target.result; if (r && r.at === o.at) st.delete(liveKey(flow, o.sess)); };
      });
    }).catch(function () { kept(false); });
  }
  function onLive(m, f) {
    var flow = typeof m.flow === 'string' ? m.flow : '', l = f.lives[flow];
    if (!flow && A.kind === 'html') return onPageText(m, f);
    if (m.t === 'init') {
      if (!mayLive(flow, f)) return;
      if (l) liveKeys.delete(l.key); // that page is gone, and its last copy came before this
      l = f.lives[flow] = { f: f, flow: flow, on: false, joined: false, key: Array.from(crypto.getRandomValues(new Uint32Array(4))).join('-') };
      liveKeys.set(l.key, l);
      // another tab with an older vitrine open can hold the database's upgrade back: don't wait for it
      // (who only reads a page has none: its scripts could leave edits there, to be sent once this person may edit)
      Promise.race([mayKeep(flow) ? liveSaved(flow) : [], new Promise(function (res) { setTimeout(res, 2000, []); })]).then(function (saved) {
        if (!mayLive(flow, f)) return;
        l.on = true;
        // who is looking is not for a page's scripts: its texts only need to know whether someone is signed in
        saved.forEach(function (r) { delete r.k; });
        toLive(l, { t: 'init', key: l.key, level: state.level, connected: state.connected, saved: saved,
          user: !boot.user ? null : flow ? {} : { id: boot.user.id, name: boot.user.name } });
      });
      return;
    }
    if (!l || !l.on) return;
    if (m.t === 'send' && m.msg) {
      var msg = { op: m.msg.op };
      if (!LIVE_OPS[msg.op]) return toLive(l, { t: 're', id: m.id, error: { code: 'invalid_argument', message: 'unknown op' } });
      if (!state.connected) return toLive(l, { t: 're', id: m.id, error: { code: 'unavailable', message: 'offline' } });
      if (flow) msg.flow = flow;
      ['since', 'sessions', 'ops', 'a', 'h', 'rev', 'hash'].forEach(function (k) { if (m.msg[k] !== undefined) msg[k] = m.msg[k]; });
      wsSend(msg).then(function (r) { if (msg.op === 'live.join') l.joined = true; toLive(l, { t: 're', id: m.id, result: r }); },
        function (e) { if (msg.op === 'live.join' && e && e.code === 'not_found') l.joined = true; toLive(l, { t: 're', id: m.id, error: e }); });
    }
  }
  // what a page's boxes say as a whole (web/flow.js). Hints, as from pick.js:
  // the page's own scripts can post the same.
  function onPageText(m, f) {
    if (f !== frame) return;
    if (m.t === 'parked') {
      if (!next || !next.asked) { if (m.ok === true) toPage({ t: 'unpark' }); return; } // asked for a version that is out of date meanwhile
      next.asked = 0; // it answers
      if (m.ok === true) showNext(typeof m.at === 'string' && typeof m.a === 'string' && typeof m.h === 'string' ? m : {});
      // someone types on and on, or the page won't have it: say that it is there, to click on
      else if (!state.pendingHead && Date.now() - next.at > HOLD_MS) { state.pendingHead = next.v; render(); }
    } else if (m.t === 'note') {
      // words to comment on: only when someone clicked or pressed a key for it, and never over a comment
      // or reply being written (its keys count as well, so a page's script could move it elsewhere)
      if (!pageNotes() || !mayLive(m.at, f) || typeof m.a !== 'string' || typeof m.b !== 'string' || typeof m.quote !== 'string') return;
      if (navigator.userActivation && !navigator.userActivation.isActive) return;
      if (PN.picking || PN.on && (PN.edit || (PN.text || '').trim() || PN.active && (PN.replies[PN.active] || '').trim())) {
        PN.msg = 'Finish what you are writing here first, or cancel it.'; renderNotes();
        return;
      }
      PN.draft = { flow: m.at, a: m.a.slice(0, 40), b: m.b.slice(0, 40), quote: m.quote.slice(0, 20000) }; // (the server takes 10000 characters)
      PN.msg = '';
      openNotes(true);
      focusDraft();
    } else if (m.t === 'open' && PN.on) openThread(m.id);
  }
  // sendNotes gives the page's boxes the threads on their words. They always have
  // them (a paste keeps words with a thread, live_core.js), and show them while the panel is open
  function sendNotes() {
    if (A.kind !== 'html') return;
    var list = PN.list.filter(function (c) { return c.flow && !c.parent && (PN.done || !c.resolved); }).map(function (c) {
      return { id: c.id, flow: c.flow, a: c.a, b: c.b, done: !!c.resolved, on: c.id === PN.active };
    });
    if (PN.draft && PN.draft.flow) list.push({ id: '', flow: PN.draft.flow, a: PN.draft.a, b: PN.draft.b, done: false, on: true });
    toPage({ t: 'notes', list: list, show: PN.on });
  }

  // ---------------- comments (documents) ----------------
  // A document's frame draws its comments (web/comments.js) but has no
  // network: the threads, placed in the version it shows, and every change
  // go through here. While someone writes a comment there, a new version
  // waits. A live document has them in its editor, on the document as it is
  // now (the editor places them); a saved copy of it shows none.
  // notesResolved: the reader asked to see resolved threads too (kept across versions).
  var docReady = false, docBusy = false, notesSeq = 0, notesResolved = false;
  function mayComment() { return (A.kind === 'markdown' || liveNow()) && !!boot.user && (LV[state.level] || 0) >= LV.interact && !state.pinned; }
  function toDoc(m) { m.__vitrine_c = 1; try { frame.contentWindow.postMessage(m, '*'); } catch (e) { } }
  function loadNotes() {
    if (A.kind === 'html') return loadPageNotes();
    if (!mayComment() || !docReady) return;
    var n = state.shown, my = ++notesSeq, live = liveNow(); // only the latest answer counts
    api('GET', '/api/artifacts/' + A.id + '/comments' + (live ? '' : '?v=' + n)).then(function (j) {
      if (my === notesSeq && (live ? liveNow() : n === state.shown) && docReady) toDoc({ t: 'comments', list: j.comments, me: { id: boot.user.id, name: boot.user.name }, mod: LV[state.level] >= LV.edit, resolved: notesResolved });
    }, function () { });
  }
  function onDoc(m) {
    if (m.t === 'ready') { docReady = true; return loadNotes(); }
    // the frame's window stays the same across versions: until the new one is
    // ready, what comes is from the old one, about text no longer shown
    if (!docReady) return;
    if (m.t === 'busy') {
      docBusy = !!m.on;
      if (!docBusy && state.pendingHead && (auto || phone.matches)) load(state.pendingHead);
      return;
    }
    if (m.t === 'show') { notesResolved = !!m.resolved; return; }
    if (!mayComment() || typeof m.ref !== 'number') return;
    var base = '/api/artifacts/' + A.id + '/comments', one = base + '/' + encodeURIComponent(String(m.id)), p;
    if (m.t === 'add') p = api('POST', base, A.kind === 'live' ? { body: m.body, parent: m.parent, a: m.a, b: m.b }
      : { body: m.body, parent: m.parent, version: state.shown, start: m.start, end: m.end, quote: m.quote });
    else if (m.t === 'resolve' || m.t === 'reopen') p = api('POST', one, { resolved: m.t === 'resolve' });
    else if (m.t === 'edit') p = api('POST', one, { body: m.body });
    else if (m.t === 'delete') p = api('DELETE', one);
    else return;
    p.then(function (j) { toDoc({ t: 'done', ref: m.ref, comment: j.comment }); }, function (e) { toDoc({ t: 'done', ref: m.ref, error: e.message }); });
  }

  // ---------------- comments (pages) ----------------
  // On an html page a thread is on an element, and its id is in the page
  // (htmlanchor.go). The page's own scripts run in the frame, so the threads
  // are drawn here, in a panel; the frame (web/pick.js) only picks an element
  // and marks those with threads. What it posts is a hint: the person writes
  // the comment here, and the server checks the element. Nothing it posts
  // costs a request: the page could post it in a loop.
  // A page can have a place of its own for the threads (the next part): they
  // are then drawn there, and the panel stays closed.
  // PN.on: the threads show, in the panel or the page's place, and are marked in the page; list: the threads placed on version listV;
  // draft: {v, at, a, k, quote} of the element picked (a: the way to it from
  // the element at, for one the page's script made; k: the item it is, named by the script); text: the words typed for it,
  // kept across a new pick; replies: words typed per thread; box: the open
  // thread's reply box, kept across lists (a reply being sent stays so);
  // msg: a note for the reader about picking; loadErr: why the list could not
  // be loaded; frameV: the version the frame was asked for (load): its
  // ordinals are that version's; none: the frame's page has no ordinals;
  // edit: {id, text, node} of one's own comment being changed; moved: the threads
  // whose element shows other words now, as the frame says (a hint, as all it says).
  var PN = { on: false, list: [], listV: 0, seq: 0, active: '', draft: null, text: '', picking: false, wantPick: false, done: false, replies: {}, box: null,
    msg: '', loadErr: '', stale: false, frameV: 0, none: false, edit: null, moved: {} };
  // The page's place: ask: someone opened the comments (the button, a mark, words to comment on); off: or closed
  // them; has: the page has a place; at: where it is, as the page last said, or null while it shows none; seq,
  // said: what the page was told last; wait: its answer is awaited; side: the panel was opened for want of a place,
  // and stays; closing: they go once the page shows them whether or not one is open; focus: the new comment's
  // box gets the focus once it shows; moved: when the place last moved
  var PL = { ask: false, off: false, has: false, at: null, seq: 0, said: '', wait: 0, side: false, closing: false, focus: false, moved: 0, h: 0, style: '', opened: 0 };
  // takeAnchor: version h only added a thread's id to an element (htmlanchor.go).
  // On the version before, the frame shows that page already: it is shown as h.
  function takeAnchor(h) {
    if (A.kind !== 'html' || !state.follow || state.shown !== state.head || h !== state.head + 1) return false;
    if (PN.listV === state.shown) PN.listV = h; // its elements' ordinals are the same: the marks stay until the new list
    state.head = state.shown = h; render(); loadNotes();
    return true;
  }
  var pdown = false; // a pointer is down in this page: what it pressed must stay until the click
  document.addEventListener('pointerdown', function () { pdown = true; }, true);
  document.addEventListener('pointerup', function () { pdown = false; }, true);
  document.addEventListener('pointercancel', function () { pdown = false; }, true);
  function pageNotes() { return A.kind === 'html' && !!boot.user && (LV[state.level] || 0) >= LV.interact && !state.pinned && state.follow; }
  function toPick(m) { m.__vitrine_pick = 1; try { frame.contentWindow.postMessage(m, '*'); } catch (e) { } }
  function loadPageNotes() {
    if (!pageNotes()) return;
    var n = state.shown, my = ++PN.seq;
    api('GET', '/api/artifacts/' + A.id + '/comments?v=' + n).then(function (j) {
      if (my !== PN.seq || n !== state.shown) return;
      PN.list = j.comments || []; PN.listV = n; PN.loadErr = '';
      // a thread gone meanwhile (resolved, deleted) is not open any more: a reply to it holds nothing back
      if (PN.active && !shownThreads().some(function (t) { return t.root.id === PN.active; })) PN.active = '';
      if (PN.edit && !PN.list.some(function (c) { return c.id === PN.edit.id; })) PN.edit = null;
      renderNotes(); setBusy(notesBusy());
    }, function (e) {
      if (my !== PN.seq) return;
      PN.loadErr = 'The comments could not be loaded: ' + e.message; renderNotes();
    });
  }
  // a new page goes into the frame (load): what was picked on the old one is not on it
  function pageLeft() {
    if (PN.picking) { PN.picking = false; PN.wantPick = true; }
    if (PN.draft && !PN.draft.flow) { PN.draft = null; PN.msg = 'The page changed: pick the element again.'; }
    placeLeft();
    if (PN.on || PN.list.length) renderNotes();
  }
  // busy: a new version waits while someone picks or writes in the open panel (their element is in the page shown)
  function setBusy(b) {
    docBusy = b;
    if (!b && state.pendingHead && (auto || phone.matches)) openHead();
  }
  function notesBusy() { return PN.on && (PN.picking || !!PN.draft || !!(PN.active && (PN.replies[PN.active] || '').trim())); }
  // n: the thread's number, on its card and its mark: in the order threads were
  // started (the list's order), resolved ones counted, so numbers don't shift
  function threads() {
    var by = {}, out = [];
    PN.list.forEach(function (c) { if (!c.parent) { by[c.id] = { root: c, replies: [], n: out.length + 1 }; out.push(by[c.id]); } });
    PN.list.forEach(function (c) { if (c.parent && by[c.parent]) by[c.parent].replies.push(c); });
    return out;
  }
  function shownThreads() { return threads().filter(function (t) { return PN.done || !t.root.resolved; }); }
  function sendMarks() {
    var at = {}, marks = [];
    if (PN.on && PN.listV === state.shown) shownThreads().forEach(function (t) {
      if (t.root.at == null) return;
      var k = JSON.stringify([t.root.at, t.root.a || '', t.root.b || '']), m = at[k];
      if (!m) { m = at[k] = { at: t.root.at, a: t.root.a || '', k: t.root.b || '', q: t.root.quote || '', id: t.root.id, ids: [], n: '', on: false }; marks.push(m); }
      m.ids.push(t.root.id);
      m.n += (m.n ? ',' : '') + t.n; // threads on one element: one mark, their numbers
      if (t.root.id === PN.active) { m.id = t.root.id; m.on = true; }
    });
    var key = JSON.stringify(marks);
    if (key !== PN.marks) { PN.marks = key; toPick({ t: 'marks', marks: marks }); }
  }
  function openNotes(on) {
    PN.on = PL.ask = on; PL.off = !on; PL.side = PL.closing = PL.focus = false;
    tellPlace(); putNotes();
    if (!on) pickMode(false);
    else if (PN.wantPick && !PN.picking && pageNotes()) return pickMode(true); // asked for before the page came
    renderNotes();
    setBusy(notesBusy());
  }
  function pickMode(on) {
    // the element must be in the latest page: a newer one waiting comes first, and picking starts on it (onPick, ready)
    if (on && state.head > state.shown) { PN.wantPick = true; return load(state.head); }
    PN.picking = on; PN.wantPick = false;
    toPick({ t: 'pick', on: on });
    if (!on) PN.msg = ''; // a note about picking again stays while picking
    setBusy(notesBusy());
    if (PN.on) renderNotes(); else drawPick();
  }
  // picking, or about to once the newer page is in
  function drawPick() {
    var on = PN.picking || PN.wantPick;
    $('pickHint').hidden = !on;
    $('pickBtn').textContent = on ? 'Cancel' : 'Comment on an element';
    document.body.classList.toggle('picking', on);
  }
  function onPick(m) {
    // the page the frame was asked for is in (the old one, still there while a new one loads, says
    // its own version): its marks, and picking if it was asked for (the old page may have had the message).
    // The page can post this too: it costs no request (load asks for the threads)
    if (m.t === 'ready' && m.v === PN.frameV) {
      PN.marks = null; PL.said = ''; PN.moved = {}; sendMarks(); sendNotes();
      PN.none = m.n === 0; // too big or too deep: the server gave it no ordinals (htmlanchor.go)
      if (PN.none && (PN.wantPick || PN.picking)) pickMode(false);
      else if ((PN.wantPick || PN.picking) && PN.on && pageNotes()) pickMode(true);
      if (PN.on) renderNotes();
      return;
    }
    if (m.t === 'place' && m.v === PN.frameV) return onPlace(m);
    if (!pageNotes()) return;
    if (m.t === 'away') return onAway();
    if (m.t === 'cancel') return pickMode(false);
    if (m.t === 'moved' && Array.isArray(m.ids)) {
      var mv = {};
      m.ids.forEach(function (id) { if (typeof id === 'string' && PN.list.some(function (c) { return c.id === id; })) mv[id] = true; });
      if (JSON.stringify(mv) !== JSON.stringify(PN.moved)) { PN.moved = mv; renderNotes(); }
      return;
    }
    // an element of the page the frame was asked for: its ordinals are that version's
    if (m.t === 'picked' && PN.picking && m.v === PN.frameV && typeof m.at === 'number' && m.at >= 0 && m.at % 1 === 0) {
      var str = function (x, n) { return typeof x === 'string' ? x.slice(0, n) : ''; };
      PN.draft = { v: PN.frameV, at: m.at, a: str(m.a, 1000), k: str(m.k, 200), quote: str(m.quote, 1000) };
      pickMode(false);
      focusDraft();
      return;
    }
    if (m.t === 'open' && PN.on) openThread(m.id); // a badge: they are there only while the threads show
  }
  function openThread(id) {
    if (typeof id !== 'string' || !PN.list.some(function (c) { return c.id === id; })) return;
    PN.active = id; PL.ask = true; PL.opened = Date.now();
    tellPlace(); putNotes(); renderNotes(); setBusy(notesBusy());
    var card = $('notesList').querySelector('[data-id="' + CSS.escape(id) + '"]');
    if (card) card.scrollIntoView({ block: 'nearest' });
  }
  function clipQuote(s) { s = String(s || '').replace(/\s+/g, ' ').trim(); return s.length > 300 ? s.slice(0, 300) + '…' : s; }
  // composer: a textarea with Cancel and a button; submit(body) returns a promise
  function composer(hint, label, text, onText, submit, cancel) {
    var ta = el('textarea', { rows: '2', placeholder: hint, 'aria-label': hint }), err = el('div', { class: 'err' });
    ta.value = text || '';
    var ok = el('button', { class: 'primary small', type: 'button', text: label });
    function go() {
      var v = ta.value.trim();
      if (!v || ok.disabled) return;
      ok.disabled = true; err.textContent = '';
      submit(v).then(function () { ok.disabled = false; }, function (e) { ok.disabled = false; err.textContent = e.message; });
    }
    ok.addEventListener('click', function (e) { e.stopPropagation(); go(); });
    ta.addEventListener('click', function (e) { e.stopPropagation(); });
    ta.addEventListener('input', function () { onText(ta.value); });
    ta.addEventListener('keydown', function (e) {
      if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); go(); }
      else if (e.key === 'Escape' && cancel) { e.stopPropagation(); cancel(); }
    });
    return el('div', {}, [ta, err, el('div', { class: 'row-btns' }, [cancel ? el('button', { class: 'small', type: 'button', text: 'Cancel', onclick: function (e) { e.stopPropagation(); cancel(); } }) : null, ok])]);
  }
  // a reply being typed holds the list back; once it is left, the list comes again (after the press that left it)
  function renderLater() {
    if (!PN.stale) return;
    if (pdown) return setTimeout(renderLater, 100);
    PN.stale = false; renderNotes();
  }
  // leave the list's textarea, which holds the list back (renderNotes)
  function leaveList() { var a = document.activeElement; if (a && $('notesList').contains(a)) a.blur(); }
  function renderNotes() {
    var ts = threads(), open = ts.filter(function (t) { return !t.root.resolved; }).length, done = ts.length - open;
    $('notesCount').textContent = open ? String(open) : '';
    $('notesBtn').hidden = !pageNotes();
    sendMarks(); sendNotes(); tellPlace();
    if (!PN.on) return;
    $('pickBtn').hidden = !pageNotes() || PN.none;
    $('notesDoneWrap').hidden = !done;
    $('notesDone').checked = PN.done;
    var msg = [PN.loadErr, PN.none ? 'Comments on elements are not available on this page: it is too big or too deeply nested.' : PN.msg].filter(Boolean).join(' ');
    $('notesMsg').textContent = msg;
    $('notesMsg').hidden = !msg;
    drawPick();
    // the draft: what was picked, and the comment on it (made again for each pick)
    var dr = $('notesDraft');
    if (!PN.draft) { dr.textContent = ''; dr.draft = null; }
    else if (dr.draft !== PN.draft) {
      var d = dr.draft = PN.draft;
      dr.textContent = '';
      dr.appendChild(el('div', { class: 'note on' }, [el('div', { class: 'quote', text: clipQuote(d.quote) }),
        composer('Add a comment…', 'Comment', PN.text, function (v) { PN.text = v; setBusy(notesBusy()); }, function (body) {
          return api('POST', '/api/artifacts/' + A.id + '/comments', d.flow ? { body: body, flow: d.flow, a: d.a, b: d.b, quote: d.quote }
            : { body: body, version: d.v, at: d.at, a: d.a, b: d.k, quote: d.quote }).then(function (j) {
            if (PN.draft !== d) return;
            PN.draft = null; PN.text = PN.msg = ''; PN.active = j.comment.id;
            // its version, before the socket says so (or if it is down): the list then has it
            if (d.flow || !takeAnchor(j.comment.version)) loadNotes();
            setBusy(notesBusy()); renderNotes();
          }, function (e) {
            if (e.data && typeof e.data.quote === 'string') { // on words that are not those shown: these are
              d.quote = e.data.quote;
              dr.querySelector('.quote').textContent = clipQuote(d.quote);
            } // or the page changed under it: the new one comes, to pick the element again there (the words stay)
            else if (e.status === 409 && PN.draft === d && state.head > state.shown) { PN.wantPick = PN.on; load(state.head); }
            throw e;
          });
        }, function () { PN.draft = null; PN.text = PN.msg = ''; setBusy(notesBusy()); renderNotes(); })]));
    }
    var list = $('notesList');
    if (list.contains(document.activeElement) && document.activeElement.tagName === 'TEXTAREA') {
      if (!PN.stale) { PN.stale = true; document.activeElement.addEventListener('blur', function () { setTimeout(renderLater, 0); }, { once: true }); }
      return;
    }
    PN.stale = false;
    var fa = document.activeElement, focused = fa && fa.parentNode === list ? fa.getAttribute('data-id') : ''; // a card the keyboard is on stays so
    list.textContent = '';
    var mod = LV[state.level] >= LV.edit, me = boot.user ? boot.user.id : '';
    var shown = shownThreads();
    if (!shown.length && !PN.draft) list.appendChild(el('p', { class: 'muted small notes-hint', text: 'No comments yet. Pick an element of the page to comment on it.' +
      (Object.keys(frame.lives).length ? ' For the words of a text people can edit: select them, then Comment.' : '') }));
    shown.forEach(function (t) {
      var r = t.root, on = r.id === PN.active;
      var card = el('div', { class: 'note' + (on ? ' on' : '') + (r.resolved ? ' done' : ''), 'data-id': r.id, tabindex: '0', role: 'button', 'aria-expanded': String(on) });
      card.addEventListener('keydown', function (e) { // a thread opens from the keyboard too
        if (e.target === card && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); card.click(); }
      });
      card.addEventListener('click', function () {
        PN.active = on ? '' : r.id;
        var near = inPlace(); // beside its words: the page moves only if they are out of sight
        if (!on && r.flow) toPage({ t: 'reveal', id: r.id, near: near });
        else if (!on && r.at != null) toPick({ t: 'reveal', at: r.at, a: r.a || '', k: r.b || '', q: r.quote || '', near: near });
        renderNotes(); setBusy(notesBusy());
      });
      card.appendChild(el('div', { class: 'head' }, [el('span', { class: 'pin', text: String(t.n), title: 'Its number on the page' }), el('div', { class: 'quote', text: clipQuote(r.quote) })]));
      if (r.resolved) card.appendChild(el('div', { class: 'warn', text: 'Resolved' }));
      if (r.gone) card.appendChild(el('div', { class: 'warn', text: r.flow ? 'The words it was on are gone.' : 'The element it was on is no longer in the page.' }));
      else if (r.changed) card.appendChild(el('div', { class: 'warn', text: 'The words changed since.' }));
      else if (PN.moved[r.id]) card.appendChild(el('div', { class: 'warn', text: 'It may have moved: the page draws something else where it was, so it is shown on the element around it.' }));
      [r].concat(t.replies).forEach(function (c) {
        var acts = el('span', { class: 'acts' });
        var act = function (label, fn) { acts.appendChild(el('button', { class: 'link small', type: 'button', text: label, onclick: function (e) { e.stopPropagation(); fn(); } })); };
        var one = '/api/artifacts/' + A.id + '/comments/' + encodeURIComponent(c.id);
        var after = function (p) { p.then(loadNotes, function (e) { alert(e.message); }); };
        if (c === r && (c.author_id === me || mod)) act(c.resolved ? 'Reopen' : 'Resolve', function () { after(api('POST', one, { resolved: !c.resolved })); });
        if (c.author_id === me) act('Edit', function () {
          PN.edit = { id: c.id, text: c.body }; renderNotes();
          var ta = $('notesList').querySelector('.c-edit textarea');
          if (ta) ta.focus();
        });
        if (c.author_id === me || mod) act('Delete', function () { if (confirm(c === r ? 'Delete this thread?' : 'Delete this comment?')) after(api('DELETE', one)); });
        card.appendChild(el('div', { class: 'c' }, [
          el('div', { class: 'c-h' }, [el('b', { text: c.author }), el('span', { class: 'muted small', text: fmtTime(c.created_at) + (c.edited ? ' (edited)' : '') }), acts]),
          PN.edit && PN.edit.id === c.id ? PN.edit.node || (PN.edit.node = editor(c, one)) : el('div', { class: 'c-t', text: c.body })
        ]));
      });
      // the reply box: the same one each time the open card is made again, so a reply being sent stays sent once
      if (on && !(PN.box && PN.box.id === r.id)) PN.box = { id: r.id, node: composer('Reply…', 'Reply', PN.replies[r.id], function (v) {
        if (v) PN.replies[r.id] = v; else delete PN.replies[r.id];
        setBusy(notesBusy());
      }, function (body) {
        return api('POST', '/api/artifacts/' + A.id + '/comments', { body: body, parent: r.id }).then(function () {
          delete PN.replies[r.id]; setBusy(notesBusy());
          leaveList(); // not what the person went on to
          if (PN.box && PN.box.id === r.id) PN.box = null;
          loadNotes();
        });
      }, null) };
      if (on) card.appendChild(PN.box.node);
      list.appendChild(card);
      if (r.id === focused) card.focus({ preventScroll: true });
    });
    arrange();
  }

  // ---------------- the page's own place for its comments ----------------
  // <live-comments> in a page is an empty place (web/place.js): the page says
  // where it is, and #notesBody, what the panel has in it, is laid over the
  // frame there. It stays in this page, so the page's scripts can neither read
  // the threads nor press anything in them. What the page says is checked:
  // numbers and colours only, and the words are always legible.
  function inPlace() { return PN.on && !PL.side && !!PL.at; }
  // putNotes: the threads in the page's place, or the panel, or nowhere
  function putNotes() {
    var place = $('place'), body = $('notesBody'), here = inPlace(), panel = PN.on && PL.ask && !here && !PL.wait;
    if (panel && PL.has && !PL.side) { PL.side = true; tellPlace(); } // with the panel open the page is narrower: its place may come and go with that
    $('notes').hidden = !panel;
    if (panel) $('history').hidden = true;
    document.body.classList.toggle('notes-on', panel);
    $('notesBtn').setAttribute('aria-pressed', String(panel || here));
    place.hidden = !here;
    var to = here ? place : $('notes');
    if (body.parentNode !== to && (here || panel)) {
      var a = document.activeElement, had = body.contains(a), s = had && a.tagName === 'TEXTAREA' ? [a.selectionStart, a.selectionEnd] : null;
      to.appendChild(body);
      if (had) { a.focus({ preventScroll: true }); if (s) a.setSelectionRange(s[0], s[1]); }
    }
    if (here) drawPlace();
    else if (body.parentNode === $('notes')) { body.removeAttribute('style'); undoMargin(); }
    if (PL.focus && (here || panel)) focusDraft();
  }
  function focusDraft() {
    var ta = $('notesDraft').querySelector('textarea');
    if (ta) ta.focus({ preventScroll: inPlace() });
    PL.focus = !!ta && document.activeElement !== ta; // it does not show yet
  }
  // tellPlace: what the page's place has to hold. Its answer says where it is then
  function tellPlace() {
    if (A.kind !== 'html' || !PL.has) return;
    var on = PN.on && !PL.side && pageNotes(), n = on ? shownThreads().length : 0;
    var active = on && (PL.ask || !!PN.active || !!PN.draft || PN.picking || PN.wantPick);
    var key = n + '|' + active, old = PL.said.split('|').slice(0, 2).join('|');
    if (PL.said === key + '|' + PL.h) return;
    PL.said = key + '|' + PL.h; PL.seq++;
    if (key !== old) { // it may come or go
      clearTimeout(PL.wait);
      PL.wait = setTimeout(function () { PL.wait = 0; putNotes(); }, 700);
    }
    toPick({ t: 'place', seq: PL.seq, count: n, active: active, h: PL.h });
  }
  // a new page goes into the frame: its place, if it has one, is somewhere else
  function placeLeft() {
    var was = inPlace();
    PL.at = null; PL.has = false; PL.said = ''; PL.side = false;
    clearTimeout(PL.wait);
    PL.wait = was ? setTimeout(function () { PL.wait = 0; putNotes(); }, 3000) : 0; // else the panel would open for a moment
    putNotes();
  }
  function onPlace(m) {
    var nums = function (a, n) { return Array.isArray(a) && a.length === n && a.every(function (x) { return typeof x === 'number' && isFinite(x) && Math.abs(x) < 1e7; }); };
    var had = PL.has;
    PL.has = m.has === true;
    if (!pageNotes()) return;
    if (PL.has && !had) {
      if (!PN.on && !PL.off) { PN.on = true; renderNotes(); } // the page shows them by itself
      tellPlace();
    } else if (had && !PL.has && !PL.ask) { PN.on = false; renderNotes(); }
    if (PL.has && m.seq !== PL.seq) return; // from before it was told
    if (PL.has || !PL.at) { clearTimeout(PL.wait); PL.wait = 0; }
    var old = PL.at;
    PL.at = PL.has && nums(m.box, 4) && nums(m.clip, 4) ? { box: m.box, clip: m.clip, lim: m.lim === true, layout: m.layout === 'margin' || m.layout === 'row' ? m.layout : 'list',
      tops: m.tops && typeof m.tops === 'object' ? m.tops : {}, style: m.style && typeof m.style === 'object' ? m.style : {} } : null;
    if (PL.at && (!old || Math.abs(old.box[0] - m.box[0]) + Math.abs(old.box[1] - m.box[1]) > 4)) PL.moved = performance.now();
    if (PL.closing) { PL.closing = false; if (PL.at) return openNotes(false); }
    putNotes();
  }
  // a click in the page, beside the comments: the open thread closes, unless someone is writing in it
  function onAway() {
    if (!inPlace() || notesBusy() || PN.edit || Date.now() - PL.opened < 300) return;
    PN.active = ''; PL.ask = false; renderNotes();
  }
  // any CSS colour as [r, g, b, a], or null
  var ink = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
  ink.canvas.width = ink.canvas.height = 1;
  function rgba(c) {
    if (typeof c !== 'string' || c.length > 200 || !CSS.supports('color', c)) return null;
    ink.clearRect(0, 0, 1, 1); ink.fillStyle = '#000'; ink.fillStyle = c; ink.fillRect(0, 0, 1, 1);
    return Array.from(ink.getImageData(0, 0, 1, 1).data);
  }
  function over(c, b) { var a = c[3] / 255; return [0, 1, 2].map(function (i) { return Math.round(c[i] * a + b[i] * (1 - a)); }).concat(255); }
  function light(c) {
    var l = c.slice(0, 3).map(function (x) { x /= 255; return x <= .03928 ? x / 12.92 : Math.pow((x + .055) / 1.055, 2.4); });
    return .2126 * l[0] + .7152 * l[1] + .0722 * l[2];
  }
  function contrast(a, b) { var x = light(a), y = light(b); return (Math.max(x, y) + .05) / (Math.min(x, y) + .05); }
  function css(c) { return 'rgb(' + c.slice(0, 3).join(' ') + ')'; }
  // the page's colours, but never words that can't be read: someone answers what they say
  function dress(s) {
    var key = JSON.stringify(s), place = $('place').style;
    if (key === PL.style) return;
    PL.style = key;
    var white = [255, 255, 255, 255], black = [20, 20, 20, 255];
    var some = function (c) { c = rgba(c); return c && c[3] > 0 ? c : null; };
    var num = function (x, lo, hi, d) { return typeof x === 'number' && isFinite(x) ? Math.max(lo, Math.min(hi, x)) : d; };
    var page = over(some(s.page) || white, white), bg = over(some(s.bg) || page, page);
    var best = contrast(white, bg) > contrast(black, bg) ? white : black;
    var pick = function (c, min) { c = c && over(c, bg); return c && contrast(c, bg) >= min ? c : null; };
    var fg = pick(some(s.fg), 4.5) || pick(some(s.color), 4.5) || best;
    var mix = function (a) { return over([fg[0], fg[1], fg[2], a * 255], bg); };
    var acc = pick(some(s.accent), 1.5) || fg;
    var vars = { '--bg': css(bg), '--card': css(bg), '--fg': css(fg), '--muted': css(pick(mix(.68), 3.5) || fg), '--line': css(some(s.line) ? over(some(s.line), bg) : mix(.2)), '--hover': css(mix(.08)),
      '--accent': css(acc), '--accent-fg': css(contrast(white, acc) > contrast(black, acc) ? white : black), '--link': css(pick(acc, 4.5) || fg), '--danger': best === white ? '#ff9b8f' : '#b42318',
      '--radius': num(s.radius, 0, 28, 10) + 'px', '--gap': num(s.gap, 0, 40, 10) + 'px', '--size': num(s.size, 13, 19, 15) + 'px' };
    Object.keys(vars).forEach(function (k) { place.setProperty(k, vars[k]); });
    place.fontFamily = ''; // (a font the page loaded is not here: the next one in its list is)
    if (typeof s.font === 'string' && s.font.length <= 300 && CSS.supports('font-family', s.font)) place.fontFamily = s.font;
  }
  function drawPlace() {
    var at = PL.at, place = $('place'), body = $('notesBody'), b = at.box, c = at.clip;
    dress(at.style);
    place.className = 'place ' + at.layout;
    place.style.visibility = c[2] > 2 && c[3] > 2 ? '' : 'hidden'; // out of sight, or under something of the page
    place.style.left = c[0] + 'px'; place.style.top = c[1] + 'px'; place.style.width = c[2] + 'px'; place.style.height = c[3] + 'px';
    body.style.left = (b[0] - c[0]) + 'px'; body.style.top = (b[1] - c[1]) + 'px'; body.style.width = b[2] + 'px';
    body.style.maxHeight = at.lim ? b[3] + 'px' : '';
    arrange();
  }
  function cards() { return [].slice.call($('notesCards').querySelectorAll('.note')); }
  function undoMargin() { cards().forEach(function (e) { e.style.top = ''; }); $('notesCards').style.height = ''; }
  // arrange: in a margin each thread is beside its words, or as near as the
  // others let it: the open one comes first. Then the page is told the height
  function arrange() {
    if (!inPlace()) return;
    var at = PL.at, body = $('notesBody'), all = $('notesCards');
    if (at.layout !== 'margin') undoMargin();
    else {
      var gap = parseFloat($('place').style.getPropertyValue('--gap')) || 0, from = all.offsetTop;
      var xs = cards().map(function (e, i) {
        var id = e.getAttribute('data-id') || '', y = Object.hasOwn(at.tops, id) ? at.tops[id] : NaN;
        return { e: e, h: e.offsetHeight, on: e.classList.contains('on'), i: i, y: typeof y === 'number' && isFinite(y) && Math.abs(y) < 1e6 ? y - from : 1e7 }; // (gone: at the end)
      }).sort(function (a, b) { return a.y - b.y || a.i - b.i; });
      var k = xs.findIndex(function (x) { return x.on && !x.e.hasAttribute('data-id'); }), end = 0; // the one being written, else the open one
      if (k < 0) k = Math.max(0, xs.findIndex(function (x) { return x.on; }));
      xs.forEach(function (x) { x.t = x.y === 1e7 ? end : Math.max(x.y, end, 0); end = x.t + x.h + gap; });
      if (xs[k] && xs[k].y !== 1e7) { // the ones above make room for it, as far as there is some
        xs[k].t = Math.max(0, xs[k].y);
        for (var i = k - 1; i >= 0; i--) xs[i].t = Math.min(xs[i].t, xs[i + 1].t - xs[i].h - gap);
        var up = Math.min(0, xs[0].t);
        for (i = 0; i <= k; i++) xs[i].t -= up;
        for (i = k + 1; i < xs.length; i++) xs[i].t = Math.max(xs[i].y === 1e7 ? 0 : xs[i].y, xs[i - 1].t + xs[i - 1].h + gap);
      }
      xs.forEach(function (x) { x.e.style.top = x.t + 'px'; });
      var last = xs[xs.length - 1];
      all.style.height = (last ? last.t + last.h : 0) + 'px';
    }
    var h = Math.min(20000, Math.ceil(body.scrollHeight));
    if (h !== PL.h) { PL.h = h; tellPlace(); }
  }
  // the wheel, or a finger, over the threads: what can't scroll there scrolls the page under them
  function passOn(e, dx, dy) {
    for (var t = e.target; t && t !== $('place'); t = t.parentNode) {
      var cs = t.nodeType === 1 && getComputedStyle(t);
      if (cs && /auto|scroll/.test(cs.overflowY) && t.scrollHeight > t.clientHeight + 1 && (dy < 0 ? t.scrollTop > 0 : t.scrollTop + t.clientHeight < t.scrollHeight - 1)) return;
      if (cs && /auto|scroll/.test(cs.overflowX) && t.scrollWidth > t.clientWidth + 1 && Math.abs(dx) > Math.abs(dy)) return;
    }
    if (e.cancelable) e.preventDefault();
    toPick({ t: 'scroll', dx: dx, dy: dy });
  }

  // changing one's own comment: its words become a box, kept across lists like the reply box
  function editor(c, one) {
    var e = PN.edit, stop = function () { if (PN.edit === e) PN.edit = null; leaveList(); renderNotes(); };
    var box = composer('Edit the comment…', 'Save', e.text, function (v) { e.text = v; }, function (body) {
      return api('POST', one, { body: body }).then(function () { stop(); loadNotes(); });
    }, stop);
    box.className = 'c-edit';
    return box;
  }
  if (A.kind === 'html') {
    $('notesBtn').addEventListener('click', function () { openNotes(!(inPlace() || !$('notes').hidden)); if (PN.on) loadNotes(); });
    document.querySelector('#notes [data-close]').addEventListener('click', function () { openNotes(false); });
    $('placeClose').addEventListener('click', function () {
      if (PN.draft || PN.picking || PN.wantPick || !(PL.ask || PN.active)) return openNotes(false);
      PL.closing = true; PL.ask = false; PN.active = ''; setBusy(notesBusy()); renderNotes(); // gone, if the page shows them only while one is open
    });
    // a page could move its place under the pointer just as someone presses in the page
    $('place').addEventListener('click', function (e) {
      if (e.detail && performance.now() - PL.moved < 250 && e.target.closest('button')) { e.preventDefault(); e.stopPropagation(); }
    }, true);
    $('place').addEventListener('wheel', function (e) {
      if (!e.ctrlKey) passOn(e, e.deltaX * (e.deltaMode === 1 ? 16 : 1), e.deltaY * (e.deltaMode === 1 ? 16 : 1));
    }, { passive: false });
    var finger = null;
    $('place').addEventListener('touchstart', function (e) { finger = e.touches.length === 1 ? e.touches[0] : null; }, { passive: true });
    $('place').addEventListener('touchmove', function (e) {
      var t = e.touches[0], f = finger;
      if (!f || e.touches.length !== 1) return;
      finger = t; passOn(e, f.clientX - t.clientX, f.clientY - t.clientY);
    }, { passive: false });
    $('place').addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && !PN.picking && (PN.active || PL.ask) && !notesBusy() && !PN.edit) { PN.active = ''; PL.ask = false; renderNotes(); }
    });
    new ResizeObserver(function () { arrange(); }).observe($('notesCards'));
    new ResizeObserver(function () { arrange(); }).observe($('notesDraft'));
    var wide = innerWidth;
    window.addEventListener('resize', function () {
      if (wide === innerWidth) return; // (a phone's keyboard)
      wide = innerWidth;
      if (PL.side && !notesBusy()) { PL.side = false; PL.at = null; tellPlace(); putNotes(); }
    });
    $('pickBtn').addEventListener('click', function () { pickMode(!PN.picking && !PN.wantPick); });
    $('notesDone').addEventListener('change', function (e) { PN.done = e.target.checked; renderNotes(); });
    document.addEventListener('keydown', function (e) {
      if (!PN.picking) return;
      if (e.key === 'Escape') pickMode(false);
      // the element around the one outlined, as in the frame (pick.js), where the keys go once it has the focus
      else if ((e.key === 'ArrowUp' || e.key === 'ArrowDown') && !/^(TEXTAREA|INPUT|SELECT)$/.test(document.activeElement.tagName)) {
        e.preventDefault(); toPick({ t: 'climb', d: e.key === 'ArrowUp' ? 1 : -1 });
      }
    });
  }

  var consentKey = 'vitrine.consent.' + A.id, consent = null, consentWait = null;
  try { consent = localStorage.getItem(consentKey); } catch (e) { }
  function askConsent() {
    if (consent === 'allow') return Promise.resolve(true);
    if (consent === 'deny') return Promise.resolve(false);
    if (consentWait) return consentWait;
    consentWait = new Promise(function (res) {
      var d = $('consent');
      d.returnValue = '';
      d.onclose = function () {
        consent = d.returnValue === 'allow' ? 'allow' : 'deny';
        try { localStorage.setItem(consentKey, consent); } catch (e) { }
        consentWait = null;
        res(consent === 'allow');
      };
      d.showModal();
    });
    return consentWait;
  }
  function runSample(id, req, gen) {
    var send = function (m) { if (gen === state.gen) { m.id = id; toFrame(m); } };
    var cacheOpt = req.cache, gc = 300000;
    if (cacheOpt && typeof cacheOpt === 'object') gc = Math.min(cacheOpt.gcTime || 300000, 86400000);
    var key = JSON.stringify([req.input, req.modelTier, req.model, req.json]);
    var hit = sampleCache.get(key);
    if (cacheOpt !== false && !(cacheOpt && cacheOpt.refresh) && hit && Date.now() - hit.at < Math.min(gc, hit.gc)) {
      setTimeout(function () { send({ t: 'sample.delta', delta: hit.text }); send({ t: 'sample.done', result: hit.result }); }, 0);
      return;
    }
    askConsent().then(function (ok) {
      if (!ok) return send({ t: 'sample.err', error: { code: 'not_granted', message: 'the viewer did not allow this page to use AI' } });
      var ctl = new AbortController(), text = '';
      samplesInFlight.set(gen + ':' + id, ctl);
      fetch('/api/sample/' + A.id, { method: 'POST', signal: ctl.signal, credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-CSRF': boot.csrf || '' },
        body: JSON.stringify({ input: req.input, modelTier: req.modelTier, model: req.model, json: req.json }) }).then(function (r) {
        if (!r.ok) return r.json().catch(function () { return {}; }).then(function (j) { send({ t: 'sample.err', error: (j.error && j.error.code) ? j.error : { code: 'upstream_error', message: r.statusText } }); });
        var reader = r.body.getReader(), dec = new TextDecoder(), buf = '';
        function pump() {
          return reader.read().then(function (x) {
            if (x.done) return;
            buf += dec.decode(x.value, { stream: true });
            var parts = buf.split('\n\n'); buf = parts.pop();
            parts.forEach(function (p) {
              var line = p.split('\n').filter(function (l) { return l.indexOf('data:') === 0; }).map(function (l) { return l.slice(5).trim(); }).join('');
              if (!line) return;
              var e; try { e = JSON.parse(line); } catch (er) { return; }
              if (e.delta) { text += e.delta; send({ t: 'sample.delta', delta: e.delta }); }
              else if (e.error) send({ t: 'sample.err', error: e.error });
              else if (e.done) {
                var result = { truncated: e.truncated, modelTierApplied: e.modelTierApplied, modelApplied: e.modelApplied };
                if (cacheOpt !== false) sampleCache.set(key, { text: text, result: result, at: Date.now(), gc: gc });
                send({ t: 'sample.done', result: result });
              }
            });
            return pump();
          });
        }
        return pump();
      }).catch(function (e) {
        if (e && e.name === 'AbortError') return;
        send({ t: 'sample.err', error: { code: 'upstream_error', message: String((e && e.message) || e) } });
      }).finally(function () { samplesInFlight.delete(gen + ':' + id); });
    });
  }

  // ---------------- microphone ----------------
  // Chrome refuses the microphone to a sandboxed page ("Invalid security
  // origin"), whatever the frame's allow attribute says. So the shell
  // records, and sends the sound to the page, where runtime.js makes it a
  // MediaStream again. The browser asks once for the whole site, so the shell
  // asks for each artifact, and starts only on a click or key in the page.
  // A yes is remembered; a no lasts until the next click.
  var micKey = 'vitrine.mic.' + A.id, micAsk = null;
  function askMic() {
    try { if (localStorage.getItem(micKey) === 'allow') return Promise.resolve(true); } catch (e) { }
    if (micAsk) return micAsk;
    micAsk = new Promise(function (res) {
      var d = $('micConsent');
      d.returnValue = '';
      d.onclose = function () {
        var ok = d.returnValue === 'allow';
        if (ok) try { localStorage.setItem(micKey, 'allow'); } catch (e) { }
        micAsk = null;
        res(ok);
      };
      d.showModal();
    });
    return micAsk;
  }
  function openMic(id, want, gen) {
    var mic = { stream: null, ctx: null }, gone = function () { return mics.get(id) !== mic; };
    var no = function (name, message) {
      if (gone() && gen !== state.gen) return;
      closeMic(id); toFrame({ t: 'mic.err', id: id, name: name, message: message });
    };
    if (A.kind !== 'html' || state.caps.indexOf('microphone') < 0) return no('NotAllowedError', 'this page does not declare the microphone');
    if (navigator.userActivation && !navigator.userActivation.isActive) return no('NotAllowedError', 'ask for the microphone from a click');
    if (!navigator.mediaDevices || !window.AudioWorkletNode) return no('NotFoundError', 'no microphone here');
    if (mics.has(id) || mics.size >= 4) return no('NotReadableError', 'the microphone is already in use');
    mics.set(id, mic);
    askMic().then(function (ok) {
      if (gone()) return;
      if (!ok) return no('NotAllowedError', 'the viewer did not allow the microphone');
      var audio = {};
      ['echoCancellation', 'noiseSuppression', 'autoGainControl'].forEach(function (k) { if (typeof want[k] === 'boolean') audio[k] = want[k]; });
      return navigator.mediaDevices.getUserMedia({ audio: audio }).then(function (stream) {
        if (gone()) return stopTracks(stream);
        mic.stream = stream;
        var ctx = mic.ctx = new AudioContext();
        return ctx.audioWorklet.addModule('/static/mic-worklet.js').then(function () {
          if (gone()) return;
          var node = new AudioWorkletNode(ctx, 'vitrine-mic', { channelCount: 1, channelCountMode: 'explicit' });
          toFrame({ t: 'mic.on', id: id, rate: ctx.sampleRate });
          node.port.onmessage = function (e) {
            if (gone() || !frame.contentWindow) return;
            frame.contentWindow.postMessage({ __vitrine: 1, t: 'mic.pcm', id: id, pcm: e.data }, '*', [e.data.buffer]);
          };
          stream.getAudioTracks()[0].onended = function () { // unplugged, or taken back in the browser's settings
            if (!gone()) { closeMic(id); toFrame({ t: 'mic.end', id: id }); }
          };
          ctx.createMediaStreamSource(stream).connect(node).connect(ctx.destination); // it puts out silence
          return ctx.resume();
        });
      });
    }).catch(function (e) { if (!gone()) no((e && e.name) || 'NotReadableError', String((e && e.message) || e)); });
  }
  function stopTracks(s) { s.getTracks().forEach(function (t) { t.stop(); }); }
  function closeMic(id) {
    var mic = mics.get(id);
    if (!mic) return;
    mics.delete(id);
    if (mic.stream) stopTracks(mic.stream);
    if (mic.ctx) mic.ctx.close().catch(function () { });
  }

  idb().catch(function () { }); // open early so saved snapshots beat the network
  render();
  load(state.shown);
  connect();
})();
