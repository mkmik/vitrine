"""The boxes of a page's flows (web/flow.js): where the text breaks, and typing,
   selecting, deleting and commenting over the breaks, with real keys and clicks.

   flow_engine_test.py                      everything, side by side
   flow_engine_test.py <browser> [keys|odd|breaks|edges|random]

   Needs no server: the page runs in a frame of a page that plays the viewer
   and the server, for two people at once. Ana's screen (flow a) and Ben's
   (flow b) are in one document, with boxes of their own, and are one text."""
import os, pathlib, random, subprocess, sys
from concurrent.futures import ThreadPoolExecutor
from playwright.sync_api import sync_playwright
WEB = pathlib.Path(__file__).parent.parent / "web"
fails = 0
def check(c, m, extra=""):
    global fails
    print(("PASS " if c else "FAIL ") + m, "" if c else extra, flush=True)
    if not c: fails += 1

PAGE = """<!doctype html><html><head><meta charset="utf-8"><title>t</title><script>window.__vitrine_flows = {};</script>
SCRIPTS<style>
body{margin:0;font:16px/1.5 Georgia,serif}
.scr{position:relative;width:900px;height:620px;border-bottom:3px solid #888}
.scr live-text{position:absolute;border:1px solid #bbb;padding:8px}
.scr p{margin:0 0 .8em}.scr h2{margin:0 0 .4em;font-size:1.3em;line-height:1.2}.scr h1{margin:0 0 .3em;font-size:2em;line-height:1.1}
#b1{left:10px;top:10px;width:260px;height:300px}#b2{left:320px;top:120px;width:200px;height:260px;transform:rotate(-3deg)}#b3{left:560px;top:10px;width:320px;height:560px}
#c1{left:10px;top:10px;width:500px;height:200px;column-count:2;column-gap:20px;text-align:justify}#c2{left:10px;top:240px;width:300px;height:220px}#c3{left:540px;top:10px;width:300px;height:200px}
.dot{float:right;width:120px;height:120px;border-radius:50%;background:#cde;shape-outside:circle();margin-left:10px}
</style></head><body>
<div class="scr" id="A"><live-text flow="a" id="b1"></live-text><live-text flow="a" id="b2"></live-text><live-text flow="a" id="b3"></live-text></div>
<div class="scr" id="B"><live-text flow="b" id="c1"></live-text><live-text flow="b" id="c2"><div class="dot"></div></live-text><live-text flow="b" id="c3"></live-text></div>
<script>
var srv = parent.srv, A, B;
addEventListener('DOMContentLoaded', function () { A = __flows.a; B = __flows.b; });
// what each box shows, as text
function shown(f){return f.boxes.map(function(b){return f.state.doc.textBetween(b.from,b.to,'\\n')})}
// what is drawn: the visible text nodes of each box
function drawn(f){return f.boxes.map(function(b){var o='',t=document.createTreeWalker(b.host,NodeFilter.SHOW_TEXT),n,r=document.createRange();while((n=t.nextNode())){if(n.parentElement.closest('.lt-off,.lt-hide,.lm,.rcaret'))continue;r.selectNodeContents(n);if(r.getClientRects().length)o+=n.data}return o})}
// makes Ana's first box about h high, and so that it ends inside a paragraph, whatever font the machine has
function cut(h){for(var b=A.boxes[0];b.el.style.height=h+'px',A.layout(0),!A.state.doc.resolve(b.to).depth&&h<600;)h+=12}
// waits ms, and then until the text is still and both copies have what the server has: a busy machine needs longer than any fixed time
async function still(ms){await new Promise(function(r){setTimeout(r,ms)});
  for(var n=0,was,now,end=performance.now()+8000;n<4&&performance.now()<end;was=now){await new Promise(function(r){requestAnimationFrame(function(){setTimeout(r)})});
    now=[A,B].map(function(f){var s=f.state.selection;return [f.stats.layouts,f.state.doc.content.size,s.anchor,s.head,f.sync.rev===srv.rev&&!f.sync.pending.length]}).join();
    n=now===was&&!/false/.test(now)?n+1:0}}
// which boxes show a thread
function boxesOf(f,n){var w=f.where(n);return f.boxes.map(function(b,i){return w.from<b.to&&w.to>b.from?i:-1}).filter(function(i){return i>=0})}
</script></body></html>"""

# the viewer (web/static/shell.js) and the server (live.go) in a few lines: one
# copy of the text, one order of operations, and a wire with a delay
VIEWER = """<!doctype html><html><head><meta charset="utf-8"><style>body{margin:0}iframe{border:0;width:920px;height:1260px;display:block}</style>SCRIPTS<script>
(function () {
  var LM = LiveModel, W = 'Text in a page usually lives in one tall column because that is what a browser does on its own while a designer would rather put it where the picture leaves room and let it go on elsewhere'.split(' ');
  function para(n, s) { var o = []; for (var i = 0; i < n; i++) o.push(W[(i * 5 + s * 3) % W.length] + (i % 11 === 10 ? ',' : '')); o = o.join(' '); return o[0].toUpperCase() + o.slice(1) + '.'; }
  var doc = LM.create(), rev = 0, q = [], t = 0, delay = 20, cur = {}, seqs = {}, items = [], first = true;
  [['h', 1, 'One text, many boxes'], ['p', 0, para(40, 1)], ['p', 0, para(70, 2)], ['h', 2, 'A second part'], ['p', 0, para(60, 3)],
    ['li', 0, 'first item of a list'], ['li', 0, 'second item, ' + para(30, 4)], ['li', 0, 'third'], ['p', 0, para(80, 5)], ['h', 2, 'The end'], ['p', 0, para(50, 6)]].forEach(function (b) {
    var at = b[0] === 'h' ? { type: 'h', level: b[1] } : b[0] === 'li' ? { type: 'p', list: 'bullet', depth: 0 } : { type: 'p' };
    if (first) LM.apply(doc, { op: 'set', id: '0.0', attrs: at }); else items.push({ b: at });
    first = false; items.push({ t: b[2] });
  });
  LM.apply(doc, { op: 'ins', id: 'seedseed00.0', after: '0.0', items: items });
  function wire(fn) { // everything arrives in the order it was sent, `delay` later
    q.push({ at: performance.now() + delay, fn: fn });
    function run() { t = 0; while (q.length && q[0].at <= performance.now() + 1) q.shift().fn(); if (q.length && !t) t = setTimeout(run, q[0].at - performance.now()); }
    if (!t) t = setTimeout(run, delay);
  }
  function to(flow, m) { m.__vitrine_l = 1; m.flow = flow; wire(function () { frames[0].postMessage(m, '*'); }); }
  function copy(x) { return JSON.parse(JSON.stringify(x)); }
  function take(ops) {
    var log = ops.map(function (o) { LM.apply(doc, o.op); seqs[o.sess] = o.seq; return { rev: ++rev, sess: o.sess, seq: o.seq, op: o.op }; });
    ['a', 'b'].forEach(function (f) { to(f, { t: 'ev', m: { ev: 'live.ops', ops: copy(log) } }); });
  }
  function cursors() { ['a', 'b'].forEach(function (f) { to(f, { t: 'ev', m: { ev: 'live.cursors', peers: Object.keys(cur).filter(function (k) { return k !== f; }).map(function (k) { return cur[k]; }) } }); }); }
  addEventListener('message', function (e) {
    var m = e.data, f = m && m.flow;
    if (!m || m.__vitrine_l !== 1 || !f) return;
    if (m.t === 'init') to(f, { t: 'init', level: 'edit', connected: true, saved: [], user: { id: f, name: f } });
    if (m.t !== 'send') return;
    var x = copy(m.msg);
    wire(function () {
      var r = true;
      if (x.op === 'live.join') r = { state: LM.state(doc), rev: rev, seqs: seqs, cursors: [] };
      else if (x.op === 'live.push') take(x.ops);
      else if (x.op === 'live.cursor') { if (x.a) cur[f] = { peer: f, name: f, a: x.a, h: x.h }; else delete cur[f]; cursors(); }
      else if (x.op === 'live.hash') r = { rev: x.rev, ok: x.rev !== rev || x.hash === LM.hash(doc) };
      to(f, { t: 're', id: m.id, result: r });
    });
  });
  window.srv = { doc: doc, get rev() { return rev; },
    agent: function (after, words) { // writes words after an item, one at a time, as update's operations do
      var c = 0, seq = 0, sess = 'agentagent';
      (function next() {
        var w = words.shift();
        if (!w) return;
        take([{ sess: sess, seq: ++seq, op: { op: 'ins', id: sess + '.' + c, after: after, items: [{ t: w }] } }]);
        c += w.length; after = sess + '.' + (c - 1);
        setTimeout(next, 45);
      })();
    } };
})();
</script></head><body><iframe src="/page"></iframe></body></html>"""
def scripts(*names): return "".join("<script>" + (WEB / n).read_text().replace("</script", "<\\/script") + "</script>\n" for n in names)
def serve(route):
    if route.request.url.endswith("/page"): body = PAGE.replace("SCRIPTS", scripts("pm.js", "live_model.js", "live_core.js", "flow.js"))
    else: body = VIEWER.replace("SCRIPTS", scripts("live_model.js"))
    route.fulfill(content_type="text/html", body=body)

# the rules every layout must keep; returns what is wrong
INV = """() => { const bad = [];
  [['A', A], ['B', B]].forEach(([n, f]) => {
    let p = 0; const doc = f.state.doc;
    f.boxes.forEach((b, i) => { if (b.from !== p && b.from < b.to) bad.push(n + i + ' starts at ' + b.from + ', the one before ended at ' + p); if (b.to > b.from) p = b.to; });
    const want = shown(f).map(s => s.replace(/\\n/g, '')), got = drawn(f).map(s => s.replace(/\\n/g, ''));
    want.forEach((w, i) => { if (w !== got[i]) bad.push(n + i + ' draws ' + JSON.stringify(got[i].slice(-30)) + ' not ' + JSON.stringify(w.slice(-30))); });
    f.boxes.forEach((b, i) => { if (b.from >= b.to || b === f.opened) return; const R = b.el.getBoundingClientRect(); const $l = doc.resolve(b.to); let q = $l.depth ? b.to : b.to - 1;
      while (q > b.from + 1 && / $/.test(doc.textBetween(q - 1, q))) q--; // (a space at a line's end may hang out)
      if (doc.resolve(q).parent.isTextblock && (doc.resolve(q).nodeBefore || {}).isText) { const r = b.view.coordsAtPos(q, -1); if ((r.top + r.bottom) / 2 > R.bottom || (r.left + r.right) / 2 > R.right) bad.push(n + i + ' last character is out of the box'); } });
    const was = f.boxes.map(b => b.to).join(); f.layout(0); const now = f.boxes.map(b => b.to).join(); // the short way ended where the whole way does
    if (was !== now) bad.push(n + ' breaks ' + was + ' but from scratch ' + now);
  });
  return bad; }"""
CONV = "() => { const t = f => f.state.doc.textBetween(0, f.state.doc.content.size, '\\n'), h = LiveModel.hash(srv.doc); return [A, B].every(f => !f.sync.pending.length && f.sync.rev === srv.rev && LiveModel.hash(f.sync.local) === h && t(f) === t(A)); }"
CARET = """n => { const f = n === 'A' ? A : B, s = f.state.selection; return { head: s.head, anchor: s.anchor, box: f.boxes.indexOf(f.active), focus: !!(f.active && f.active.view.hasFocus()) }; }"""

def run(p, name, part):
    b = getattr(p, name).launch(); tab = b.new_page(viewport={"width": 920, "height": 1260}); errs = []
    tab.on("pageerror", lambda e: "ResizeObserver loop" in str(e) or errs.append(str(e))) # (Safari's note that a box grew as it was told its width: it is told again)
    tab.route("**/*", serve)
    tab.goto("http://flows.test/"); pg = tab.frames[1]
    pg.wait_for_function("window.__flows && __flows.b && A === __flows.a && A.editable() && B.editable()")
    pg.wait_for_timeout = lambda ms: pg.evaluate("ms => still(ms)", ms)
    k, m, T = tab.keyboard, tab.mouse, lambda m: name + ": " + m
    inv = lambda m: (lambda r: check(not r, T(m), r[:3]))(pg.evaluate(INV))
    conv = lambda m: (pg.wait_for_timeout(250), check(pg.evaluate(CONV), T(m)))
    put = lambda who, pos, head=None: (pg.evaluate("([w, a, h]) => { const f = w === 'A' ? A : B, z = f.state.doc.content.size; f.select(Math.min(a, z), Math.min(h, z), true); }", [who, pos, pos if head is None else head]), pg.wait_for_timeout(30))
    car = lambda w="A": pg.evaluate(CARET, w)
    size = lambda: pg.evaluate("A.state.doc.content.size")
    text = lambda: pg.evaluate("A.state.doc.textBetween(0, A.state.doc.content.size, '\\n')")
    brk = lambda i=0, w="A": pg.evaluate("([w, i]) => (w === 'A' ? A : B).boxes[i].to", [w, i])
    # the first box ends inside a paragraph, whatever font the machine has
    pg.evaluate("cut(300)")
    inv("first layout")
    {"keys": keys, "odd": odd, "breaks": breaks, "edges": edges, "random": rand}[part](locals()); check(not errs, T("no script errors"), errs[:3])
    b.close()

def keys(v):
    pg, k, m, T, inv, conv, put, car, size, text, brk, name = (v[x] for x in "pg k m T inv conv put car size text brk name".split())
    # the page's own break rules
    r = pg.evaluate("""async () => { const wait = () => still(60), st = document.createElement('style'), out = []; document.head.append(st);
      const starts = () => A.boxes.map(b => { const $p = A.state.doc.resolve(b.from), n = $p.depth ? null : $p.nodeAfter; return b.from >= b.to ? '' : n ? n.type.name : 'in ' + $p.parent.type.name; });
      st.textContent = '#A h2 { break-before: page }'; A.layout(0); await wait(); out.push(starts(), !shown(A).some(t => t.slice(1).includes('A second part')) && A.over > 40);
      st.textContent = '#A #b1 { height: auto !important } #A h1 { break-after: page }'; A.layout(0); await wait(); out.push(shown(A)[0], A.boxes[0].el.offsetHeight < 140, A.boxes[1].from < A.boxes[1].to);
      return [out, () => st.remove()][0]; }""")
    check(r[1] and r[2] == "One text, many boxes" and r[3] and r[4], T("the page's break rules: a heading starts a box, a title has one of its own"), r); inv("with them")
    pg.evaluate("[...document.head.querySelectorAll('style')].pop().remove(); A.layout(0)")
    # typing at the end of a full box: the caret goes on into the next one
    e = brk(); put("A", e - 1); before = car()
    k.type("pushing words over the edge ", delay=5); pg.wait_for_timeout(60); c = car()
    check(before["box"] == 0 and c["box"] == 1 and c["focus"], T("typing at the end of a box goes on in the next"), [before, c])
    check("pushing words over the edge" in text(), T("nothing typed is lost on the way")); inv("after typing over an edge")
    for _ in range(28): k.press("Backspace")
    pg.wait_for_timeout(60); c = car()
    check("pushing" not in text() and c["box"] == 0, T("Backspace goes back into the box before"), c); inv("after deleting back")
    conv("both people and the server agree")
    # arrows across the gap, both ways
    e = brk(); put("A", e - 1); k.press("ArrowRight"); k.press("ArrowRight"); k.press("ArrowRight"); pg.wait_for_timeout(50); c = car()
    check(c["box"] == 1 and c["head"] in (e + 1, e + 2), T("ArrowRight walks into the next box"), [e, c])
    for _ in range(4): k.press("ArrowLeft")
    pg.wait_for_timeout(50); c = car(); check(c["box"] == 0 and c["head"] < e, T("ArrowLeft walks back"), [e, c])
    put("A", pg.evaluate("e => { const b = A.boxes[0], x = b.el.getBoundingClientRect().left + 120; while (b.view.coordsAtPos(e).left > x) e--; return e; }", e - 3)); at = car()["head"]; k.press("ArrowDown"); pg.wait_for_timeout(50); c = car(); check(c["box"] == 1, T("ArrowDown from the last line goes to the next box"), c)
    k.press("ArrowUp"); pg.wait_for_timeout(50); c = car(); check(c["box"] == 0 and abs(c["head"] - at) < 6, T("ArrowUp from the first line goes back, to about where it was"), [at, c])
    # a selection over three boxes, by dragging
    r = pg.evaluate("() => { const c = (b, p) => { const r = b.view.coordsAtPos(p); return [r.left + 1, (r.top + r.bottom) / 2]; }; return [c(A.boxes[0], A.boxes[0].from + 40), c(A.boxes[2], A.boxes[2].from + 60)]; }")
    m.move(*r[0]); m.down(); m.move(r[0][0] + 5, r[0][1] + 5)
    b1 = pg.locator("#b2").bounding_box(); m.move(b1["x"] + 90, b1["y"] + 100, steps=4); m.move(*r[1], steps=4); m.up(); pg.wait_for_timeout(80)
    c = car(); d = pg.evaluate("[A.boxes[0].from, A.boxes[2].from]")
    check(abs(c["anchor"] - d[0] - 40) <= 1 and abs(c["head"] - d[1] - 60) <= 1, T("dragging selects across boxes"), [c, d])
    n = size(); k.type("Gone. "); pg.wait_for_timeout(80)
    check(size() < n - 300 and "Gone. " in text(), T("typing replaces what is selected in all of them"), [n, size()]); inv("after replacing across boxes"); conv("agree after that")
    for _ in range(9): # (typed slowly, it is more than one step)
        if size() != n: k.press("ControlOrMeta+z"); pg.wait_for_timeout(30)
    check(size() == n, T("undo brings it back"), [n, size()]); inv("after undo"); conv("agree after undo")
    # shift+arrows over the edge keep where the selection began
    e = brk(); put("A", e - 6)
    for _ in range(12): k.press("Shift+ArrowRight")
    pg.wait_for_timeout(60); c = car(); check(c["anchor"] == e - 6 and c["head"] > e + 3 and c["box"] == 1, T("Shift+ArrowRight selects over the edge"), [e, c])
    # Enter and joining paragraphs right at the edge
    e = brk(); put("A", e + 1); k.press("Enter"); pg.wait_for_timeout(50); inv("Enter at the start of a box"); k.press("Backspace"); pg.wait_for_timeout(50); inv("Backspace joins it again"); conv("agree")
    # the other person's page breaks elsewhere, their caret is on the same words
    pos = brk() + 5; put("A", pos); pg.wait_for_timeout(200)
    at = pg.evaluate("() => { const b = B.boxes.findIndex(b => b.host.querySelector('.rcaret')); return [b, B.boxes.filter(b => b.host.querySelector('.rcaret')).length, A.boxes.findIndex(b => A.state.selection.head >= b.from && A.state.selection.head < b.to)]; }")
    check(at[1] == 1, T("a caret shows once on the other page"), at)
    # an agent writes in the middle while Ben types at the end of his first box
    pg.evaluate("() => { const t = B.sync.toks.filter(t => t.k === 'c' && t.pos < 200).pop(); srv.agent(t.id, 'and an agent writes these words in the middle of it, one after the other, while'.match(/\\S+\\s*/g)); }")
    e = brk(0, "B"); put("B", e - 1); k.type("Ben types here meanwhile. ", delay=25)
    try: pg.wait_for_function("A.state.doc.textContent.includes('one after the other, while')", timeout=20000)
    except Exception: pass
    pg.wait_for_timeout(100)
    check("Ben types here meanwhile." in text() and "one after the other, while" in text(), T("an agent and a person write at once")); inv("after both"); conv("agree after both")
    # a thread stays on its words, in whichever box shows them; on the other page too
    pg.evaluate("() => { const p = A.boxes[1].from; A.select(p - 12, p + 12); window.n = A.pick(); n.id = 1; }")
    w = pg.evaluate("[boxesOf(A, n), A.where(n).text === n.quote, B.where(n).text === n.quote]"); check(w == [[0, 1], True, True], T("a comment over a break shows in both boxes, and on the other page"), w)
    put("A", 3); k.type("Many more words come before it now, so it moves along. " * 3); pg.wait_for_timeout(300)
    w = pg.evaluate("[boxesOf(A, n), A.where(n).text === n.quote, B.where(n).text === n.quote]"); check(w[0] in ([1], [2]) and w[1] and w[2], T("it moves along with its words"), w); inv("after that"); conv("agree")
    # a box the page hides while it is empty comes back when there is text for it; overset asks the page for room
    r = pg.evaluate("""async () => { const wait = () => still(60), st = document.createElement('style'), b = A.boxes.map(x => x.el), h = b[0].style.height;
      st.textContent = '#A live-text[empty]{display:none}'; document.head.append(st); const seen = [];
      b[0].style.height = 'auto'; await wait(); seen.push(b.map(x => x.getClientRects().length > 0));
      b[0].style.height = h; await wait(); seen.push(b.map(x => x.getClientRects().length > 0)); st.remove();
      const more = e => { if (e.detail.words) { const n = document.createElement('live-text'); n.setAttribute('flow', 'a'); n.className = 'more'; n.style.cssText = 'width:200px;height:120px'; document.getElementById('A').append(n); } }, box3 = b[2].style.height;
      document.getElementById('A').addEventListener('overset', more); b[2].style.height = '60px'; for (let i = 0; i < 12; i++) await wait();
      seen.push(document.querySelectorAll('.more').length > 1, A.over); b[2].style.height = box3; document.getElementById('A').removeEventListener('overset', more); document.querySelectorAll('.more').forEach(x => x.remove()); await wait(); return seen }""")
    check(r[0] == [True, False, False] and all(r[1][:2]) and r[2:] == [True, 0], T("hidden empty boxes come back; a listener makes room for overset text"), r); inv("after boxes came and went")
    # the page hides or removes every box while someone is at text that fits nowhere (a slide that turned): no box to open, and all is well when they come back
    r = pg.evaluate("""async () => { const wait = () => still(60), bs = A.boxes.map(b => b.el), box = bs[0].parentElement, h = bs[2].style.height, bad = [], was = A.over; const err = e => bad.push(String(e.message)); addEventListener('error', err); addEventListener('unhandledrejection', e => bad.push(String(e.reason)));
      bs[2].style.height = '60px'; A.layout(0); A.select(A.end + 3, A.end + 3, true); const open = !!A.opened;
      box.style.display = 'none'; A.layout(0); await wait(); A.select(A.end + 3, A.end + 3, true); await wait(); box.style.display = ''; await wait();
      A.select(A.end + 3, A.end + 3, true); bs.forEach(b => b.remove()); await wait(); A.layout(0); A.peek(); bs.forEach(b => box.append(b)); bs[2].style.height = h; await wait(); A.select(5, 5, true); await wait(); removeEventListener('error', err); return [open, bad, A.boxes.length, A.over - was]; }""")
    check(r == [True, [], 3, 0], T("no box is drawn while someone is at left-over text"), r); inv("after that")
    # columns in a box without a height, or not full, end at one height
    r = pg.evaluate("""async () => { const b = A.boxes[2], st = document.createElement('style'); st.textContent = '#A #b3 { height: auto; column-count: 2; column-gap: 12px }'; document.head.append(st); A.layout(0); await still(120);
      const x = [A.over, b.el.offsetHeight], R = b.el.getBoundingClientRect(), c = b.view.coordsAtPos(b.to - 1, -1); x.push(c.left > R.left + R.width / 2); st.remove(); A.layout(0); await still(60); x.push(b.el.hasAttribute('loose')); return x; }""")
    check(r[0] == 0 and r[2] and not r[3], T("columns of a box that grows are of one height"), r); inv("after that")
    # typing on where the last box is full: it opens, so the words can be seen, and closes when the caret leaves
    pg.evaluate("A.boxes[2].el.style.height = '60px'"); pg.wait_for_timeout(80); h = pg.evaluate("A.boxes[2].el.offsetHeight"); e = brk(2); put("A", e); k.type("Typed where nothing fits. ", delay=5); pg.wait_for_timeout(60)
    r = pg.evaluate("() => { const b = A.boxes[2], s = A.state.selection.head; return [b.el.hasAttribute('open'), b.el.offsetHeight, s <= b.to && b.inside(s, -1), drawn(A)[2].includes('Typed where nothing fits.')]; }")
    check(r[0] and r[1] == h and r[2] and r[3], T("the last box scrolls while the caret is past its end"), r); inv("while open")
    put("A", 5); r = pg.evaluate("[A.boxes[2].el.hasAttribute('open'), A.boxes[2].el.offsetHeight]"); check(r == [False, h], T("and closes when it leaves"), r)
    pg.click("#b3 .over"); pg.wait_for_timeout(50); k.type("Q"); check(pg.evaluate("A.boxes[2].el.hasAttribute('open') && A.state.doc.textBetween(A.state.selection.head - 1, A.state.selection.head) === 'Q'"), T("a click on what is left over goes to it")); k.press("Backspace"); inv("after that"); conv("agree")
    if name == "chromium": # an input method, at the edge of a box
        c = pg.page.context.new_cdp_session(pg.page); e = brk(); put("A", e - 1)
        for s in ["n", "ni", "nih", "nihon", "日本", "日本語の長い文章がここに"]: c.send("Input.imeSetComposition", {"text": s, "selectionStart": len(s), "selectionEnd": len(s)}); pg.wait_for_timeout(20)
        c.send("Input.insertText", {"text": "日本語の長い文章がここに"}); pg.wait_for_timeout(200)
        check(text().count("日本語の長い文章がここに") == 1 and "nih" not in text(), T("an input method writes over the edge of a box")); inv("after composing"); conv("agree after composing")

def odd(v):
    """Faults an outside review found: each was a real one."""
    pg, k, m, T, inv, conv, put, car, size, text, brk, name = (v[x] for x in "pg k m T inv conv put car size text brk name".split())
    css = lambda c, ms=150: (pg.evaluate("c => { window.xs && xs.remove(); window.xs = document.createElement('style'); xs.textContent = c; document.head.append(xs); }", c), pg.wait_for_timeout(ms))
    def quiet(m): # nothing may need a layout by hand: it is as from scratch, and says what is left over
        inv(m)
    css("#A { font-size: 21px }"); quiet("bigger text through a parent"); css(""); quiet("and back")
    pg.evaluate("() => { const i = document.createElement('i'); i.id = 'pic'; i.style.cssText = 'float:right;width:20px;height:20px'; A.boxes[0].el.prepend(i); }"); pg.wait_for_timeout(100); pg.evaluate("pic.style.width = pic.style.height = '130px'"); pg.wait_for_timeout(120); quiet("a picture that gets its size late"); pg.evaluate("pic.remove()"); pg.wait_for_timeout(100)
    css("@keyframes pop { from { transform: scale(0) } to { transform: none } } #A live-text { animation: pop .3s .1s both }", 700); quiet("boxes that grow out of nothing"); css("")
    css("#A #b2 { transform: scale(0) }", 1500); n = pg.evaluate("A.stats.layouts"); pg.wait_for_timeout(1000); n = pg.evaluate("A.stats.layouts") - n; css("", 1200); check(n < 8, T("a box kept at nothing is looked at now and then only"), n); quiet("and once it is back")
    # Enter at the end of a last box that is exactly full
    pg.evaluate("() => { const b = A.boxes[2]; b.el.style.height = 'auto'; A.layout(0); b.el.style.height = b.el.offsetHeight + 'px'; A.layout(0); const e = A.state.doc.content.size - 1; A.select(e, e, true); }"); k.press("Enter"); k.type("Hello world", delay=20); pg.wait_for_timeout(100)
    check(pg.evaluate("A.state.doc.lastChild.textContent") == "Hello world", T("Enter past the end of a full box, then typing"), pg.evaluate("A.state.doc.lastChild.textContent")); conv("agree")
    # only reading: the rest can still be reached
    pg.evaluate("A.boxes[2].el.style.height = '200px'; A.sync.canEdit = false; A.boxes.forEach(b => A.may(b))"); pg.wait_for_timeout(100); pg.click("#b3 .over"); a = pg.evaluate("!!A.opened"); m.click(900, 640); z = pg.evaluate("!!A.opened"); check(a and not z, T("who only reads can open what is left over"), [a, z]); pg.evaluate("A.sync.canEdit = true; A.boxes.forEach(b => A.may(b))")
    # text that comes without a key press, over a selection of two boxes
    e = brk(); put("A", e - 30, e + 30); n = size(); k.insert_text("spoken"); pg.wait_for_timeout(100); check(size() == n - 60 + 6, T("dictated text replaces all of a selection over two boxes"), [n, size()]); inv("after it")
    if name == "chromium":
        c = pg.page.context.new_cdp_session(pg.page); e = brk(); put("A", e - 30, e + 30); n = size()
        for t in ["n", "ni", "日本"]: c.send("Input.imeSetComposition", {"text": t, "selectionStart": len(t), "selectionEnd": len(t)}); pg.wait_for_timeout(30)
        c.send("Input.insertText", {"text": "日本"}); pg.wait_for_timeout(200); check(size() == n - 60 + 2, T("an input method does too"), [n, size()]); inv("after that"); conv("agree")
    # deletes without a Backspace key, at the start of a box inside a paragraph
    pg.evaluate("cut(296)"); pg.wait_for_timeout(100); e = brk(); inside = pg.evaluate("e => A.state.doc.resolve(e).depth > 0", e)
    pg.evaluate("e => A.select(e, e, false, A.boxes[1])", e); n = size(); pg.evaluate("document.activeElement.dispatchEvent(new InputEvent('beforeinput', { inputType: 'deleteContentBackward', bubbles: true, cancelable: true }))"); pg.wait_for_timeout(80); check(inside and size() == n - 1, T("a phone's delete at the start of a box"), [inside, n, size()])
    e = brk(); pg.evaluate("e => A.select(e, e, false, A.boxes[1])", e); k.press("Alt+ArrowLeft") if name != "x" else None; h = car(); check(h["head"] < e and h["box"] == 0, T("a word back over a break"), [e, h]); conv("agree")
    # out of a selection over two boxes
    for key, end in (("ArrowLeft", 0), ("ArrowRight", 1), ("ArrowUp", 0), ("ArrowDown", 1)):
        put("A", 60, 338); k.press(key); h = car(); check(h["head"] == h["anchor"] == (60, 338)[end], T(key + " leaves a selection over two boxes"), h)
    # columns: down from the foot of the first one stays in the box
    css("#A #b1 { width: 420px; height: 200px; column-count: 2; column-gap: 20px }"); q = pg.evaluate("() => { const b = A.boxes[0], R = b.el.getBoundingClientRect(); for (let p = b.from + 30; p < b.to; p++) if (b.view.coordsAtPos(p).left > R.left + 215) return p; }")
    put("A", q - 5); k.press("ArrowDown"); h = car(); check(h["box"] == 0, T("down in a box of columns stays in it"), [q, h]); put("A", q + 5); k.press("ArrowUp"); h = car(); check(h["box"] == 0, T("so does up"), [q, h]); css("")
    pg.evaluate("() => { window.got = 0; document.addEventListener('keydown', window.cnt = () => got++); }"); put("A", 60); k.press("ArrowRight"); k.type("x "); r = [pg.evaluate("got"), car()["head"]]; pg.evaluate("document.removeEventListener('keydown', cnt)"); check(r == [0, 63], T("the page's own shortcuts don't hear the typing"), r)
    # the page's own style for buttons; a box moved to another place
    css("button { position: relative; float: left }"); r = pg.evaluate("() => { const r = document.querySelector('#A .over').getBoundingClientRect(), R = A.boxes[2].el.getBoundingClientRect(); return r.left > R.left && r.right <= R.right && r.bottom <= R.bottom; }"); check(r, T("what is left over is announced, whatever the page's buttons look like")); css("")
    pg.evaluate("document.getElementById('A').prepend(document.getElementById('b3'))"); pg.wait_for_timeout(120); check(pg.evaluate("document.querySelectorAll('#A .over').length") == (1 if pg.evaluate("A.over > 0") else 0), T("one announcement after a box moved")); inv("after the move")
    n = pg.evaluate("() => { const el = document.getElementById('b2'); for (let i = 0; i < 5; i++) { el.setAttribute('order', i % 2); } el.removeAttribute('order'); let n = 0; const s = A.select; A.select = function () { n++; return s.apply(this, arguments); }; el.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, clientX: 5, clientY: 5 })); delete A.select; return n; }"); check(n == 1, T("a click beside the text is heard once, however often the box moved"), n)
    # a listener whose boxes have no room must not hang the page
    n = pg.evaluate("""async () => { let n = 0; const R = document.getElementById('A'); A.boxes.forEach(b => b.el.style.height = '40px'); const add = e => { if (e.detail.words) { n++; const x = document.createElement('live-text'); x.setAttribute('flow', 'a'); x.style.cssText = 'width:0;height:0;border:0;padding:0'; x.className = 'nil'; R.append(x); } }; R.addEventListener('overset', add); A.layout(0); await still(400); R.removeEventListener('overset', add); document.querySelectorAll('.nil').forEach(x => x.remove()); return n; }"""); check(1 < n < 60, T("a listener whose boxes have no room is asked again, but not for ever"), n)
    # scripts without spaces, and from right to left
    pg.evaluate("""() => { const zh = '文字在一個盒子裡開始，在下一個盒子裡繼續。每個螢幕自己決定在哪裡換行'.repeat(12); const he = 'טקסט אחד בכמה תיבות עובר מתיבה לתיבה '.repeat(30); window.set = t => { A.dispatch(A.state.tr.replaceWith(0, A.state.doc.content.size, A.core.schema.nodes.paragraph.create(null, A.core.schema.text(t)))); }; A.boxes.forEach((b, i) => b.el.style.height = ['200px', '200px', '500px'][i]); window.zh = zh; window.he = he; set(zh); }"""); pg.wait_for_timeout(150)
    r = pg.evaluate("() => { const b = A.boxes[1], R = b.el.getBoundingClientRect(), c = b.view.coordsAtPos(b.to, -1); return [R.bottom - c.bottom, c.bottom - c.top]; }"); check(r[0] < r[1] * 2.2, T("Chinese fills the box to its last line"), r); inv("Chinese")
    pg.evaluate("set(he)"); pg.wait_for_timeout(150); r = pg.evaluate("A.boxes.map(b => b.to - b.from)"); check(min(r[:2]) > 60, T("Hebrew fills every box"), r); inv("Hebrew"); conv("agree in the end")

def breaks(v):
    """What a browser deletes itself, next to the hidden part of a paragraph that two boxes share: only what it was asked to."""
    pg, k, T, inv, conv, name = (v[x] for x in "pg k T inv conv name".split())
    pg.evaluate("window.doc0 = A.state.doc; window.full = () => A.state.doc.textBetween(0, A.state.doc.content.size, '\\n')")
    bad = []; word = "Alt" if sys.platform == "darwin" else "Control"
    def at(x, y, box, do): # what goes when the selection is from x to y, counted from the break
        pg.evaluate("A.dispatch(A.state.tr.replaceWith(0, A.state.doc.content.size, doc0.content))"); pg.wait_for_timeout(40)
        t, q, inside = pg.evaluate("([x, y, box]) => { const q = A.boxes[1].from; A.select(q + x, q + y, true, A.boxes[box]); return [full(), A.state.doc.textBetween(0, q, '\\n').length, A.state.doc.resolve(q).parentOffset > 20]; }", [x, y, box])
        do(); pg.wait_for_timeout(120)
        r = pg.evaluate("full()"); bad.extend(pg.evaluate(INV)); return t, q, inside, r
    def gone(what, x, y, r):
        t, q, inside, now = r; want = t[:q + x] + t[q + y:]
        check(inside and now == want, T(what), [inside, len(t), len(now), now[max(0, q - 30):q + 20]])
    key = lambda c: lambda: k.press(c)
    cmd = lambda c: lambda: pg.evaluate("c => { document.execCommand(c); }", c)
    gone("Backspace after the first letter of a box", 0, 1, at(1, 1, 1, key("Backspace")))
    gone("a word back at the start of a box", 0, 3, at(3, 3, 1, key(word + "+Backspace")))
    gone("Delete before the first letter of a box", 0, 1, at(0, 0, 1, key("Delete")))
    gone("Delete before the last letter of a box", -1, 0, at(-1, -1, 0, key("Delete")))
    gone("a delete from a menu, first letter", 0, 1, at(1, 1, 1, cmd("delete")))
    gone("a delete from a menu, last letter", -1, 0, at(-1, -1, 0, cmd("forwardDelete")))
    gone("a selection at the start of a box", 0, 8, at(0, 8, 1, key("Backspace")))
    check(not bad, T("each is drawn as it is"), bad[:3]); conv("agree")
    if name != "chromium": return
    c = pg.page.context.new_cdp_session(pg.page)
    ime = lambda *ts: [c.send("Input.imeSetComposition", {"text": t, "selectionStart": len(t), "selectionEnd": len(t)}) for t in ts]
    for what, x, y, box in (("over a break", -7, 8, 1), ("over a break, backwards", 8, -7, 0), ("at the start of a box", 0, 8, 1), ("up to the end of a box", -8, 0, 1), ("over three boxes", -5, None, 2), ("at a caret", 0, 0, 1)):
        if y is None: y = pg.evaluate("() => { A.dispatch(A.state.tr.replaceWith(0, A.state.doc.content.size, doc0.content)); return A.boxes[1].to - A.boxes[1].from + 6; }")
        lo, hi = min(x, y), max(x, y)
        for how, do, put in (("given up", lambda: ime("n", "あ", ""), ""), ("done", lambda: (ime("n", "あ"), c.send("Input.insertText", {"text": "亜"})), "亜")):
            t, q, inside, now = at(x, y, box, do)
            sel = len(pg.evaluate("([x, y]) => { A.dispatch(A.state.tr.replaceWith(0, A.state.doc.content.size, doc0.content)); const q = A.boxes[1].from; return doc0.textBetween(q + x, q + y, '\\n'); }", [lo, hi]))
            check(inside and now == t[:q + lo] + put + t[q + lo + sel:], T("an input method " + what + ", " + how), [inside, len(t), len(now), sel, now[max(0, q - 30):q + 20]])
    check(not bad, T("and drawn as it is"), bad[:3]); conv("agree")

def edges(v):
    """Keys at a box's edge, where the browser knows nothing of the next one."""
    pg, k, m, T, inv, conv, put, car, text, brk, name = (v[x] for x in "pg k m T inv conv put car text brk name".split())
    pg.evaluate("window.doc0 = A.state.doc"); word = "Alt" if sys.platform == "darwin" else "Control"
    P = lambda *c: {"type": "paragraph", "content": [{"type": "text", "text": x} if isinstance(x, str) else x for x in c]}
    def fresh(*doc, css=""):
        pg.evaluate("""([doc, c]) => { window.xs && xs.remove(); window.xs = document.createElement('style'); xs.textContent = c; document.head.append(xs);
          A.dispatch(A.state.tr.replaceWith(0, A.state.doc.content.size, doc.length ? doc.map(n => A.core.schema.nodeFromJSON(n)) : doc0.content)); }""", [doc, css]); pg.wait_for_timeout(200)
    at = lambda p, box: (pg.evaluate("([p, b]) => A.select(p, p, true, A.boxes[b])", [p, box]), pg.wait_for_timeout(30))
    # the start of a selection stays where it was, whichever box the keys have come to
    for a, n, go, back in ((3, 5, "ArrowLeft", "ArrowRight"), (-3, 5, "ArrowRight", "ArrowLeft")):
        fresh(); q = brk(); put("A", q + a); r = []
        for key in [go] * n + [back] * (n + 2): k.press("Shift+" + key); pg.wait_for_timeout(15); r.append(car()["anchor"] - q)
        check(set(r) == {a} and car()["head"] == q + a + (2 if back == "ArrowRight" else -2), T("Shift+" + go + " over a break and back again"), [r, car(), q])
    for a, key, n in ((60, "Shift+ArrowDown", 16), (100, "Shift+" + word + "+ArrowRight", 50)):
        fresh(); put("A", a)
        for _ in range(n): k.press(key); pg.wait_for_timeout(10)
        c = car(); check(c["anchor"] == a and c["head"] > brk(), T(key + " keeps the start, boxes away"), [c, brk()])
    # lines that end with a break of their own, cut there: every key does its one thing, on both sides
    code = {"type": "code_block", "attrs": {"lang": ""}, "content": [{"type": "text", "text": "\n".join("line %d of the code = %d;" % (i, i * i) for i in range(60))}]}
    lines = P(*[x for i in range(40) for x in ("line %d of it" % i, {"type": "hard_break"})]); bad = []
    full = lambda: pg.evaluate("A.state.doc.textBetween(0, A.state.doc.content.size, '|', '^')")
    for what, doc in (("code", code), ("lines", lines)):
        for x, box in ((-1, 0), (0, 0), (0, 1), (1, 1)):
            for key in ("Backspace", "Delete", "x"):
                fresh(P("Intro " + "words that go on and on " * 5), doc); q = brk(); at(q + x, box); t, o = full(), car()["head"] - 2
                k.press(key); pg.wait_for_timeout(40); now = full()
                if now != {"Backspace": t[:o - 1] + t[o:], "Delete": t[:o] + t[o + 1:], "x": t[:o] + "x" + t[o:]}[key]: bad.append([what, x, box, key, now[max(0, o - 12):o + 12]])
    check(not bad, T("keys at a break between two lines"), bad[:4]); inv("after them")
    # and no line of them is lost out of sight, nor left out where there is room
    B = {"type": "hard_break"}; it = "words that go on "
    for what, *doc in (("lines", lines), ("blank lines", P(*[x for i in range(40) for x in ("line %d" % i, B, *([B, B] if i % 4 == 3 else []))])), ("a break at the end", P(it * 40, B)), ("breaks first", P(*[B] * 4, it * 40)), ("breaks only", P(*[B] * 30), P(it * 9))):
        fresh(P("Intro " + it * 5), *doc, css="#A #b2 { transform: none !important }"); put("A", 3); pg.wait_for_timeout(60)
        r = pg.evaluate("""() => A.boxes.map(b => { const R = b.el.getBoundingClientRect(), w = document.createTreeWalker(b.host, 4); let n, out = 0, low = 0;
          while (n = w.nextNode()) if (!n.parentElement.closest('.lt-off, .lt-hide')) { const r = document.createRange(); r.selectNodeContents(n); for (const q of r.getClientRects()) if (q.width) { if ((q.top + q.bottom) / 2 > R.bottom || q.left > R.right) out++; else low = Math.max(low, q.bottom - R.top); } }
          return [out, Math.round(R.height - low)]; })""")
        check(not any(x[0] for x in r) and (what == "breaks only" or r[0][1] < 90), T("a paragraph of " + what + " over the boxes"), r); inv("with it")
    fresh(); q = brk(); at(q, 0); t = text(); k.press(word + "+Delete"); pg.wait_for_timeout(40); check(0 < len(t) - len(text()) < 15, T("a word forward, deleted from a box's end"), len(t) - len(text()))
    # over a rule to the box before
    H = lambda s: {"type": "heading", "attrs": {"level": 2}, "content": [{"type": "text", "text": s}]}; HR = {"type": "hr"}
    fresh(H("One"), P("first words"), HR, H("Two"), P("second words"), css="#A h2 { break-before: page }"); put("A", pg.evaluate("A.boxes[1].from + 2")); k.press("ArrowUp"); pg.wait_for_timeout(40)
    c = car(); check(c["box"] == 0, T("ArrowUp over a rule goes to the box before"), c)
    # words that don't fit are opened: the caret goes there in every browser, a link too
    fresh(css="#A #b3 { height: 60px !important }"); e = pg.evaluate("A.end"); put("A", 5); put("A", e + 40); pg.wait_for_timeout(60); t = text(); k.type("Q"); pg.wait_for_timeout(60)
    i = pg.evaluate("p => A.state.doc.textBetween(0, p, '\\n').length", e + 40); check(text() == t[:i] + "Q" + t[i:], T("typing in the words that don't fit"), [i, car()])
    put("A", e + 10, e + 20); pg.wait_for_timeout(500); k.press("ControlOrMeta+k"); pg.wait_for_timeout(200); o = pg.evaluate("!!A.opened"); k.type("https://a.example/"); k.press("Enter"); pg.wait_for_timeout(100)
    ln = pg.evaluate("p => A.state.doc.rangeHasMark(p, p + 10, A.core.schema.marks.link)", e + 10); check(o and ln, T("a link on words that don't fit: they stay open while it is written"), [o, ln])
    # hidden boxes between two others are not the box before
    fresh(); pg.evaluate("() => { for (let i = 0; i < 3; i++) { const x = document.createElement('live-text'); x.setAttribute('flow', 'a'); x.className = 'hid'; x.style.display = 'none'; A.boxes[0].el.after(x); } }"); pg.wait_for_timeout(150)
    q = pg.evaluate("() => { const b = A.boxes.findIndex((b, i) => i && b.to > b.from), f = A.boxes[b].from, t = A.state.doc.textBetween(f, f + 60); return [f + 1, f + t.indexOf(' ')]; }"); put("A", *q); k.press("Backspace"); pg.wait_for_timeout(80); inv("a shorter word after boxes not drawn")
    pg.evaluate("document.querySelectorAll('.hid').forEach(x => x.remove())")
    # every box gone for a moment, as another person types; a paragraph of very many words
    r = pg.evaluate("""async () => { const wait = () => still(60), els = A.boxes.map(b => [b.el, b.el.parentNode]); els.forEach(([e]) => e.remove()); await wait();
      const t = B.state.tr.insertText('Later ', 1); B.dispatch(t); await wait(); const none = A.state.doc.textContent.startsWith('Later '); els.forEach(([e, p]) => p.append(e)); await wait(); return [none, A.boxes.length, A.boxes[0].to > 100]; }"""); check(r == [True, 3, True], T("words that come while the page has no boxes"), r); inv("with them back")
    r = pg.evaluate("() => { const b = A.boxes[0], S = A.core.schema, d = S.nodes.doc.create(null, [S.nodes.paragraph.create(null, S.text('word '.repeat(160000)))]), t = b.to; b.to = d.content.size; try { b.decos(d); return 'fine'; } catch (e) { return String(e); } finally { b.to = t; } }"); check(r == "fine", T("a paragraph of very many words"), r)
    # a script writes the boxes anew: they are in the page's order (Safari tells of the new ones first), and there is one text in each
    look = """([s, n]) => (async () => { const c = document.getElementById('A'), bad = []; const t = c.cloneNode(true); t.querySelectorAll('.lt, .over').forEach(x => x.remove()); const clean = t.innerHTML;
      for (let i = 0; i < n; i++) { if (s) c.innerHTML += s; else c.innerHTML = clean; await still(40);
        const els = [...c.querySelectorAll('live-text')], o = A.boxes.map(b => els.indexOf(b.el)).join(), lt = els.map(e => e.querySelectorAll('.lt').length).join(), at = c.querySelectorAll('.over').length + '/' + c.querySelectorAll('[overset]').length + '/' + c.querySelectorAll('[open]').length;
        if (o !== '0,1,2' || lt !== '1,1,1' || !(A.boxes[0].to > 100) || at !== (A.over ? '1/1/' : '0/0/') + (A.opened ? 1 : 0)) bad.push([i, o, lt, at, A.boxes[0].to]); }
      return bad; })()"""
    fresh(css="#A #b3 { height: 60px !important }"); r = pg.evaluate(look, ["", 25]); check(not r, T("boxes written anew by a script, 25 times"), r[:3]); inv("after them")
    e = pg.evaluate("A.end"); put("A", e + 5); pg.wait_for_timeout(60); o = pg.evaluate("!!document.querySelector('#A [open]')"); r = pg.evaluate(look, ["<i></i>", 3]); check(o and not r, T("a script that adds to what holds the boxes, with innerHTML +="), [o, r[:3]]); inv("after it")
    pg.evaluate("A.dispatch(A.state.tr.insertText('Changed ', A.state.doc.resolve(1).start()))"); pg.wait_for_timeout(100); r = pg.evaluate("drawn(A)[0].slice(0, 8)"); check(r == "Changed ", T("and an edit shows"), r)
    # a long word, and words held together, count as one that a box must have room for
    pg.evaluate("t => { A.boxes[0].el.style.height = 'auto'; }", None); fresh({"type": "paragraph", "content": [{"type": "text", "text": "These words came from a web page with fixed spaces between them.".replace(" ", "\u00a0")}]}); r = pg.evaluate("[A.boxes[0].to, A.state.doc.content.size, A.over]"); check(r[0] == r[1] and not r[2], T("words joined by fixed spaces stay in a box that grows"), r); inv("with them")
    # a word too long for the box only once the box is narrower
    pg.evaluate("[2, 1].forEach(i => A.boxes[i].el.remove())"); fresh(P("Before it."), P("Image sha256:" + "0123456789abcdef" * 4), P("The rest of the text, which matters."), css="#A #b1 { width: 100%; box-sizing: border-box; left: 0 }"); put("B", 3) # (a caret past the end would have it laid out twice)
    for w in (900, 340, 900, 340):
        pg.evaluate("w => { document.getElementById('A').style.width = w + 'px'; }", w); pg.wait_for_timeout(150)
        r = pg.evaluate("""() => { const b = A.boxes[0], R = b.el.getBoundingClientRect(), w = document.createTreeWalker(b.host, 4), r = document.createRange(); let n, out = 0; while (n = w.nextNode()) if (!n.parentElement.closest('.lt-off, .lt-hide')) { r.selectNodeContents(n); for (const q of r.getClientRects()) if (q.right > R.right + 1) out++; }
          return [out, b.to === A.state.doc.content.size, A.over]; }"""); check(r == [0, True, 0], T("a long word in a box that is now %d wide" % w), r)

def rand(v):
    pg, k, T, inv, conv, put, car, size, text, brk = (v[x] for x in "pg k T inv conv put car size text brk".split())
    # random edits by both, with real keys
    rnd = random.Random(int(os.environ.get('SEED', 7))); keys = ["Backspace", "Delete", "Enter", "ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight", "Shift+ArrowDown", "Shift+ArrowLeft", "ControlOrMeta+z", "ControlOrMeta+b"]
    worst = 0
    for i in range(60):
        w = rnd.choice("AB"); n = pg.evaluate("w => (w === 'A' ? A : B).state.doc.content.size", w)
        put(w, rnd.randint(1, n - 1), rnd.choice([None, None, None, rnd.randint(1, n - 1) if i % 9 == 0 else None]))
        for _ in range(rnd.randint(1, 5)):
            if rnd.random() < .55: k.type(rnd.choice(["word ", "a", "longer sentence of words. ", "x y "]))
            else: k.press(rnd.choice(keys))
        if i % 6 == 5:
            pg.wait_for_timeout(180); r = pg.evaluate(INV)
            if r: check(False, T(f"random edits, round {i}"), r[:3]); break
            if not pg.evaluate(CONV): check(False, T(f"random edits: copies differ, round {i}")); break
    else: check(True, T("60 rounds of random keys by two people: layouts right, copies alike"))
    # boxes come, go and change size
    pg.evaluate("document.querySelector('#b1').style.height = '90px'"); pg.wait_for_timeout(80); inv("a box made smaller")
    pg.evaluate("document.querySelector('#b2').remove()"); pg.wait_for_timeout(80); inv("a box removed"); check(pg.evaluate("A.boxes.length") == 2, T("the chain closes over it"))
    pg.evaluate("document.querySelector('#b3').style.height = 'auto'"); pg.wait_for_timeout(80); inv("the last box without a height"); check(pg.evaluate("A.over") == 0, T("then nothing is left over"))
    pg.evaluate("document.querySelector('#b1').style.display = 'none'; A.layout(0)"); pg.wait_for_timeout(80); inv("a box not drawn takes no text")
    st = pg.evaluate("[A.stats, B.stats]"); print("    layout ms, mean:", [round(s["ms"] / s["layouts"], 2) for s in st])

if len(sys.argv) > 1:
    with sync_playwright() as p:
        for part in sys.argv[2:] or ["keys", "odd", "breaks", "edges", "random"]: run(p, sys.argv[1], part)
else: # each browser, and each part, in a process of its own, as many at once as there are processors
    with ThreadPoolExecutor(os.cpu_count()) as pool:
        xs = pool.map(lambda j: subprocess.run([sys.executable, __file__, *j], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True),
                      [(b, part) for b in ("chromium", "firefox", "webkit") for part in ("keys", "odd", "breaks", "edges", "random")])
    for x in xs:
        o = x.stdout
        print("\n".join(l for l in o.splitlines() if not l.startswith("FAILS:")))
        fails += o.count("\nFAIL ") + o.startswith("FAIL ") + (x.returncode != 0 and "FAIL" not in o)
print("FAILS:", fails)
sys.exit(1 if fails else 0)
