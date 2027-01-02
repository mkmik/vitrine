package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

var (
	doctypeRE = regexp.MustCompile(`(?i)^\s*<!doctype[^>]*>`)
	// harden.js renames these the same way in HTML that page code parses
	dsdRE = regexp.MustCompile(`(?i)(shadowroot)(mode|delegatesfocus|clonable|serializable)`)
)

// injectRuntime puts the runtime first in the page, so the page's own markup
// can't hide it: a <head> found by search could sit inside a comment, a
// <script> string or a <textarea>, and the runtime would never run. Only a
// leading doctype goes before it (keeping standards mode); a doctype ends at
// its first '>', so nothing in it can open a comment.
//
// It also turns off declarative shadow roots in the page's own markup: the
// parser attaches them itself, without attachShadow, so harden.js never sees
// the root, and a frame in a closed one can't be reached. A <template
// shadowrootmode> stays a plain template. The runtime is added after the
// rename: harden.js spells these names itself.
func injectRuntime(html, script string) string {
	html = dsdRE.ReplaceAllString(html, "${1}_${2}")
	tag := "<script>" + script + "</script>"
	n := 0
	if loc := doctypeRE.FindStringIndex(html); loc != nil {
		n = loc[1]
	}
	return html[:n] + tag + html[n:]
}

func readScripts(names ...string) string {
	var b strings.Builder
	for _, n := range names {
		s, _ := webFS.ReadFile("web/" + n)
		b.Write(s)
		b.WriteByte('\n')
	}
	return strings.ReplaceAll(b.String(), "</script", "<\\/script")
}

var (
	runtimeSrc = sync.OnceValue(func() string { return readScripts("harden.js", "runtime.js", "pick.js") })
	// outside the viewer (thumbnails, the bare page) claude.use has no shell to
	// talk to and always gives null: the full runtime would be 12 KB of dead
	// weight on every thumbnail in the list
	rawRuntimeSrc = sync.OnceValue(func() string { return readScripts("harden.js", "runtime-raw.js") })
)

// placeSrc is what says where the viewer draws a page's comments, for a page
// that has a place for them, <live-comments>. Outside the viewer there are none.
var (
	placeSrc  = sync.OnceValue(func() string { return readScripts("place.js") })
	placeNone = "</script><style>live-comments{display:none!important}</style><script>"
)

// placeJS goes after the runtime of a page with that html. The name may be in
// a script that makes the element, so it is looked for anywhere. files: the page
// has some, and one of them may make it.
func placeJS(html, mode string, files bool) string {
	if !files && !strings.Contains(strings.ToLower(html), "live-comments") {
		return ""
	}
	if mode != "frame" {
		return placeNone
	}
	return "</script><script>" + placeSrc()
}

// flowSrc is what runs the live texts of a page (flows.go).
var flowSrc = sync.OnceValue(func() string { return readScripts("pm.js", "live_model.js", "live_core.js", "flow.js") })

// flowJS is the script for the boxes of version n of page a, with the words
// of its flows at that version: what they show where they never connect (an
// older version, the bare page), and before they have. "": it has none.
// ponytail: written into the page, about 75 KB gzipped with each version. A
// <script src> would be kept by the browser, but the frame has no cookies,
// so a sign-in proxy in front of the server would refuse it.
func (s *Server) flowJS(a *Artifact, n int) (string, error) {
	tags, err := s.st.pageTags(a.ID, n)
	if err != nil || len(tags.flows) == 0 {
		return "", err
	}
	states, err := s.st.flowStates(a.ID, n, tags.flows)
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(states) // \u003c for <: no </script> in it
	return "window.__vitrine_flows=" + string(b) + ";\n" + flowSrc(), nil
}

// runtimeJS configures the page runtime; y > 0 opens the page scrolled down that far.
func (s *Server) runtimeJS(mode string, y int) string {
	cfg, _ := json.Marshal(map[string]any{"mode": mode, "y": y})
	src := runtimeSrc
	if mode == "raw" {
		src = rawRuntimeSrc
	}
	return "window.__vitrine_cfg=" + string(cfg) + ";\n" + src()
}

// permissionsPolicy turns off device and sensor access for artifact pages. The
// microphone too: Chrome refuses it to a sandboxed page whatever this says, so
// a page that declares it gets the sound from the shell (openMic in shell.js).
const permissionsPolicy = "camera=(), microphone=(), geolocation=(), display-capture=(), usb=(), serial=(), hid=(), bluetooth=(), " +
	"midi=(), payment=(), publickey-credentials-get=(), accelerometer=(), gyroscope=(), magnetometer=(), screen-wake-lock=(), " +
	"idle-detection=(), local-fonts=(), window-management=(), browsing-topics=()"

func contentHeaders(h http.Header, csp string) {
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", csp)
	h.Set("Permissions-Policy", permissionsPolicy)
	h.Set("X-DNS-Prefetch-Control", "off")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

// contentCSP is the policy of a page's frame. files: the path its own files
// are under (filesPath), or "".
func (s *Server) contentCSP(frameAncestors, files string) string {
	if files != "" {
		files = s.cfg.BaseURL + files
	}
	cdn := strings.TrimSpace(strings.Join(s.cfg.CDNs, " ") + " " + files)
	return strings.Join([]string{
		// no popups (links go through the shell), no alert/confirm/prompt
		"sandbox allow-scripts allow-forms allow-downloads",
		"default-src 'none'",
		"script-src 'unsafe-inline' 'unsafe-eval' blob: data: " + cdn,
		"style-src 'unsafe-inline' blob: data: " + cdn,
		"font-src data: blob: " + cdn,
		"img-src data: blob: " + cdn,
		"media-src data: blob: " + files,
		"connect-src " + cdn,
		"worker-src blob:",
		"child-src 'none'",
		"frame-src 'none'",
		"manifest-src 'none'",
		"form-action 'none'",
		"base-uri 'none'",
		"frame-ancestors " + frameAncestors,
	}, "; ")
}

// ownSrc is a path of this server as a CSP source. Opened at another address
// (localhost, a port-forward) or at an IPv6 one, which CSP can't name, it is
// the whole host: what files.go refuses by itself (handleFile) is all that then
// keeps people's files out of vitrine's own pages.
func (s *Server) ownSrc(r *http.Request, path string) string {
	if !strings.EqualFold(r.Host, s.base.Host) || strings.HasPrefix(r.Host, "[") {
		return "'self'"
	}
	return s.base.Host + path // without a scheme: the page's own, or https
}

func (s *Server) shellCSP(r *http.Request) string {
	ws := "wss://" + s.base.Host
	if s.base.Scheme == "http" {
		ws = "ws://" + s.base.Host
	}
	// frame-src limits the artifact frame to /c/: browsers apply the parent's
	// frame-src to the frame's own navigations too, so a page cannot take its
	// frame to another site (leaking data in the URL) or to a vitrine page.
	// Not 'self' for scripts: people's files are on this host too (files.go).
	static := s.ownSrc(r, "/static/")
	return "default-src 'self'; script-src " + static + " " + s.ownSrc(r, "/speculationrules") + "; worker-src " + s.ownSrc(r, "/sw.js") + "; style-src " + static + "; img-src 'self' data: blob: https://gravatar.com; connect-src 'self' " + ws +
		"; frame-src " + s.cfg.BaseURL + "/c/; form-action 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'"
}

func (s *Server) securityHeaders(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Content-Security-Policy", s.shellCSP(r))
	h.Set("X-Frame-Options", "DENY")
}

// page serves one of the app's HTML pages with boot data.
func (s *Server) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// after sign-out the index shows "Sign in" instead: going straight to the
		// IdP would sign the user back in from its own session
		if s.cfg.RequireSignIn && s.userOf(r) == nil && !(name == "index.html" && r.URL.Query().Has("signed_out")) {
			http.Redirect(w, r, s.loginURL(r.URL.RequestURI()), http.StatusFound)
			return
		}
		if name == "index.html" && s.base.Scheme == "https" { // browsers only prefetch over https, WebKit logs errors otherwise
			w.Header().Set("Speculation-Rules", `"/speculationrules"`)
		}
		var extra map[string]any
		if u := s.userOf(r); u != nil && r.URL.Path == "/" {
			extra = map[string]any{"initial": s.firstScreen(w, r, u)}
		}
		s.renderPage(w, r, name, s.bootFor(r, extra))
	}
}

var (
	tmplMu   sync.Mutex
	pageTmpl = map[string]*template.Template{}
	bootID   = strconv.FormatInt(time.Now().UnixNano(), 36)
	// assetVer changes whenever any file under web/static does, so pages never
	// pair a new template with a browser-cached copy of the old script or styles.
	assetVer = func() string {
		h := sha256.New()
		fs.WalkDir(webFS, "web/static", func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := webFS.ReadFile(p)
				h.Write([]byte(p))
				h.Write(b)
			}
			return nil
		})
		return hex.EncodeToString(h.Sum(nil))[:10]
	}()
)

func (s *Server) renderPage(w http.ResponseWriter, r *http.Request, name string, boot map[string]any) {
	tmplMu.Lock()
	t, ok := pageTmpl[name]
	if !ok {
		b, _ := webFS.ReadFile("web/" + name)
		t = template.Must(template.New(name).Parse(string(b)))
		pageTmpl[name] = t
	}
	tmplMu.Unlock()
	bj, _ := json.Marshal(boot)
	s.securityHeaders(w, r)
	if boot["frameable"] == true { // the raw wrapper may be embedded anywhere
		w.Header().Del("X-Frame-Options")
		w.Header().Set("Content-Security-Policy", strings.Replace(s.shellCSP(r), "frame-ancestors 'none'", "frame-ancestors *", 1))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if c, ok := boot["status"].(int); ok {
		w.WriteHeader(c)
	}
	t.Execute(w, map[string]any{"Boot": string(bj), "Title": boot["title"], "V": assetVer})
}

func (s *Server) bootFor(r *http.Request, extra map[string]any) map[string]any {
	b := map[string]any{"base": s.cfg.BaseURL, "auth": s.cfg.Auth, "mcp_url": s.cfg.BaseURL + "/mcp", "title": "Artifacts", "version": version,
		"sample": s.cfg.LLMURL != "", "org": s.cfg.OrgName, "require_signin": s.cfg.RequireSignIn, "public_sharing": !s.cfg.NoPublicSharing}
	if ss := s.sessionOf(r); ss != nil {
		b["user"] = map[string]string{"id": ss.User.ID, "email": ss.User.Email, "name": ss.User.DisplayName(), "avatar": gravatarURL(ss.User.Email, ss.User.DisplayName())}
		b["csrf"] = ss.CSRF
		b["can_create"] = s.mayCreate(ss.User)
	}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

// gravatarURL is the user's Gravatar image; without one, Gravatar draws their initials.
func gravatarURL(email, name string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	var ini []rune
	for _, w := range strings.Fields(name) {
		if ini = append(ini, unicode.ToUpper([]rune(w)[0])); len(ini) == 2 {
			break
		}
	}
	return "https://gravatar.com/avatar/" + hex.EncodeToString(h[:]) + "?s=64&d=initials&initials=" + url.QueryEscape(string(ini))
}

// resolveView decides which version a viewer may see. n = 0 means "default".
func (s *Server) resolveView(a *Artifact, acc Access, n int) (shown int, follow bool, ok bool) {
	if acc.Level == lvNone {
		return 0, false, false
	}
	if a.Kind != kindMarkdown && acc.Level < lvEdit && acc.Pinned == 0 {
		// Sharing saves the edits of an artifact's live texts as a new head before
		// the grant: a's head may be from before that, but acc is from after it.
		cur, err := s.st.artifact(a.ID)
		if err != nil {
			return 0, false, false
		}
		a = cur
	}
	if n == 0 {
		if acc.Pinned > 0 {
			return acc.Pinned, false, true
		}
		return a.Head, true, true
	}
	if n < 1 || n > a.Head {
		return 0, false, false
	}
	if acc.Level >= lvEdit || n == acc.Pinned || (acc.Pinned == 0 && n == a.Head) {
		return n, false, true
	}
	return 0, false, false
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.securityHeaders(w, r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(404)
	signin := ""
	if s.userOf(r) == nil {
		signin = `<p><a href="` + htmlEsc(s.loginURL(r.URL.RequestURI())) + `">Sign in</a> if this was shared with you.</p>`
	}
	w.Write([]byte(`<!doctype html><meta name=viewport content="width=device-width"><link rel=stylesheet href="/static/app.css"><main class="empty"><h1>Not found</h1><p>This artifact does not exist, or you don't have access to it.</p>` + signin + `<p><a href="/">All artifacts</a></p></main>`))
}

func pathInt(r *http.Request, k string) int {
	n, _ := strconv.Atoi(r.PathValue(k))
	return n
}

func (s *Server) handleShell(w http.ResponseWriter, r *http.Request) {
	a, err := s.st.artifact(r.PathValue("id"))
	if err != nil && !errors.Is(err, errNotFound) {
		unavailable(w, err)
		return
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	ss, err := s.sessionErr(r)
	if err != nil {
		unavailable(w, err)
		return
	}
	var u *User
	if ss != nil {
		u = ss.User
	}
	acc := s.st.accessFor(a, u)
	if acc.Level == lvNone && u == nil {
		http.Redirect(w, r, s.loginURL(r.URL.RequestURI()), http.StatusFound)
		return
	}
	n := pathInt(r, "n")
	if acc.Level == lvNone {
		s.privatePage(w, r, a, u) // ids are random: saying it exists gives nothing away
		return
	}
	shown, follow, ok := s.resolveView(a, acc, n)
	if !ok {
		if n != 0 {
			http.Redirect(w, r, "/a/"+a.ID, http.StatusFound)
			return
		}
		s.notFound(w, r)
		return
	}
	var flows []string // the live texts the page shown has a place for
	if a.Kind == kindHTML {
		tags, _ := s.st.pageTags(a.ID, shown)
		flows = tags.flows
	}
	s.renderPage(w, r, "shell.html", s.bootFor(r, map[string]any{
		"title": a.Title, "artifact": map[string]any{
			"id": a.ID, "title": a.Title, "description": a.Description, "head": a.Head, "shown": shown, "follow": follow, "flows": flows,
			"pinned": acc.Pinned, "level": levelName(acc.Level), "caps": a.Caps().Names, "url": s.artifactURL(a.ID), "kind": a.Kind,
			"updated_at": a.UpdatedAt, "frame_key": frameKey(a), "starred": u != nil && s.st.starred(u.ID, a.ID),
		},
		"thumb": thumbJSON(s.st.thumbMeta(a.ID)),
	}))
}

func (s *Server) serveContent(w http.ResponseWriter, a *Artifact, n int, html, mode, ancestors, files string, y int) {
	h := w.Header()
	if isDoc(a.Kind) {
		nonce := randToken("")[:22]
		contentHeaders(h, s.markdownCSP(nonce, ancestors))
		w.Write([]byte(markdownPage(a.Title, html, nonce)))
		return
	}
	js := s.runtimeJS(mode, y) + placeJS(html, mode, files != "")
	if flows, err := s.flowJS(a, n); err != nil {
		unavailable(w, err)
		return
	} else if flows != "" {
		js += "</script><script>" + flows
	}
	contentHeaders(h, s.contentCSP(ancestors, files))
	if mode == "frame" { // for comments on its elements (htmlanchor.go)
		html = tagElements(html)
	}
	w.Write([]byte(injectRuntime(html, js)))
}

// handleFrame serves a version for the shell's sandboxed iframe: at
// /c/<id>/<n>, from where a page with files goes on to their folder (files.go).
func (s *Server) handleFrame(w http.ResponseWriter, r *http.Request) {
	n := pathInt(r, "n")
	if r.PathValue("key") != "" { // in the folder, n is the files' version
		n, _ = strconv.Atoi(r.URL.Query().Get("v"))
	}
	// Only ever inside a frame: the parent's CSP is what keeps a page from
	// navigating itself to another site. Opened directly, go to the viewer.
	if r.Header.Get("Sec-Fetch-Dest") == "document" {
		http.Redirect(w, r, "/a/"+r.PathValue("id")+"/v/"+strconv.Itoa(n), http.StatusFound)
		return
	}
	a, err := s.st.artifact(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	acc := s.st.accessFor(a, s.userOf(r))
	shown, _, ok := s.resolveView(a, acc, n)
	if !ok && acc.Level > lvNone && acc.Pinned == 0 && n > 0 && n < a.Head {
		// their shell came with version n, and people typed in the page's texts
		// since (flows.go): the head is the same page. (Read after acc, as sharing
		// saves what was deleted before it as a new head.)
		if na, err := s.st.artifact(a.ID); err == nil {
			if same, err := onlyWords(s.st.db, a.ID, n, na.Head); err == nil && same {
				a, shown, ok = na, na.Head, true
			}
		}
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	files, err := s.filesPath(r, a, shown)
	if err != nil {
		unavailable(w, err)
		return
	}
	if files != "" && r.URL.Path != files {
		q := r.URL.Query()
		q.Set("v", strconv.Itoa(n)) // as asked: pick.js tells the viewer which one it is
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, files+"?"+q.Encode(), http.StatusFound)
		return
	}
	mode := "frame"
	if r.URL.Query().Get("raw") == "1" {
		mode = "raw"
	}
	y, _ := strconv.Atoi(r.URL.Query().Get("vy")) // documents read it themselves
	y = max(y, 0)
	// A version never changes. With the k the shell got from the server
	// (frameKey) the URL names exact bytes, so the browser keeps them without
	// asking again: a reload costs no round trip. Access was checked by the
	// shell that built the URL. Without k (or with an old one, or for /0, which
	// follows the head) the browser asks each time and gets a 304.
	cc := "private, no-cache"
	if n > 0 && n == shown && r.URL.Query().Get("k") == frameKey(a) {
		cc = "private, max-age=31536000, immutable"
	}
	// a cached copy must never answer a top-level visit, which is redirected above
	w.Header().Add("Vary", "Sec-Fetch-Dest")
	editor := a.Kind == kindLive && n == 0 && acc.Pinned == 0 && mode == "frame"
	sum := sha256.Sum256([]byte(fmt.Sprint(a.ID, shown, mode, y, a.Kind, a.Title, editor)))
	etag := `W/"` + bootID + "-" + hex.EncodeToString(sum[:12]) + `"`
	w.Header().Set("ETag", etag)
	if inm := r.Header.Get("If-None-Match"); inm == "*" || strings.Contains(inm, etag[2:]) {
		w.Header().Set("Cache-Control", cc)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if editor {
		// the editor: it loads the document itself, over the shell's socket
		nonce := randToken("")[:22]
		w.Header().Set("Cache-Control", cc)
		// it may frame /c/embed only: an embed's HTML runs there (handleEmbed)
		// and forms and downloads, as pages: an embed's submit handler runs
		// (form-action stays 'none'), its download links save
		csp := strings.Replace(s.markdownCSP(nonce, "'self'"), "frame-src 'none'", "frame-src "+s.cfg.BaseURL+"/c/embed", 1)
		contentHeaders(w.Header(), strings.Replace(csp, "sandbox allow-scripts", "sandbox allow-scripts allow-forms allow-downloads", 1))
		w.Write([]byte(livePage(a.Title, nonce)))
		return
	}
	html, err := s.st.versionHTML(a.ID, shown)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", cc)
	s.serveContent(w, a, shown, html, mode, "'self'", files, y)
}

// frameKey changes whenever a version's frame bytes could: on a restart (new
// runtime or CSP, as bootID) or a new title (documents show it).
func frameKey(a *Artifact) string {
	sum := sha256.Sum256([]byte(a.Title))
	return bootID + hex.EncodeToString(sum[:4])
}

func (s *Server) handleRaw(w http.ResponseWriter, r *http.Request) {
	a, err := s.st.artifact(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	u := s.userOf(r)
	acc := s.st.accessFor(a, u)
	if acc.Level == lvNone && u == nil {
		http.Redirect(w, r, s.loginURL(r.URL.RequestURI()), http.StatusFound)
		return
	}
	shown, _, ok := s.resolveView(a, acc, pathInt(r, "n"))
	if !ok {
		s.notFound(w, r)
		return
	}
	// The bare page is still framed: a top-level page could navigate itself
	// anywhere, a framed one is held to /c/ by this wrapper's CSP.
	s.renderPage(w, r, "raw.html", map[string]any{"title": a.Title, "frameable": true,
		"src": "/c/" + a.ID + "/" + strconv.Itoa(shown) + "?raw=1&k=" + frameKey(a)})
}

// handleSource returns a version's stored text as-is: the markdown of a
// document or the HTML source of a page, or with ?flow= the markdown of that
// live text of the page. ?download=1 saves it as a file.
func (s *Server) handleSource(w http.ResponseWriter, r *http.Request) {
	a, err := s.st.artifact(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	u := s.userOf(r)
	acc := s.st.accessFor(a, u)
	if acc.Level == lvNone && u == nil {
		http.Redirect(w, r, s.loginURL(r.URL.RequestURI()), http.StatusFound)
		return
	}
	shown, follow, ok := s.resolveView(a, acc, pathInt(r, "n"))
	if !ok {
		s.notFound(w, r)
		return
	}
	flow, name, ext := r.URL.Query().Get("flow"), fileSlug(a.Title), ".html"
	if flow != "" {
		if s.flowFor(a, acc, shown, flow) != nil {
			s.notFound(w, r)
			return
		}
		name += "-" + flow
	}
	if isDoc(a.Kind) || flow != "" {
		ext = ".md"
	}
	var text string
	switch {
	case follow && (a.Kind == kindLive || flow != ""):
		text, err = s.liveMarkdown(flowKey(a.ID, flow)) // as it is now, not as last saved
		if err == nil && flow != "" {
			err = s.flowNow(a.ID, acc, flow)
		}
	case flow != "":
		var texts map[string]string
		texts, err = flowTexts(s.st.db, a.ID, shown)
		text = texts[flow]
	default:
		text, err = s.st.versionHTML(a.ID, shown)
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-store")
	if r.URL.Query().Get("download") != "" {
		h.Set("Content-Disposition", `attachment; filename="`+name+ext+`"`)
	}
	w.Write([]byte(text))
}

var slugRE = regexp.MustCompile(`[^a-z0-9]+`)

func fileSlug(t string) string {
	s := strings.Trim(slugRE.ReplaceAllString(strings.ToLower(t), "-"), "-")
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	if s == "" {
		s = "artifact"
	}
	return s
}

// ---- UI API ----

func (s *Server) apiMe(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.bootFor(r, nil)) }

func (s *Server) apiList(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	items, err := s.listItems(ss.User, r.URL.Query())
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

// listItems is one page of the artifact list, as /api/artifacts and the
// index page's first screen both give it.
func (s *Server) listItems(u *User, qs url.Values) ([]ListItem, error) {
	before, _ := strconv.ParseInt(qs.Get("before"), 10, 64)
	items, err := s.st.listFor(u, qs.Get("q"), 60, before, ListFilter{Owner: qs.Get("owner"), Kind: qs.Get("kind"), Folder: qs.Get("folder"), Starred: qs.Get("starred") != ""})
	if err != nil {
		return nil, err
	}
	for i := range items {
		acc := s.st.accessFor(items[i].Artifact, u)
		items[i].Level = levelName(acc.Level)
		if acc.Level == lvOwner {
			items[i].Grants, _ = s.st.grants(items[i].ID)
		}
	}
	if items == nil {
		items = []ListItem{}
	}
	return items, nil
}

// firstScreen puts the folders and the first page of artifacts the index's
// URL asks for into the page itself, so it draws without waiting on the API.
// The query is the one app.js's listURL() sends for that URL.
func (s *Server) firstScreen(w http.ResponseWriter, r *http.Request, u *User) map[string]any {
	q, key := url.Values{}, map[string]string{} // key: which view this is, for app.js to check before using it
	for _, k := range []string{"q", "owner", "kind", "folder", "starred"} {
		v := r.URL.Query().Get(k)
		key[k] = v
		if v != "" {
			q.Set(k, v)
		}
	}
	if len(q) == 0 {
		q.Set("folder", "none") // the top level lists artifacts in no folder
	}
	items, err := s.listItems(u, q)
	if err != nil {
		return nil
	}
	fs, err := s.st.folders(u)
	if err != nil {
		return nil
	}
	// start the thumbnails the first rows show along with the page
	n := 0
	for _, it := range items {
		if it.ThumbImg != 0 && n < 12 {
			w.Header().Add("Link", "</a/"+it.ID+"/thumb?v="+strconv.FormatInt(it.ThumbImg, 10)+">; rel=preload; as=image")
			n++
		}
	}
	return map[string]any{"key": key, "items": items, "folders": fs}
}

func (s *Server) loadForAPI(w http.ResponseWriter, r *http.Request, need int) (*Session, *Artifact, Access) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return nil, nil, Access{}
	}
	a, err := s.st.artifact(r.PathValue("id"))
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "not_found"})
		return nil, nil, Access{}
	}
	acc := s.st.accessFor(a, ss.User)
	if acc.Level < need {
		code := 403
		if acc.Level == lvNone {
			code = 404
		}
		writeJSON(w, code, map[string]string{"error": "not_permitted"})
		return nil, nil, Access{}
	}
	return ss, a, acc
}

func (s *Server) apiArtifact(w http.ResponseWriter, r *http.Request) {
	_, a, acc := s.loadForAPI(w, r, lvView)
	if a == nil {
		return
	}
	out := map[string]any{"artifact": a, "level": levelName(acc.Level), "pinned": acc.Pinned, "url": s.artifactURL(a.ID)}
	if acc.Level == lvOwner {
		out["grants"], _ = s.st.grants(a.ID)
	}
	writeJSON(w, 200, out)
}

func (s *Server) apiHistory(w http.ResponseWriter, r *http.Request) {
	_, a, acc := s.loadForAPI(w, r, lvEdit)
	if a == nil {
		return
	}
	vs, _ := s.st.versions(a.ID)
	// live texts the page has no place for: this is the only way to them
	fs, _ := s.pageFlows(a, acc, a.Head, true)
	fs = slices.DeleteFunc(fs, func(f flowInfo) bool { return !f.Hidden })
	writeJSON(w, 200, map[string]any{"head": a.Head, "versions": vs, "unplaced": fs})
}

func readBody(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}

func (s *Server) apiRestore(w http.ResponseWriter, r *http.Request) {
	ss, a, _ := s.loadForAPI(w, r, lvEdit)
	if a == nil {
		return
	}
	var req struct {
		Version int `json:"version"`
	}
	readBody(r, &req)
	na, err := s.opRestore(a.ID, req.Version, a.Head, "user:"+ss.User.Email)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	page, flows := s.hub.pageOf(na) // the viewer loads it at once, maybe before the hub tells it
	writeJSON(w, 200, map[string]any{"head": na.Head, "page": page, "flows": flows})
}

func (s *Server) apiShare(w http.ResponseWriter, r *http.Request) {
	_, a, _ := s.loadForAPI(w, r, lvOwner)
	if a == nil {
		return
	}
	var req struct {
		Who     string `json:"who"`
		Level   string `json:"level"`
		Version int    `json:"version"`
	}
	if err := readBody(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	gs, err := s.opShare(a, req.Who, req.Level, req.Version)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"grants": gs})
}

func (s *Server) apiMeta(w http.ResponseWriter, r *http.Request) {
	_, a, _ := s.loadForAPI(w, r, lvEdit)
	if a == nil {
		return
	}
	var req struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
	}
	readBody(r, &req)
	na, err := s.st.setMeta(a.ID, req.Title, req.Description)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	s.hub.artifactChanged(na)
	writeJSON(w, 200, map[string]any{"artifact": na})
}

// apiDuplicate copies one version the caller can see into a new artifact they own.
func (s *Server) apiDuplicate(w http.ResponseWriter, r *http.Request) {
	ss, a, acc := s.loadForAPI(w, r, lvView)
	if a == nil {
		return
	}
	var req struct {
		Version int `json:"version"`
	}
	readBody(r, &req)
	n, follow, ok := s.resolveView(a, acc, req.Version)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "not_found"})
		return
	}
	if a.Kind == kindHTML && follow { // as it is now: once saved, that is a version, which stays as it is while it is read
		err := s.liveHold(a, func([]*liveDoc) (err error) {
			a, err = s.st.artifact(a.ID)
			return err
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		n = a.Head
	}
	html, err := s.st.versionHTML(a.ID, n)
	texts := map[string]string{}
	if err == nil {
		var fs []flowInfo
		fs, err = s.pageFlows(a, acc, n, false)
		for _, f := range fs {
			texts[f.Flow] = f.md
		}
	}
	if a.Kind == kindLive && req.Version == 0 && acc.Pinned == 0 {
		html, err = s.liveMarkdown(a.ID)
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if a.Kind == kindLive && strings.TrimSpace(html) == "" {
		html = sep + "\n" // an empty live document: one empty paragraph
	}
	na, _, err := s.opCreatePage(&Principal{User: ss.User, Label: "user:" + ss.User.Email}, a.Kind, "Copy of "+a.Title, a.Description, html, texts, a.Capabilities, copyFiles(a.ID, n))
	if err != nil {
		code := 400
		if oe, ok := err.(*opError); ok && oe.Code == "not_permitted" {
			code = 403
		}
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"id": na.ID, "url": s.artifactURL(na.ID)})
}

// handleThumb serves an artifact's uploaded thumbnail image.
func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	a, err := s.st.artifact(r.PathValue("id"))
	if err != nil || s.st.accessFor(a, s.userOf(r)).Level == lvNone {
		http.NotFound(w, r)
		return
	}
	mime, data, err := s.st.thumbImage(a.ID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Links carry ?v=<when the image changed>, so a new image is a new URL and
	// the browser keeps this one: the list shows it without a round trip.
	// A revoked share or a sign-out leaves the copy this browser already saw.
	// ponytail: two saves in one second share a v; key on a content hash if that bites.
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	h := w.Header()
	h.Set("ETag", etag)
	if r.URL.Query().Has("v") {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	if inm := r.Header.Get("If-None-Match"); inm == "*" || strings.Contains(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", mime)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Write(data)
}

const maxThumb = 2 << 20

var thumbTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}

func thumbJSON(y int, img int64, auto int) map[string]any {
	return map[string]any{"y": y, "img": img, "auto": auto}
}

// apiThumb sets the thumbnail: a JSON {"y": n} shows the page scrolled to n
// (0 = the top, the default); an image body replaces it with that image.
// ?auto=n marks an image the viewer took by itself of version n: it never
// replaces one a person chose.
func (s *Server) apiThumb(w http.ResponseWriter, r *http.Request) {
	_, a, _ := s.loadForAPI(w, r, lvEdit)
	if a == nil {
		return
	}
	auto, _ := strconv.Atoi(r.URL.Query().Get("auto"))
	if auto < 0 || auto > a.Head || auto > 0 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSON(w, 400, map[string]string{"error": "bad auto version"})
		return
	}
	var err error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var req struct {
			Y int `json:"y"`
		}
		if err := readBody(r, &req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "bad json"})
			return
		}
		err = s.st.setThumb(a.ID, max(req.Y, 0), "", nil)
	} else {
		b, rerr := io.ReadAll(http.MaxBytesReader(w, r.Body, maxThumb))
		if rerr != nil {
			writeJSON(w, 413, map[string]string{"error": "image too large (2 MB at most)"})
			return
		}
		// trust the bytes, not the header: never store something a browser would run (SVG, HTML)
		mime := http.DetectContentType(b)
		if !thumbTypes[mime] {
			writeJSON(w, 400, map[string]string{"error": "use a PNG, JPEG, WebP or GIF image"})
			return
		}
		if auto > 0 {
			err = s.st.setAutoThumb(a.ID, auto, mime, b)
		} else {
			err = s.st.setThumb(a.ID, 0, mime, b)
		}
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, thumbJSON(s.st.thumbMeta(a.ID)))
}

func (s *Server) apiDelete(w http.ResponseWriter, r *http.Request) {
	_, a, _ := s.loadForAPI(w, r, lvOwner)
	if a == nil {
		return
	}
	if err := s.st.deleteArtifact(a.ID); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.hub.artifactDeleted(a.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- folders: personal, see Store.folders ----

func (s *Server) apiFolders(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	fs, err := s.st.folders(ss.User)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"folders": fs})
}

// apiFolderSave creates a folder (no {fid}) or renames one.
func (s *Server) apiFolderSave(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := readBody(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	var out any
	var err error
	if id := r.PathValue("fid"); id == "" {
		out, err = s.st.createFolder(ss.User.ID, req.Name)
	} else {
		err = s.st.renameFolder(ss.User.ID, id, req.Name)
		out = map[string]bool{"ok": true}
	}
	folderReply(w, out, err)
}

func (s *Server) apiFolderDelete(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	folderReply(w, map[string]bool{"ok": true}, s.st.deleteFolder(ss.User.ID, r.PathValue("fid")))
}

// apiFile puts an artifact the caller can see into one of their folders, or back at the top ("").
func (s *Server) apiFile(w http.ResponseWriter, r *http.Request) {
	ss, a, _ := s.loadForAPI(w, r, lvView)
	if a == nil {
		return
	}
	var req struct {
		Folder string `json:"folder"`
	}
	if err := readBody(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	folderReply(w, map[string]bool{"ok": true}, s.st.fileArtifact(ss.User.ID, a.ID, req.Folder))
}

// apiStar stars or unstars an artifact the caller can see, for them alone.
func (s *Server) apiStar(w http.ResponseWriter, r *http.Request) {
	ss, a, _ := s.loadForAPI(w, r, lvView)
	if a == nil {
		return
	}
	var req struct {
		Starred bool `json:"starred"`
	}
	if err := readBody(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	folderReply(w, map[string]bool{"starred": req.Starred}, s.st.setStar(ss.User.ID, a.ID, req.Starred))
}

func folderReply(w http.ResponseWriter, out any, err error) {
	switch {
	case err == errNotFound:
		writeJSON(w, 404, map[string]string{"error": "not_found"})
	case err != nil:
		writeJSON(w, 400, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, 200, out)
	}
}

func (s *Server) apiTokens(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	ts, _ := s.st.listTokens(ss.User.ID)
	if ts == nil {
		ts = []TokenInfo{}
	}
	writeJSON(w, 200, map[string]any{"tokens": ts})
}

func (s *Server) apiCreateToken(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	readBody(r, &req)
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "token"
	}
	t, err := s.st.createPAT(ss.User.ID, name)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"token": t})
}

func (s *Server) apiRevokeToken(w http.ResponseWriter, r *http.Request) {
	ss := s.apiSession(w, r)
	if ss == nil {
		return
	}
	if err := s.st.revokeToken(ss.User.ID, r.PathValue("tid")); err != nil {
		writeJSON(w, 404, map[string]string{"error": "not_found"})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// embedPage runs one embed of a live document (a code block in "embed"):
// the editor around it sends the HTML by postMessage, and it sends back its
// height. The page holds nothing, so it may be framed anywhere: it has no
// frame-ancestors, which could not name the editor anyway (a sandboxed frame
// is an opaque origin, matched by no source). The HTML gets the CSP of
// pages, in a sandbox of its own, and their hardening (harden.js): it is
// written first, alone, so the HTML after it goes through its document.write
// (no frames, no declarative shadow roots), as a page's own markup would.
var embedPage = sync.OnceValue(func() string {
	h, _ := json.Marshal(readScripts("harden.js")) // \u003c: no </script> in it
	return `<!doctype html><html><head><meta charset="utf-8"></head><body><script>
var HARDEN = ` + string(h) + `;
// an embed takes the focus only on the reader's click or key in it (or from
// within, once it has it): else the keys someone types in the document
// would go to it. Run first, as harden.js, so its code finds these in place.
function focusGate() {
  // a frame may move focus while it has it, or while the reader presses in it;
  // what it calls is kept now, before its own script can replace it
  var apply = Reflect.apply, gd = Object.getOwnPropertyDescriptor, hasFocus = Document.prototype.hasFocus,
    ev = (gd(window, 'event') || {}).get, trusted = gd(new Event('x'), 'isTrusted').get, type = gd(Event.prototype, 'type').get,
    press = { __proto__: null, pointerdown: 1, pointerup: 1, mousedown: 1, mouseup: 1, click: 1, touchstart: 1, touchend: 1 };
  function ok() {
    if (apply(hasFocus, document, [])) return true;
    var e = ev && apply(ev, window, []);
    try { return !!e && apply(trusted, e, []) && press[apply(type, e, [])] === 1; } catch (x) { return false; }
  }
  function gate(o, name) {
    var f = o && o[name];
    if (typeof f !== 'function') return;
    Object.defineProperty(o, name, { value: function () { if (ok()) return apply(f, this, arguments); }, writable: false, configurable: false });
  }
  [window.HTMLElement, window.SVGElement, window.MathMLElement].forEach(function (c) { if (c) gate(c.prototype, 'focus'); });
  [window.HTMLInputElement, window.HTMLTextAreaElement].forEach(function (c) { if (c) gate(c.prototype, 'select'); });
  if (window.HTMLDialogElement) gate(HTMLDialogElement.prototype, 'showModal');
  gate(window, 'focus');
}
addEventListener('message', function go(e) {
  var m = e.data;
  if (e.source !== parent || !m || m.__vitrine_embed !== 1) return;
  removeEventListener('message', go);
  var h = String(m.html), d = /^\s*<!doctype[^>]*>/i.exec(h), n = d ? d[0].length : 0;
  document.open();
  // a press in it, which the editor counts as the reader's: said with the key
  // its script can't see (its listener goes first, and the key stays here)
  var key = String(m.key), P = parent;
  addEventListener('pointerdown', function (e) { if (e.isTrusted) P.postMessage({ __vitrine_embed_press: key }, '*'); }, true);
  document.write((/^\s*<(!doctype|html)/i.test(h) ? h.slice(0, n) :
    '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><style>:root{color-scheme:light dark;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}body{margin:0;padding:4px 2px;position:relative}</style>') +
    '<script>' + HARDEN + '<\/script><script>(' + focusGate + ')()<\/script>');
  document.write(h.slice(n));
  document.close();
  // as tall as the page, and what is placed out of its flow (the body holds
  // a fragment's absolute parts); a change that only follows the frame's own
  // (content sized by the window: 100vh) is not one, or it would grow to the cap
  var last = -1, pn = 0, pv = 0, held = -1, post = function () {
    var v = innerHeight, b = document.body,
      n = Math.ceil(Math.max(document.documentElement.getBoundingClientRect().height, b ? b.scrollHeight : 0));
    if (v !== pv && n - pn === v - pv) held = n; // not this height, until the content changes
    pn = n; pv = v;
    if (n === last || n === held) return;
    held = -1; last = n;
    parent.postMessage({ __vitrine_embed_h: n }, '*');
  };
  // a timer, not a frame: Chromium draws no frames for an offscreen one (nor observes its size)
  var tm = 0, soon = function () { if (!tm) tm = setTimeout(function () { tm = 0; post(); }, 50); };
  new ResizeObserver(soon).observe(document.documentElement);
  new MutationObserver(soon).observe(document, { subtree: true, childList: true, attributes: true, characterData: true }); // a panel opens
  addEventListener('transitionend', soon, true); addEventListener('animationend', soon, true); // and grows
  addEventListener('load', post); post();
});
parent.postMessage({ __vitrine_embed_ready: 1 }, '*');
</script></body></html>`
})

func (s *Server) handleEmbed(w http.ResponseWriter, r *http.Request) {
	// asked each time, a 304 until a restart (a new CSP or hardening)
	etag := `W/"` + bootID + `-embed"`
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etag)
	if strings.Contains(r.Header.Get("If-None-Match"), etag[2:]) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	contentHeaders(w.Header(), strings.Replace(s.contentCSP("*", ""), "; frame-ancestors *", "", 1))
	w.Write([]byte(embedPage()))
}
