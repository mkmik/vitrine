/* Access requests (requests.go). On the private page: the "Request access"
   button. On every page of a signed-in user: the open asks for their
   artifacts, in a corner card, to allow or deny. */
(function () {
  'use strict';
  var boot = JSON.parse(document.body.dataset.boot);
  if (!boot.user) return;
  function el(tag, attrs, kids) {
    var e = document.createElement(tag);
    for (var k in attrs || {}) { if (k === 'text') e.textContent = attrs[k]; else if (k.slice(0, 2) === 'on') e.addEventListener(k.slice(2), attrs[k]); else e.setAttribute(k, attrs[k]); }
    (kids || []).forEach(function (c) { if (c) e.appendChild(typeof c === 'string' ? document.createTextNode(c) : c); });
    return e;
  }
  function json(r) {
    return r.json().catch(function () { return {}; }).then(function (j) {
      if (!r.ok) throw new Error(j.error || r.statusText || 'HTTP ' + r.status);
      return j;
    });
  }
  // the page may be the service worker's older copy: take the session's CSRF token as it is now
  function post(path, body) {
    return fetch('/api/me', { credentials: 'same-origin' }).then(json).then(function (me) {
      return fetch(path, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-CSRF': me.csrf || '' },
        body: JSON.stringify(body || {}) }).then(json);
    });
  }

  var P = boot.private, btn = document.getElementById('reqAccess');
  if (P && btn) {
    document.getElementById('privWho').textContent = 'You are signed in as ' + boot.user.email + ' and don\u2019t have access. Ask its owner.';
    var sent = function () { btn.disabled = true; btn.textContent = 'Request sent'; };
    if (P.requested) sent();
    btn.addEventListener('click', function () {
      btn.disabled = true;
      post('/api/artifacts/' + P.id + '/access-request').then(function (j) {
        if (j.has_access) location.reload(); else sent();
      }, function (e) { btn.disabled = false; document.getElementById('reqErr').textContent = e.message; });
    });
  }

  fetch('/api/access-requests', { credentials: 'same-origin' }).then(json).then(function (j) {
    var rs = j.requests || [];
    if (!rs.length) return;
    var list = el('div', { class: 'inbox-list' });
    var box = el('aside', { class: 'inbox', role: 'status', 'aria-label': 'Access requests' }, [
      el('div', { class: 'inbox-head' }, [el('b', { text: 'Access requests' }),
        el('button', { class: 'icon', 'aria-label': 'Hide', title: 'Hide', text: '\u2715', onclick: function () { box.remove(); } })]),
      list]);
    rs.forEach(function (r) {
      var lvl = el('select', { 'aria-label': 'Level' }, [el('option', { value: 'view', text: 'Viewer' }),
        el('option', { value: 'interact', text: 'Interactor' }), el('option', { value: 'edit', text: 'Editor' })]);
      var err = el('div', { class: 'err small' });
      var answer = function (level) {
        row.querySelectorAll('button, select').forEach(function (b) { b.disabled = true; });
        post('/api/artifacts/' + r.artifact_id + '/access-requests/' + r.user_id, { level: level }).then(function () {
          row.remove();
          if (!list.children.length) box.remove();
        }, function (e) {
          err.textContent = e.message;
          row.querySelectorAll('button, select').forEach(function (b) { b.disabled = false; });
        });
      };
      var row = el('div', { class: 'inbox-row' }, [
        el('div', {}, [el('b', { text: r.name || r.email.split('@')[0] }), ' ', el('span', { class: 'muted', text: r.email }),
          ' wants to see ', el('a', { href: '/a/' + r.artifact_id, text: r.title })]),
        el('div', { class: 'row' }, [lvl,
          el('button', { class: 'primary small', text: 'Allow', onclick: function () { answer(lvl.value); } }),
          el('button', { class: 'small', text: 'Deny', onclick: function () { answer('none'); } })]),
        err]);
      list.appendChild(row);
    });
    document.body.appendChild(box);
  }, function () { });
})();
