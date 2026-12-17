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
        time.sleep(0.15)
    return None

# a page with words, an element its script draws, and a click counter: picking must not reach the page
PAGE = """<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"></head><body>
<h1>Sales</h1>
<p id="target">Revenue went up 5% in Q1.</p>
<div id="chart"></div>
<p id="other">Costs stayed flat.</p>
<ul id="rows"></ul><template id="row"><li>a row</li></template>
<script>
window.clicks = 0;
document.addEventListener('click', function () { window.clicks++; });
var s = document.createElement('span'); s.id = 'bar'; s.textContent = 'bar drawn by script'; document.getElementById('chart').appendChild(s);
for (var i = 0; i < 3; i++) document.getElementById('rows').appendChild(document.getElementById('row').content.cloneNode(true));
</script></body></html>"""
aid = tool("create", html=PAGE, title="Sales")["result"]["id"]
tool("share", id=aid, who="friend@example.com", level="interact")
tool("share", id=aid, who="viewer@example.com", level="view")
# too deep for the server to give its elements ordinals: no comments on elements there
deep = tool("create", html="<!doctype html><body>" + "<div>" * 600 + "deep</body>", title="Deep")["result"]["id"]
tool("share", id=deep, who="friend@example.com", level="interact")

def frame_of(pg):
    return wait_for(lambda: (lambda f: f.evaluate("!!document.getElementById('target')") and f)(pg.locator("#frame").element_handle().content_frame()))

def outlined(f):
    return f.evaluate("(() => { const b = document.querySelector('vitrine-pick'); return b && b.style.display === 'block' && b.textContent; })()")

def pick(pg, sel):
    pg.click("#pickBtn")
    f = frame_of(pg)
    el = f.locator(sel)
    el.hover()
    shown = wait_for(lambda: outlined(f))
    el.click()
    return shown

with sync_playwright() as p:
    for engine in (p.chromium, p.firefox, p.webkit):
        name = engine.name
        b = engine.launch()
        friend = b.new_context(viewport={"width": 1280, "height": 800}).new_page()
        friend.goto(BASE + "/auth/login?email=friend@example.com&next=/a/" + aid)
        owner = b.new_context(viewport={"width": 1280, "height": 800}).new_page()
        owner.goto(BASE + "/auth/login?email=marko@test&next=/a/" + aid)
        viewer = b.new_context().new_page()
        viewer.goto(BASE + "/auth/login?email=viewer@example.com&next=/a/" + aid)
        ff, of = frame_of(friend), frame_of(owner)
        frame_of(viewer)
        check(wait_for(lambda: friend.is_visible("#notesBtn")), name + ": a commenter has the comments button")
        check(viewer.locator("#notesBtn").is_hidden(), name + ": a viewer has none")
        ff.evaluate("window.mark = 1"); of.evaluate("window.mark = 1")
        head = tool("read", id=aid)["result"]["head"]
        before = len([c for c in owner.request.get(BASE + "/api/artifacts/" + aid + "/comments").json()["comments"] if not c.get("parent") and not c.get("resolved")])
        q = "only 5%? (" + name + ")"

        friend.click("#notesBtn")
        label = pick(friend, "#target")
        check(label == "p#target", name + ": hovering outlines the element and names it: %r" % label)
        check(wait_for(lambda: "Revenue went up 5%" in friend.inner_text("#notesDraft")), name + ": the picked element's words head the draft")
        check(ff.evaluate("window.clicks") == 0, name + ": the page never saw the click")
        friend.fill("#notesDraft textarea", q)
        friend.click("#notesDraft button.primary")
        check(wait_for(lambda: q in friend.inner_text("#notesList")), name + ": the thread is in the panel")
        res = tool("read", id=aid)["result"]
        check(res["head"] == head + 1, name + ": the id went in as a new version")
        check(any(t["comments"][0]["body"] == q for t in res.get("comments", [])), name + ": an agent reads the thread")
        check(wait_for(lambda: ff.evaluate("document.querySelectorAll('vitrine-mark').length") == 1), name + ": the element is marked")
        time.sleep(1)
        check(ff.evaluate("window.mark") == 1, name + ": the commenter's page was not loaded again")
        check(of.evaluate("window.mark") == 1 and wait_for(lambda: owner.inner_text("#notesCount") == str(before + 1)), name + ": nor the owner's, who sees the count")
        check(wait_for(lambda: owner.inner_text("#ver") == "v%d" % (head + 1)), name + ": the owner is on the new version")

        # the owner opens it from the mark, and replies
        owner.click("#notesBtn")
        wait_for(lambda: of.evaluate("document.querySelectorAll('vitrine-badge').length") == 1)
        of.locator("vitrine-badge").click()
        check(wait_for(lambda: owner.locator("#notesList .note.on").count() == 1), name + ": the badge opens the thread")
        owner.fill("#notesList .note.on textarea", "yes, see Q2 " + name)
        owner.click("#notesList .note.on button.primary")
        check(wait_for(lambda: "yes, see Q2 " + name in friend.inner_text("#notesList")), name + ": the reply reaches the commenter live")
        # its author changes their words; the owner has no Edit on them
        check(owner.locator("#notesList .note.on button", has_text="Edit").count() == 1, name + ": the owner can edit only their own reply")
        card = friend.locator("#notesList .note", has_text=q)
        card.locator("button", has_text="Edit").first.click()
        friend.fill("#notesList .c-edit textarea", q + " really")
        friend.click("#notesList .c-edit button.primary")
        check(wait_for(lambda: q + " really" in owner.inner_text("#notesList") and "(edited)" in friend.inner_text("#notesList")), name + ": the edit reaches the owner")
        check(friend.locator("#notesList .c-edit").count() == 0, name + ": the editor closes")
        check(tool("read", id=aid)["result"]["head"] == head + 1, name + ": editing made no version")

        # an element the page's script made is picked as itself, like an inspector does; the arrows go to the one around it and back
        friend.click("#pickBtn")
        ff.locator("#bar").hover()
        check(wait_for(lambda: outlined(ff) == "span#bar"), name + ": a drawn element is outlined itself: %r" % outlined(ff))
        friend.keyboard.press("ArrowUp")
        check(wait_for(lambda: outlined(ff) == "div#chart"), name + ": up outlines the element around it: %r" % outlined(ff))
        friend.keyboard.press("ArrowDown")
        check(wait_for(lambda: outlined(ff) == "span#bar"), name + ": down goes back: %r" % outlined(ff))
        ff.locator("#bar").click()
        check(wait_for(lambda: "bar drawn by script" in friend.inner_text("#notesDraft")), name + ": its words head the draft")
        friend.fill("#notesDraft textarea", "bar? " + name)
        friend.click("#notesDraft button.primary")
        check(wait_for(lambda: any(t.get("inside") == "span:nth-child(1)" and t["comments"][0]["body"] == "bar? " + name for t in tool("read", id=aid)["result"].get("comments", []))), name + ": an agent reads the way to it from its element")
        check(wait_for(lambda: ff.evaluate("[...document.querySelectorAll('vitrine-mark')].some(m => m.style.display === 'block' && Math.abs(parseFloat(m.style.width) - document.getElementById('bar').getBoundingClientRect().width) < 1)")), name + ": its mark is on the drawn element")
        label = pick(friend, "#target")
        friend.press("#notesDraft textarea", "Escape")
        check(wait_for(lambda: friend.inner_text("#notesDraft") == ""), name + ": Escape drops the draft")
        friend.click("#pickBtn"); friend.keyboard.press("Escape")
        check(wait_for(lambda: friend.inner_text("#pickBtn") == "Comment on an element"), name + ": Escape stops picking")
        # picking asked for while the page loads again starts once it is in
        friend.click("#reload"); friend.click("#pickBtn")
        ff = frame_of(friend)
        check(wait_for(lambda: ff.evaluate("document.documentElement.style.cursor") == "crosshair"), name + ": picking asked for during a reload starts on the new page")
        friend.click("#pickBtn")
        check(wait_for(lambda: ff.evaluate("document.documentElement.style.cursor") == ""), name + ": and stops")
        # a thread opens from the keyboard
        friend.locator("#notesList .note").last.focus()
        was = friend.locator("#notesList .note.on").count()
        friend.keyboard.press("Enter")
        check(wait_for(lambda: friend.locator("#notesList .note.on").count() == 1 - was), name + ": Enter opens or closes a thread")
        friend.keyboard.press("Enter")
        check(wait_for(lambda: friend.locator("#notesList .note.on").count() == was), name + ": and the card keeps the keyboard")
        label = pick(friend, "#rows li:nth-child(2)")
        check(label == "li", name + ": a copy of a template's element is picked itself: %r" % label)
        friend.press("#notesDraft textarea", "Escape")

        # a new version while someone picks: it waits, and the comment goes on the new page after picking again there
        friend.click("#pickBtn")
        res = tool("read", id=aid)["result"]
        tool("edit", id=aid, base_version=res["head"], edits=[{"old_text": "Costs stayed flat.", "new_text": "Costs stayed flat!"}])
        check(wait_for(lambda: "of" in friend.inner_text("#ver")), name + ": the new version waits while picking: %r" % friend.inner_text("#ver"))
        ff = frame_of(friend)
        ff.locator("#other").click()
        friend.fill("#notesDraft textarea", "flat? " + name)
        friend.click("#notesDraft button.primary")
        check(wait_for(lambda: "pick the element again" in friend.inner_text("#notesMsg") and friend.inner_text("#pickBtn") == "Cancel"), name + ": an element of the old page: the new one comes, to pick again")
        ff = frame_of(friend)
        check(wait_for(lambda: ff.evaluate("document.body.innerText").find("flat!") >= 0), name + ": the frame has the new version")
        ff.locator("#other").click()
        check(wait_for(lambda: friend.input_value("#notesDraft textarea") == "flat? " + name), name + ": the words typed stay")
        friend.click("#notesDraft button.primary")
        check(wait_for(lambda: "flat? " + name in friend.inner_text("#notesList")), name + ": and the comment goes on the new page")

        # an agent rewrites the page without the element: the thread is gone, not elsewhere
        res = tool("read", id=aid)["result"]
        tool("rewrite", id=aid, base_version=res["head"], html=PAGE.replace('<p id="target">Revenue went up 5% in Q1.</p>', ""))
        check(wait_for(lambda: friend.locator("#notesList .note", has_text=q).filter(has_text="no longer in the page").count() == 1), name + ": a thread whose element went shows it: %r %r" % (friend.inner_text("#ver"), friend.inner_text("#notesList")))
        friend.goto(BASE + "/a/" + deep)
        friend.click("#notesBtn")
        check(wait_for(lambda: "not available on this page" in friend.inner_text("#notesMsg") and friend.locator("#pickBtn").is_hidden()), name + ": a page with no ordinals says so, and offers no picking")
        b.close()
        # the next engine starts from a page with no threads on its elements
        res = tool("read", id=aid)["result"]
        tool("rewrite", id=aid, base_version=res["head"], html=PAGE)
print("FAILS: %d" % fails)
