import json, urllib.request, urllib.error, math, struct, wave
from playwright.sync_api import sync_playwright
BASE = "http://127.0.0.1:8899"
TOK = open("/tmp/vt/tok").read().strip()
fails = 0
def check(c, m):
    global fails
    print(("PASS " if c else "FAIL ") + m, flush=True)
    if not c: fails += 1
def tool(name, **a):
    r = urllib.request.Request(BASE + "/api/v1/tools/" + name, data=json.dumps(a).encode(), method="POST", headers={"Authorization": "Bearer " + TOK})
    return json.loads(urllib.request.urlopen(r).read())["result"]

WAV = "/tmp/vt/a440.wav"
with wave.open(WAV, "wb") as w:
    w.setparams((1, 2, 48000, 0, "NONE", ""))
    w.writeframes(b"".join(struct.pack("<h", int(12000 * math.sin(2 * math.pi * 440 * i / 48000))) for i in range(48000)))

PAGE = """<!doctype html><title>mic</title><button id=go>go</button><button id=off>off</button><pre id=out>idle</pre><script>
let s, ctx;
const ask = async () => {
  try {
    s = await navigator.mediaDevices.getUserMedia({audio: {echoCancellation: false, noiseSuppression: false, autoGainControl: false}});
    ctx = new AudioContext(); const an = ctx.createAnalyser(); an.fftSize = 16384; ctx.createMediaStreamSource(s).connect(an);
    s.getAudioTracks()[0].onended = () => { out.textContent = 'ended'; };
    out.textContent = 'live';
    window.pitch = () => { const b = new Float32Array(an.frequencyBinCount); an.getFloatFrequencyData(b); let m = 0; b.forEach((v, i) => { if (v > b[m]) m = i; }); return [m * ctx.sampleRate / an.fftSize, b[m]]; };
  } catch (e) { out.textContent = e.name; }
};
go.onclick = ask; off.onclick = () => { s.getTracks()[0].stop(); out.textContent = s.getTracks()[0].readyState; };
</script>"""
# the shell's own recordings, to see that they end
SPY = """if (top === self && navigator.mediaDevices) { window.__tracks = []; const g = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
navigator.mediaDevices.getUserMedia = async c => { const s = await g(c); window.__want = c; window.__tracks.push(...s.getTracks()); return s; }; }"""
live = "window.__tracks.filter(t => t.readyState === 'live').length"

yes = tool("create", title="Mic", html=PAGE, capabilities={"microphone": {}})
other = tool("create", title="Mic too", html=PAGE, capabilities={"microphone": {}})
plain = tool("create", title="No mic", html=PAGE)
check("warnings" not in yes, "microphone is a known capability")

with sync_playwright() as p:
    br = p.chromium.launch(args=["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", "--use-file-for-fake-audio-capture=" + WAV])
    cx = br.new_context(); cx.add_init_script(SPY)
    pg = cx.new_page(); errs = []
    pg.on("pageerror", lambda e: errs.append(str(e)))
    pg.goto(BASE + "/auth/login?email=marko@test&next=/")
    fr = pg.frame_locator("#frame"); out = fr.locator("#out")
    def says(t, timeout=8000):
        try: fr.locator("#out", has_text=t).wait_for(timeout=timeout); return True
        except Exception: return False
    def shows(a):
        pg.goto(BASE + "/a/" + a["id"]); out.wait_for()

    shows(plain); fr.locator("#go").click()
    check(says("NotAllowedError") and not pg.locator("#micConsent").is_visible() and pg.evaluate(live) == 0, "refused without the declaration, unasked")

    shows(yes)
    fr.locator("#go").click()
    pg.locator("#micConsent").wait_for()
    check(pg.evaluate(live) == 0, "nothing records before the viewer said yes")

    shows(yes); fr.locator("#go").click()
    pg.locator("#micConsent").wait_for()
    pg.locator("#micConsent button[value=deny]").click()
    check(says("NotAllowedError") and pg.evaluate(live) == 0, "a no is NotAllowedError")
    fr.locator("#go").click()
    pg.locator("#micConsent button[value=allow]").click()
    check(says("live") and pg.evaluate(live) == 1, "asked again on the next click, a yes records")
    check(pg.evaluate("window.__want.audio.echoCancellation === false && window.__want.audio.autoGainControl === false"), "the page's sound settings are kept")
    pg.wait_for_timeout(1500)
    f = next(f for f in pg.frames if f != pg.main_frame)
    hz, db = f.evaluate("pitch()")
    check(abs(hz - 440) < 4 and db > -40, "the page hears a clean 440 Hz (%.0f Hz, %.0f dB)" % (hz, db))
    fr.locator("#off").click()
    check(says("ended"), "track.stop() ends the page's track")
    pg.wait_for_timeout(300)
    check(pg.evaluate(live) == 0, "and the recording")

    fr.locator("#go").click()
    check(says("live") and not pg.locator("#micConsent").is_visible(), "a yes is remembered")
    tool("edit", id=yes["id"], base_version=1, edits=[{"old_text": "idle", "new_text": "second"}])
    check(says("second") and pg.evaluate(live) == 0, "a new version stops the recording")
    fr.locator("#go").click(); says("live")
    pg.evaluate("window.__tracks.at(-1).dispatchEvent(new Event('ended'))")
    check(says("ended"), "the page is told when the microphone goes away")

    shows(other); fr.locator("#go").click()
    pg.locator("#micConsent").wait_for()
    check(pg.evaluate(live) == 0, "another artifact asks for itself")
    check(not errs, "no page errors " + "; ".join(errs))
    br.close()
print("FAILS: %d" % fails)
