import io, json, os, struct, subprocess, tempfile, time, urllib.request, wave, zlib
from concurrent.futures import ThreadPoolExecutor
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
def wait_for(fn, timeout=10):
    end = time.time() + timeout
    while time.time() < end:
        try:
            v = fn()
            if v: return v
        except Exception: pass
        time.sleep(0.15)
    return None

# add(a, b), by hand
WASM = bytes.fromhex("0061736d0100000001070160027f7f017f030201000707010361646400000a09010700200020016a0b")
def png(r, g, b):
    part = lambda t, d: struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d))
    return b"\x89PNG\r\n\x1a\n" + part(b"IHDR", struct.pack(">IIBBBBB", 1, 1, 8, 2, 0, 0, 0)) + part(b"IDAT", zlib.compress(bytes([0, r, g, b]))) + part(b"IEND", b"")
PNG = png(0, 0, 0)
WAV = io.BytesIO()
with wave.open(WAV, "wb") as w: w.setparams((1, 2, 8000, 0, "NONE", "")); w.writeframes(bytes(8000))
PAGE = """<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="css/site.css"><script src="js/app.js"></script><script type="module" src="js/mod.js"></script></head><body>
<div id="sq"></div><p id="p">hi</p><img id="im" src="img/dot.png"><a id="dl" href="data/rows.csv">the data</a>
<script>
var R = {};
async function t(n, f) { try { R[n] = String(await Promise.race([f(), new Promise(function (_, no) { setTimeout(function () { no('timeout'); }, 8000); })])); } catch (e) { R[n] = 'FAILED ' + e; } }
var js = function (s) { return URL.createObjectURL(new Blob([s])); };
addEventListener('load', async function () {
  R.script = window.fromApp; R.module = window.fromMod;
  R.css = getComputedStyle(p).color; R.img = im.naturalWidth;
  await t('csv', async function () { return (await (await fetch('data/rows.csv')).text()).trim(); });
  await t('wasm', async function () { return (await WebAssembly.instantiateStreaming(fetch('add.wasm'))).instance.exports.add(2, 3); });
  await t('audio', function () { return new Promise(function (y, n) { var a = new Audio('beep.wav'); a.onloadedmetadata = function () { y(a.duration); }; a.onerror = function () { n(a.error.message); }; }); });
  await t('worker', async function () { var s = await (await fetch('js/worker.js')).text(); return new Promise(function (y, n) { var w = new Worker(js(s)); w.onmessage = function (e) { y(e.data); }; w.onerror = n; }); });
  await t('svg', async function () { var i = new Image(); i.crossOrigin = 'anonymous'; i.src = 'img/logo.svg'; await i.decode();
    var c = document.createElement('canvas'), g = c.getContext('2d'); g.drawImage(i, 0, 0); return [...g.getImageData(5, 5, 1, 1).data]; });
  await t('missing', async function () { return (await fetch('data/no.json')).status; });
  await t('up', async function () { return (await fetch('../../../../healthz')).status; });
  await t('other', async function () { return (await fetch(OTHER)).status; });
  await t('hash', async function () { return location.hash; });
  document.body.dataset.r = JSON.stringify(R);
});
</script></body></html>"""
FILES = {
    "js/app.js": b"window.fromApp = 'app 1';",
    "js/mod.js": b"import { x } from './lib/x.js'; window.fromMod = x;",
    "js/lib/x.js": b"export const x = 'module';",
    "js/worker.js": b"postMessage('from a worker');",
    "css/more.css": b"#p { color: rgb(1, 2, 3); }",
    "css/site.css": b"@import 'more.css'; #p { background: url(../img/bg.png); }\n"
                    b"body { margin: 0; background: rgb(0, 200, 0); } #sq { height: 200px; background: url('../img/red.png'); }",
    "img/dot.png": PNG, "img/bg.png": PNG, "img/red.png": png(255, 0, 0),
    "img/logo.svg": b"<svg xmlns='http://www.w3.org/2000/svg' width='10' height='10'><style>.a{fill:rgb(255,0,0)}</style><rect class='a' width='10' height='10'/></svg>",
    "data/rows.csv": b"a,b\n1,2\n",
    "add.wasm": WASM, "beep.wav": WAV.getvalue(),
    "page.html": b"<script>document.title = 'ran'</script>",
}

def upload(files, **a):
    """runs the very command the tool gives, in the folder of the files"""
    up = tool("upload", files=list(files), **a)["result"]
    with tempfile.TemporaryDirectory() as d:
        for n, b in files.items():
            os.makedirs(os.path.dirname(os.path.join(d, n)), exist_ok=True)
            open(os.path.join(d, n), "wb").write(b)
        return json.loads(subprocess.run(up["command"], shell=True, cwd=d, capture_output=True, check=True).stdout)["result"]

other = upload({"index.html": b"<p>other", "x.txt": b"secret"}, kind="html", title="Other")["id"]
tool("share", id=other, who="public", level="view")
# where a signed-out visitor gets the other page's file: a page of its own may not
class Stay(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a): return None
try: urllib.request.build_opener(Stay).open(BASE + "/c/" + other + "/1")
except urllib.error.HTTPError as e: OTHER = BASE + e.headers["Location"].split("?")[0] + "x.txt"
check(urllib.request.urlopen(OTHER).read() == b"secret", "the other page's file opens by its URL")

WANT = {"script": "app 1", "module": "module", "css": "rgb(1, 2, 3)", "img": 1, "csv": "a,b\n1,2", "wasm": "5", "audio": "0.5", "worker": "from a worker", "missing": "404", "svg": "255,0,0,255"}

def engine(name):
    out = []
    ok = lambda c, m: out.append((bool(c), name + ": " + m))
    page = PAGE.replace("OTHER", json.dumps(OTHER))
    made = upload({"index.html": page.encode(), **FILES}, kind="html", title="With files " + name)
    aid = made["id"]
    tool("share", id=aid, who="public", level="view")
    with sync_playwright() as p:
        br = getattr(p, name).launch()
        def visit(path, email=None):
            c = br.new_context(accept_downloads=True); pg = c.new_page()
            pg.asked = []
            pg.on("request", lambda r: pg.asked.append(r.url))
            pg.got = set()
            pg.on("response", lambda r: pg.got.add(r.url.rsplit("/", 1)[-1]) if r.ok else None)
            if email: pg.goto(BASE + "/auth/login?email=" + email + "&next=/")
            pg.goto(BASE + path)
            return pg
        res = lambda pg: wait_for(lambda: json.loads(pg.frame_locator("iframe").locator("body").get_attribute("data-r", timeout=1000)), 30) or {}
        def good(r, what, **more):
            for k, v in {**WANT, **more}.items(): ok(r.get(k) == v, f"{what}: {k} ({r.get(k)!r})")
            for k in ("up", "other"): ok(str(r.get(k)).startswith("FAILED"), f"{what}: no fetch of what isn't its own: {k} ({r.get(k)!r})")
        pg = visit("/a/" + aid + "#at", "marko@test")
        good(res(pg), "the viewer", hash="#at")
        ok(wait_for(lambda: "bg.png" in pg.got), "an image named in a stylesheet, relative to it")
        ok(wait_for(lambda: pg.evaluate("navigator.serviceWorker.getRegistration().then(r => !!r)")), "the viewer's service worker still runs")

        # a link to a file saves it, as does opening one by itself: nothing here opens as a page of vitrine's
        with pg.expect_download(timeout=10000) as dl: pg.frame_locator("#frame").locator("#dl").click()
        ok(open(dl.value.path(), "rb").read() == FILES["data/rows.csv"], "a link to a file saves it")
        folder = [u for u in pg.asked if u.endswith("/add.wasm")][0][:-len("add.wasm")]
        for f in ("data/rows.csv", "page.html"):
            two = pg.context.new_page()
            with two.expect_download(timeout=10000) as dl:
                try: two.goto(folder + f)
                except Exception: pass  # a download is no page to go to
            ok(open(dl.value.path(), "rb").read() == FILES[f], f + " opened by itself is saved")

        # the viewer itself never runs a page's script
        ran = pg.evaluate("""u => new Promise(y => { var s = document.createElement('script'); s.src = u; s.onload = () => y('ran'); s.onerror = () => y('refused'); document.head.append(s); })""",
                          [u for u in pg.asked if u.endswith("/js/app.js")][0])
        ok(ran == "refused" and not pg.evaluate("window.fromApp"), "the viewer's own page refuses to run it: " + ran)

        # new HTML: the files are the browser's own copies
        files = lambda: sorted(set(u for u in pg.asked if u.endswith((".wasm", ".js")) and "/c/" in u))
        before = files()
        v = tool("edit", id=aid, base_version=1, edits=[{"old_text": ">hi<", "new_text": ">hello<"}])["result"]["version"]
        ok(wait_for(lambda: pg.frame_locator("#frame").locator("#p").inner_text(timeout=1000) == "hello"), "new HTML shows by itself")
        good(res(pg), "after new HTML")
        ok(files() == before, "new HTML asks for no other URLs of files")
        # comments on elements: the page says it is version 2, though its files are version 1's
        pg.click("#notesBtn"); pg.click("#pickBtn")
        el = pg.frame_locator("#frame").locator("#p"); el.hover()
        wait_for(lambda: pg.frame_locator("#frame").locator("vitrine-pick").evaluate("e => e.style.display === 'block'", timeout=1000)); el.click()
        ok(wait_for(lambda: "hello" in pg.inner_text("#notesDraft")), "an element can be picked for a comment")
        pg.fill("#notesDraft textarea", "why?"); pg.click("#notesDraft button.primary")
        ok(wait_for(lambda: pg.frame_locator("#frame").locator("vitrine-mark").count() == 1), "and has its mark")
        v = tool("read", id=aid)["result"]["version"]

        # the picture for the list: with the page's own styles, and the image they name
        pg.reload()
        seen = lambda: pg.evaluate("""u => fetch(u).then(r => r.ok ? r.blob() : Promise.reject()).then(createImageBitmap).then(b => {
            var c = document.createElement('canvas'), g = c.getContext('2d'); c.width = b.width; c.height = b.height; g.drawImage(b, 0, 0);
            var at = (x, y) => [...g.getImageData(x, y, 1, 1).data].slice(0, 3).map(n => Math.round(n / 85));
            return [at(b.width >> 1, 20), at(b.width >> 1, b.height - 5)]; })""", "/a/" + aid + "/thumb?" + str(time.time()))
        ok(wait_for(lambda: seen() == [[3, 0, 0], [0, 2, 0]], 15), "the thumbnail has the styles: %s" % wait_for(seen, 1))

        # new files: the page loads again with them
        v = tool("edit", id=aid, base_version=v, path="js/app.js", edits=[{"old_text": "app 1", "new_text": "app 2"}])["result"]["version"]
        ok(wait_for(lambda: res(pg).get("script") == "app 2"), "a changed file shows by itself")
        ok(files() != before, "and has a URL of its own")
        # an older version has its files
        pg.goto(BASE + "/a/" + aid + "/v/1")
        ok(res(pg).get("script") == "app 1", "an older version runs with its own files")

        # signed out: the shared link, and the bare page
        for path in ("/a/" + aid, "/a/" + aid + "/raw"):
            good(res(visit(path)), "signed out, " + path.replace(aid, "<id>"), script="app 2")
        br.close()
    return out

with ThreadPoolExecutor(3) as ex:
    for out in ex.map(engine, ("chromium", "firefox", "webkit")):
        for c, m in out: check(c, m)
print("FAILS:", fails)
