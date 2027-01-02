# a page's own place for its comments (<live-comments>): the page lays it out, the viewer draws the threads over it
import json, os, time, urllib.request
from playwright.sync_api import sync_playwright
BASE = os.environ.get("VT_BASE", "http://127.0.0.1:8899")
TOK = open(os.environ.get("VT_TOK", "/tmp/vt/tok")).read().strip()
fails = 0
def check(c, m):
    global fails
    print(("PASS " if c else "FAIL ") + m, flush=True)
    if not c: fails += 1
def tool(name, **a):
    r = urllib.request.Request(BASE + "/api/v1/tools/" + name, data=json.dumps(a).encode(), method="POST", headers={"Authorization": "Bearer " + TOK})
    try: return json.loads(urllib.request.urlopen(r).read())
    except urllib.error.HTTPError as e: return json.loads(e.read())
def wait_for(fn, timeout=8):
    end = time.time() + timeout
    while time.time() < end:
        try:
            v = fn()
            if v: return v
        except Exception: pass
        time.sleep(0.1)
    return None

STORY = "# Trip\n\n" + "\n\n".join("Part %s: we left the %s before sunrise and the ferry took its time." % (i, w) for i, w in enumerate("harbour station village market bridge castle forest lake".split()))
# the page's script keeps every message it hears and every text it can find: a comment's words must not be there
SPY = "<script>window.heard=[];addEventListener('message',e=>heard.push(JSON.stringify(e.data)));</script>"
def page(css, body): return "<!doctype html><html><head><meta name='viewport' content='width=device-width, initial-scale=1'>" + SPY + "<style>body{margin:0;font:16px/1.6 sans-serif;background:#fff;color:#222}" + css + "</style></head><body>" + body + "</body></html>"
MARGIN = page(".g{display:grid;grid-template-columns:minmax(0,1fr) 280px;gap:30px;padding:20px}live-comments{--comment-background:rgb(255,250,230);--comment-color:rgb(255,250,231)}"
    "#pic{height:60px;background:#cde;margin-top:900px}#dlg{display:none;position:fixed;inset:0;background:#000;z-index:9}@media(max-width:800px){.g{display:block}live-comments{display:none}}",
    "<div class=g><div><live-text flow=story></live-text><div id=pic>A picture</div></div><live-comments layout=margin></live-comments></div><div id=dlg></div>")
OVERLAY = page("live-comments{position:fixed;right:10px;bottom:10px;width:300px;max-height:400px;background:#eee;padding:10px}live-comments:not([data-active]){display:none}main{padding:20px}",
    "<main><live-text flow=story></live-text></main><live-comments></live-comments>")
# a place only on a narrow page: the panel makes the page narrow, and must not go back and forth with it
NARROW = page("@media(min-width:801px){live-comments{display:none}}", "<live-text flow=story></live-text><live-comments></live-comments>")

def make(html, title):
    i = tool("create", html=html, title=title, flows={"story": STORY})["result"]["id"]
    tool("share", id=i, who="friend@example.com", level="interact")
    tool("share", id=i, who="viewer@example.com", level="view")
    return i

def user(b, email, w=1200):
    c = b.new_context(viewport={"width": w, "height": 800})
    c.request.get(BASE + "/auth/login?email=" + email)
    pg = c.new_page()
    pg.errs = []
    pg.on("pageerror", lambda e: pg.errs.append(str(e)))
    return pg

def frame(pg): return pg.locator("#frame").element_handle().content_frame()
def ready(pg): return wait_for(lambda: frame(pg).locator("live-text .lt p").count() > 3 and pg.locator("#conn.on").count())
def box(pg, sel): return pg.locator(sel).first.bounding_box()
def word(pg, w):  # where a word of the text is, on the screen
    r = frame(pg).evaluate("""w => { const t = document.createTreeWalker(document.querySelector('live-text'), 4); let n;
      while (n = t.nextNode()) { const i = n.data.indexOf(w); if (i >= 0) { const r = document.createRange(); r.setStart(n, i); r.setEnd(n, i + w.length); const b = r.getBoundingClientRect(); return [b.x, b.y, b.width, b.height]; } } }""", w)
    f = box(pg, "#frame")
    return r and [r[0] + f["x"], r[1] + f["y"], r[2], r[3]]
def comment(pg, w, text):
    x, y, ww, h = word(pg, w)
    pg.mouse.dblclick(x + ww / 2, y + h / 2)
    frame(pg).locator("vitrine-bar button.b-note").click()
    ok = wait_for(lambda: pg.evaluate("document.activeElement.matches('#notesDraft textarea')"))
    pg.keyboard.type(text)
    pg.wait_for_timeout(350)  # a press right after the place moved does not count
    pg.click("#notesDraft .primary")
    return ok and wait_for(lambda: pg.locator("#notesList .note", has_text=text).count())
placed = lambda pg: pg.locator("#place").is_visible() and not pg.locator("#notes").is_visible()
paneled = lambda pg: pg.locator("#notes").is_visible() and not pg.locator("#place").is_visible()
nothing = lambda pg: not pg.locator("#notes").is_visible() and not pg.locator("#place").is_visible()

with sync_playwright() as p:
    for engine in (p.chromium, p.firefox, p.webkit):
        n = engine.name + ": "
        b = engine.launch()
        mid, oid, nid = make(MARGIN, "Margin"), make(OVERLAY, "Overlay"), make(NARROW, "Narrow")
        me = user(b, "marko@test")

        # ---- a margin
        me.goto(BASE + "/a/" + mid); ready(me)
        check(nothing(me) and not frame(me).locator("live-comments").is_visible(), n + "no comments: no place for them")
        check(comment(me, "village", "SECRET one"), n + "selected words: written in the page's place, with the focus there")
        check(wait_for(lambda: placed(me)), n + "the thread is in the page's place, the panel stays closed")
        check(comment(me, "castle", "SECRET two"), n + "a second one")
        near = lambda w, t: abs(word(me, w)[1] - box(me, "#place .note:has-text('%s')" % t)["y"]) < 30
        check(wait_for(lambda: near("castle", "SECRET two")), n + "a thread is beside its words")
        b0, h0 = box(me, "#place"), frame(me).evaluate("(() => { const r = document.querySelector('live-comments').getBoundingClientRect(); return [r.x, r.width]; })()")
        check(abs(b0["x"] - h0[0]) < 2 and abs(b0["width"] - h0[1]) < 2, n + "the place is where the page put it")
        check(me.locator("#place .note").first.evaluate("e => getComputedStyle(e).backgroundColor") == "rgb(255, 250, 230)", n + "the page's colour")
        check(me.locator("#place .c-t").first.evaluate("e => getComputedStyle(e).color") != "rgb(255, 250, 231)", n + "but not words nobody can read")
        frame(me).evaluate("scrollTo(0, 120)")
        check(wait_for(lambda: near("castle", "SECRET two")), n + "it scrolls along")
        me.mouse.move(box(me, "#place .note")["x"] + 20, box(me, "#place .note")["y"] + 20); me.mouse.wheel(0, 100)
        check(wait_for(lambda: frame(me).evaluate("scrollY") > 180), n + "the wheel over a thread scrolls the page")
        frame(me).evaluate("scrollTo(0, 0)")
        seen = frame(me).evaluate("heard.join() + document.documentElement.outerHTML")
        check("SECRET" not in seen and "castle" in seen, n + "the page's scripts never get a comment's words")
        frame(me).evaluate("document.getElementById('dlg').style.display = 'block'")
        check(wait_for(lambda: me.locator("#place").evaluate("e => getComputedStyle(e).visibility") == "hidden"), n + "a dialog of the page covers the comments too")
        frame(me).evaluate("document.getElementById('dlg').style.display = ''")
        check(wait_for(lambda: placed(me)), n + "and they are back after it")

        # on an element, from the place
        me.wait_for_timeout(350); me.click("#place #pickBtn")
        frame(me).evaluate("scrollTo(0, 9999)"); me.wait_for_timeout(300)
        frame(me).locator("#pic").click()
        check(wait_for(lambda: me.evaluate("document.activeElement.matches('#place #notesDraft textarea')")), n + "an element is picked: the comment is written in the place")
        check(wait_for(lambda: abs(box(me, "#notesDraft .note")["y"] - box(me, "#frame")["y"] - frame(me).evaluate("document.getElementById('pic').getBoundingClientRect().y")) < 30), n + "beside the element")
        me.keyboard.type("SECRET three"); me.wait_for_timeout(350); me.click("#notesDraft .primary")
        check(wait_for(lambda: me.locator("#place #notesList .note").count() == 3), n + "and is there")

        # somebody else: they come by themselves; an answer
        fr = user(b, "friend@example.com")
        fr.goto(BASE + "/a/" + mid); ready(fr)
        check(wait_for(lambda: placed(fr) and fr.locator("#place .note").count() == 3), n + "someone else sees them when the page opens")
        fr.wait_for_timeout(350); fr.locator("#place .note", has_text="SECRET one").locator(".c-t").click()
        fr.locator("#place .note.on textarea").fill("An answer"); fr.wait_for_timeout(350); fr.click("#place .note.on .primary")
        check(wait_for(lambda: me.locator("#place .note", has_text="An answer").count()), n + "an answer from the place shows live")
        seen = frame(me).evaluate("heard.join() + document.documentElement.outerHTML")
        check("An answer" not in seen and "friend" not in seen, n + "nor an answer, or who wrote it")
        fr.wait_for_timeout(350); fr.click("#placeClose")
        check(wait_for(lambda: nothing(fr) and not frame(fr).locator("live-comments").is_visible()), n + "closed: the page has its room back")
        fr.click("#notesBtn")
        check(wait_for(lambda: placed(fr)), n + "the button brings them back")
        vw = user(b, "viewer@example.com")
        vw.goto(BASE + "/a/" + mid); ready(vw); vw.wait_for_timeout(600)
        check(nothing(vw) and not frame(vw).locator("live-comments").is_visible(), n + "who may only view sees no comments, and no empty place")

        # a new layout
        v = tool("read", id=mid)["result"]
        tool("edit", id=mid, base_version=v.get("version") or v.get("head"), edits=[{"old_text": "1fr) 280px", "new_text": "1fr) 340px"}])
        check(wait_for(lambda: placed(me) and abs(box(me, "#place")["width"] - 340) < 2, 15), n + "a new layout: the threads are in its place")

        # narrow: the page has no place there
        ph = user(b, "friend@example.com", 420)
        ph.goto(BASE + "/a/" + mid); ready(ph); ph.wait_for_timeout(600)
        check(nothing(ph), n + "a narrow page that hides its place: nothing opens by itself")
        ph.click("#notesBtn")
        check(wait_for(lambda: paneled(ph) and ph.locator("#notes .note").count() == 3), n + "and the panel has the comments")

        # ---- an overlay, only while a thread is open
        me.goto(BASE + "/a/" + oid); ready(me)
        check(comment(me, "village", "SECRET four") and wait_for(lambda: placed(me)), n + "overlay: it comes to write a comment")
        me.wait_for_timeout(400); me.mouse.click(700, 700)
        check(wait_for(lambda: nothing(me)), n + "a click beside it: it goes")
        x, y, w, h = word(me, "village"); me.mouse.click(x + w / 2, y + h / 2)
        check(wait_for(lambda: placed(me) and me.locator("#place .note.on").count()), n + "a click on commented words: it is there")
        me.wait_for_timeout(350); me.locator("#place .note.on textarea").fill("half an ans"); me.mouse.click(700, 700); me.wait_for_timeout(400)
        check(placed(me), n + "but not while someone writes")
        me.locator("#place .note.on textarea").fill(""); me.wait_for_timeout(350); me.click("#placeClose")
        check(wait_for(lambda: nothing(me)), n + "its ✕ closes it")
        me.click("#notesBtn")
        check(wait_for(lambda: placed(me)), n + "the button opens it")

        # ---- the panel does not flap
        me.goto(BASE + "/a/" + nid); ready(me); me.set_viewport_size({"width": 1000, "height": 800}); me.wait_for_timeout(300)
        me.click("#notesBtn"); wait_for(lambda: paneled(me))
        me.evaluate("window.flaps = 0; new MutationObserver(() => window.flaps++).observe(document.getElementById('notes'), {attributes: true, attributeFilter: ['hidden']})")
        me.wait_for_timeout(2000)
        check(paneled(me) and me.evaluate("window.flaps") == 0, n + "a place that is there only beside the open panel: the panel stays")

        me.goto(BASE + "/a/" + mid + "/raw"); me.wait_for_timeout(300)
        raw = [f for f in me.frames if f.locator("live-comments").count()]
        check(raw and not raw[0].locator("live-comments").is_visible(), n + "the bare page has no empty place")
        for x in (me, fr, vw, ph): check(not x.errs, n + "no errors: " + "; ".join(x.errs))
        b.close()
print("FAILS: %d" % fails)
