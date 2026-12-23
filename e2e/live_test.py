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
# The owner's socket goes through a Playwright route, which forwards messages
# only while this script is inside a Playwright call: wait in one, not in time.sleep.
pump = []
def sleep(s):
    if pump: pump[0].wait_for_timeout(s * 1000)
    else: time.sleep(s)
def wait_for(fn, timeout=8):
    end = time.time() + timeout
    while time.time() < end:
        try:
            v = fn()
            if v: return v
        except Exception: pass
        sleep(0.15)
    return None

MD = """# Launch plan

We ship on **Friday**.

- design
- build

- [ ] write docs

> Measure twice.

```go
fmt.Println("hi")
```

The end.
"""
aid = tool("create", markdown=MD, live=True, title="Live test")["result"]["id"]
tool("share", id=aid, who="friend@example.com", level="edit")
tool("share", id=aid, who="viewer@example.com", level="view")

def server_md():
    """the document as the server has it, as markdown"""
    return "\n".join(re.findall(r"<b [^>]*>(.*?)</b>", tool("read", id=aid)["document"], re.S))

def editor(pg):
    """the live editor's frame, once it is up"""
    return wait_for(lambda: (lambda f: f.evaluate("!!document.querySelector('.ProseMirror')") and f)(pg.locator("#frame").element_handle().content_frame()), 10)

# what a reader sees, block by block (no list markers, no others' cursors)
TEXT = """() => [...document.querySelector('.ProseMirror').children].map(e => {
  const c = e.cloneNode(true); c.querySelectorAll('[contenteditable=false], .rcaret').forEach(x => x.remove()); return c.textContent;
}).join('\\n')"""
def text(f): return f.evaluate(TEXT)

def caret(f, words, end=True):
    """puts the caret right after (or before) the first occurrence of words"""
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
    sleep(0.1)  # the editor reads the selection on selectionchange

def select(f, words):
    f.evaluate("""w => {
      const root = document.querySelector('.ProseMirror'); root.focus();
      const t = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      for (let n; (n = t.nextNode());) {
        const i = n.data.indexOf(w);
        if (i < 0) continue;
        const r = document.createRange(); r.setStart(n, i); r.setEnd(n, i + w.length);
        getSelection().removeAllRanges(); getSelection().addRange(r); return;
      }
      throw new Error('not found: ' + w);
    }""", words)
    sleep(0.1)

def status(f): return f.evaluate("(document.querySelector('.lbar .status') || {}).textContent || ''")

with sync_playwright() as p:
    b = p.chromium.launch()
    errs = []
    net = {"down": False, "deaf": False, "socks": []}  # cut the owner's connection, or what the server says, at will
    def route(ws):
        if net["down"]: return ws.close()
        net["socks"].append(ws)
        srv = ws.connect_to_server()
        srv.on_message(lambda m: None if net["deaf"] else ws.send(m))
    def page(email):
        c = b.new_context(viewport={"width": 1200, "height": 900})
        if email == "marko@test": c.route_web_socket("**/ws/**", route)
        pg = c.new_page()
        pg.on("console", lambda m: m.type == "error" and errs.append(m.text))
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.goto(BASE + "/auth/login?email=" + email + "&next=/a/" + aid)
        return c, pg

    octx, owner = page("marko@test")
    pump.append(owner)
    of = editor(owner)
    check(bool(of), "the owner gets the editor")
    check(of and "We ship on Friday." in text(of), "it shows the document: %r" % (of and text(of)))
    check(of.evaluate("document.querySelector('.ProseMirror').contentEditable") == "true", "editable for an editor")
    check(of.evaluate("!document.getElementById('lbar').hidden"), "toolbar shown")
    check(of.evaluate("!!document.querySelector('h1') && !!document.querySelector('p.li-bullet') && !!document.querySelector('p.li-check') && !!document.querySelector('blockquote') && !!document.querySelector('pre code')"),
          "headings, lists, tasks, quotes and code render as such")
    check(owner.locator("#ver").text_content() == "Live", "the bar says Live: %r" % owner.locator("#ver").text_content())
    check(owner.evaluate("document.getElementById('lvl').options[1].textContent") == "Commenter", "sharing offers commenters, not interactors")
    of.evaluate("window.__mark = 1")  # gone if the frame reloads

    # typing reaches the server
    caret(of, "The end")
    owner.keyboard.type(" Really")
    check(wait_for(lambda: "The end Really." in server_md()), "typing is saved: %r" % server_md())
    check(wait_for(lambda: status(of) == "Saved"), "status says saved: %r" % status(of))

    # formatting: bold from the keyboard, a list from markdown shortcuts
    select(of, "design")
    owner.keyboard.press("ControlOrMeta+b")
    check(wait_for(lambda: "- **design**" in server_md()), "bold: %r" % server_md())
    caret(of, "The end Really.")
    owner.keyboard.press("Enter")
    owner.keyboard.type("1. first")
    owner.keyboard.press("Enter")
    owner.keyboard.type("second")
    check(wait_for(lambda: "1. first\n2. second" in server_md()), "numbered list from typing: %r" % server_md())
    owner.keyboard.press("Enter")
    owner.keyboard.press("Enter")  # an empty item leaves the list
    owner.keyboard.type("after")
    check(wait_for(lambda: server_md().rstrip().endswith("after")), "Enter twice leaves the list: %r" % server_md())
    # the task's box
    of.locator(".lm-check").first.dispatch_event("mousedown")
    check(wait_for(lambda: "- [x] write docs" in server_md()), "checking a task: %r" % server_md())

    # pasting HTML: nested lists, marks and links (unsafe ones dropped)
    caret(of, "after")
    owner.keyboard.press("Enter")
    of.evaluate("""() => {
      const dt = new DataTransfer();
      dt.setData('text/html', '<ul><li>one <b>bold</b></li><li>two<ul><li>three <a href="https://example.com/x">link</a> <a href="javascript:alert(1)">bad</a></li></ul></li></ul><p>tail</p>');
      dt.setData('text/plain', 'one bold two three link bad tail');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
    }""")
    md = wait_for(lambda: (lambda m: "tail" in m and m)(server_md()))
    check(md and "after\n- one **bold**" in md and "  - three [link](https://example.com/x) bad" in md and "javascript" not in md, "pasted lists keep their nesting, marks and safe links: %r" % (md or "")[-160:])
    # the editor's own copy, pasted back, keeps list kinds, depths, tasks and placeholders (review round 8)
    caret(of, "tail")
    owner.keyboard.press("Enter")
    of.evaluate("""() => {
      const dt = new DataTransfer();
      dt.setData('text/html', '<p class="li li-bullet" data-depth="0">pb one</p><p class="li li-check done" data-depth="1">pb two</p><div class="pending" data-intent="pb soon"></div><p>pb end</p>');
      dt.setData('text/plain', 'pb one pb two pb end');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
    }""")
    md = wait_for(lambda: (lambda m: "pb end" in m and m)(server_md()))
    check(md and "- pb one\n  - [x] pb two" in md and "<?pending pb soon?>" in md, "its own HTML pasted keeps lists and placeholders: %r" % (md or "")[-160:])
    # a checked task nested in a plain item: only the task is checked (review round 9)
    caret(of, "pb end")
    owner.keyboard.press("Enter")
    of.evaluate("""() => {
      const dt = new DataTransfer();
      dt.setData('text/html', '<ul><li>pc parent<ul><li><input type="checkbox" checked> pc child</li></ul></li></ul>');
      dt.setData('text/plain', 'pc parent pc child');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
    }""")
    md = wait_for(lambda: (lambda m: "pc child" in m and m)(server_md()))
    check(md and "- pc parent\n  - [x] pc child" in md, "a nested task's box is its own: %r" % (md or "")[-80:])
    # words copied from a list item join the block they are pasted in (review round 9)
    caret(of, "pb end")
    of.evaluate("""() => {
      const dt = new DataTransfer();
      dt.setData('text/html', '<p class="li li-bullet" data-depth="0" data-pm-slice="1 1 []">pd words</p>');
      dt.setData('text/plain', 'pd words');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
    }""")
    md = wait_for(lambda: (lambda m: "pd words" in m and m)(server_md()))
    check(md and "\npb endpd words\n" in md, "words from a list item join the paragraph: %r" % (md or "")[-80:])

    # a second editor: both type at once in the same paragraph, and agree
    fctx, friend = page("friend@example.com")
    ff = editor(friend)
    check(bool(ff) and wait_for(lambda: text(ff) == text(of)), "the friend sees the same document")
    caret(of, "We ship", end=False)
    caret(ff, "Friday", end=True)
    for i in range(6):
        owner.keyboard.type("A%d " % i)
        friend.keyboard.type(" B%d" % i)
    same = wait_for(lambda: text(of) == text(ff) and "A5" in text(of) and "B5" in text(ff))
    check(same, "concurrent typing converges: %r / %r" % (text(of)[:80], text(ff)[:80]))
    line = [l for l in text(of).split("\n") if "ship" in l][0]
    check(line.startswith("A0 A1 A2 A3 A4 A5 We ship on Friday B0 B1 B2 B3 B4 B5"), "each one's words stay where they typed them: %r" % line)
    check(wait_for(lambda: "B5" in server_md() and "A5" in server_md()), "and the server has it all")

    # undo takes back one's own typing, even when someone typed the same letter just before it
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "Ω", "after": "0.0"}])
    check(wait_for(lambda: "Ω" in text(of) and "Ω" in text(ff)), "a paragraph to work in")
    caret(of, "Ω")
    owner.keyboard.type("ж")
    check(wait_for(lambda: "Ωж" in text(ff)), "the friend sees the owner's letter")
    caret(ff, "Ω")
    friend.keyboard.type("ж")
    check(wait_for(lambda: "Ωжж" in text(of)), "the owner sees the friend's, before theirs")
    sleep(0.6)  # a new undo group
    owner.keyboard.press("ControlOrMeta+z")
    left = """s => { const t = __live.sync.toks, i = t.findIndex(x => x.ch === 'Ω'); return t[i + 1].ch === 'ж' && t[i + 2].ch !== 'ж' && t[i + 1].id.startsWith(s + '.'); }"""
    check(wait_for(lambda: "Ωж\n" in text(of) + "\n" and of.evaluate(left, ff.evaluate("__live.sync.sess"))), "undo removed the owner's letter, not the friend's: %r" % text(of)[:40])
    check(wait_for(lambda: text(ff) == text(of)), "and both agree")

    # undo still finds one's typing after an agent changed paragraphs on both sides of it at once
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "Ψ1\n\nΨ2\n\nΨ3", "after": "0.0"}])
    check(wait_for(lambda: "Ψ3" in text(of)), "three paragraphs")
    sleep(0.6)
    caret(of, "Ψ2")
    owner.keyboard.type("q")
    check(wait_for(lambda: "Ψ2q" in server_md()), "the owner typed in the middle one")
    tool("update", id=aid, ops=[{"op": "replace", "find": "Ψ1", "with": "Ψ1x"}, {"op": "replace", "find": "Ψ3", "with": "Ψ3x"}])
    check(wait_for(lambda: "Ψ1x" in text(of) and "Ψ3x" in text(of)), "the agent's edits arrive")
    sleep(0.6)
    owner.keyboard.press("ControlOrMeta+z")
    check(wait_for(lambda: "Ψ1x\nΨ2\nΨ3x" in server_md()), "undo took back the owner's letter only: %r" % server_md()[:80])

    # and after someone else made one's new words bold
    sleep(0.6)
    caret(of, "Ψ2")
    owner.keyboard.type(" bolded")
    check(wait_for(lambda: "Ψ2 bolded" in server_md()), "the owner typed more")
    tool("update", id=aid, ops=[{"op": "format", "find": "bolded", "mark": "strong", "value": True}])
    check(wait_for(lambda: of.evaluate("[...document.querySelectorAll('strong')].some(e => e.textContent === 'bolded')")), "the agent's bold arrives")
    sleep(0.6)
    owner.keyboard.press("ControlOrMeta+z")
    check(wait_for(lambda: "Ψ1x\nΨ2\nΨ3x" in server_md()), "undo took back the bolded words: %r" % server_md()[:80])

    # and when the same update also changed the text right before them
    sleep(0.6)
    caret(of, "Ψ2")
    owner.keyboard.type(" mixed")
    check(wait_for(lambda: "Ψ2 mixed" in server_md()), "the owner typed again")
    tool("update", id=aid, ops=[{"op": "replace", "find": "Ψ2", "with": "Ψ2!"}, {"op": "format", "find": " mixed", "mark": "em", "value": True}])
    check(wait_for(lambda: "Ψ2!" in text(of) and of.evaluate("[...document.querySelectorAll('em')].some(e => e.textContent.includes('mixed'))")), "the agent's edit and emphasis arrive")
    sleep(0.6)
    owner.keyboard.press("ControlOrMeta+z")
    check(wait_for(lambda: "Ψ1x\nΨ2!\nΨ3x" in server_md()), "undo took back the words next to the agent's change: %r" % server_md()[:80])

    # and after an agent made the paragraph before into code: its line break shows differently there (review round 13)
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "Κa\\\nb\n\nΚ2", "after": "0.0"}])
    check(wait_for(lambda: "Κ2" in text(of)), "a paragraph with a line break, and one after it")
    sleep(0.6)
    caret(of, "Κ2")
    owner.keyboard.type("!")
    check(wait_for(lambda: "Κ2!" in server_md()), "the owner typed in the second")
    kid = re.search(r'<b id="([^"]+)"[^>]*>Κa', tool("read", id=aid)["document"]).group(1)
    tool("update", id=aid, ops=[{"op": "set", "block": kid, "attrs": {"type": "code"}, "force": True}])
    check(wait_for(lambda: of.evaluate("[...document.querySelectorAll('pre')].some(e => e.textContent.includes('Κa'))")), "the first is code now")
    sleep(0.6)
    owner.keyboard.press("ControlOrMeta+z")
    check(wait_for(lambda: "Κ2!" not in server_md() and "Κ2" in server_md()), "undo took back the owner's letter: %r" % server_md()[:120])

    # and typing in the very block an agent makes code, or no longer code (review round 14)
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "Λa\\\nb **bold**", "after": "0.0"}])
    check(wait_for(lambda: "Λa" in text(of)), "a paragraph with a line break and bold")
    for kind, word in (("code", "X"), ("p", "Y")):
        sleep(0.6)
        caret(of, "Λa")
        owner.keyboard.type(word)
        check(wait_for(lambda: "Λa" + word in server_md()), "the owner typed in it")
        lid = re.search(r'<b id="([^"]+)"[^>]*>(```\n)?Λa', tool("read", id=aid)["document"]).group(1)
        tool("update", id=aid, ops=[{"op": "set", "block": lid, "attrs": {"type": kind}, "force": True}])
        check(wait_for(lambda: of.evaluate("[...document.querySelectorAll('pre')].some(e => e.textContent.includes('Λa'))") == (kind == "code")), "it is " + kind + " now")
        sleep(0.6)
        owner.keyboard.press("ControlOrMeta+z")
        check(wait_for(lambda: "Λa" + word not in server_md() and "Λa" in server_md()), "undo took back the owner's letter in it: %r" % server_md()[:120])

    # a pasted link whose address ends in a space keeps the link, and the words with it (review round 14)
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "Μ paste", "after": "0.0"}])
    check(wait_for(lambda: "Μ paste" in text(of)), "a paragraph to paste in")
    caret(of, "Μ paste")
    of.evaluate("""() => { const dt = new DataTransfer();
      dt.setData('text/html', ' notes from <a href="https://example.com ">here</a>'); dt.setData('text/plain', ' notes from here');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); }""")
    check(wait_for(lambda: "notes from [here](https://example.com)" in server_md()), "the paste reaches the server: %r" % server_md()[:80])

    # Delete at the end of a paragraph pulls in the list item after it: the nested item after that
    # has nothing to nest under any more, and comes out a level here as everywhere (seen in CI)
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "Δp\n\n- Δtwo\n  - Δthr", "after": "0.0"}])
    check(wait_for(lambda: "Δthr" in text(of)), "a paragraph, then a nested list")
    heals = of.evaluate("__live.sync.heals")
    caret(of, "Δp")
    owner.keyboard.press("Delete")
    check(wait_for(lambda: "ΔpΔtwo\n- Δthr" in server_md()), "joined, and the item is at the top level: %r" % server_md()[:80])
    check(of.evaluate("__live.sync.heals") == heals, "with nothing to correct: %r" % of.evaluate("__live.sync.heals"))

    # Tab on the first item of a numbered list (nothing to nest under) changes nothing, and throws nothing
    n = len(errs)
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "Solo para\n\n1. solo item", "after": "0.0"}])
    check(wait_for(lambda: "solo item" in text(of)), "a numbered list")
    caret(of, "solo item")
    owner.keyboard.press("Tab")
    owner.keyboard.type("!")
    check(wait_for(lambda: "1. solo item!" in server_md()), "the item stays at the top level: %r" % server_md()[:200])
    check(len(errs) == n, "no errors: %s" % errs[n:])

    # a heading has no line breaks (markdown can't keep one)
    caret(of, "Launch")
    owner.keyboard.press("Shift+Enter")
    owner.keyboard.type("!")
    check(wait_for(lambda: "# Launch! plan" in server_md()), "Shift+Enter in a heading: %r" % server_md()[:40])
    check(of.evaluate("!document.querySelector('h1 br')"), "makes no break")

    # an input method composing while someone else types: nothing is lost or undone
    cdp = octx.new_cdp_session(owner)
    caret(of, "Measure", end=False)
    caret(ff, "design")
    cdp.send("Input.imeSetComposition", {"text": "ka", "selectionStart": 2, "selectionEnd": 2})
    sleep(0.2)
    friend.keyboard.type(" X1")
    sleep(0.8)  # the friend's words arrive while the owner is still composing
    cdp.send("Input.imeSetComposition", {"text": "かな", "selectionStart": 2, "selectionEnd": 2})
    sleep(0.2)
    cdp.send("Input.insertText", {"text": "かな"})
    friend.keyboard.type(" X2")
    check(wait_for(lambda: text(of) == text(ff) and "かなMeasure" in text(of) and "X1 X2" in text(of)), "composing while others type: %r" % text(of)[:120])
    check(wait_for(lambda: "かなMeasure" in server_md() and "X1 X2" in server_md()), "and the server has both")

    # others' cursors
    check(wait_for(lambda: of.evaluate("[...document.querySelectorAll('.rcaret .rname')].map(e => e.textContent).join()") != ""), "the owner sees the friend's cursor")

    # an agent's edit shows up live, without reloading the frame
    r = tool("update", id=aid, ops=[{"op": "replace", "find": "Measure twice.", "with": "Measure three times."}])
    check("error" not in r, "agent update: %s" % r)
    check(wait_for(lambda: "Measure three times." in text(of) and "Measure three times." in text(ff)), "the agent's edit appears in both editors")
    check(of.evaluate("window.__mark") == 1, "without reloading the editor")
    check(wait_for(lambda: of.evaluate("[...document.querySelectorAll('.rcaret.agent')].length") > 0), "the agent's cursor shows where it wrote")

    # a viewer: sees it live, can't edit
    vctx, viewer = page("viewer@example.com")
    vf = editor(viewer)
    check(bool(vf) and vf.evaluate("document.querySelector('.ProseMirror').contentEditable") == "false", "a viewer can't edit")
    check(vf.evaluate("document.getElementById('lbar').hidden"), "and has no toolbar")
    caret(ff, "The end")
    friend.keyboard.type(" Indeed")
    check(wait_for(lambda: "Indeed" in text(vf)), "a viewer sees changes live")
    # a viewer's visits don't pile up copies on the device (review round 7)
    for _ in range(2):
        sleep(1.3)
        viewer.reload()
        vf = editor(viewer)
    sleep(1.3)
    recs = viewer.evaluate("""new Promise(r => { var q = indexedDB.open('vitrine'); q.onsuccess = () => {
        var g = q.result.transaction('live').objectStore('live').getAll(); g.onsuccess = () => r(g.result.length); }; })""")
    check(recs == 1, "a viewer keeps one copy: %r" % recs)

    # offline: edits wait on this device, then go out
    net["down"] = True
    for ws in net["socks"]: ws.close()  # the connection drops
    check(wait_for(lambda: status(of).startswith("Offline")), "status says offline: %r" % status(of))
    caret(of, "Indeed")
    owner.keyboard.type(" offline words")
    check("offline words" not in server_md(), "the edit waits while offline")
    check(wait_for(lambda: "1 unsent" in status(of)), "status counts unsent edits: %r" % status(of))
    sleep(0.5)  # kept on this device (offline, a quarter second after the last key)
    owner.reload()
    of = editor(owner)
    check(of and "Indeed offline words" in text(of), "reloaded offline, the kept edit is still there")
    check(of and of.evaluate("document.querySelector('.ProseMirror').contentEditable") == "false", "but read-only until the server answers")
    net["down"] = False
    check(wait_for(lambda: "Indeed offline words" in server_md(), 30), "after reconnecting the edit is saved: %r" % server_md())
    check(wait_for(lambda: text(ff) == text(of), 10), "and the friend has it")
    check(wait_for(lambda: of.evaluate("document.querySelector('.ProseMirror').contentEditable") == "true"), "and the editor is editable again")

    # the server saves an edit but its answer is lost with the connection; typing on must still arrive
    caret(of, "offline words")
    net["deaf"] = True
    owner.keyboard.insert_text(" A1")  # one edit: the next waits for this one's answer, which never comes
    check(wait_for(lambda: "offline words A1" in server_md()), "the server has the edit it could not confirm")
    net["down"] = True
    for ws in net["socks"]: ws.close()
    net["deaf"] = False
    check(wait_for(lambda: status(of).startswith("Offline")), "offline again")
    owner.keyboard.type(" B2")
    net["down"] = False
    check(wait_for(lambda: "offline words A1 B2" in server_md(), 30), "after reconnecting both are there: %r" % server_md()[-120:])

    # a paragraph with line breaks made a heading offline: the words between
    # stay as they were, so someone else's delete of them stands (review round 7)
    # (and in a long one, past the editor's diff: review round 8)
    LONG = "y" * 12000
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "Brk one\\\nbrk middle\\\nbrk two\n\nLng one\\\nlng middle " + LONG + "\\\nlng two", "after": "0.0"}])
    check(wait_for(lambda: "lng two" in text(of)), "paragraphs with line breaks")
    net["down"] = True
    for ws in net["socks"]: ws.close()
    check(wait_for(lambda: status(of).startswith("Offline")), "offline once more")
    caret(of, "brk middle")
    of.click("button.b-h1")
    caret(of, "lng middle")
    of.click("button.b-h1")
    H1S = "[...document.querySelectorAll('h1')].map(h => { h = h.cloneNode(true); h.querySelectorAll('.rcaret').forEach(c => c.remove()); return h.textContent; })"  # without others' cursors
    check(wait_for(lambda: sum(h.startswith(("Brk one brk middle brk two", "Lng one lng middle " + LONG + " lng two")) for h in of.evaluate(H1S)) == 2), "headings here: %r" % [h[:40] for h in of.evaluate(H1S)])
    tool("update", id=aid, ops=[{"op": "delete", "find": "brk middle"}, {"op": "delete", "find": "lng middle"}])
    net["down"] = False
    check(wait_for(lambda: "brk two" in server_md() and "# Brk one" in server_md() and "# Lng one" in server_md(), 30), "the headings arrive: %r" % server_md()[:120])
    check("brk middle" not in server_md() and "lng middle" not in server_md(), "and the deletes stand: %r" % server_md()[:120])
    # code of two lines made a heading is one line, as its markdown (review round 8)
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "```\ncd one\ncd two\n```", "after": "0.0"}])
    check(wait_for(lambda: "cd two" in text(of)), "a code block")
    caret(of, "cd one")
    of.click("button.b-h1")
    check(wait_for(lambda: "cd one cd two" in of.evaluate(H1S)), "code made a heading: %r" % [h[:40] for h in of.evaluate(H1S)])
    check(wait_for(lambda: "cd one cd two" in ff.evaluate(H1S)), "for the friend too: %r" % [h[:40] for h in ff.evaluate(H1S)])
    # the editor says where the reader is, for a thumbnail's "current view" (review round 12)
    owner.evaluate("window.__ys = []; addEventListener('message', e => { if (e.data && e.data.__vitrine_md === 1) window.__ys.push(e.data.y); })")
    of.evaluate("window.scrollTo(0, 300)")
    check(wait_for(lambda: owner.evaluate("window.__ys.some(y => y > 0)")), "the editor reports where it is scrolled")
    of.evaluate("window.scrollTo(0, 0)")
    # sharing: commenters in every one of the dialog's choices, never "Interactor"
    owner.click("#shareBtn")
    check(wait_for(lambda: owner.evaluate("document.querySelectorAll('#share select').length > 2")), "the share dialog lists the grants")
    names = owner.evaluate("[...new Set([...document.querySelectorAll('#share select option')].filter(o => o.value === 'interact').map(o => o.textContent))]")
    check(names == ["Commenter"], "commenters offered: %r" % names)
    owner.keyboard.press("Escape")
    check(wait_for(lambda: text(ff) == text(of), 10), "both pages agree")

    # an older version shows as a plain document, the current one is the editor
    old = b.new_context(viewport={"width": 1200, "height": 900}).new_page()
    old.goto(BASE + "/auth/login?email=marko@test&next=/a/" + aid + "/v/1")
    oldf = wait_for(lambda: (lambda f: f.evaluate("!!document.getElementById('doc') && !document.querySelector('.loading')") and f)(old.locator("#frame").element_handle().content_frame()))
    check(oldf and not oldf.evaluate("!!document.querySelector('.ProseMirror')") and "We ship on" in oldf.evaluate("document.getElementById('doc').textContent"),
          "version 1 shows the markdown as it was")
    # in History the latest version opens as it was saved too; Live goes back to the editor (review round 11)
    old.click("#historyBtn")
    old.locator("#versions button", has_text="(latest)").click()
    plain = lambda: (lambda f: f and f.evaluate("!!document.getElementById('doc') && !document.querySelector('.ProseMirror') && !document.querySelector('.loading')"))(old.locator("#frame").element_handle().content_frame())
    check(wait_for(lambda: "/v/" in old.url and plain()), "the latest version opens as saved: %r" % old.url)
    old.locator("#versions button", has_text="Live").first.click()
    check(bool(editor(old)) and "/v/" not in old.url, "Live goes back to the editor: %r" % old.url)

    # the source link gives markdown
    src = owner.evaluate("p => fetch(p).then(r => r.text())", "/a/" + aid + "/source")
    check("Indeed offline words" in src and src.startswith("# Launch! plan"), "source is the current markdown: %r" % src[:80])

    # both press random keys at once: the editors and the server end up alike,
    # and no edit had to be corrected or the copy loaded again
    import random
    rnd = random.Random(7)
    KEYS = ["a", "b", " ", "é", "Enter", "Backspace", "Delete", "ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Shift+ArrowLeft",
            "Shift+ArrowRight", "ControlOrMeta+b", "ControlOrMeta+i", "ControlOrMeta+z", "Shift+Enter", "End", "Home"]
    caret(of, "The end")
    caret(ff, "design")
    for i in range(300):
        for pg in (owner, friend):
            k = rnd.choice(KEYS)
            if len(k) == 1 or k == "é": pg.keyboard.type(k * rnd.randint(1, 3))
            else: pg.keyboard.press(k)
        if i % 50 == 0: sleep(0.3)
    same = wait_for(lambda: text(of) == text(ff) and status(of) == "Saved" and status(ff) == "Saved", 20)
    check(same, "random keys from both converge")
    counts = lambda f: f.evaluate("[__live.sync.heals, __live.sync.resyncs]")
    check(counts(of) == [0, 0] and counts(ff) == [0, 0], "nothing corrected or loaded again: %s %s" % (counts(of), counts(ff)))
    sleep(1.1)  # the server answers one hash check a second
    check(of.evaluate("__live.hash()") == {"rev": of.evaluate("__live.sync.rev"), "ok": True}, "the server's copy hashes the same")
    tool("update", id=aid, ops=[{"op": "insert", "markdown": "The end.", "at": "end"}])  # for the engines below

    # a paste of many long placeholders goes out in pieces the server takes (review round 11)
    big = tool("create", markdown="Big paste\n", live=True, title="Big")["result"]["id"]
    bp = octx.new_page()
    bp.goto(BASE + "/a/" + big)
    bf = editor(bp)
    caret(bf, "Big paste")
    bf.evaluate("""() => {
      const dt = new DataTransfer(), intent = '😀'.repeat(497);
      dt.setData('text/html', Array.from({ length: 400 }, (_, i) => '<div class="pending" data-intent="' + intent + i + '"></div>').join('') + '<p>after big</p>');
      dt.setData('text/plain', 'after big');
      document.querySelector('.ProseMirror').dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
    }""")
    bmd = lambda: tool("read", id=big)["document"]
    check(wait_for(lambda: bmd().count("&lt;?pending") + bmd().count("<?pending") >= 400 and "after big" in bmd(), 30), "400 long placeholders pasted reach the server")
    bp.close()

    # the worker's saved copy of a live document carries the old session's token: the shell takes the new one (review round 13)
    sctx = b.new_context()
    sp = sctx.new_page()
    sp.goto(BASE + "/auth/login?email=marko@test&next=/a/" + big)
    check(editor(sp) and wait_for(lambda: sp.evaluate("!!navigator.serviceWorker.controller")), "the worker runs this page")
    sp.reload()  # now the worker keeps a copy
    editor(sp)
    sctx.clear_cookies()
    sp.goto(BASE + "/auth/login?email=marko@test&next=/")  # a new session
    st = owner.evaluate("""([id, t]) => fetch('/api/artifacts/' + id + '/meta', { method: 'POST', body: JSON.stringify({ title: t }),
      headers: { 'Content-Type': 'application/json', 'X-CSRF': JSON.parse(document.body.dataset.boot).csrf } }).then(r => r.status)""", [big, "Renamed big"])
    check(st == 200, "renamed elsewhere: %r" % st)
    sp.goto(BASE + "/a/" + big)  # the saved copy, then 'stale'
    check(editor(sp), "the saved copy opens")
    check(wait_for(lambda: sp.locator("#titleText").inner_text() == "Renamed big" and sp.title() == "Renamed big"), "with the title as it is now (review round 14): %r" % sp.locator("#titleText").inner_text())
    sleep(1.5)
    said = []
    sp.on("dialog", lambda d: (said.append(d.message), d.dismiss()))
    sp.click("#starBtn")
    starred = lambda: sp.evaluate("id => fetch('/api/artifacts?starred=1').then(r => r.json()).then(j => j.items.some(i => i.id === id))", big)
    check(wait_for(starred) and not said, "a star from it reaches the server: %r" % said)
    # its session ends (signed out in another tab): it asks to sign in rather than retrying for ever
    sp2 = sctx.new_page()
    sp2.goto(BASE + "/")
    sp2.click("button.avatar")
    sp2.click("#usermenu button")
    check(wait_for(lambda: "signed_out" in sp2.url), "signed out in another tab")
    check(wait_for(lambda: "/auth/login" in sp.url, 15), "the open live document goes to sign-in: %r" % sp.url)
    # and its saved copy, opened signed out, does too
    sp.goto(BASE + "/auth/login?email=marko@test&next=/a/" + big)
    check(editor(sp), "signed in again")
    sp.reload()
    editor(sp)
    sctx.clear_cookies()
    sp.goto(BASE + "/a/" + big)
    check(wait_for(lambda: "/auth/login" in sp.url, 15), "the saved copy goes to sign-in: %r" % sp.url)
    sctx.close()

    # signing out asks first while this browser keeps edits not yet sent (review round 9)
    lst = octx.new_page()
    lst.goto(BASE + "/")
    lst.evaluate("""() => new Promise(r => { const q = indexedDB.open('vitrine', 2);
      q.onupgradeneeded = () => { q.result.createObjectStore('snaps', { keyPath: 'k' }); q.result.createObjectStore('live', { keyPath: 'k' }); };
      q.onsuccess = () => { const t = q.result.transaction('live', 'readwrite'); t.objectStore('live').put({ k: JSON.parse(document.body.dataset.boot).user.id + '|zz|s', at: 1, pending: [{}] }); t.oncomplete = () => { q.result.close(); r(); }; }; })""")
    asked, ok = [], {"yes": False}
    lst.on("dialog", lambda d: (asked.append(d.message), d.accept() if ok["yes"] else d.dismiss()))
    lst.click("button.avatar")
    lst.click("#usermenu button")
    check(wait_for(lambda: asked) and "not have reached the server" in asked[0], "sign out asks first: %r" % asked)
    sleep(0.5)
    check("signed_out" not in lst.url and lst.locator("button.avatar").count() == 1, "and stays signed in when told no")
    # told yes: this account's copies go, another account's unsent edits in this browser stay (review round 10)
    lst.evaluate("""() => new Promise(r => { const q = indexedDB.open('vitrine');
      q.onsuccess = () => { const t = q.result.transaction('live', 'readwrite'); t.objectStore('live').put({ k: 'someoneelse|zz|s', at: 1, pending: [{}] }); t.oncomplete = () => { q.result.close(); r(); }; }; })""")
    ok["yes"] = True
    lst.evaluate("document.querySelector('#usermenu button').click()")  # the menu is still open
    check(wait_for(lambda: "signed_out" in lst.url), "signed out when told yes")
    keys = lst.evaluate("""() => new Promise(r => { const q = indexedDB.open('vitrine');
      q.onsuccess = () => { if (!q.result.objectStoreNames.contains('live')) return r([]);
        const g = q.result.transaction('live').objectStore('live').getAllKeys(); g.onsuccess = () => r(g.result); }; })""")
    check(keys == ["someoneelse|zz|s"], "only another account's records are left: %r" % keys)

    bad = [e for e in errs if "Content Security Policy" not in e and "WebSocket" not in e]
    check(not bad, "no console errors: " + "; ".join(bad)[:400])
    b.close()

    # every engine: typing and someone else's change
    for eng in (p.chromium, p.firefox, p.webkit):
        br = eng.launch()
        pg = br.new_context(viewport={"width": 1200, "height": 900}).new_page()
        pump[:] = [pg]
        pg.goto(BASE + "/auth/login?email=marko@test&next=/a/" + aid)
        f = editor(pg)
        check(bool(f), eng.name + ": editor loads")
        if f:
            caret(f, "The end")
            pg.keyboard.type(" " + eng.name)
            check(wait_for(lambda: "The end " + eng.name in server_md()), eng.name + ": typing is saved: %r" % server_md()[-200:])
            tool("update", id=aid, ops=[{"op": "insert", "markdown": "From the agent in " + eng.name, "at": "end"}])
            check(wait_for(lambda: "From the agent in " + eng.name in text(f)), eng.name + ": an agent's edit appears")
            # an embed: its HTML runs in a frame of its own, hardened as pages are, as tall as it is
            k = "k" + eng.name  # this engine's own: the document keeps the last engine's
            tool("update", id=aid, ops=[{"op": "insert", "at": "end", "markdown":
                "```embed\n<button id=%s onclick=\"this.textContent++\">0</button><div style=\"height:300px\"></div>"
                "<i id=rtc></i><script>rtc.textContent = typeof RTCPeerConnection</script>\n```" % k}])
            def fr():
                for c in f.child_frames:
                    try:
                        if c.evaluate("!!document.getElementById(%r)" % k):
                            return c
                    except Exception:
                        pass
            w = lambda: fr() and fr().evaluate("document.getElementById(%r).textContent" % k)
            check(wait_for(lambda: w() == "0"), eng.name + ": an embed runs")
            if w() == "0":
                fr().click("#" + k)
                check(wait_for(lambda: w() == "1"), eng.name + ": an embed takes clicks")
                check(fr().evaluate("rtc.textContent") == "undefined", eng.name + ": an embed has no WebRTC")
            last = "[...document.querySelectorAll('.embed')].pop()"
            check(wait_for(lambda: f.evaluate("parseInt(%s.querySelector('iframe').style.height)" % last) > 300), eng.name + ": an embed is as tall as its content")
            check(f.evaluate("getComputedStyle(%s.querySelector('pre')).display" % last) == "none", eng.name + ": an embed's source is hidden")
            # one that takes the focus itself (focus(), a label's click) when the pointer
            # comes to rest on it gets it taken back: the keys go to the document.
            # In a document of its own: one that grabs it on a timer would take keys typed in the meantime
            sid = tool("create", title="steal " + eng.name, live=True, markdown="Typed here\n\n```embed\n"
                "<label id=lb for=si>.</label><input id=si><div style=\"height:200px\"></div><script>var n = 0;"
                "addEventListener('mousemove', function () { n++; si.focus(); lb.click(); })</script>\n```\n")["result"]["id"]
            pg.goto(BASE + "/a/" + sid)
            g = editor(pg)
            s = lambda: next((c for c in g.child_frames if c.evaluate("!!window.si")), None)
            ok = g and wait_for(s)
            check(bool(ok), eng.name + ": a self-focusing embed runs")
            if ok:
                caret(g, "Typed here")
                b = g.locator(".embed iframe").bounding_box()
                pg.mouse.move(b["x"] + 20, b["y"] + 20)
                pg.mouse.move(b["x"] + 30, b["y"] + 30)
                pg.wait_for_timeout(300)
                pg.keyboard.type(" kept", delay=60)
                got = lambda: (s().evaluate("[n, si.value]"))
                check(wait_for(lambda: "Typed here kept" in tool("read", id=sid)["document"]) and got()[0] > 0 and got()[1] == "",
                      eng.name + ": an embed can't take the focus: tries, keys %r" % (got(),))
        br.close()
print("FAILS:", fails)
