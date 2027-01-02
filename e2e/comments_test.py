import json, os, re, time, urllib.request
from playwright.sync_api import sync_playwright
BASE = os.environ.get("VT_BASE", "http://127.0.0.1:8899")
TOK_FILE = os.environ.get("VT_TOK", "/tmp/vt/tok")
TOK = open(TOK_FILE).read().strip()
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

# what sits before the words commented on is everything the page and the
# server must read the same way: tables, code, a diagram, entities, emoji, footnotes
MD = """# Walrus notes

Intro with &amp; entities, an emoji 🦭 and `code`.[^1]

| Name | Value |
|------|-------|
| alpha | 1 |

- [x] done
- [ ] todo

```go
func main() { fmt.Println("hi") }
```

```mermaid
graph LR
  A[Agent] --> B[vitrine]
```

<details><summary>More</summary>hidden <kbd>Ctrl</kbd></details>

The walrus eats clams at dawn.

## Later

Seals sleep on the ice.

[^1]: A footnote.
"""
doc = tool("create", markdown=MD)["result"]
aid = doc["id"]
tool("share", id=aid, who="friend@example.com", level="interact")
tool("share", id=aid, who="viewer@example.com", level="view")

def frame_of(pg):
    # the viewer's frame once its document is in (WebKit names a sandboxed frame about:blank, so not by URL)
    return wait_for(lambda: (lambda f: f.evaluate("!!document.getElementById('doc')") and f)(pg.locator("#frame").element_handle().content_frame()))

def settle(f):
    """the editor reads the selection on selectionchange, which comes a little later: a paste before that goes to the old place"""
    f.evaluate("() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(r, 50))))")

def select(f, words, last=False):
    """selects the first occurrence of words in the document (or the last in the first text that has them), as a reader would"""
    f.evaluate("""([w, last]) => {
      const t = document.createTreeWalker(document.getElementById('doc'), NodeFilter.SHOW_TEXT);
      for (let n; (n = t.nextNode());) {
        const i = last ? n.data.lastIndexOf(w) : n.data.indexOf(w);
        if (i < 0) continue;
        const r = document.createRange(); r.setStart(n, i); r.setEnd(n, i + w.length);
        getSelection().removeAllRanges(); getSelection().addRange(r); return;
      }
      throw new Error('not found: ' + w);
    }""", [words, last])
    settle(f)

def marked(f, name="vc"):
    """the words under each highlight called name"""
    return f.evaluate("n => { const h = CSS.highlights.get(n); return h ? [...h].map(r => r.toString().replace(/\\s+/g, ' ')) : []; }", name)

def comment(pg, words, body):
    f = frame_of(pg)
    select(f, words)
    btn = f.locator(".vc-add")
    if not wait_for(lambda: btn.is_visible(), 4): return False
    btn.click()
    f.locator(".vc-draft textarea").fill(body)
    f.locator(".vc-draft textarea").press("Control+Enter")
    return wait_for(lambda: f.locator(".vc-card .vc-t", has_text=body).count() == 1 and f.locator(".vc-draft").count() == 0)

with sync_playwright() as p:
    # the page and the server must agree on the text to the character, in every engine
    for eng in (p.firefox, p.webkit):
        b = eng.launch()
        pg = b.new_context(viewport={"width": 1300, "height": 900}).new_page()
        pg.goto(BASE + "/auth/login?email=marko@test&next=/a/" + aid)
        f = frame_of(pg)
        wait_for(lambda: f.locator(".mermaid svg").count() == 1, 15)
        ok = comment(pg, "Seals sleep", eng.name + " was here")
        check(bool(ok), eng.name + ": comment from a selection")
        line = MD.split("\n").index("Seals sleep on the ice.") + 1
        check(any((t["words"], t["line"], t["comments"][0]["body"]) == ("Seals sleep", line, eng.name + " was here")
                  for t in tool("read", id=aid)["result"].get("comments", [])), eng.name + ": an agent reads the thread")
        check(wait_for(lambda: "Seals sleep" in marked(f, "vc-on")), eng.name + ": highlight on the server's span: %s" % marked(f, "vc-on"))
        f.locator(".vc-card.on .vc-i[aria-label='Edit']").click()
        f.locator(".vc-edit textarea").fill(eng.name + " changed it")
        f.locator(".vc-edit textarea").press("Control+Enter")
        check(wait_for(lambda: f.locator(".vc-card .vc-t", has_text=eng.name + " changed it (edited)").count() == 1), eng.name + ": edit a comment")
        f.locator(".vc-card.on .vc-i[aria-label='Delete thread']").click()
        f.locator(".vc-card.on .vc-i[aria-label='Delete thread']").click()
        check(wait_for(lambda: f.locator(".vc-card").count() == 0), eng.name + ": delete a thread (two clicks)")
        b.close()

    b = p.chromium.launch()
    owner_ctx = b.new_context(viewport={"width": 1300, "height": 900})
    owner = owner_ctx.new_page()
    errs = []
    owner.on("console", lambda m: errs.append(m.text) if m.type == "error" else None)
    owner.goto(BASE + "/auth/login?email=marko@test&next=/a/" + aid)
    friend = b.new_context(viewport={"width": 1300, "height": 900}).new_page()
    friend.goto(BASE + "/auth/login?email=friend@example.com&next=/a/" + aid)
    viewer = b.new_context(viewport={"width": 1300, "height": 900}).new_page()
    viewer.goto(BASE + "/auth/login?email=viewer@example.com&next=/a/" + aid)
    of, ff, vf = frame_of(owner), frame_of(friend), frame_of(viewer)
    wait_for(lambda: of.locator(".mermaid svg").count() == 1 and ff.locator(".mermaid svg").count() == 1, 15)
    wait_for(lambda: of.locator("pre code.hljs").count() >= 1, 15)

    check(bool(comment(owner, "eats clams", "Why clams?")), "owner comments on a selection")
    check(marked(of, "vc-on") == ["eats clams"], "the new thread's words are highlighted: %s" % marked(of, "vc-on"))
    card = of.locator(".vc-card.on")
    box, doc_box = card.bounding_box(), of.locator("#doc").bounding_box()
    check(box and box["x"] > doc_box["x"] + doc_box["width"] - 20, "the card sits in the right margin")
    check(wait_for(lambda: ff.locator(".vc-card .vc-t", has_text="Why clams?").count() == 1), "friend sees it at once")
    check(marked(ff) == ["eats clams"], "friend sees the highlight: %s" % marked(ff))

    # the viewer may only read the document
    select(vf, "Seals sleep")
    time.sleep(0.6)
    check(vf.locator(".vc-add").count() == 0 and vf.locator(".vc-card").count() == 0, "a viewer gets no comments")
    check(viewer.request.get(BASE + "/api/artifacts/" + aid + "/comments").status == 403, "a viewer may not read them")

    # friend replies, by clicking the highlighted words
    r = ff.evaluate("""() => { const r = [...CSS.highlights.get('vc')][0].getClientRects()[0]; return [r.left + r.width / 2, r.top + r.height / 2]; }""")
    ff.locator("body").click(position={"x": r[0], "y": r[1]})
    check(wait_for(lambda: ff.locator(".vc-card.on").count() == 1), "a click on highlighted words opens the thread")

    # a new version lands while friend writes: it waits, then the thread follows its words
    ff.locator(".vc-card.on .vc-reply textarea").fill("They are tasty.")
    v2 = tool("edit", id=aid, base_version=1, edits=[{"old_text": "Intro with", "new_text": "A new first line.\n\nIntro with"},
                                                    {"old_text": "at dawn", "new_text": "at noon"}])
    check(v2.get("result", {}).get("version") == 2, "agent writes v2")
    check(wait_for(lambda: owner.locator("#ver").inner_text() == "v2"), "the owner's view moves to v2")
    time.sleep(1)
    check(friend.locator("#ver").inner_text().startswith("v1") and "v2" in friend.locator("#badge").inner_text(),
          "friend's view waits while they write: %s / %s" % (friend.locator("#ver").inner_text(), friend.locator("#badge").inner_text()))
    ff.locator(".vc-card.on .vc-reply button.pri").click()
    check(wait_for(lambda: friend.locator("#ver").inner_text() == "v2"), "after the reply is sent, friend's view moves to v2")
    ff = frame_of(friend)
    check(wait_for(lambda: marked(ff) == ["eats clams"]), "on v2 the thread is still on its words: %s" % marked(ff))
    of = frame_of(owner)
    check(wait_for(lambda: of.locator(".vc-card .vc-t", has_text="They are tasty.").count() == 1), "owner sees the reply")
    check(marked(of) == ["eats clams"] and of.locator(".vc-note").count() == 0, "owner: on its words in v2, unchanged")

    # the words themselves change: the thread covers what replaced them, and says so
    tool("edit", id=aid, base_version=2, edits=[{"old_text": "eats clams", "new_text": "devours mussels"}])
    of = wait_for(lambda: owner.locator("#ver").inner_text() == "v3" and frame_of(owner))
    check(bool(of) and wait_for(lambda: marked(of) == ["devours mussels"]), "rewritten words: the thread covers the new ones: %s" % (of and marked(of)))
    check(wait_for(lambda: "eats clams" in of.locator(".vc-note").inner_text()), "and shows what they were")

    # the owner changes their words; only a comment's author may
    of.locator(".vc-card").click()
    check(of.locator(".vc-card .vc-i[aria-label='Edit']").count() == 1, "the owner may edit their comment, not friend's reply")
    of.locator(".vc-card.on .vc-c").first.locator(".vc-i[aria-label='Edit']").click()
    ta = of.locator(".vc-card.on .vc-edit textarea")
    check(wait_for(lambda: ta.input_value() == "Why clams?"), "edit: the words in an editor")
    ta.fill("Why clams, of all things?")
    ta.evaluate("t => { t.dataset.mine = '1'; t.setSelectionRange(4, 4); }")
    # a reply comes meanwhile: the card is filled again around the same editor
    ff = wait_for(lambda: friend.locator("#ver").inner_text() == "v3" and frame_of(friend))
    ff.locator(".vc-card").click()
    ff.locator(".vc-card.on .vc-reply textarea").fill("Cold too?")
    ff.locator(".vc-card.on .vc-reply button.pri").click()
    check(wait_for(lambda: of.locator(".vc-card .vc-t", has_text="Cold too?").count() == 1), "the owner sees a reply while editing")
    check(of.locator(".vc-edit textarea[data-mine]").count() == 1 and ta.evaluate("t => [t.value, t.selectionStart, document.activeElement === t]") == ["Why clams, of all things?", 4, True],
          "the editor is the same, where the owner left it: %s" % ta.evaluate("t => [t.value, t.selectionStart, document.activeElement === t]"))
    ta.press("Control+Enter")
    check(wait_for(lambda: of.locator(".vc-edit").count() == 0 and "Why clams, of all things? (edited)" in of.locator(".vc-card .vc-t").first.inner_text()),
          "edit: saved, and marked edited")
    check(bool(ff) and wait_for(lambda: ff.locator(".vc-card .vc-t", has_text="Why clams, of all things?").count() == 1), "edit: friend sees the new words")
    check(ff.locator(".vc-card .vc-c").first.locator(".vc-i[aria-label='Edit']").count() == 0 and ff.locator(".vc-card .vc-i[aria-label='Edit']").count() == 2,
          "friend may edit their replies, not the owner's comment")
    # saved unchanged: the page writes no more, and new versions come again (review round 12)
    owner.evaluate("() => { window.__busy = []; addEventListener('message', e => { if (e.data && e.data.t === 'busy') window.__busy.push(e.data.on); }); }")
    of.locator(".vc-card.on .vc-c").first.locator(".vc-i[aria-label='Edit']").click()
    of.locator(".vc-card.on .vc-edit textarea").press("Control+Enter")
    check(wait_for(lambda: of.locator(".vc-edit").count() == 0 and owner.evaluate("window.__busy") == [True, False]),
          "edit saved unchanged: not busy any more: %s" % owner.evaluate("window.__busy"))

    # resolve: gone for everybody
    of.locator(".vc-card.on .vc-i[aria-label='Resolve']").click()
    check(wait_for(lambda: of.locator(".vc-card").count() == 0 and marked(of) == []), "resolving hides the thread")
    check(wait_for(lambda: ff.locator(".vc-card").count() == 0), "for friend too")

    # resolved threads on request, greyed; the choice holds on the next version; reopen
    res = of.locator(".vc-res")
    check(wait_for(lambda: res.is_visible() and res.inner_text() == "Show 1 resolved"), "a button offers the resolved thread")
    res.click()
    check(wait_for(lambda: of.locator(".vc-card.vc-done").count() == 1 and marked(of, "vc-done") == ["devours mussels"]),
          "the resolved thread is shown, on its words: %s" % marked(of, "vc-done"))
    check(res.inner_text() == "Hide resolved" and ff.locator(".vc-card").count() == 0, "only to who asked")
    tool("edit", id=aid, base_version=3, edits=[{"old_text": "## Later", "new_text": "## Afterwards"}])
    of = wait_for(lambda: owner.locator("#ver").inner_text() == "v4" and frame_of(owner))
    check(bool(of) and wait_for(lambda: of.locator(".vc-card.vc-done").count() == 1), "still shown on the next version")
    of.locator(".vc-card.vc-done").click()
    of.locator(".vc-card.on .vc-i[aria-label='Reopen']").click()
    check(wait_for(lambda: of.locator(".vc-card.vc-done").count() == 0 and marked(of, "vc-on") == ["devours mussels"]), "reopen")
    ff = wait_for(lambda: friend.locator("#ver").inner_text() == "v4" and frame_of(friend))
    check(bool(ff) and wait_for(lambda: marked(ff) == ["devours mussels"]), "reopened for friend too")
    of.locator(".vc-card.on .vc-i[aria-label='Resolve']").click()
    check(wait_for(lambda: of.locator(".vc-card.vc-done").count() == 1 and ff.locator(".vc-card").count() == 0), "resolved again: stays in sight for who shows resolved")

    # friend may not resolve or delete the owner's thread
    check(bool(comment(owner, "Seals sleep", "Cold?")), "owner comments again")
    ff = frame_of(friend)
    check(wait_for(lambda: ff.locator(".vc-card .vc-t", has_text="Cold?").count() == 1), "friend sees it")
    check(ff.locator(".vc-card .vc-i[aria-label='Resolve'], .vc-card .vc-i[aria-label='Delete thread']").count() == 0,
          "friend gets no resolve or delete on the owner's thread")

    # share dialog names the level after what it does on a document
    owner.locator("#shareBtn").click()
    check(wait_for(lambda: owner.locator("#lvl option[value=interact]").inner_text() == "Commenter"), "share dialog: Commenter")
    owner.keyboard.press("Escape")

    # an agent rewrites the whole document: the paragraph with a thread moves to
    # the top and changes a little, the resolved thread's paragraph is dropped
    md = tool("read", id=aid)["markdown"]
    md = md.replace("The walrus devours mussels at noon.\n\n", "").replace("Seals sleep on the ice.\n", "")
    md = md.replace("A new first line.\n", "A new first line.\n\nSeals sleep on the ice, all day long.\n")
    check(tool("rewrite", id=aid, base_version=4, markdown=md).get("result", {}).get("version") == 5, "agent rewrites the document as v5")
    of = wait_for(lambda: owner.locator("#ver").inner_text() == "v5" and frame_of(owner))
    check(bool(of) and wait_for(lambda: marked(of) == ["Seals sleep"]), "the moved paragraph's thread is on its words: %s" % (of and marked(of)))
    gone = of.locator(".vc-card.vc-done")
    check(wait_for(lambda: "was removed: “The walrus eats clams" in gone.inner_text() or "was removed: “eats clams" in gone.inner_text()), "the dropped paragraph's thread says its words were removed")
    check(gone.bounding_box()["y"] > of.locator(".mermaid").bounding_box()["y"], "and sits where they were, not at the top")

    # a phone: the open thread is a sheet at the bottom
    ph = b.new_context(viewport={"width": 390, "height": 800}, storage_state=owner_ctx.storage_state(), has_touch=True).new_page()
    ph.goto(BASE + "/a/" + aid)
    pf = frame_of(ph)
    check(wait_for(lambda: marked(pf) == ["Seals sleep"]), "phone: highlight")
    check(pf.locator(".vc-card").first.is_hidden(), "phone: no margin cards")
    r = pf.evaluate("""() => { const r = [...CSS.highlights.get('vc')][0].getClientRects()[0]; return [r.left + 4, r.top + r.height / 2]; }""")
    pf.locator("body").click(position={"x": r[0], "y": r[1]})
    sheet = pf.locator(".vc-card.on")
    check(wait_for(lambda: sheet.is_visible()), "phone: a tap opens the thread")
    sb = sheet.bounding_box()
    check(sb and sb["y"] + sb["height"] > 700 and sb["width"] > 350, "phone: as a sheet at the bottom %s" % sb)
    words = wait_for(lambda: (lambda b: b if b < sb["y"] else None)(pf.evaluate("[...CSS.highlights.get('vc-on')][0].getBoundingClientRect().bottom")), 3)
    check(bool(words), "phone: the words stay in sight above the sheet")
    check(pf.evaluate("document.documentElement.scrollWidth <= window.innerWidth + 1"), "phone: no horizontal overflow")
    ph.screenshot(path=os.path.join(os.path.dirname(TOK_FILE), "comments_phone.png"))
    owner.screenshot(path=os.path.join(os.path.dirname(TOK_FILE), "comments_shell.png"))

    bad = [e for e in errs if "Content Security Policy" not in e]
    check(not bad, "no console errors: " + "; ".join(bad)[:300])
    b.close()

# ---------------- live documents ----------------
# A thread is on its words' first and last character: it follows them as
# people type, and an agent's rewrite that keeps them keeps it on them.
LMD = "# Field notes\n\nThe walrus eats clams at dawn.\n\nSeals sleep on the ice.\n\nPenguins waddle.\n"
lid = tool("create", markdown=LMD, live=True, title="Live notes")["result"]["id"]
tool("share", id=lid, who="friend@example.com", level="interact")
tool("share", id=lid, who="viewer@example.com", level="view")

def live_frame(pg):
    """the live editor's frame, once the document is in it"""
    return wait_for(lambda: (lambda f: f.evaluate("!!document.querySelector('.ProseMirror') && document.querySelector('.ProseMirror').textContent.includes('Field notes')") and f)(pg.locator("#frame").element_handle().content_frame()), 10)

def lmarked(f, name="vc"):
    """marked, without the editor's own bits (others' cursors, list markers)"""
    return f.evaluate("""n => { const h = CSS.highlights.get(n); return h ? [...h].map(r => {
      const c = r.cloneContents(); c.querySelectorAll('[contenteditable=false], .rcaret').forEach(x => x.remove()); return c.textContent.replace(/\\s+/g, ' ');
    }) : []; }""", name)

def ltext(f):
    """the editor's text as a reader sees it (no cursors, no list markers)"""
    return f.evaluate("""() => { const c = document.querySelector('.ProseMirror').cloneNode(true);
      c.querySelectorAll('[contenteditable=false], .rcaret').forEach(x => x.remove()); return c.textContent; }""")

def comment_f(f, words, body, last=False):
    wait_for(lambda: f.locator("#vc").count() == 1)  # the threads are in
    select(f, words, last)
    btn = f.locator(".vc-add")
    if not wait_for(lambda: btn.is_visible(), 4): return False
    btn.click()
    f.locator(".vc-draft textarea").fill(body)
    f.locator(".vc-draft textarea").press("Control+Enter")
    return wait_for(lambda: f.locator(".vc-card .vc-t", has_text=body).count() == 1 and f.locator(".vc-draft").count() == 0)

def caret(f, words, end=True):
    """puts the editor's caret right after (or before) the first occurrence of words"""
    f.evaluate("""([w, end]) => {
      const root = document.querySelector('.ProseMirror'); root.focus();
      const t = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      for (let n; (n = t.nextNode());) {
        const i = n.data.indexOf(w);
        if (i < 0) continue;
        const r = document.createRange(); r.setStart(n, end ? i + w.length : i); r.collapse(true);
        getSelection().removeAllRanges(); getSelection().addRange(r); return;
      }
      throw new Error('not found: ' + w);
    }""", [words, end])
    settle(f)

def note(f, i=0):
    n = f.locator(".vc-card .vc-note")
    return n.nth(i).inner_text() if n.count() > i else ""

with sync_playwright() as p:
    # from a selection to ids and back to a highlight, in every engine
    for eng in (p.firefox, p.webkit):
        b = eng.launch()
        pg = b.new_context(viewport={"width": 1300, "height": 900}).new_page()
        pg.goto(BASE + "/auth/login?email=marko@test&next=/a/" + lid)
        f = live_frame(pg)
        check(bool(f) and bool(comment_f(f, "Seals sleep", eng.name + " was here")), eng.name + ": live: comment from a selection")
        res = tool("read", id=lid, find="Seals sleep")
        ts = res["result"].get("comments", [])
        check([(t["words"], t["comments"][0]["body"]) for t in ts] == [("Seals sleep", eng.name + " was here")]
              and '<b id="%s"' % ts[0]["block"] in res["document"], eng.name + ": live: an agent reads the thread: %r" % ts)
        check(wait_for(lambda: lmarked(f, "vc-on") == ["Seals sleep"]), eng.name + ": live: highlight on its words: %s" % lmarked(f, "vc-on"))
        f.locator(".vc-card.on .vc-i[aria-label='Delete thread']").click()
        f.locator(".vc-card.on .vc-i[aria-label='Delete thread']").click()
        check(wait_for(lambda: f.locator(".vc-card").count() == 0), eng.name + ": live: delete the thread")
        b.close()

    b = p.chromium.launch()
    errs = []
    def page(email):
        pg = b.new_context(viewport={"width": 1300, "height": 900}).new_page()
        pg.on("console", lambda m: m.type == "error" and errs.append(m.text))
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.goto(BASE + "/auth/login?email=" + email + "&next=/a/" + lid)
        return pg
    owner, friend, viewer = page("marko@test"), page("friend@example.com"), page("viewer@example.com")
    of, ff, vf = live_frame(owner), live_frame(friend), live_frame(viewer)
    check(bool(of and ff and vf), "live: everyone gets the document")
    check(ff.evaluate("document.querySelector('.ProseMirror').contentEditable") == "false", "live: a commenter reads, does not write")

    check(bool(comment_f(ff, "eats clams", "Why clams?")), "live: a commenter comments on a selection")
    check(lmarked(ff, "vc-on") == ["eats clams"], "live: on its words: %s" % lmarked(ff, "vc-on"))
    check(wait_for(lambda: lmarked(of) == ["eats clams"]), "live: the owner sees it on them: %s" % lmarked(of))
    select(vf, "Seals sleep")
    vf.wait_for_timeout(400)
    check(vf.locator(".vc-add").count() == 0 and vf.locator(".vc-card").count() == 0, "live: a viewer gets no comments")
    check(viewer.request.get(BASE + "/api/artifacts/" + lid + "/comments").status == 403, "live: a viewer may not read them")

    # the owner types inside the words: the thread grows with them, and says they changed
    caret(of, "eats ")
    owner.keyboard.insert_text("big ")
    check(wait_for(lambda: lmarked(of) == ["eats big clams"] and lmarked(ff, "vc-on") == ["eats big clams"]), "live: words typed in between are in it: %s %s" % (lmarked(of), lmarked(ff, "vc-on")))
    check(wait_for(lambda: "changed since. It was: “eats clams”" in note(ff)), "live: and it says they changed: %r" % note(ff))
    # right before them: not in it
    caret(of, "The walrus ")
    owner.keyboard.insert_text("often ")
    check(wait_for(lambda: "often eats" in ltext(ff) and lmarked(of) == ["eats big clams"] and lmarked(ff, "vc-on") == ["eats big clams"]),
          "live: words typed before them are not: %s %s" % (lmarked(of), lmarked(ff, "vc-on")))

    # words the owner just typed: their edits reach the server before the thread
    caret(of, "Penguins waddle.")
    owner.keyboard.insert_text(" Fast ones run.")
    check(bool(comment_f(of, "Fast ones", "Which ones?")), "live: a thread on words just typed")
    check(wait_for(lambda: "Fast ones" in lmarked(ff)), "live: the commenter sees it on them: %s" % lmarked(ff))
    # Ctrl+Alt+M with no words selected, or AltGr+M (Ctrl+Alt on Windows), is typing (review round 2)
    caret(of, "Seals")
    km = """g => { const e = new KeyboardEvent('keydown', { key: 'µ', code: 'KeyM', ctrlKey: true, altKey: true, modifierAltGraph: g, bubbles: true, cancelable: true });
      document.querySelector('.ProseMirror').dispatchEvent(e); return e.defaultPrevented; }"""
    check(not of.evaluate(km, False), "live: Ctrl+Alt+M with no words selected is left to the editor")
    select(of, "Seals")
    check(not of.evaluate(km, True) and of.locator(".vc-draft").count() == 0, "live: AltGr+M starts no comment")

    # an agent rewrites the document and keeps the words: the thread stays on them
    r = tool("read", id=lid)["result"]
    md = "# Field notes\n\nA new first paragraph.\n\nThe walrus often eats big clams at dawn, every day.\n\nSeals sleep on the ice.\n\nPenguins waddle. Fast ones run.\n"
    check("result" in tool("rewrite", id=lid, base_version=r["rev"], markdown=md), "live: an agent rewrites the document")
    check(wait_for(lambda: "A new first paragraph." in ltext(ff)), "live: the commenter sees the rewrite")
    check(wait_for(lambda: sorted(lmarked(ff) + lmarked(ff, "vc-on")) == ["Fast ones", "eats big clams"]), "live: both threads stay on their words: %s" % (lmarked(ff) + lmarked(ff, "vc-on")))

    # deleting the words: the thread says they were removed, beside where they were
    select(of, "often eats big clams at dawn")
    owner.keyboard.press("Backspace")
    gone = ff.locator(".vc-card", has_text="Why clams?")
    check(wait_for(lambda: "was removed: “eats clams”" in gone.inner_text()), "live: deleted words: the thread says so")
    check(wait_for(lambda: lmarked(ff) + lmarked(ff, "vc-on") == ["Fast ones"]), "live: and nothing is highlighted for it: %s" % (lmarked(ff) + lmarked(ff, "vc-on")))
    gy, py = gone.bounding_box()["y"], ff.locator(".ProseMirror p", has_text="Seals").bounding_box()["y"]
    check(gy < py, "live: it sits where they were, not at the bottom: %s < %s" % (gy, py))
    # on a phone there are no words to tap: a pin where they were opens it (review round 2)
    check(bool(comment_f(ff, "Fast ones", "Fast?")), "live: a second thread on the same words")
    lp = b.new_context(viewport={"width": 390, "height": 800}, has_touch=True).new_page()
    lp.goto(BASE + "/auth/login?email=friend@example.com&next=/a/" + lid)
    lf = live_frame(lp)
    pin = lf.locator(".vc-pin:visible")
    check(wait_for(lambda: pin.count() == 1), "live: phone: a pin for the thread whose words went")
    pb = pin.bounding_box() if pin.count() else None
    check(bool(pb) and pb["x"] + pb["width"] <= 390 and abs(pb["y"] - lf.locator(".ProseMirror p", has_text="The walrus").bounding_box()["y"]) < 40, "live: phone: beside where they were: %s" % pb)
    if pb: pin.tap()
    check(wait_for(lambda: lf.locator(".vc-card.on", has_text="Why clams?").is_visible()), "live: phone: tapping it opens the thread")
    # two threads on the same words: tapping them again opens the other (review round 3)
    lf.locator(".vc-card.on .vc-close").tap()
    opened = set()
    for _ in range(2):
        prev = lf.evaluate("document.querySelector('.vc-card.on .vc-t')?.textContent || ''")
        lf.evaluate("""() => { for (const r of CSS.highlights.get('vc')) if (r.toString().includes('Fast')) {
          const b = r.getClientRects()[0], x = b.left + 4, y = b.top + b.height / 2;
          document.elementFromPoint(x, y).dispatchEvent(new MouseEvent('click', { clientX: x, clientY: y, bubbles: true })); return; } }""")
        opened.add(wait_for(lambda: (lambda t: t if t and t != prev else None)(lf.evaluate("document.querySelector('.vc-card.on .vc-t')?.textContent || ''")), 3))
    check(opened == {"Which ones?", "Fast?"}, "live: phone: tapping the words again opens the other thread on them: %s" % opened)
    # a link in them: a tap opens the thread, not the link; with it open, the next tap opens the link (review round 15)
    tool("update", id=lid, ops=[{"op": "insert", "at": "end", "markdown": "Read [the guide](https://example.com/g) now."}])
    # two threads there: each tap opens the next, then the link (review round 16)
    check(wait_for(lambda: "the guide" in ltext(lf)) and bool(comment_f(ff, "the guide", "Which guide?")) and bool(comment_f(ff, "the guide", "Is it new?")), "live: two threads on a link")
    lp.evaluate("window.__opened = []; addEventListener('message', e => { if (e.data && e.data.__vitrine_open) __opened.push(e.data.url); })")
    lf.locator(".vc-card.on .vc-close").tap()
    seen = []
    for _ in range(2):
        prev = lf.evaluate("document.querySelector('.vc-card.on .vc-t')?.textContent || ''")
        lf.locator(".ProseMirror a", has_text="the guide").tap()
        lp.wait_for_timeout(300)
        seen.append(wait_for(lambda: (lambda t: t if t and t != prev else None)(lf.evaluate("document.querySelector('.vc-card.on .vc-t')?.textContent || ''")), 3))
    check(sorted(seen, key=str) == ["Is it new?", "Which guide?"] and lp.evaluate("__opened.length") == 0,
          "live: phone: tapping a link in threads' words opens each thread, not the link: %s %s" % (seen, lp.evaluate("__opened")))
    lf.locator(".ProseMirror a", has_text="the guide").tap()
    check(wait_for(lambda: lp.evaluate("__opened.length") == 1), "live: phone: with the last open, the next tap opens the link")
    lp.context.close()
    for g in ("Which guide?", "Is it new?"):
        of.locator(".vc-card", has_text=g).first.click()
        of.locator(".vc-card.on .vc-i[aria-label='Resolve']").click()
        wait_for(lambda: of.locator(".vc-card .vc-t", has_text=g).count() == 0)

    # back on the document with its socket late: a thread added before it connects comes with it (review round 5)
    held = []
    rp = friend.context.new_page()
    rp.route_web_socket(re.compile(r".*/ws/.*"), lambda ws: held.append(ws))
    rp.goto(BASE + "/a/" + lid)
    rf = live_frame(rp)
    check(bool(rf) and wait_for(lambda: rf.locator(".vc-card").count() > 0 and len(held) == 1), "live: back with the socket held: the threads are there")
    check(bool(comment_f(of, "every day", "Daily?")), "live: a thread added meanwhile")
    rp.wait_for_timeout(300)
    held[0].connect_to_server()
    check(wait_for(lambda: rf.locator(".vc-card .vc-t", has_text="Daily?").count() == 1), "live: it comes once the socket connects")
    rp.close()

    # an agent writes a block again, deleting it and inserting the same: same
    # text, new characters, and maybe the same DOM: the thread on it is gone
    # all the same (review round 1; a replace now keeps the words, round 13)
    check(bool(comment_f(ff, "Seals sleep", "Cold?")), "live: a thread on a paragraph")
    sid = re.search(r'<b id="([^"]+)" h="([^"]+)">Seals sleep', tool("read", id=lid)["document"])
    tool("update", id=lid, ops=[{"op": "insert", "after": sid.group(1), "markdown": "Seals sleep on the ice."},
                                {"op": "delete", "block": sid.group(1), "if_hash": sid.group(2)}])
    seals = ff.locator(".vc-card", has_text="Cold?")
    check(wait_for(lambda: "was removed: “Seals sleep”" in seals.inner_text()), "live: a block put back as it was: the thread says its words went")
    check(wait_for(lambda: "Seals sleep" not in lmarked(ff) + lmarked(ff, "vc-on")), "live: and is not highlighted: %s" % (lmarked(ff) + lmarked(ff, "vc-on")))

    # a new thread waits for the page's own edits; cancelled meanwhile, it is not sent (review round 1)
    n0 = len(owner.request.get(BASE + "/api/artifacts/" + lid + "/comments").json()["comments"])
    of.evaluate("__live.sync.pending.push({ sess: 'zzzzzzzzzz', seq: 1, op: {}, sent: true, wire: true })")  # held back
    select(of, "Penguins")
    of.locator(".vc-add").click()
    of.locator(".vc-draft textarea").fill("never sent")
    of.locator(".vc-draft textarea").press("Control+Enter")
    of.wait_for_timeout(300)
    of.locator(".vc-draft button", has_text="Cancel").click()
    of.evaluate("__live.sync.pending = __live.sync.pending.filter(p => p.sess !== 'zzzzzzzzzz')")
    of.wait_for_timeout(800)
    check(len(owner.request.get(BASE + "/api/artifacts/" + lid + "/comments").json()["comments"]) == n0, "live: a cancelled thread is not sent")
    # words typed over a thread's words are new ones, even the letters they share: the thread is gone (review round 2)
    check(bool(comment_f(ff, "Penguins", "Birds?")), "live: a thread on a word")
    select(of, "Penguins")
    owner.keyboard.type("nests")
    birds = ff.locator(".vc-card", has_text="Birds?")
    check(wait_for(lambda: "nests waddle" in ltext(ff) and "was removed: “Penguins”" in birds.inner_text()), "live: words typed over it: the thread is gone: %r" % birds.inner_text())

    # a paragraph with line breaks made a heading: the breaks become spaces, the words between keep their thread (review round 4)
    caret(of, "Fast ones run.")
    owner.keyboard.press("Enter")
    owner.keyboard.type("alpha")
    owner.keyboard.press("Shift+Enter")
    owner.keyboard.type("Go")
    owner.keyboard.press("Shift+Enter")
    owner.keyboard.type("omega")
    check(wait_for(lambda: "omega" in ltext(ff)) and bool(comment_f(ff, "Go", "Go where?")), "live: a thread on words between line breaks")
    caret(of, "omega")
    owner.keyboard.press("ControlOrMeta+Alt+1")
    check(wait_for(lambda: ff.locator(".ProseMirror h1", has_text="alpha Go omega").count() == 1), "live: the paragraph is a heading")
    check(wait_for(lambda: "Go" in lmarked(ff) + lmarked(ff, "vc-on") and "removed" not in ff.locator(".vc-card", has_text="Go where?").inner_text()),
          "live: and the thread stays on its words: %s %r" % (lmarked(ff) + lmarked(ff, "vc-on"), ff.locator(".vc-card", has_text="Go where?").inner_text()))

    # pasted over it: words that keep all of it at their end (review round 6)
    select(of, "Go")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'Get Go');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "alpha Get Go omega" in ltext(ff) and "Go" in lmarked(ff) + lmarked(ff, "vc-on") and "removed" not in ff.locator(".vc-card", has_text="Go where?").inner_text()),
          "live: \"Get Go\" pasted over it: the thread stays on Go: %s %r" % (lmarked(ff) + lmarked(ff, "vc-on"), ff.locator(".vc-card", has_text="Go where?").inner_text()))

    # and with words after it too: all of it is in them once (review round 7)
    select(of, "Go")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'Get ready and Go now');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "Get ready and Go now omega" in ltext(ff) and "Go" in lmarked(ff) + lmarked(ff, "vc-on")),
          "live: \"Get ready and Go now\" pasted over it: the thread stays on Go: %s" % (lmarked(ff) + lmarked(ff, "vc-on")))

    # and where the old words are all in the new in pieces too, they stay
    # on the place that has them whole (review round 8)
    select(of, "every day")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'every week, every day and some day');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "every week, every day and some day." in ltext(ff) and "every day" in lmarked(ff) + lmarked(ff, "vc-on")
                   and not any("week" in w for w in lmarked(ff) + lmarked(ff, "vc-on"))),
          "live: \"every week, every day and some day\" pasted over it: the thread stays on every day: %s" % (lmarked(ff) + lmarked(ff, "vc-on")))

    # and the other way: words pasted over more that hold them (review round 9)
    select(of, "every week, every day and some day")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'every day');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: ", every day.Seals" in ltext(ff) and "every day" in lmarked(ff) + lmarked(ff, "vc-on")),
          "live: \"every day\" pasted over more that held it: the thread stays on every day: %s %r" % (lmarked(ff) + lmarked(ff, "vc-on"), ltext(ff)))

    # the whole sentence pasted, longer or shorter: its ends meet inside the
    # words, which are once between them (review round 10)
    for was, now in (("The walrus , every day.", "The walrus , every week, every day and some day."),
                     ("The walrus , every week, every day and some day.", "The walrus , every day.")):
        select(of, was)
        of.evaluate("""(t) => { const dt = new DataTransfer(); dt.setData('text/plain', t);
          document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""", now)
        check(wait_for(lambda: now + "Seals" in ltext(ff) and "every day" in lmarked(ff) + lmarked(ff, "vc-on")
                       and not any("week" in w for w in lmarked(ff) + lmarked(ff, "vc-on"))),
              "live: %r pasted over the sentence: the thread stays on every day: %s" % (now, lmarked(ff) + lmarked(ff, "vc-on")))

    # and with the end changed too: the thread's words, once in what is pasted, keep it (review round 11)
    select(of, "The walrus , every day.")
    of.evaluate("""(t) => { const dt = new DataTransfer(); dt.setData('text/plain', t);
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""",
      "The walrus , every week, every day and some day!")
    check(wait_for(lambda: "some day!Seals" in ltext(ff) and "every day" in lmarked(ff) + lmarked(ff, "vc-on")
                   and not any("week" in w for w in lmarked(ff) + lmarked(ff, "vc-on"))),
          "live: the thread's words, once in what is pasted over the sentence, keep it: %s" % (lmarked(ff) + lmarked(ff, "vc-on")))

    # its last letter deleted, then the sentence pasted over: the words still there keep it (review round 13)
    caret(of, "every day")
    owner.keyboard.press("Backspace")
    check(wait_for(lambda: "every da and some day!" in ltext(ff) and "every da" in lmarked(ff) + lmarked(ff, "vc-on")), "live: its last letter deleted: %s" % (lmarked(ff) + lmarked(ff, "vc-on")))
    select(of, "The walrus , every week, every da and some day!")
    of.evaluate("""(t) => { const dt = new DataTransfer(); dt.setData('text/plain', t);
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""",
      "The walrus , every da.")
    # (the "." lands where the deleted "y" was: inside the thread, as typing there would)
    check(wait_for(lambda: "every da.Seals" in ltext(ff) and any(w.startswith("every da") for w in lmarked(ff) + lmarked(ff, "vc-on"))),
          "live: then the sentence pasted over: its words still there keep it: %s" % (lmarked(ff) + lmarked(ff, "vc-on")))

    # words pasted over others as long: the letters alike in place are chance, the thread is gone (review round 5)
    caret(of, "omega")
    owner.keyboard.press("Enter")
    owner.keyboard.type("Ship.")
    check(wait_for(lambda: "Ship." in ltext(ff)) and bool(comment_f(ff, "Ship.", "Ship it?")), "live: a thread on a word")
    select(of, "Ship.")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'Stop.');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    ship = ff.locator(".vc-card", has_text="Ship it?")
    check(wait_for(lambda: "Stop." in ltext(ff) and "was removed: “Ship.”" in ship.inner_text()), "live: words pasted over it: the thread is gone: %r" % ship.inner_text())

    # a thread that goes on past what is pasted over keeps its words at that end (review round 13)
    caret(of, "Stop.")
    owner.keyboard.press("Enter")
    owner.keyboard.type("Parisian artists met in Paris today.")
    check(wait_for(lambda: "Paris today." in ltext(ff)) and bool(comment_f(ff, "Paris today", "Where in Paris?"))
          and wait_for(lambda: of.locator(".vc-card .vc-t", has_text="Where in Paris?").count() == 1), "live: a thread on Paris today")
    select(of, "Parisian artists met in Paris")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'Paris');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "Stop.Paris today." in ltext(ff) and "Paris today" in lmarked(ff) + lmarked(ff, "vc-on")),
          "live: \"Paris\" pasted over more, up to the thread's end: it stays on Paris today: %s %r" % (lmarked(ff) + lmarked(ff, "vc-on"), ltext(ff)))

    # its words twice in what is pasted, once as whole words: it stays there (review round 15)
    select(of, "Paris today.")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'Paris todays and Paris today, yes.');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    where = lambda: ff.evaluate("""() => [...CSS.highlights.get('vc') || [], ...CSS.highlights.get('vc-on') || []].filter(r => r.toString() === 'Paris today')
      .map(r => r.startContainer.data.slice(0, r.startOffset))""")
    check(wait_for(lambda: "Paris todays and Paris today, yes." in ltext(ff) and where() == ["Paris todays and "]),
          "live: its words pasted twice, once whole: the thread stays on those: %s" % where())

    # words the old text has twice: the one left whole is not taken for the thread's (review round 16)
    caret(of, "today, yes.")
    owner.keyboard.press("Enter")
    owner.keyboard.type("One file, two file")
    check(wait_for(lambda: "One file, two file" in ltext(ff)) and bool(comment_f(ff, "file", "Which file?", last=True))
          and wait_for(lambda: of.locator(".vc-card .vc-t", has_text="Which file?").count() == 1), "live: a thread on the second file")
    select(of, "One file, two file")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'One file, two files');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    at = lambda w: ff.evaluate("""w => [...CSS.highlights.get('vc') || [], ...CSS.highlights.get('vc-on') || []].filter(r => r.toString() === w)
      .map(r => r.startContainer.data.slice(0, r.startOffset))""", w)
    check(wait_for(lambda: "One file, two files" in ltext(ff) and at("file") == ["One file, two "]),
          "live: \"s\" added: the thread stays on the second file: %s" % at("file"))
    # and a character of two halves on its own is a whole word (review round 16)
    owner.keyboard.press("End")
    owner.keyboard.press("Enter")
    owner.keyboard.type("\U00020BB7 is here.")
    check(wait_for(lambda: "\U00020BB7 is here." in ltext(ff)) and bool(comment_f(ff, "\U00020BB7", "Which one?"))
          and wait_for(lambda: of.locator(".vc-card .vc-t", has_text="Which one?").count() == 1), "live: a thread on one character")
    select(of, "\U00020BB7 is here.")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', '\U00020BB7\u7530 is here. Visit \U00020BB7.');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "Visit \U00020BB7." in ltext(ff) and at("\U00020BB7") == ["\U00020BB7\u7530 is here. Visit "]),
          "live: pasted twice, once on its own: the thread stays there: %s" % at("\U00020BB7"))

    # a selection that begins inside a word: whole words are as in the document (review round 18)
    owner.keyboard.press("End")
    owner.keyboard.press("Enter")
    owner.keyboard.type("The playbook was uploaded. Please attach a book.")
    check(wait_for(lambda: "Please attach a book." in ltext(ff)) and bool(comment_f(ff, "book", "Which book?", last=True))
          and wait_for(lambda: of.locator(".vc-card .vc-t", has_text="Which book?").count() == 1), "live: a thread on the last book")
    select(of, "book was uploaded. Please attach a book")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'er book is ready');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "The player book is ready." in ltext(ff) and at("book") == ["The player "]),
          "live: pasted from inside a word: the thread stays on book: %s" % at("book"))

    # resolved threads shown: their words are not kept first, the open ones' are, as on the server (review round 20)
    owner.keyboard.press("End")
    owner.keyboard.press("Enter")
    owner.keyboard.type("The catalog was shelved. We need a cat.")
    check(wait_for(lambda: "We need a cat." in ltext(ff)) and bool(comment_f(ff, "The catalog", "Old catalog?"))
          and bool(comment_f(ff, "cat", "Which cat?", last=True)), "live: threads on The catalog and the last cat")
    ff.locator(".vc-card", has_text="Old catalog?").click()
    ff.locator(".vc-card.on .vc-i[aria-label='Resolve']").click()
    of.locator(".vc-res").click()
    check(wait_for(lambda: of.locator(".vc-card .vc-t", has_text="Old catalog?").count() == 1 and of.locator(".vc-card .vc-t", has_text="Which cat?").count() == 1
                   and "Resolved" in of.locator(".vc-card", has_text="Old catalog?").inner_text()), "live: the owner shows it resolved")
    select(of, "The catalog was shelved. We need a cat.")
    of.evaluate("""() => { const dt = new DataTransfer(); dt.setData('text/plain', 'We need a cat. The catalog was shelved.');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "We need a cat. The catalog was shelved." in ltext(ff) and at("cat") == ["We need a "]),
          "live: the sentences swapped: the open thread stays on cat: %s" % at("cat"))
    of.locator(".vc-res").click()

    # two paragraphs swapped, the thread's word twice in its own: the paragraph keeps it (review round 21:
    # the server's rewrite needed a fix for this, the editor already did it)
    caret(of, "The catalog was shelved.")
    owner.keyboard.press("Enter")
    owner.keyboard.type("Rome is warm. Rome is sunny.")
    owner.keyboard.press("Enter")
    owner.keyboard.type("We ship the release on Friday after a final engineering review.")
    check(wait_for(lambda: "engineering review." in ltext(ff)), "live: two paragraphs typed: %r" % ltext(ff)[-120:])
    check(bool(comment_f(ff, "Rome", "Which Rome?", last=True)) and wait_for(lambda: of.locator(".vc-card .vc-t", has_text="Which Rome?").count() == 1),
          "live: a thread on the second Rome: %s" % at("Rome"))
    of.evaluate("""() => {
      const t = document.createTreeWalker(document.getElementById('doc'), NodeFilter.SHOW_TEXT), r = document.createRange();
      for (let n; (n = t.nextNode());) {
        if (n.data.startsWith('Rome is warm.')) r.setStart(n, 0);
        if (n.data.endsWith('engineering review.')) r.setEnd(n, n.data.length);
      }
      getSelection().removeAllRanges(); getSelection().addRange(r);
      const dt = new DataTransfer(); dt.setData('text/plain', 'We ship the release on Friday after a final engineering review.\\nRome is warm. Rome is sunny.');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "engineering review.Rome is warm. Rome is sunny." in ltext(ff) and at("Rome") == ["Rome is warm. "]),
          "live: the paragraphs swapped: the thread stays on the second Rome: %s" % at("Rome"))

    # replies and resolving, as on any document; the reply's answer comes
    # after the list that has it, and it is shown once (review round 7)
    posts, notes_url = [], re.compile(r".*/api/artifacts/[^/?]+/comments$")
    friend.route(notes_url, lambda r: posts.append(r) if r.request.method == "POST" else r.continue_())
    gone.click()
    ff.locator(".vc-card.on .vc-reply textarea").fill("Mussels then")
    ff.locator(".vc-card.on .vc-reply textarea").press("Control+Enter")
    check(wait_for(lambda: friend.title() is not None and posts), "live: the reply is sent")
    answer = posts[0].fetch()
    check(wait_for(lambda: ff.locator(".vc-card .vc-t", has_text="Mussels then").count() == 1), "live: the reply comes in the list first")
    posts[0].fulfill(response=answer)
    wait_for(lambda: ff.locator(".vc-card .vc-t", has_text="Mussels then").count() > 1, timeout=2)
    check(ff.locator(".vc-card .vc-t", has_text="Mussels then").count() == 1, "live: and its late answer adds it no second time")
    friend.unroute(notes_url)
    check(wait_for(lambda: of.locator(".vc-card .vc-t", has_text="Mussels then").count() == 1), "live: the owner sees the reply")
    of.locator(".vc-card", has_text="Why clams?").click()
    of.locator(".vc-card.on .vc-i[aria-label='Resolve']").click()
    check(wait_for(lambda: ff.locator(".vc-card", has_text="Why clams?").count() == 0), "live: resolving hides it for everyone")

    # a saved copy shows no comments
    sv = b.new_context(viewport={"width": 1300, "height": 900}).new_page()
    sv.goto(BASE + "/auth/login?email=marko@test&next=/a/" + lid + "/v/1")
    sf = wait_for(lambda: (lambda f: f.evaluate("!!document.querySelector('#doc h1')") and f)(sv.locator("#frame").element_handle().content_frame()))
    sf.wait_for_timeout(600)
    check(bool(sf) and sf.locator(".vc-card").count() == 0 and not lmarked(sf), "live: a saved copy shows no comments")

    # sharing offers commenters
    owner.click("#shareBtn")
    check(wait_for(lambda: owner.evaluate("[...document.querySelectorAll('#share select option')].some(o => o.value === 'interact' && o.textContent === 'Commenter' && !o.disabled)")), "live: the share dialog offers Commenter")
    owner.keyboard.press("Escape")
    owner.screenshot(path=os.path.join(os.path.dirname(TOK_FILE), "comments_live.png"))
    bad = [e for e in errs if "Content Security Policy" not in e]
    check(not bad, "live: no console errors: " + "; ".join(bad)[:300])
    b.close()
print("FAILS:", fails)
