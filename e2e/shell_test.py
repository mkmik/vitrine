import json, urllib.request, time
from playwright.sync_api import sync_playwright
BASE = "http://127.0.0.1:8899"
TOK = open("/tmp/vt/tok").read().strip()
ICON = open("web/static/icon-192.png", "rb").read()  # small enough to upload as is
fails = 0
def check(c, m):
    global fails
    print(("PASS " if c else "FAIL ") + m, flush=True)
    if not c: fails += 1
def tool(name, **a):
    r = urllib.request.Request(BASE + "/api/v1/tools/" + name, data=json.dumps(a).encode(), method="POST", headers={"Authorization": "Bearer " + TOK})
    return json.loads(urllib.request.urlopen(r).read())["result"]
def wait_for(fn, timeout=8):
    end = time.time() + timeout
    while time.time() < end:
        try:
            v = fn()
            if v: return v
        except Exception: pass
        time.sleep(0.15)
    return None

PAGE = "<!doctype html><html><body style='background:#e66'><h1 id=h>shell</h1><p id=r></p><script>document.getElementById('r').textContent = Math.random()</script></body></html>"
a = tool("create", title="Shell test", html=PAGE)
aid, url = a["id"], BASE + "/a/" + a["id"]

with sync_playwright() as p:
    br = p.chromium.launch()
    errors = []
    def ctx(email):
        c = br.new_context(permissions=["clipboard-read", "clipboard-write"])
        pg = c.new_page()
        pg.on("pageerror", lambda e: errors.append(email + ": " + str(e)))
        pg.goto(BASE + "/auth/login?email=" + email + "&next=/")
        return pg
    owner, friend, carol = ctx("marko@test"), ctx("friend@example.com"), ctx("carol@example.com")
    fr = lambda pg: pg.frame_locator("#frame")
    api = lambda pg, path: pg.evaluate("p => fetch(p).then(r => r.json())", path)
    grants = lambda: {g["audience"]: g["level"] for g in api(owner, "/api/artifacts/" + aid)["grants"] or []}
    shown = lambda pg: fr(pg).locator("#h").inner_text() == "shell"
    private = lambda pg: "This artifact is private" in pg.locator("body").inner_text()
    def menu(pg):  # the title menu, opened from closed (Copy link closes it a moment later)
        wait_for(lambda: pg.locator("#titleMenu:popover-open").count() == 0)
        pg.locator("#title").click()

    # --- the bar and the title menu ---
    owner.goto(url)
    check(wait_for(lambda: shown(owner)), "owner sees the page")
    check(owner.locator("#shareBtn").is_visible() and not owner.locator("#copyBtn").is_visible(), "owner: Share, no Copy link button")
    r0 = fr(owner).locator("#r").inner_text()
    owner.locator("#reload").click()
    check(wait_for(lambda: fr(owner).locator("#r").inner_text() not in ("", r0)), "reload runs the page again")
    check(owner.locator("#src").get_attribute("href") == "/a/" + aid + "/source", "source link")
    check(owner.locator("#raw").get_attribute("href") == "/a/" + aid + "/raw", "bare page link")
    check(PAGE in owner.evaluate("p => fetch(p).then(r => r.text())", "/a/" + aid + "/source"), "source serves the page's HTML")
    tool("edit", id=aid, base_version=1, edits=[{"old_text": "<p id=r>", "new_text": "<p>v2</p><p id=r>"}])
    check(wait_for(lambda: owner.locator("#ver").inner_text() == "v2"), "a new version lands")
    menu(owner)
    check(wait_for(lambda: owner.locator("#edited").inner_text().startswith("Edited ")), "title menu says when it was edited")
    for b in ("renameBtn", "dupBtn", "thumbBtn", "copyItem", "srcItem", "rawItem"):
        check(owner.locator("#" + b).is_visible(), "owner's title menu has " + b)
    owner.locator("#copyItem").click()
    check(wait_for(lambda: owner.evaluate("navigator.clipboard.readText()") == url), "title menu copies the link")
    check(not owner.locator("#mdItem").is_visible(), "a page has no Copy as Markdown")

    # --- Copy as Markdown: a document's source, from the title menu and from the list ---
    MD = "# Copy me\n\n- one\n- **two**\n"
    did = tool("create", title="Copy md", markdown=MD)["id"]
    owner.goto(BASE + "/a/" + did)
    menu(owner)
    owner.locator("#mdItem").click()
    check(wait_for(lambda: owner.evaluate("navigator.clipboard.readText()") == MD), "title menu copies a document's markdown")
    owner.goto(BASE + "/")
    card = owner.locator(".cell", has_text="Copy md"); card.hover(); card.locator(".more").click()
    owner.evaluate("navigator.clipboard.writeText('')")
    owner.locator(".menu button", has_text="Copy as Markdown").click()
    check(wait_for(lambda: owner.evaluate("navigator.clipboard.readText()") == MD), "list menu copies a document's markdown")
    owner.goto(url)
    check(wait_for(lambda: shown(owner)), "back on the page")

    # --- thumbnail dialog ---
    menu(owner)
    owner.locator("#thumbBtn").click()
    check(wait_for(lambda: owner.locator("#thumbDlg").is_visible()), "thumbnail dialog opens")
    owner.locator("#thumbView").click()
    check(wait_for(lambda: owner.locator("#thumbPrev img").count() == 1, 15), "use current view: previews a captured image")
    owner.locator("#thumbSave").click()
    check(wait_for(lambda: not owner.locator("#thumbDlg").is_visible()), "save closes the dialog")
    th = lambda: owner.evaluate("p => fetch(p).then(async r => [r.headers.get('content-type'), [...new Uint8Array(await r.arrayBuffer())]])", "/a/" + aid + "/thumb")
    check(wait_for(lambda: th()[0].startswith("image/")), "current view is saved as the thumbnail image")
    menu(owner)
    owner.locator("#thumbBtn").click()
    owner.locator("#thumbFile").set_input_files("web/static/icon-192.png")
    check(wait_for(lambda: owner.locator("#thumbPrev img").count() == 1), "upload: previews the file")
    owner.locator("#thumbSave").click()
    check(wait_for(lambda: not owner.locator("#thumbDlg").is_visible()), "upload: save closes the dialog")
    check(wait_for(lambda: bytes(th()[1]) == ICON), "upload: the thumbnail is the uploaded image")
    check(any(i["id"] == aid and i.get("thumb_img") for i in api(owner, "/api/artifacts")["items"]), "the list knows the thumbnail image")
    menu(owner)
    owner.locator("#thumbBtn").click()
    owner.locator("#thumbFile").set_input_files(files=[{"name": "x.svg", "mimeType": "image/png", "buffer": b"<svg xmlns='http://www.w3.org/2000/svg'/>"}])
    owner.locator("#thumbSave").click()
    check(wait_for(lambda: "PNG, JPEG" in owner.locator("#thumbErr").inner_text()), "upload: a non-image is refused with a message")
    owner.locator("#thumbDlg button", has_text="Cancel").click()
    check(bytes(th()[1]) == ICON, "a refused upload keeps the thumbnail")

    # --- share dialog ---
    friend.goto(url)
    check(wait_for(lambda: private(friend)), "friend: not shared yet, private page")
    owner.locator("#shareBtn").click()
    check(wait_for(lambda: owner.locator("#share").is_visible() and "(you)" in owner.locator("#people").inner_text()), "share dialog lists the owner")
    owner.locator("#who").fill("friend@example.com")
    owner.locator("#lvl").select_option("view")
    owner.locator("#grantBtn").click()
    check(wait_for(lambda: grants().get("email:friend@example.com") == "view"), "add a person as viewer")
    row = owner.locator("#people .grant", has_text="friend@example.com")
    check(wait_for(lambda: row.count() == 1) and owner.locator("#who").input_value() == "", "the person shows up, the field clears")
    friend.goto(url)
    check(wait_for(lambda: shown(friend)), "friend opens the shared page")
    check(friend.locator("#copyBtn").is_visible() and not friend.locator("#shareBtn").is_visible(), "viewer: Copy link, no Share")
    check(not friend.locator("#historyBtn").is_visible(), "viewer: no history")
    menu(friend)
    check(not friend.locator("#renameBtn").is_visible() and not friend.locator("#thumbBtn").is_visible(), "viewer: no rename, no thumbnail")
    friend.keyboard.press("Escape")
    friend.locator("#copyBtn").click()
    check(wait_for(lambda: friend.evaluate("navigator.clipboard.readText()") == url), "viewer copies the link")
    row.locator("select").last.select_option("edit")
    check(wait_for(lambda: grants().get("email:friend@example.com") == "edit"), "change the person's level to editor")
    check(wait_for(lambda: shown(friend) and friend.locator("#historyBtn").is_visible()), "friend's open page picks up the new level")
    row.locator("select").last.select_option("none")
    check(wait_for(lambda: "email:friend@example.com" not in grants()), "remove the person's access")
    check(wait_for(lambda: private(friend), 15), "friend's open page loses access")

    carol.goto(url)
    check(wait_for(lambda: private(carol)), "carol: restricted, private page")
    carol.locator("#reqAccess").click()
    check(wait_for(lambda: carol.locator("#reqAccess").inner_text() == "Request sent"), "carol asks the owner for access")
    owner.locator("#general select").first.select_option("users")
    check(wait_for(lambda: grants().get("users") == "view"), "general access: anyone who signs in")
    carol.goto(url)
    check(wait_for(lambda: shown(carol)), "carol opens it")
    owner.locator("#general select").first.select_option("")
    check(wait_for(lambda: grants() == {}), "general access back to restricted")
    check(wait_for(lambda: private(carol), 15), "carol's open page loses access")
    owner.locator("#shareCopy").click()
    check(wait_for(lambda: owner.evaluate("navigator.clipboard.readText()") == url), "share dialog copies the link")
    owner.locator("#share button[value=close]").click()

    # --- the page's #hash rides in the address bar, both ways, in three engines ---
    DECK = ("<!doctype html><html><body><h1 id=s></h1><p id=r></p><script>document.getElementById('r').textContent = Math.random();"
            "const show = () => { document.getElementById('s').textContent = location.hash || 'start' }; addEventListener('hashchange', show); show()</script></body></html>")
    hid = tool("create", title="Hash deck", html=DECK)["id"]
    hurl = BASE + "/a/" + hid
    for eng in (p.chromium, p.firefox, p.webkit):
        b = br if eng is p.chromium else eng.launch()
        pg = ctx("marko@test") if eng is p.chromium else b.new_context().new_page()
        if eng is not p.chromium: pg.goto(BASE + "/auth/login?email=marko@test&next=/")
        n = eng.name
        inner = lambda: next(f for f in pg.frames if "/c/" in f.url)
        slide = lambda: fr(pg).locator("#s").inner_text()
        here = lambda: pg.evaluate("location.href")  # pg.url misses a replaceState made in answer to the frame
        pg.goto(hurl + "#3")
        check(wait_for(lambda: slide() == "#3"), n + ": a link's #hash reaches the page")
        inner().evaluate("location.hash = '#4'")
        check(wait_for(lambda: here() == hurl + "#4"), n + ": the page's hash change shows in the address bar")
        inner().evaluate("history.replaceState(null, '', '#5')")
        check(wait_for(lambda: here() == hurl + "#5"), n + ": so does its replaceState")
        r0 = fr(pg).locator("#r").inner_text()
        pg.locator("#reload").click()
        check(wait_for(lambda: fr(pg).locator("#r").inner_text() not in ("", r0) and slide() == "#5"), n + ": reload runs the page again, on its hash")
        pg.evaluate("location.hash = '#7'")
        check(wait_for(lambda: slide() == "#7"), n + ": a hash typed in the address bar reaches the open page")
        if eng is p.chromium:
            menu(pg); pg.locator("#copyItem").click()
            check(wait_for(lambda: pg.evaluate("navigator.clipboard.readText()") == hurl + "#7"), n + ": Copy link keeps the hash")
        pg.goto(hurl + "/raw#8")
        check(wait_for(lambda: slide() == "#8"), n + ": the bare page passes its #hash in")
        inner().evaluate("location.hash = '#9'")
        check(wait_for(lambda: here() == hurl + "/raw#9"), n + ": and shows the page's")
        if b is not br: b.close()

    # --- deleted while open ---
    tool("delete", id=aid, confirm=aid)
    check(wait_for(lambda: owner.locator("#gone").is_visible() and "deleted" in owner.locator("#gone").inner_text()), "an open page says it was deleted")
    check(not errors, "no page errors" + ("" if not errors else ": " + " | ".join(errors[:3])))
    br.close()
print("FAILS:", fails)
