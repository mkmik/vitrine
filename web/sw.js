// The index and artifact pages (/a/<id>) open from this worker's copy at once,
// and the copy is refreshed from the network in the background
// (stale-while-revalidate). When the fresh page differs from the copy shown
// (a new version, a rename, access taken away, signed out), the page is told
// 'stale' and starts over from the new copy. app.js also checks the index
// copy against the server (see revalidate there).
// Every other request goes to the network as usual.
'use strict';
var CACHE = 'vitrine-pages';

self.addEventListener('install', function () { self.skipWaiting(); });
self.addEventListener('activate', function (e) { e.waitUntil(self.clients.claim()); });

function kept(p) { return p === '/' || /^\/a\/[^/]+$/.test(p); }

self.addEventListener('fetch', function (e) {
  var req = e.request, url = new URL(req.url);
  if (req.mode !== 'navigate' || req.method !== 'GET' || url.origin !== location.origin || !kept(url.pathname) || url.searchParams.has('signed_out')) return;
  var hit = caches.match(req);
  var fresh = fetch(req).then(function (res) {
    return caches.open(CACHE).then(function (c) {
      // a signed-out visitor is redirected to sign in: forget the copy so the next visit asks too
      if (res.ok && res.type === 'basic' && !res.redirected) return c.put(req, res.clone()).then(function () { return res; });
      return c.delete(req).then(function () { return res; });
    });
  });
  e.respondWith(hit.then(function (h) { return h ? h.clone() : fresh; }));
  e.waitUntil(Promise.all([hit, fresh]).then(function (r) {
    var copy = r[0], res = r[1];
    if (!copy) return; // the page came from the network: nothing to correct
    var same = res.ok && res.type === 'basic' && !res.redirected ? Promise.all([copy.text(), res.text()]).then(function (t) { return t[0] === t[1]; }) : Promise.resolve(false);
    return same.then(function (s) {
      if (!s) return self.clients.get(e.resultingClientId).then(function (c) { if (c) c.postMessage('stale'); });
    });
  }).catch(function () { }));
});
