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

  // ---------------- comments (web/comments.js draws them) ----------------
  // The server places each thread as a span of this version's text (docMap
  // in doctext.go, which must match textIndex here to the UTF-16 unit).
  if (parent !== window && window.VComments) repaint = VComments({
    doc: doc,
    pick: function () {
      var s = getSelection(), r = s.rangeCount && s.getRangeAt(0);
      if (!r || r.collapsed || !doc.contains(r.commonAncestorContainer)) return null;
      var ix = textIndex(), a = offsetOf(ix, r.startContainer, r.startOffset), b = offsetOf(ix, r.endContainer, r.endOffset);
      while (a < b && ix.text.charAt(a) === ' ') a++;
      while (b > a && ix.text.charAt(b - 1) === ' ') b--;
      var q = ix.text.slice(a, b);
      return b > a ? { span: [a, b], quote: q, add: { start: a, end: b, quote: q } } : null;
    },
    where: function (xs) {
      var ix = textIndex(), n = ix.text.length;
      return xs.map(function (x) {
        var sp = x.span, r = sp ? rangeOf(ix, sp[0], sp[1]) : null;
        // words gone: the card stays where they were, beside the text that follows
        return { range: r, at: sp && !r && n ? rangeOf(ix, Math.min(sp[0], n - 1), Math.min(sp[0], n - 1) + 1) : null,
          gone: !!x.gone || !sp, changed: !!x.changed };
      });
    }
  }).repaint;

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
})();
