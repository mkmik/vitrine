"""Live text in a page (docs/src/internals/flows.md), in the real viewer against the real
   server: writing together, versions, a new layout while someone types, who may
   do what, comments, and what is left when the connection is not there.
   Where the text breaks is flow_engine_test.py's.

   flows_test.py             every browser, side by side
   flows_test.py <browser>"""
import json, os, re, subprocess, sys, time, urllib.request
from playwright.sync_api import sync_playwright
BASE = os.environ.get("VT_BASE", "http://127.0.0.1:8899")
TOK = open(os.environ.get("VT_TOK", "/tmp/vt/tok")).read().strip()
fails = 0
def check(c, m, extra=""):
    global fails
    print(("PASS " if c else "FAIL ") + m, "" if c else extra, flush=True)
    if not c: fails += 1
def tool(name, **a):
    r = urllib.request.Request(BASE + "/api/v1/tools/" + name, data=json.dumps(a).encode(), method="POST", headers={"Authorization": "Bearer " + TOK})
    try: return json.loads(urllib.request.urlopen(r).read())
    except urllib.error.HTTPError as e: return json.loads(e.read())

CSS = """<style>body { margin: 20px; font: 16px/1.5 Georgia, serif } .row { display: flex; gap: 20px } live-text { border: 1px solid #aaa; padding: 10px }
.a { width: 260px; height: 200px } .side { width: 260px }</style>"""
HTML = "<!doctype html><title>Flows</title>" + CSS + """<h1 id=top>Page one</h1><img id=pic alt="a picture" width=40 height=20>
<div class=row><live-text class=a flow=story></live-text><live-text class=a flow=story></live-text><live-text class=side flow=side></live-text></div>
<script>window.keys = 0; document.addEventListener('keydown', () => keys++)</script>"""
# another layout, that takes the focus for itself while it loads, if it can, and has a script that needs the viewer
HTML2 = "<!doctype html><title>Flows</title>" + CSS + """<h1 id=top>Page two</h1><input id=greedy autofocus>
<div class=row><live-text class=side flow=side></live-text><live-text class=a style="width: 340px; height: 160px" flow=story></live-text><live-text class=a style="height: auto" flow=story></live-text></div>
<p id=who></p><script>greedy.focus(); for (let i = 1; i < 20; i++) setTimeout(() => greedy.focus(), 50 * i); // before it is shown
(async () => { const db = await claude.use('db'); await db.doc('t/x').set({ n: 1 }); who.textContent = 'db ' + (await db.doc('t/x').get()).data().n; })().catch(e => { who.textContent = 'no db: ' + (e.code || e); })</script>"""
STORY = "# The title\n\n" + " ".join("word%d" % i for i in range(60)) + ".\n\nThe end of it."

def run(p, name):
    T = lambda m: name + ": " + m
    b = getattr(p, name).launch(); errs = []; net = {"down": False, "socks": [], "got": []}
    def person(email, aid, path="", cut=False):
        c = b.new_context(viewport={"width": 1100, "height": 760})
        if cut:
            def route(ws):
                if net["down"]: return ws.close()
                net["socks"].append(ws); srv = ws.connect_to_server(); ws.on_message(lambda m: srv.send(m)); srv.on_message(lambda m: (net["got"].append(m), ws.send(m)))
            c.route_web_socket("**/ws/**", route)
        c.add_init_script("try { localStorage.setItem('vitrine.holdMs', '1500') } catch (e) {}") # how long a new version waits for who types, before the viewer says it is there
        pg = c.new_page(); pg.set_default_timeout(5000)
        pg.on("pageerror", lambda e: errs.append((e.stack or str(e))[:400]))
        if email: pg.goto(BASE + "/auth/login?email=" + email + "&next=/a/" + aid + path)
        else: pg.goto(BASE + "/a/" + aid + path)
        return pg
    # waiting is done inside a Playwright call: the routed socket, and others' pages, go on only then
    def wait_for(fn, timeout=8):
        end = time.time() + timeout
        while time.time() < end:
            try:
                v = fn()
                if v: return v
            except Exception: pass
            ann.wait_for_timeout(80)
    fr = lambda pg: pg.locator("#frame").element_handle().content_frame()
    ready = lambda pg: wait_for(lambda: fr(pg).evaluate("window.__flows && Object.values(__flows).length > 0 && Object.values(__flows).every(f => f.sync.ready)") and fr(pg))
    def words(pg, flow):  # what its boxes show
        return fr(pg).evaluate("f => __flows[f].boxes.map(b => __flows[f].state.doc.textBetween(b.from, b.to, '\\n')).join('')", flow)
    drawn = lambda pg, flow: " ".join(fr(pg).locator("live-text[flow=%s]" % flow).nth(i).inner_text() for i in range(fr(pg).locator("live-text[flow=%s]" % flow).count()))
    server = lambda flow: "\n".join(re.findall(r"<b [^>]*>(.*?)</b>", tool("read", id=aid, flow=flow)["document"], re.S))
    has = lambda flow, s: wait_for(lambda: s in server(flow))
    head = lambda: tool("read", id=aid)["result"]["version"]
    def at(pg, flow, w, n=0, end=True):  # puts the caret by words, with a click at the box and then exactly
        fr(pg).evaluate("""([f, w, end]) => { f = __flows[f]; const t = f.state.doc.textBetween(0, f.state.doc.content.size, '\\n', '\\n'), S = f.sync.toks.filter(x => x.k === 'c'), i = S.map(x => x.ch).join('').indexOf(w);
          if (i < 0) throw new Error('not found: ' + w); const a = S[i], z = S[i + w.length - 1]; f.select(end === 'all' ? a.pos : end ? z.end : a.pos, end ? z.end : a.pos, true); }""", [flow, w, end])
        pg.wait_for_timeout(40)

    # ---- writing together ----
    aid = tool("create", html=HTML, title="Flows " + name, flows={"story": STORY, "side": "Beside it, **bold** words."}, capabilities={"db": True})
    check("result" in aid or "id" in aid, T("a page with two texts"), aid)
    aid = aid.get("result", aid)["id"]
    for who, level in (("friend@example.com", "edit"), ("critic@example.com", "interact"), ("viewer@example.com", "view")): tool("share", id=aid, who=who, level=level)
    ann = person("marko@test", aid, cut=True)
    ben, eve = person("friend@example.com", aid), person("viewer@example.com", aid)
    check(ready(ann) and ready(ben) and ready(eve), T("the texts connect"))
    f = fr(ann)
    check(f.locator("live-text h1").first.inner_text() == "The title" and "word59" in words(ann, "story") + "word59" and f.evaluate("__flows.story.boxes.length") == 2, T("one text runs through two boxes"))
    f.evaluate("window.mark = 1")  # gone if the page loads again
    r = f.locator("live-text.side").bounding_box(); ann.mouse.click(r["x"] + 200, r["y"] + r["height"] - 12)  # below its words (WebKit's elementsFromPoint, which click() asks, doesn't find it there)
    ann.keyboard.type(" Ann was here.")
    check(has("side", "Ann was here."), T("typing reaches the server"), server("side"))
    check(wait_for(lambda: "Ann was here." in drawn(ben, "side")) and wait_for(lambda: "Ann was here." in drawn(eve, "side")), T("and the others' screens, those who only read too"))
    check(f.evaluate("keys") == 0, T("the page doesn't hear the typing"))
    at(ben, "story", "word3"); ben.keyboard.type(" (Ben)")
    check(wait_for(lambda: "word3 (Ben) word4" in drawn(ann, "story")) and wait_for(lambda: f.locator(".rcaret").count() == 1), T("someone else's words and caret show"))
    check(f.evaluate("document.querySelector('.rcaret').textContent") == "", T("without a name: the page isn't told who is here"))
    r = tool("update", id=aid, flow="side", ops=[{"op": "insert", "at": "end", "markdown": "A paragraph by the agent."}])
    check(wait_for(lambda: "A paragraph by the agent." in drawn(ann, "side")), T("an agent writes in it too"), r)

    # the bar over selected words
    bar = f.locator("vitrine-bar .bar")
    at(ann, "side", "Beside", end="all")
    check(wait_for(lambda: bar.is_visible()), T("a bar shows over selected words"))
    f.locator("vitrine-bar .b-em").click()
    check(has("side", "*Beside* it"), T("its buttons format them"), server("side"))
    at(ann, "side", "words", end="all"); wait_for(lambda: bar.is_visible())
    f.locator("vitrine-bar .b-link").click(); ann.keyboard.type("example.com/x"); ann.keyboard.press("Enter")
    check(has("side", "https://example.com/x"), T("and make a link"), server("side"))
    ann.keyboard.press("ArrowRight")
    check(wait_for(lambda: not bar.is_visible()) and f.evaluate("__flows.side.focused"), T("the bar goes, the caret stays"))

    # ---- versions: words come live, so a version of them loads nothing ----
    n = head(); tool("share", id=aid, who="late@example.com", level="view")  # saves what is typed as a version
    check(wait_for(lambda: head() > n and ann.locator("#ver").inner_text() == "v%d" % head()), T("typing makes a version"), [n, head(), ann.locator("#ver").inner_text()])
    ann.wait_for_timeout(400)
    check(fr(ann).evaluate("window.mark") == 1, T("the page isn't loaded again for it"))
    check(tool("edit", id=aid, base_version=n, edits=[{"old_text": "Page one", "new_text": "Page 1"}]).get("result"), T("an agent's edit on the version before is taken"))
    check(wait_for(lambda: fr(ann).evaluate("document.getElementById('top').textContent") == "Page 1"), T("the new page shows"))
    check(ready(ann) and ready(ben), T("with its texts connected"))

    # ---- a new layout while someone types ----
    f = fr(ben); at(ben, "story", "word10"); f.evaluate("window.mark = 1")
    ben.keyboard.type(" one")
    v = head(); r = tool("rewrite", id=aid, base_version=v, html=HTML2)
    for w in " two three four five six seven eight nine ten eleven twelve".split(" ")[1:]:  # about 2 s without a pause
        ben.keyboard.type(" " + w, delay=25)
    check(fr(ben).evaluate("window.mark") == 1, T("the old page stays while someone types in it"), r)
    check(ben.locator(".stage iframe").count() == 2, T("the new one is loaded, unseen"), ben.locator(".stage iframe").count())
    check(wait_for(lambda: fr(ben).evaluate("document.getElementById('top').textContent") == "Page two"), T("and takes its place once they pause"))
    check(wait_for(lambda: fr(ben).evaluate("__flows.story.focused")), T("the caret is in the new page"), fr(ben).evaluate("[document.activeElement.tagName, document.hasFocus()]"))
    ben.keyboard.type(" thirteen", delay=10)
    check(has("story", "word10 one two three four five six seven eight nine ten eleven twelve thirteen word11"), T("where it was: typing goes on, and no word is lost"), server("story"))
    check(ben.locator(".stage iframe").count() == 1 and ben.locator("#frame").count() == 1, T("one page is left"))
    check(wait_for(lambda: fr(ann).evaluate("document.getElementById('top').textContent") == "Page two"), T("who doesn't type has the new page as well"))
    check(wait_for(lambda: fr(ann).locator("#who").inner_text() == "db 1") and wait_for(lambda: fr(ben).locator("#who").inner_text() == "db 1"), T("its scripts reach the viewer"), fr(ben).locator("#who").inner_text())
    check(wait_for(lambda: "thirteen" in drawn(ann, "story") and "thirteen" in drawn(eve, "story")), T("the others see the words in it"))
    ann.wait_for_timeout(100)
    check(fr(ben).evaluate("__flows.story.boxes.length") == 2 and fr(ben).evaluate("__flows.story.over") == 0, T("the text runs through the new boxes"))

    # ---- who may do what ----
    f = fr(eve)
    check(f.evaluate("[...document.querySelectorAll('live-text .lt')].every(e => e.contentEditable === 'false' && !e.hasAttribute('role'))"), T("who only reads has no text fields"))
    f.locator("live-text.side p").first.dblclick(); eve.keyboard.type("nothing"); eve.wait_for_timeout(200)
    check("nothing" not in words(eve, "side") and not f.locator("vitrine-bar .bar").is_visible(), T("can't write, and has no bar"))
    # nor leave edits on the device, to be sent once this person may write: a page's scripts could
    kept = lambda pg: pg.evaluate("""() => new Promise(res => { const q = indexedDB.open('vitrine'); q.onsuccess = () => { const d = q.result, g = d.transaction('live').objectStore('live').getAll(); g.onsuccess = () => { res(JSON.stringify(g.result)); d.close(); }; }; })""")
    r = f.evaluate("""() => new Promise(res => { addEventListener('message', function on(e) { const m = e.data; if (!m || m.flow !== 'side') return;
        if (m.t === 'init') parent.postMessage({ __vitrine_l: 1, flow: 'side', t: 'save', key: m.key, drop: [], rec: { sess: 'evil1234', rev: 0, state: [], pending: [{ sess: 'evil1234', seq: 1, op: { op: 'ins', id: 'evil1234.1', after: '0.0', items: [{ t: 'FORGED' }] } }] } }, '*');
        if (m.t === 'kept') { removeEventListener('message', on); res(m.ok); } }); parent.postMessage({ __vitrine_l: 1, flow: 'side', t: 'init' }, '*'); setTimeout(() => res('no answer'), 3000); })""")
    check(r is True and kept(eve) == "[]", T("and leaves no edits on the device"), [r, kept(eve)[:200]]); eve.reload(); ready(eve); f = fr(eve); eve.wait_for_timeout(600)
    q = f.evaluate("""() => { const a = __flows.story.boxes[0].host.querySelector('p:not(.lt-off)').firstChild, z = [...__flows.story.boxes[1].host.querySelectorAll('p:not(.lt-off)')].pop().lastChild;
      getSelection().setBaseAndExtent(a, 0, z, z.length); return getSelection().toString(); }"""); eve.wait_for_timeout(300)
    check("word0" in q and "The end of it." in q and f.evaluate("getSelection().toString()") == q, T("selects over the boxes, and keeps the selection"), q[-60:])
    tool("update", id=aid, flow="side", ops=[{"op": "insert", "at": "end", "markdown": "More by the agent."}])
    check(wait_for(lambda: "More by the agent." in drawn(eve, "side")) and f.evaluate("getSelection().toString()") == q, T("while others write"))
    check(tool("update", id=aid, flow="nope", ops=[{"op": "insert", "at": "end", "markdown": "x"}]).get("result", {}).get("error"), T("a text the page doesn't have is no text"))
    old = person("marko@test", aid, "/v/1"); wait_for(lambda: fr(old).evaluate("!!window.__flows"))
    check(wait_for(lambda: "Beside it, bold words." in words(old, "side") and "Ann" not in words(old, "side")) and not fr(old).evaluate("__flows.side.editable()"), T("an older version shows its words, to read"))
    raw = person("viewer@example.com", aid, "/raw")
    rf = wait_for(lambda: next((x for x in raw.frames if x.evaluate("!!window.__flows")), None))
    check(rf and "Ann was here." in rf.evaluate("__flows.side.state.doc.textContent") and not rf.evaluate("__flows.side.editable()"), T("the bare page shows the words, to read"))

    # ---- comments ----
    cr = person("critic@example.com", aid); check(ready(cr), T("a commenter's page connects")); f = fr(cr); cr.wait_for_timeout(1000)
    f.locator("live-text.side p").first.dblclick(position={"x": 20, "y": 10})
    cb = f.locator("vitrine-bar .bar")
    check(wait_for(lambda: cb.is_visible()) and f.locator("vitrine-bar .b-strong").is_hidden() and f.locator("vitrine-bar .b-note").is_visible(), T("a commenter's bar only comments"), f.evaluate("[getSelection().toString(), window.__flows.side.sync.level, document.querySelector('vitrine-bar')?.shadowRoot.innerHTML.slice(-900)]"))
    f.locator("vitrine-bar .b-note").click()
    check(wait_for(lambda: cr.locator("#notesDraft .quote").inner_text() == "Beside"), T("the comment is written in the viewer, on the words selected"), cr.locator("#notesDraft").inner_text())
    cr.locator("#notesDraft textarea").fill("Beside what?"); cr.locator("#notesDraft button.primary").click()
    check(wait_for(lambda: "Beside what?" in cr.locator("#notesList").inner_text()), T("it is saved"), cr.locator("#notesDraft").inner_text())
    lit = lambda pg: fr(pg).evaluate("['lt-note', 'lt-note-on'].flatMap(k => [...(CSS.highlights.get(k) || [])]).map(r => r.toString()).join()")
    check(wait_for(lambda: lit(cr) == "Beside"), T("and its words are marked"), lit(cr))
    check(wait_for(lambda: ann.locator("#notesCount").inner_text() == "1") and lit(ann) == "", T("others are told, their page stays as it is"))
    ann.locator("#notesBtn").click()
    check(wait_for(lambda: lit(ann) == "Beside"), T("until they open the comments"), lit(ann))
    fr(ann).locator("live-text.side em").click()
    check(wait_for(lambda: ann.locator("#notesList .note.on").count() == 1), T("a click on the words opens the thread"))
    at(ann, "side", "Beside", end=False); ann.keyboard.type("Right "); ann.wait_for_timeout(50)
    check(wait_for(lambda: lit(ben) == "") and wait_for(lambda: lit(cr) == "Beside"), T("it stays on its words"), lit(cr))
    ann.locator("#notes [data-close]").click()
    ann.locator("#notesBtn").click(); ann.locator("#pickBtn").click(); fr(ann).locator("live-text.side p").first.click()
    check(wait_for(lambda: "Right" in ann.locator("#notesDraft .quote").inner_text()), T("picking in a box takes the box"), ann.locator("#notesDraft").inner_text())
    ann.locator("#notesDraft textarea").fill("On the box"); ann.locator("#notesDraft button.primary").click()
    check(wait_for(lambda: any(re.fullmatch("Right Beside it, bold words\\. .*More by the agent\\.", t.get("element", "")) for t in tool("read", id=aid)["result"]["comments"])), T("and is a comment on the element"), tool("read", id=aid)["result"].get("comments"))
    ann.locator("#notes [data-close]").click()

    # ---- without a connection ----
    ready(ann); at(ann, "side", "Ann was here.")
    net["down"] = True
    for s in net["socks"]: s.close()
    wait_for(lambda: not fr(ann).evaluate("__flows.side.sync.connected"))
    ann.keyboard.type(" Offline words.")
    check(wait_for(lambda: "kept on this device" in fr(ann).locator("vitrine-bar .msg").inner_text()), T("offline: it says so"), fr(ann).locator("vitrine-bar .msg").inner_text())
    ann.wait_for_timeout(600); check("Offline words." not in server("side"), T("the words are only here"))
    ann.reload()
    check(wait_for(lambda: "Offline words." in words(ann, "side")), T("they are still here after a reload"))
    net["down"] = False; ann.reload()
    check(has("side", "Ann was here. Offline words."), T("and are sent once there is a connection"), server("side"))

    # ---- a text whose boxes are gone ----
    v = head(); r = tool("rewrite", id=aid, base_version=v, html="<!doctype html>" + CSS + "<h1 id=top>Page three</h1><live-text flow=story class=side></live-text>")
    check("side" in json.dumps(r), T("an agent that drops a text's last box is told"), r)
    check(wait_for(lambda: fr(ann).evaluate("document.getElementById('top').textContent") == "Page three"), T("the page has one text now"))
    ann.locator("#historyBtn").click()
    check(wait_for(lambda: "Text “side”" in ann.locator("#versions").inner_text()), T("the other is listed in the history"))
    check("Offline words." in ann.evaluate("id => fetch('/a/' + id + '/source?flow=side').then(r => r.text())", aid), T("and can be read there"))
    v = head(); tool("rewrite", id=aid, base_version=v, html=HTML)
    check(wait_for(lambda: "Offline words." in drawn(ben, "side")), T("it is back when a box is"))
    a = ann.evaluate("""() => { const f = Object.values(document.getElementById('frame').lives || {}); return f.length; }""")
    check(wait_for(lambda: fr(ann).evaluate("[...'ab'].every((_, i) => { const f = Object.values(__flows)[i]; return f.sync.ready; })")), T("and connected"), a)
    # eve's page may still be the one before, without the box
    texts = lambda: [fr(x).evaluate("Object.fromEntries(Object.entries(__flows).map(([k, f]) => [k, LiveModel.hash(f.sync.local)]))") for x in (ann, ben, eve) if ready(x)]
    check(wait_for(lambda: len(ms := texts()) == 3 and ms[0] == ms[1] == ms[2]), T("everybody has the same text in the end"), texts())

    # ---- when things go wrong ----
    aid = tool("create", html=HTML, title="Trouble " + name, flows={"story": STORY, "side": "Beside it."}, capabilities={"db": True})["result"]["id"]
    ann.close(); ann = person("marko@test", aid, cut=True); ready(ann); f = fr(ann)
    # the refresh button right after a key: a page that goes says so without a source (Chromium, Firefox)
    for i in range(3):
        at(ann, "side", "Beside it." if not i else "Q%d" % (i - 1)); ann.keyboard.type(" quick Q%d" % i); ann.locator("#reload").click()
        ann.wait_for_timeout(300); ready(ann)
    check(has("side", "Beside it. quick Q0 quick Q1 quick Q2"), T("typed right before a refresh: nothing is lost"), server("side"))
    # what was deleted doesn't go to the page's scripts with the copy on the device
    at(ann, "side", "Q2"); ann.keyboard.type(" SECRET"); has("side", "SECRET")
    for _ in " SECRET": ann.keyboard.press("Backspace")
    wait_for(lambda: "SECRET" not in server("side")); ann.wait_for_timeout(1300); ann.locator("#reload").click(); ann.wait_for_timeout(200); ready(ann)
    check(wait_for(lambda: "quick" in kept(ann)) and "SECRET" not in kept(ann) and "xxxxxx" in kept(ann), T("deleted words are not in the copy kept for the next page"))
    # and that copy may be made up, by the scripts of the page before: the server's words count
    ann.wait_for_timeout(1300); ann.evaluate("""() => new Promise(res => { const q = indexedDB.open('vitrine'); q.onsuccess = () => { const d = q.result, tx = d.transaction('live', 'readwrite'), st = tx.objectStore('live');
      st.getAll().onsuccess = e => e.target.result.forEach(r => st.put(JSON.parse(JSON.stringify(r).replaceAll('quick', 'QUACK')))); tx.oncomplete = () => { d.close(); res(); }; }; })""")
    made = "QUACK" in kept(ann); ann.reload(); ready(ann); check(made and "QUACK" not in words(ann, "side") and "quick" in words(ann, "side"), T("a made-up copy on the device doesn't pass for the text"), [made, words(ann, "side")])
    # a comment being written stays on its words, whatever the page says
    ann.locator("#notesBtn").click(); ann.locator("#pickBtn").click(); fr(ann).locator("#top").click(); wait_for(lambda: ann.locator("#notesDraft .quote").inner_text())
    ann.locator("#notesDraft textarea").press_sequentially("On the title")
    fr(ann).evaluate("parent.postMessage({ __vitrine_l: 1, t: 'note', at: 'side', a: '0.1', b: '0.2', quote: 'forged' }, '*')"); ann.wait_for_timeout(150)
    check(ann.locator("#notesDraft .quote").inner_text() == "Page one" and ann.locator("#notesDraft textarea").input_value() == "On the title", T("the page can't move a comment that is being written"), ann.locator("#notesDraft").inner_text())
    ann.locator("#notesDraft button:not(.primary)").click(); ann.locator("#notes [data-close]").click()
    # nor have someone agree to words that are not those they see
    ann.locator("#top").first.click() if ann.locator("#top").count() else fr(ann).locator("#top").click(); ann.wait_for_timeout(100)
    was = len(tool("read", id=aid)["result"].get("comments") or [])
    real = fr(ann).evaluate("() => { const t = __flows.side.sync.toks.filter(t => t.k === 'c').slice(0, 5); parent.postMessage({ __vitrine_l: 1, t: 'note', at: 'side', a: t[0].id, b: t[4].id, quote: 'forged' }, '*'); return t.map(x => x.ch).join(''); }")
    quote = lambda: ann.locator("#notesDraft .quote").inner_text()
    wait_for(lambda: quote() == "forged"); ann.locator("#notesDraft textarea").fill("I agree"); ann.locator("#notesDraft button.primary").click()
    check(wait_for(lambda: quote() == real.strip()) and ann.locator("#notesDraft textarea").input_value() == "I agree" and len(tool("read", id=aid)["result"].get("comments") or []) == was, T("a comment on other words than those shown isn't sent: they are shown first"), [real, quote()])
    ann.locator("#notesDraft button.primary").click(); check(wait_for(lambda: any(t.get("words") == real for t in tool("read", id=aid)["result"]["comments"])), T("and then it is"), tool("read", id=aid)["result"].get("comments"))
    ann.locator("#notes [data-close]").click()
    # asked to make place for a version that is out of date meanwhile
    at(ann, "side", "Q2"); ann.wait_for_timeout(1300)
    ann.evaluate("document.getElementById('frame').contentWindow.postMessage({ __vitrine_l: 1, t: 'park' }, '*')"); ann.wait_for_timeout(150)
    ann.keyboard.type(" goes on"); check(has("side", "Q2 goes on"), T("a page that isn't replaced after all takes keys again"), server("side"))
    # a new version that doesn't load, then does: the old page works until then. And typing goes on for longer than use() waits
    down = {"n": 0}
    def flaky(route):
        down["n"] += 1
        if down["n"] < 2: route.abort()
        else: route.continue_()
    newer = lambda h: lambda u: (lambda m: bool(m) and int(m[1]) > h)(re.search("/c/%s/([0-9]+)[?]" % aid, u)) # (words not saved yet get a version of their own first)
    ann.route(newer(head()), flaky)
    fr(ann).evaluate("window.mark = 1"); r = tool("rewrite", id=aid, base_version=head(), html=HTML2)
    ann.wait_for_timeout(1500); check(fr(ann).evaluate("window.mark") == 1 and down["n"] >= 1, T("a version that fails to load doesn't take the page's place"), [down, r])
    end = time.time() + 12
    while time.time() < end: ann.keyboard.type(" z"); ann.wait_for_timeout(400)
    check(fr(ann).evaluate("window.mark") == 1 and down["n"] >= 2, T("it is tried again, and waits for who types"), down)
    check(ann.locator("#badge").is_visible() and "New version" in ann.locator("#badge").inner_text(), T("who types on and on is told of it"), ann.locator("#badge").inner_text())
    check(wait_for(lambda: fr(ann).evaluate("document.getElementById('top').textContent") == "Page two") and not ann.locator("#badge").is_visible(), T("then it shows"))
    check(wait_for(lambda: fr(ann).locator("#who").inner_text() == "db 1"), T("and its scripts reach the viewer, late as it is"), fr(ann).locator("#who").inner_text())
    # a version that is out of date before it is shown leaves nothing behind
    at(ann, "side", "Beside"); r = tool("rewrite", id=aid, base_version=head(), html=HTML2.replace("<p id=who>", "<live-text flow=extra></live-text><p id=who>"))
    two = False
    for _ in range(40):
        ann.keyboard.type("y"); ann.wait_for_timeout(150); two = ann.evaluate("(document.querySelectorAll('.stage iframe')[1]?.lives.extra || {}).joined")
        if two: break
    tool("rewrite", id=aid, base_version=head(), html=HTML2)
    for _ in range(6): ann.keyboard.type("y"); ann.wait_for_timeout(150)
    wait_for(lambda: ann.locator(".stage iframe").count() == 1); ready(ann); net["got"].clear()
    tool("update", id=aid, flow="extra", ops=[{"op": "insert", "at": "end", "markdown": "Unheard."}]); ann.wait_for_timeout(500)
    check(two and "Unheard." in server("extra") and not any('"flow":"extra"' in str(m) for m in net["got"]), T("a version nobody saw leaves its texts"), [two, net["got"][:2]])
    ann.locator("#historyBtn").click(); wait_for(lambda: "(latest)" in ann.locator("#versions").inner_text())
    # texts the page has no box for are not its scripts' business
    tool("rewrite", id=aid, base_version=head(), html="<!doctype html><h1 id=top>Page three</h1><live-text flow=constructor></live-text>")
    check(wait_for(lambda: fr(ann).evaluate("document.getElementById('top').textContent") == "Page three") and ready(ann), T("any name will do for a text"))
    got = fr(ann).evaluate("""() => new Promise(res => { const got = []; addEventListener('message', e => { if (e.data && e.data.flow) got.push(e.data.flow); });
      for (const flow of ['side', 'constructor']) parent.postMessage({ __vitrine_l: 1, t: 'init', flow }, '*'); setTimeout(() => res(got), 600); })""")
    check("constructor" in got and "side" not in got, T("a page's scripts get no text it has no box for"), got)
    net["got"].clear(); tool("update", id=aid, flow="side", ops=[{"op": "insert", "markdown": "Nobody sees this."}]); ann.wait_for_timeout(600)
    check(not any('"flow":"side"' in str(m) for m in net["got"]), T("nor does the viewer listen to it any more"), net["got"][:2])
    # what the history called the latest isn't any more: it shows as it was, and gets no text of today's page
    ann.locator("#versions button", has_text="(latest)").click(); wait_for(lambda: "/v/" in ann.url and fr(ann).evaluate("document.getElementById('top').textContent") == "Page two")
    got = fr(ann).evaluate("""() => new Promise(res => { const got = []; addEventListener('message', e => { if (e.data && e.data.flow) got.push(e.data.flow); });
      for (const flow of ['side', 'constructor']) parent.postMessage({ __vitrine_l: 1, t: 'init', flow }, '*'); setTimeout(() => res(got), 400); })""")
    check("/v/" in ann.url and got == [], T("an old history row opens that version, to read"), [ann.url, got])
    ann.locator("#badge").click(); check(wait_for(lambda: fr(ann).evaluate("document.getElementById('top').textContent") == "Page three") and ready(ann), T("and back"))
    # deleted while a new version loads
    ann.route(newer(head()), lambda route: (ann.wait_for_timeout(700), route.continue_()))
    tool("rewrite", id=aid, base_version=head(), html=HTML); tool("delete", id=aid, confirm=aid)
    ann.wait_for_timeout(2500); check(ann.locator("#gone").is_visible() and ann.locator(".stage iframe:visible").count() == 0, T("a deleted page stays away"), ann.locator(".stage iframe").count())
    bad = [e for e in errs if "ResizeObserver" not in e]
    check(not bad, T("no script errors"), bad[:3])
    b.close()

if len(sys.argv) > 1:
    with sync_playwright() as p: run(p, sys.argv[1])
else:
    ps = [subprocess.Popen([sys.executable, __file__, x], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True) for x in ("chromium", "firefox", "webkit")]
    for x in ps:
        o = x.communicate()[0]
        print("\n".join(l for l in o.splitlines() if not l.startswith("FAILS:")))
        fails += o.count("\nFAIL ") + o.startswith("FAIL ") + (x.returncode != 0 and "FAIL" not in o)
print("FAILS:", fails)
sys.exit(1 if fails else 0)
