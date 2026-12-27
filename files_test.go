package main

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// filesRig is a server with someone who uploads and people who look.
type filesRig struct {
	t *testing.T
	s *Server
	h http.Handler
	p *Principal
}

func newFilesRig(t *testing.T, st *Store) *filesRig {
	t.Helper()
	s, u := liveServer(t, st)
	s.cfg.MaxFilesBytes, s.cfg.MaxFilesHistBytes = 1<<20, 1<<30
	pat, err := st.createPAT(u.ID, "cli")
	must(t, err)
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Authorization", "Bearer "+pat)
	p, _ := s.bearer(r)
	return &filesRig{t, s, s.routes(), p}
}

type fileParts [][2]string // path, content

// send asks for an upload command and sends parts as curl would.
func (f *filesRig) send(args map[string]any, parts fileParts) map[string]any {
	f.t.Helper()
	if args["files"] == nil {
		var names []string
		for _, p := range parts {
			names = append(names, p[0])
		}
		args["files"] = names
	}
	out, _, isErr := call(f.t, f.s, f.p, "upload", args)
	if isErr {
		f.t.Fatalf("upload: %v", out)
	}
	return f.post(regexp.MustCompile(`vup_\w+`).FindString(out["command"].(string)), parts)
}

func (f *filesRig) post(tok string, parts fileParts) map[string]any {
	f.t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	for _, p := range parts {
		w, _ := m.CreateFormFile(p[0], filepath.Base(p[0]))
		w.Write([]byte(p[1]))
	}
	m.Close()
	r := httptest.NewRequest("POST", "/api/v1/upload", &b)
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	var out struct{ Result map[string]any }
	must(f.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out.Result
}

// get opens a path with a session's token ("": signed out).
func (f *filesRig) get(path, session string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = f.s.base.Host
	if session != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

// folder opens version n of a page as a viewer's frame does, and returns
// where it is sent: the folder of its files.
func (f *filesRig) folder(id string, n int, session string) string {
	f.t.Helper()
	w := f.get(fmt.Sprintf("/c/%s/%d?k=x", id, n), session)
	at, q, _ := strings.Cut(w.Header().Get("Location"), "?")
	if w.Code != 302 || !strings.HasPrefix(at, "/c/"+id+"/") || !strings.HasSuffix(at, "/") || !strings.Contains(q, "k=x") {
		f.t.Fatalf("frame of v%d: %d %q", n, w.Code, w.Header().Get("Location"))
	}
	return at
}

func (f *filesRig) list(id string, n int) string {
	f.t.Helper()
	fs, err := pageFiles(f.s.st.db, id, n)
	must(f.t, err)
	var out []string
	for _, x := range fs {
		b, _, err := f.s.st.fileBytes(id, n, x.Path, 1<<30)
		must(f.t, err)
		out = append(out, x.Path+"="+string(b))
	}
	return strings.Join(out, " ")
}

func TestFiles(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		f := newFilesRig(t, st)
		wasm := "\x00asm\x01\x00\x00\x00\xff"
		out := f.send(map[string]any{"kind": "html", "title": "App"}, fileParts{{"index.html", "<p>one"}, {"js/app.js", "let a = 1"}, {"add.wasm", wasm}, {"empty.txt", ""}})
		id, _ := out["id"].(string)
		if id == "" || len(out["files"].([]any)) != 3 {
			t.Fatalf("create: %v", out)
		}
		is := func(n int, want string) {
			t.Helper()
			if got := f.list(id, n); got != want {
				t.Fatalf("files of v%d: %q, want %q", n, got, want)
			}
		}
		same := f.send(map[string]any{"kind": "html", "title": "Same"}, fileParts{{"index.html", "<p>"}, {"x.js", "x"}, {"y.js", "y"}})["id"].(string)
		one := "add.wasm=" + wasm + " empty.txt= js/app.js=let a = 1"
		is(1, one)

		// a new version keeps what it doesn't name, and the page's HTML
		if out = f.send(map[string]any{"id": id, "base_version": 1, "remove": []string{"empty.txt"}, "description": "d"}, fileParts{{"js/app.js", "let a = 2"}, {"a.css", "p{}"}}); out["version"] != 2.0 {
			t.Fatalf("files only: %v", out)
		}
		two := "a.css=p{} add.wasm=" + wasm + " js/app.js=let a = 2"
		is(2, two)
		is(1, one)
		if h, _ := st.versionHTML(id, 2); h != "<p>one" {
			t.Fatalf("html of v2: %q", h)
		}
		if a, _ := st.artifact(id); a.Title != "App" || a.Description != "d" {
			t.Fatalf("title or description: %+v", a)
		}
		if out = f.send(map[string]any{"id": id, "base_version": 1}, fileParts{{"x.js", "x"}}); out["error"] != "conflict" {
			t.Fatalf("an upload over a version it hasn't seen: %v", out)
		}

		// the agent reads and edits a text one
		if out, text, isErr := call(t, f.s, f.p, "read", map[string]any{"id": id, "path": "js/app.js"}); isErr || text != "let a = 2" || out["path"] != "js/app.js" {
			t.Fatalf("read: %v %q", out, text)
		}
		if _, text, _ := call(t, f.s, f.p, "read", map[string]any{"id": id, "path": "index.html"}); text != "<p>one" {
			t.Fatalf("read index.html: %q", text)
		}
		edit := func(base int, path, from, to string) map[string]any {
			t.Helper()
			out, _, _ := call(t, f.s, f.p, "edit", map[string]any{"id": id, "base_version": base, "path": path, "edits": []Edit{{from, to}}})
			return out
		}
		if out := edit(2, "js/app.js", "a = 2", "a = 3"); out["version"] != 3.0 {
			t.Fatalf("edit: %v", out)
		}
		three := strings.Replace(two, "a = 2", "a = 3", 1)
		is(3, three)
		for _, c := range []struct {
			base          int
			path, from, e string
		}{{3, "js/app.js", "nope", "edit_failed"}, {3, "add.wasm", "asm", "invalid_argument"}, {3, "no.js", "x", "not_found"}, {2, "js/app.js", "a = 3", "conflict"}} {
			if out := edit(c.base, c.path, c.from, ""); out["error"] != c.e {
				t.Fatalf("edit %+v: %v", c, out)
			}
		}

		// the HTML alone, then taking files away without sending any
		if out, _, isErr := call(t, f.s, f.p, "rewrite", map[string]any{"id": id, "base_version": 3, "html": "<p>four"}); isErr {
			t.Fatalf("rewrite: %v", out)
		}
		is(4, three)
		if v, _ := filesVersion(st.db, id, 4); v != 3 {
			t.Fatalf("files version of v4: %d", v)
		}
		if out, _, isErr := call(t, f.s, f.p, "upload", map[string]any{"id": id, "base_version": 4, "remove": []string{"a.css", "add.wasm", "js/app.js"}}); isErr || out["version"] != 5.0 || out["files"] != nil {
			t.Fatalf("remove all: %v", out)
		}
		is(5, "")
		if w := f.get("/c/"+id+"/5", ""); w.Code != 404 { // private
			t.Fatalf("private page: %d", w.Code)
		}

		// new HTML sent as a file, and a file that is the same as before, leave the files where they are
		if out = f.send(map[string]any{"id": same, "base_version": 1}, fileParts{{"index.html", "<p>new"}, {"x.js", "x"}}); out["version"] != 2.0 {
			t.Fatalf("html only: %v", out)
		}
		if v, _ := filesVersion(st.db, same, 2); v != 1 {
			t.Fatalf("files version after new html: %d", v)
		}

		// all versions together have a limit: a file counts again each time it changes, and only then
		f.s.cfg.MaxFilesHistBytes = 12 // x, y and ten more
		for i, c := range []struct {
			parts  fileParts
			remove []string
			e      any
		}{{fileParts{{"x.js", "0123456789"}}, nil, nil}, {fileParts{{"y.js", "1"}}, nil, "too_large"}, {fileParts{{"y.js", "x"}}, nil, nil}, {fileParts{{"index.html", "<p>newer"}}, []string{"y.js"}, nil}} {
			a, _ := st.artifact(same)
			if out := f.send(map[string]any{"id": same, "base_version": a.Head, "remove": c.remove}, c.parts); out["error"] != c.e {
				t.Fatalf("upload %d at the limit of all versions: %v", i, out)
			}
		}
		f.s.cfg.MaxFilesHistBytes = 1 << 30

		// restoring brings the files of then back, and a copy has them
		if out, _, isErr := call(t, f.s, f.p, "restore", map[string]any{"id": id, "version": 2, "base_version": 5}); isErr {
			t.Fatalf("restore: %v", out)
		}
		is(6, two)
		cp, _, err := f.s.opCreatePage(f.p, kindHTML, "Copy", "", "<p>x", nil, nil, copyFiles(id, 6))
		must(t, err)

		// nothing is stored of what is refused
		for _, c := range []struct {
			name  string
			parts fileParts
			e     string
		}{
			{"too large", fileParts{{"big.bin", strings.Repeat("x", 1<<20)}}, "too_large"},
			{"over the whole limit", fileParts{{"big.bin", strings.Repeat("x", 4<<20)}}, "too_large"},
			{"twice", fileParts{{"x.js", "1"}, {"x.js", "2"}}, "invalid_argument"},
			{"up", fileParts{{"x.js", "1"}, {"../x.js", "2"}}, "invalid_argument"},
			{"quote", fileParts{{"x.js", "1"}, {"x'y.js", "2"}}, "invalid_argument"},
			{"empty page", fileParts{{"index.html", ""}, {"x.js", "2"}}, "invalid_argument"},
			{"not text", fileParts{{"index.html", "\xff"}}, "invalid_argument"},
		} {
			if out := f.send(map[string]any{"id": id, "base_version": 6, "files": []string{"x.js"}}, c.parts); out["error"] != c.e {
				t.Fatalf("%s: %v", c.name, out)
			}
		}
		for what, body := range map[string][2]string{
			"not a form": {"text/plain", "x"},
			"a value":    {"multipart/form-data; boundary=b", "--b\r\nContent-Disposition: form-data; name=\"x.js\"\r\n\r\n1\r\n--b--\r\n"},
			"half":       {"multipart/form-data; boundary=b", "--b\r\nContent-Disposition: form-data; name=\"x.js\"; filename=\"x.js\"\r\n\r\n1"},
		} {
			out, _, _ := call(t, f.s, f.p, "upload", map[string]any{"id": id, "base_version": 6, "files": []string{"x.js"}})
			r := httptest.NewRequest("POST", "/api/v1/upload", strings.NewReader(body[1]))
			r.Header.Set("Authorization", "Bearer "+regexp.MustCompile(`vup_\w+`).FindString(out["command"].(string)))
			r.Header.Set("Content-Type", body[0])
			w := httptest.NewRecorder()
			if f.h.ServeHTTP(w, r); w.Code != 400 {
				t.Fatalf("%s: %d %s", what, w.Code, w.Body)
			}
		}
		if out := f.send(map[string]any{"id": id, "base_version": 6, "remove": []string{"no.js"}}, fileParts{{"x.js", "1"}}); out["error"] != "invalid_argument" {
			t.Fatalf("removing what isn't there: %v", out)
		}
		var many []string
		for i := range maxFiles + 2 {
			many = append(many, fmt.Sprint(i))
		}
		for _, args := range []map[string]any{
			{"kind": "html", "title": "t", "files": []string{"js/app.js"}},                         // no page
			{"kind": "html", "title": "t", "files": []string{"index.html"}, "remove": many[:1]},    // nothing to remove yet
			{"kind": "live", "files": []string{"index.html"}},                                      // not a page
			{"id": id, "base_version": 6, "files": []string{"a b.js"}},                             // a name to quote
			{"id": id, "base_version": 6, "files": []string{"x:y.js"}},                             // a URL with a scheme
			{"id": id, "base_version": 6, "files": []string{"/x.js"}},                              // not relative
			{"id": id, "base_version": 6, "files": []string{"x.js", "x.js"}},                       // twice
			{"id": id, "base_version": 6, "files": []string{"a.css"}, "remove": []string{"a.css"}}, // both
			{"id": id, "base_version": 6, "files": many},                                           // too many
		} {
			if out, _, isErr := call(t, f.s, f.p, "upload", args); !isErr || out["error"] != "invalid_argument" && out["error"] != "too_large" {
				t.Fatalf("%v: %v", args, out)
			}
		}
		if a, _ := st.artifact(id); a.Head != 6 {
			t.Fatalf("head after refusals: %d", a.Head)
		}

		// same bytes are kept once, and all go with the artifact
		blobs := func(aid string) (n int) {
			st.db.QueryRow(`SELECT COUNT(DISTINCT hash) FROM blobs WHERE artifact_id=?`, aid).Scan(&n)
			return
		}
		if n := blobs(id); n != 5 { // wasm, a=1, a=2, a=3, css
			t.Fatalf("%d blobs", n)
		}
		must(t, st.deleteArtifact(id))
		if n := blobs(id); n != 0 {
			t.Fatalf("%d blobs after delete", n)
		}
		// a copy of a page that is deleted meanwhile is refused, not made without its files
		if _, _, err := f.s.opCreatePage(f.p, kindHTML, "Copy", "", "<p>x", nil, nil, copyFiles(id, 1)); err == nil {
			t.Fatal("a copy of a deleted page")
		}
		id = cp.ID
		is(1, two)
	})
}

// A file longer than a piece: whole, in ranges, copied, and cut short.
func TestBigFile(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		f := newFilesRig(t, st)
		f.s.cfg.MaxFilesBytes = 4 * blobPiece
		tmp := t.TempDir() // where it waits while it arrives
		t.Setenv("TMPDIR", tmp)
		big := bytes.Repeat([]byte("0123456789abcde\xff"), blobPiece/8) // two pieces, of which one gets shorter
		rand.Read(big[blobPiece:])
		big = append(big, "the end"...)
		id := f.send(map[string]any{"kind": "html", "title": "Big"}, fileParts{{"index.html", "<p>"}, {"v.mp4", string(big)}})["id"].(string)
		if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
			t.Fatalf("left behind: %v %v", left, err)
		}
		t.Setenv("TMPDIR", filepath.Join(tmp, "no"))
		if out := f.send(map[string]any{"id": id, "base_version": 1}, fileParts{{"v.mp4", string(big)}}); out["error"] != "internal" || !strings.Contains(out["message"].(string), "TMPDIR") {
			t.Fatalf("no place for it: %v", out)
		}
		cp, _, err := f.s.opCreatePage(f.p, kindHTML, "Copy", "", "<p>x", nil, nil, copyFiles(id, 1))
		must(t, err)
		must(t, st.setGrant(cp.ID, Grant{Audience: "public", Level: "view"}))
		url := f.folder(cp.ID, 1, "") + "v.mp4"
		if w := f.get(url, ""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), big) {
			t.Fatalf("whole: %d, %d bytes", w.Code, w.Body.Len())
		}
		for _, c := range []struct {
			ask      string
			from, to int
		}{{"0-1", 0, 2}, {fmt.Sprintf("%d-%d", blobPiece-3, blobPiece+3), blobPiece - 3, blobPiece + 4}, {"-7", len(big) - 7, len(big)}, {fmt.Sprintf("%d-", 2*blobPiece), 2 * blobPiece, len(big)}} {
			r := httptest.NewRequest("GET", url, nil)
			r.Header.Set("Range", "bytes="+c.ask)
			w := httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), big[c.from:c.to]) {
				t.Fatalf("range %s: %d, %d bytes", c.ask, w.Code, w.Body.Len())
			}
		}
		// what gets shorter is stored so; a store from before that has it as it is
		stored := func(seq int) (n int) {
			must(t, st.db.QueryRow(`SELECT LENGTH(data) FROM blobs WHERE artifact_id=? AND seq=?`, cp.ID, seq).Scan(&n))
			return
		}
		if a, b, c := stored(0), stored(1), stored(2); a > blobPiece/100 || b != blobPiece || c != len("the end") {
			t.Fatalf("stored: %d, %d and %d bytes", a, b, c)
		}
		_, err = st.db.Exec(`UPDATE blobs SET data=? WHERE artifact_id=? AND seq=0`, big[:blobPiece], cp.ID)
		must(t, err)
		if w := f.get(url, ""); !bytes.Equal(w.Body.Bytes(), big) {
			t.Fatalf("not gzipped: %d, %d bytes", w.Code, w.Body.Len())
		}

		// a long text: read shows how it starts, edit changes one of up to a page's size
		must(t, st.setGrant(id, Grant{Audience: "public", Level: "view"}))
		long := strings.Repeat("é", maxFileText)
		f.send(map[string]any{"id": id, "base_version": 1}, fileParts{{"long.txt", "x" + long}}) // (x: the cut is inside an é)
		out, text, isErr := call(t, f.s, f.p, "read", map[string]any{"id": id, "path": "long.txt"})
		if isErr || out["size"] != float64(2*maxFileText+1) || len(text) < maxFileText-4 || !strings.HasPrefix("x"+long, text) || out["note"] == nil {
			t.Fatalf("read long.txt: %v, %d bytes", out, len(text))
		}
		f.s.cfg.MaxVersionBytes = maxFileText
		if out, _, _ := call(t, f.s, f.p, "edit", map[string]any{"id": id, "base_version": 2, "path": "long.txt", "edits": []Edit{{"x", "y"}}}); out["error"] != "too_large" {
			t.Fatalf("edit long.txt: %v", out)
		}

		// a piece that can't be read: nothing on the way may take the rest for the file, also when it is compressed
		_, err = st.db.Exec(`DELETE FROM blobs WHERE artifact_id=? AND seq=1`, cp.ID)
		must(t, err)
		_, err = st.db.Exec(`UPDATE files SET path='v.json' WHERE artifact_id=?`, cp.ID)
		must(t, err)
		r := httptest.NewRequest("GET", strings.Replace(url, "v.mp4", "v.json", 1), nil)
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		func() {
			defer func() {
				if recover() != http.ErrAbortHandler {
					t.Fatal("half a file was served as if whole")
				}
			}()
			f.h.ServeHTTP(w, r)
		}()
		zr, err := gzip.NewReader(w.Body)
		must(t, err)
		if _, err := io.Copy(io.Discard, zr); err == nil {
			t.Fatal("half a file ends as a whole one does")
		}
	})
}

// Who gets a page's files: the page's viewers, while they may see it.
func TestFileKeys(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		f := newFilesRig(t, st)
		id := f.send(map[string]any{"kind": "html", "title": "App"}, fileParts{{"index.html", "<p>one"}, {"app.js", "let a = 1"}, {"p.html", "<script>1</script>"}})["id"].(string)
		session := func(u *User) string {
			tok, _, err := st.createSession(u.ID, time.Hour)
			must(t, err)
			return tok
		}
		au, err := st.upsertUser("dev|ann", "ann@example.com", "")
		must(t, err)
		owner, ann := session(f.p.User), session(au)
		must(t, st.setGrant(id, Grant{Audience: "email:ann@example.com", Level: "view"}))
		want := func(what, path string, code int) *httptest.ResponseRecorder {
			t.Helper()
			w := f.get(path, "") // as the browser: without the cookie
			if w.Code != code {
				t.Fatalf("%s: %d, want %d", what, w.Code, code)
			}
			return w
		}

		at := f.folder(id, 1, ann)
		w := want("a file", at+"app.js", 200)
		h := w.Header()
		if w.Body.String() != "let a = 1" || h.Get("Content-Type") != "text/javascript; charset=utf-8" || h.Get("Access-Control-Allow-Origin") != "*" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Disposition") != "attachment" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("file: %q %v", w.Body, h)
		}
		if h := want("html as a file", at+"p.html", 200).Header(); h.Get("Content-Type") != "application/octet-stream" || h.Get("Content-Disposition") != "attachment" {
			t.Fatalf("html as a file: %v", h)
		}
		if h := want("no such file", at+"no.js", 404).Header(); h.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatal("the page's fetch can't see the 404")
		}
		r := httptest.NewRequest("GET", at+"app.js", nil)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Sec-Fetch-Dest", "script")
		own := httptest.NewRecorder()
		if f.h.ServeHTTP(own, r); own.Code != 404 {
			t.Fatalf("a script of vitrine's own page: %d", own.Code)
		}

		// the page itself, in the same folder, may load from there and nowhere else on this host
		page := f.get(at+"?v=1", ann)
		csp := page.Header().Get("Content-Security-Policy")
		for _, d := range []string{"script-src", "style-src", "font-src", "img-src", "media-src", "connect-src"} {
			_, rest, _ := strings.Cut(csp, d+" ")
			v, _, _ := strings.Cut(rest, ";")
			if !slices.Contains(strings.Fields(v), "https://x"+at) || strings.Count(v, "https://x") != 1 {
				t.Fatalf("%s: %s", d, v)
			}
		}
		if page.Code != 200 || !strings.Contains(page.Body.String(), ">one") {
			t.Fatalf("page: %d", page.Code)
		}
		if csp := f.get("/a/"+id, owner).Header().Get("Content-Security-Policy"); strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "script-src x/static/ ") {
			t.Fatalf("the viewer would run people's files: %s", csp)
		}

		// opened at another host (localhost, a port-forward), the app still has its own scripts
		for host, want := range map[string]string{"x": "script-src x/static/ ", "localhost:8787": "script-src 'self' ", "[::1]:8787": "script-src 'self' ", "y;script-src *": "script-src 'self' "} {
			r := httptest.NewRequest("GET", "/", nil)
			r.Host = host
			w := httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) || strings.Contains(csp, "*") {
				t.Fatalf("at %s: %s", host, csp)
			}
		}

		// a key is for one viewer and one list of files, and is always the same
		if f.folder(id, 1, ann) != at || f.folder(id, 1, owner) == at {
			t.Fatal("keys: not one for each viewer")
		}
		if w := f.get(at+"?v=1", owner); w.Code != 302 || strings.HasPrefix(w.Header().Get("Location"), at) {
			t.Fatalf("someone else's folder: %d %s", w.Code, w.Header().Get("Location"))
		}
		key := strings.Split(at, "/")[4]
		other := f.send(map[string]any{"kind": "html", "title": "Other"}, fileParts{{"index.html", "<p>o"}, {"app.js", "o"}})["id"].(string)
		must(t, st.setGrant(other, Grant{Audience: "email:ann@example.com", Level: "view"}))
		want("another page's files with it", "/c/"+other+"/1/"+key+"/app.js", 404)
		want("a made-up key", "/c/"+id+"/1/AAAA/app.js", 404)
		want("a changed key", strings.Replace(at, key, key[:20]+string('A'+(key[20]+1)%26)+key[21:], 1)+"app.js", 404)

		// the browser keeps the files while only the HTML changes
		_, _, err = f.s.opRewrite(f.p, id, 1, kindHTML, "<p>two", nil, nil)
		must(t, err)
		if f.folder(id, 2, ann) != at {
			t.Fatal("new HTML moved the files")
		}
		if l := f.get("/c/"+id+"/2", ann).Header().Get("Location"); l != at+"?v=2" {
			t.Fatalf("the frame doesn't say which version it is (pick.js): %s", l)
		}
		// a page left open while new files come still has its own
		f.send(map[string]any{"id": id, "base_version": 2}, fileParts{{"app.js", "let a = 3"}})
		if w := want("the open page", at+"app.js", 200); w.Body.String() != "let a = 1" {
			t.Fatalf("the open page's file: %q", w.Body)
		}
		want("the next files with it", "/c/"+id+"/3/"+key+"/app.js", 404)
		// but not for long: they may be gone for a reason. Who edits sees every version
		mine := f.folder(id, 1, owner)
		_, err = st.db.Exec(`UPDATE versions SET created_at=? WHERE artifact_id=? AND n=3`, now()-int64(oldFiles/time.Second), id)
		must(t, err)
		want("replaced files", at+"app.js", 404)
		want("replaced files, for an editor", mine+"app.js", 200)

		// pinned to an older version
		must(t, st.setGrant(id, Grant{Audience: "email:ann@example.com", Level: "view", Pinned: 2}))
		want("pinned to it", at+"app.js", 200)
		three := f.folder(id, 3, owner)
		must(t, st.setGrant(id, Grant{Audience: "email:ann@example.com", Level: "view"}))
		at3 := f.folder(id, 3, ann)
		must(t, st.setGrant(id, Grant{Audience: "email:ann@example.com", Level: "view", Pinned: 1}))
		want("pinned to an earlier one", at3+"app.js", 404)

		// access taken away, signed out, a server started again
		must(t, st.setGrant(id, Grant{Audience: "email:ann@example.com", Level: "none"}))
		want("unshared", at+"app.js", 404)
		s2, err := newServer(f.s.cfg, st)
		must(t, err)
		f.h = s2.routes()
		want("after a restart", three+"app.js", 200)
		st.deleteSession(owner)
		want("signed out", three+"app.js", 404)

		// a public page, without signing in
		must(t, st.setGrant(id, Grant{Audience: "public", Level: "view"}))
		pub := f.folder(id, 0, "")
		want("public", pub+"app.js", 200)
		was := session(au)
		at = f.folder(id, 0, was)
		st.deleteSession(was)
		want("public, signed out since", at+"app.js", 200)
		must(t, st.setGrant(id, Grant{Audience: "public", Level: "none"}))
		want("no longer public", pub+"app.js", 404)
	})
}
