import json, os, time, urllib.request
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

def select(f, words):
    """selects the first occurrence of words in the document, as a reader would"""
    f.evaluate("""w => {
      const t = document.createTreeWalker(document.getElementById('doc'), NodeFilter.SHOW_TEXT);
      for (let n; (n = t.nextNode());) {
        const i = n.data.indexOf(w);
        if (i < 0) continue;
        const r = document.createRange(); r.setStart(n, i); r.setEnd(n, i + w.length);
        getSelection().removeAllRanges(); getSelection().addRange(r); return;
      }
      throw new Error('not found: ' + w);
    }""", words)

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
print("FAILS:", fails)
