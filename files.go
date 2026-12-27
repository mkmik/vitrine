package main

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// A page may come with files: scripts, images, fonts, data, wasm. It loads
// them by relative path (js/app.js), as from a folder it shares with them.
//
// Files belong to versions. The files table has the whole list of a page's
// files at each version that changed it, so a version has the list of the
// newest one up to it (its files version). The bytes are in blobs, once for
// each content an artifact has had, in pieces: serving a file, or a part of a
// video, holds one piece in memory. A piece that gets smaller is stored gzipped.
//
// A page with files is served at /c/<id>/<files version>/<key>/?v=<version>:
// that makes the relative paths work, and lets the browser keep the files
// while only the HTML changes. The sandboxed page has no origin, so browsers
// don't send vitrine's cookie with what it loads: the key says who is asking.

const (
	maxFiles    = 256
	pageFile    = "index.html" // what upload calls the page itself
	maxFileText = 256 << 10    // bytes of a file that read shows
	blobPiece   = 1 << 20      // bytes of a file in one row
	oldFiles    = time.Hour    // that a page which was open when its files changed can still load the old ones
)

// fileTypes: not mime.TypeByExtension, which depends on the machine.
var fileTypes = map[string]string{
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".wasm": "application/wasm", ".json": "application/json", ".map": "application/json", ".pdf": "application/pdf",
	".csv": "text/csv; charset=utf-8", ".tsv": "text/tab-separated-values; charset=utf-8", ".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".svg": "image/svg+xml", ".ico": "image/x-icon",
	".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf", ".otf": "font/otf",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".wav": "audio/wav",
}

func fileType(name string) string {
	return cmp.Or(fileTypes[strings.ToLower(path.Ext(name))], "application/octet-stream")
}

// checkFilePath allows only names that are the same in a URL, a shell command
// and a curl argument.
func checkFilePath(p string) error {
	if len(p) > 200 {
		return oerr("invalid_argument", "file path over 200 bytes: %.40s…", p)
	}
	for sg := range strings.SplitSeq(p, "/") {
		if checkSegment(sg) != nil || strings.Contains(sg, ":") {
			return oerr("invalid_argument", "bad file path %q: use a relative path like js/app.js, of letters, digits and _ - . ~ @ +", p)
		}
	}
	return nil
}

// fileChange is what a new version does to a page's files. The others stay.
type fileChange struct {
	put    map[string][]byte
	remove []string
}

type pageFileInfo struct {
	Path string `json:"path"`
	Size int    `json:"size"`
	Type string `json:"type"`
	hash string
}

// ---- store ----

// filesVersion is the version whose list of files version n of page aid has;
// 0: it has no files.
func filesVersion(q querier, aid string, n int) (int, error) {
	var v int
	var p string // an empty list is one row without a path
	err := q.QueryRow(`SELECT version, path FROM files WHERE artifact_id=? AND version<=? ORDER BY version DESC, path DESC LIMIT 1`, aid, n).Scan(&v, &p)
	if err == sql.ErrNoRows || err == nil && p == "" {
		return 0, nil
	}
	return v, err
}

// pageFiles lists the files of version n of page aid, by path.
func pageFiles(q querier, aid string, n int) ([]pageFileInfo, error) {
	v, err := filesVersion(q, aid, n)
	if err != nil || v == 0 {
		return nil, err
	}
	rows, err := q.Query(`SELECT path, hash, size FROM files WHERE artifact_id=? AND version=? ORDER BY path`, aid, v)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pageFileInfo
	for rows.Next() {
		var f pageFileInfo
		if err := rows.Scan(&f.Path, &f.hash, &f.Size); err != nil {
			return nil, err
		}
		f.Type = fileType(f.Path)
		out = append(out, f)
	}
	return out, rows.Err()
}

// pageFile is one file of version nof page aid.
func (s *Store) pageFile(aid string, n int, p string) (f pageFileInfo, err error) {
	v, err := filesVersion(s.db, aid, n)
	if err != nil {
		return f, err
	}
	err = s.db.QueryRow(`SELECT path, hash, size FROM files WHERE artifact_id=? AND version=? AND path=?`, aid, v, p).Scan(&f.Path, &f.hash, &f.Size)
	if err == sql.ErrNoRows {
		err = errNotFound
	}
	f.Type = fileType(f.Path)
	return f, err
}

// fileBytes is what one file of version n of page aid has in it, up to limit
// bytes, and its size.
func (s *Store) fileBytes(aid string, n int, p string, limit int) (b []byte, size int, err error) {
	f, err := s.pageFile(aid, n, p)
	if err != nil {
		return nil, 0, err
	}
	b = make([]byte, min(f.Size, limit))
	_, err = (&blob{db: s.db, aid: aid, f: f}).ReadAt(b, 0)
	return b, f.Size, err
}

// blob reads the bytes of a file, up to its size, from their pieces.
type blob struct {
	db   *DB
	aid  string
	f    pageFileInfo
	seq  int64 // data is this piece
	data []byte
	err  error
}

func (b *blob) ReadAt(p []byte, off int64) (n int, err error) {
	for n < len(p) {
		at := off + int64(n)
		if b.data == nil || b.seq != at/blobPiece {
			b.seq, b.data = at/blobPiece, nil
			if b.err = b.db.QueryRow(`SELECT data FROM blobs WHERE artifact_id=? AND hash=? AND seq=?`, b.aid, b.f.hash, b.seq).Scan(&b.data); b.err != nil {
				return n, b.err
			}
			if int64(len(b.data)) < min(blobPiece, int64(b.f.Size)-b.seq*blobPiece) { // shorter than the piece is: gzipped (putBlob)
				if b.data, b.err = gunz(b.data); b.err != nil {
					return n, b.err
				}
			}
		}
		c := copy(p[n:], b.data[min(at%blobPiece, int64(len(b.data))):])
		if c == 0 {
			b.err = io.ErrUnexpectedEOF
			return n, b.err
		}
		n += c
	}
	return n, nil
}

// filesShown says whether m is the files version of what a viewer sees: of
// page aid as it is now or, for a while, was, or of the version they are pinned to.
func (s *Store) filesShown(aid string, m, pinned int) (bool, error) {
	if pinned != 0 {
		v, err := filesVersion(s.db, aid, pinned)
		return v == m, err
	}
	var next int64
	err := s.db.QueryRow(`SELECT v.created_at FROM files f JOIN versions v ON v.artifact_id=f.artifact_id AND v.n=f.version
		WHERE f.artifact_id=? AND f.version>? ORDER BY f.version LIMIT 1`, aid, m).Scan(&next)
	if err == sql.ErrNoRows {
		return true, nil
	}
	return now()-next < int64(oldFiles/time.Second), err
}

// writeFiles makes fs the list of files from version n of page aid on.
func writeFiles(tx *Tx, aid string, n int, fs []pageFileInfo) error {
	if len(fs) == 0 {
		fs = []pageFileInfo{{}}
	}
	for _, f := range fs {
		if _, err := tx.Exec(`INSERT INTO files(artifact_id, version, path, hash, size) VALUES(?,?,?,?,?)`, aid, n, f.Path, f.hash, f.Size); err != nil {
			return err
		}
	}
	return nil
}

// These three go with a new version (writePage, createPage), as one with it.

// putFiles changes the files of the page.
func (s *Server) putFiles(c *fileChange) func(*Tx, *Artifact) error {
	return func(tx *Tx, a *Artifact) error {
		was, err := pageFiles(tx, a.ID, a.Head)
		if err != nil {
			return err
		}
		fs := slices.Clone(was)
		for _, p := range c.remove {
			i := slices.IndexFunc(fs, func(f pageFileInfo) bool { return f.Path == p })
			if i < 0 {
				return oerr("invalid_argument", "remove: the page has no file %q (nothing was changed)", p)
			}
			fs = slices.Delete(fs, i, i+1)
		}
		total := 0
		for _, f := range fs {
			if _, again := c.put[f.Path]; !again {
				total += f.Size
			}
		}
		for _, b := range c.put {
			total += len(b)
		}
		if total > s.cfg.MaxFilesBytes {
			return oerr("too_large", "the page's files would be %d bytes together; the limit is %d", total, s.cfg.MaxFilesBytes)
		}
		for _, p := range slices.Sorted(maps.Keys(c.put)) {
			sum := sha256.Sum256(c.put[p])
			f := pageFileInfo{Path: p, Size: len(c.put[p]), Type: fileType(p), hash: hex.EncodeToString(sum[:])}
			if i := slices.IndexFunc(fs, func(f pageFileInfo) bool { return f.Path == p }); i >= 0 {
				fs[i] = f
			} else {
				fs = append(fs, f)
			}
		}
		if len(fs) > maxFiles {
			return oerr("too_large", "the page would have %d files; the limit is %d", len(fs), maxFiles)
		}
		if slices.Equal(fs, was) {
			return nil // the files keep their URLs, and the browsers what they have
		}
		if err := writeFiles(tx, a.ID, a.Head, fs); err != nil || len(c.put) == 0 {
			return err
		}
		var all int
		if err := tx.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM (SELECT DISTINCT hash, size FROM files WHERE artifact_id=?) AS f`, a.ID).Scan(&all); err != nil {
			return err
		}
		if all > s.cfg.MaxFilesHistBytes {
			return oerr("too_large", "the files of all versions of this page would be %d bytes together; the limit is %d. Old versions keep theirs, so go on with a new page that has only the files of now: create it, or ask the user to duplicate this one (in the menu of its title)", all, s.cfg.MaxFilesHistBytes)
		}
		for _, f := range fs {
			if b, ok := c.put[f.Path]; ok {
				if err := putBlob(tx, a.ID, f.hash, b); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

// putBlob stores data, unless the artifact has it. Pieces that gzip makes
// shorter are stored so: their length says it (blob.ReadAt).
func putBlob(tx *Tx, aid, hash string, data []byte) error {
	if err := tx.QueryRow(`SELECT hash FROM blobs WHERE artifact_id=? AND hash=? LIMIT 1`, aid, hash).Scan(new(string)); err != sql.ErrNoRows {
		return err
	}
	seq := 0
	for b := range slices.Chunk(data, blobPiece) {
		if z := gzLevel(b, gzip.DefaultCompression); len(z) < len(b) { // (the best level takes 8 times as long, for 1% less)
			b = z
		}
		if _, err := tx.Exec(`INSERT INTO blobs(artifact_id, hash, seq, data) VALUES(?,?,?,?)`, aid, hash, seq, b); err != nil {
			return err
		}
		seq++
	}
	return nil
}

// restoreFiles gives the page the files it had at version n.
func restoreFiles(n int) func(*Tx, *Artifact) error {
	return func(tx *Tx, a *Artifact) error {
		was, err := filesVersion(tx, a.ID, n)
		if err != nil {
			return err
		}
		if now, err := filesVersion(tx, a.ID, a.Head); err != nil || now == was {
			return err
		}
		fs, err := pageFiles(tx, a.ID, n)
		if err != nil {
			return err
		}
		return writeFiles(tx, a.ID, a.Head, fs)
	}
}

// copyFiles gives a new page the files of version n of another one.
// ponytail: copies the bytes; share blobs between artifacts, with something that drops unused ones, if big pages get duplicated a lot
func copyFiles(from string, n int) func(*Tx, *Artifact) error {
	return func(tx *Tx, a *Artifact) error {
		// it stays until this is done; without the lock, a copy of a page that is deleted right now would lack some
		if err := tx.QueryRow(`SELECT id FROM artifacts WHERE id=?`+tx.d.forUpdate(), from).Scan(new(string)); err == sql.ErrNoRows {
			return fmt.Errorf("the page was deleted")
		} else if err != nil {
			return err
		}
		fs, err := pageFiles(tx, from, n)
		if err != nil || len(fs) == 0 {
			return err
		}
		hs := map[string]bool{}
		for _, f := range fs {
			if hs[f.hash] {
				continue
			}
			hs[f.hash] = true
			if _, err := tx.Exec(`INSERT INTO blobs(artifact_id, hash, seq, data) SELECT ?, hash, seq, data FROM blobs WHERE artifact_id=? AND hash=?`, a.ID, from, f.hash); err != nil {
				return err
			}
		}
		return writeFiles(tx, a.ID, a.Head, fs)
	}
}

// secret is a random value this store keeps under a name, made when first asked for.
func (s *Store) secret(name string) ([]byte, error) {
	if _, err := s.db.Exec(`INSERT INTO secrets(name, value) VALUES(?,?) ON CONFLICT(name) DO NOTHING`, name, randToken("")); err != nil {
		return nil, err
	}
	var v string
	if err := s.db.QueryRow(`SELECT value FROM secrets WHERE name=?`, name).Scan(&v); err != nil {
		return nil, err
	}
	return hex.DecodeString(v)
}

// ---- keys ----

// fileKeys makes the keys in the URLs of files. A key is the viewer's session
// (its token's hash; "" for a visitor who isn't signed in), sealed for one
// files version of one page: it is worth nothing for another, ends with the
// session, and page code, which can read it, learns nothing about the viewer
// from it. The same viewer gets the same key again, so the browser finds the
// files it kept.
type fileKeys struct {
	secret []byte
	aead   cipher.AEAD
}

func newFileKeys(secret []byte) (*fileKeys, error) {
	k := &fileKeys{secret: secret}
	b, err := aes.NewCipher(k.mac("key", ""))
	if err != nil {
		return nil, err
	}
	k.aead, err = cipher.NewGCM(b)
	return k, err
}

func (k *fileKeys) mac(use, msg string) []byte {
	h := hmac.New(sha256.New, k.secret)
	h.Write([]byte(use + "\x00" + msg))
	return h.Sum(nil)
}

func (k *fileKeys) seal(aid string, m int, session string) string {
	b, _ := hex.DecodeString(session)
	page := fmt.Sprintf("%s/%d", aid, m)
	nonce := k.mac("nonce", page+"/"+session)[:k.aead.NonceSize()] // from what is sealed: never one nonce for two things
	return base64.RawURLEncoding.EncodeToString(k.aead.Seal(nonce, nonce, b, []byte(page)))
}

func (k *fileKeys) open(aid string, m int, key string) (session string, ok bool) {
	b, err := base64.RawURLEncoding.DecodeString(key)
	n := k.aead.NonceSize()
	if err != nil || len(b) < n {
		return "", false
	}
	b, err = k.aead.Open(nil, b[:n], b[n:], fmt.Appendf(nil, "%s/%d", aid, m))
	return hex.EncodeToString(b), err == nil
}

// ---- serving ----

// filesPath is where version n of page a is served to the viewer of r, with
// its files under it; "": it has none.
func (s *Server) filesPath(r *http.Request, a *Artifact, n int) (string, error) {
	if a.Kind != kindHTML {
		return "", nil
	}
	m, err := filesVersion(s.st.db, a.ID, n)
	if err != nil || m == 0 {
		return "", err
	}
	session := ""
	if ss := s.sessionOf(r); ss != nil {
		session = ss.Hash
	}
	return fmt.Sprintf("/c/%s/%d/%s/", a.ID, m, s.fileKeys.seal(a.ID, m, session)), nil
}

// handleFile serves a page's file to the page, and the page itself at the
// folder's own URL.
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("path")
	if name == "" {
		s.handleFrame(w, r)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*") // for modules, fonts and fetch, which sees a 404 only with it; the key is what guards the file
	w.Header().Add("Vary", "Sec-Fetch-Site, Sec-Fetch-Dest")
	// The page has no origin: a script this site's own pages ask for is not theirs. (Only scripts: Firefox
	// says same-origin too for an image, or another sheet, that a page's stylesheet names.)
	if d := r.Header.Get("Sec-Fetch-Dest"); r.Header.Get("Sec-Fetch-Site") == "same-origin" && (d == "script" || strings.HasSuffix(d, "worker")) {
		http.NotFound(w, r)
		return
	}
	id, m := r.PathValue("id"), pathInt(r, "n")
	session, ok := s.fileKeys.open(id, m, r.PathValue("key"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	// The key says that its viewer could see these files once. Now, too?
	// (Not resolveView: a page that stays open while a new version comes out
	// still loads its own files.)
	fail := func(err error) {
		if errors.Is(err, errNotFound) {
			http.NotFound(w, r)
		} else {
			unavailable(w, err)
		}
	}
	var u *User
	if session != "" {
		ss, err := s.st.sessionByHash(session)
		if err == nil {
			u = ss.User
		} else if !errors.Is(err, errNotFound) { // (it ended: they are a visitor now)
			fail(err)
			return
		}
	}
	a, err := s.st.artifact(id)
	if err != nil {
		fail(err)
		return
	}
	acc := s.st.accessFor(a, u)
	if acc.Level < lvEdit { // who may edit sees every version (resolveView)
		if ok, err = s.st.filesShown(id, m, acc.Pinned); err != nil {
			fail(err)
			return
		}
	}
	if acc.Level == lvNone || !ok {
		http.NotFound(w, r)
		return
	}
	f, err := s.st.pageFile(id, m, name)
	if err != nil {
		fail(err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.Type)
	h.Set("X-Content-Type-Options", "nosniff")
	// A file is never a page of this site: opened by itself, it is saved.
	h.Set("Content-Disposition", "attachment")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Referrer-Policy", "no-referrer") // the URL has the key
	h.Set("ETag", `"`+f.hash[:24]+`"`)      // (the list of files at m never changes: nor does what this URL gives)
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	b := &blob{db: s.st.db, aid: id, f: f}
	http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(b, 0, int64(f.Size)))
	if b.err != nil { // the headers are out: only a broken connection says that this isn't all, so that nobody keeps it
		log.Printf("file %s of %s: %v", name, id, b.err)
		panic(http.ErrAbortHandler)
	}
}

// ---- what the tools do with files ----

// opFiles makes a new version of a page that differs only in its files (and
// title and description, if given).
func (s *Server) opFiles(p *Principal, ref string, base int, c *fileChange, title, desc *string) (*Artifact, error) {
	same := func(_ *Artifact, html string) (string, error) { return html, nil }
	return s.opChange(p, ref, base, same, title, desc, s.putFiles(c))
}

// opEditFile is opEdit on a text file of a page.
func (s *Server) opEditFile(p *Principal, ref string, base int, name string, edits []Edit, title *string) (*Artifact, error) {
	c := &fileChange{put: map[string][]byte{}}
	return s.opChange(p, ref, base, func(a *Artifact, html string) (string, error) {
		text, size, err := s.fileText(a, a.Head, name, s.cfg.MaxVersionBytes)
		if err != nil {
			return "", err
		}
		if size > s.cfg.MaxVersionBytes {
			return "", oerr("too_large", "%s is over %d bytes: replace it with upload", name, s.cfg.MaxVersionBytes)
		}
		text, err = applyEdits(text, edits)
		c.put[name] = []byte(text)
		return html, err
	}, title, nil, s.putFiles(c))
}

// fileText is a text file of version n of page a, up to limit bytes, and
// its whole size.
func (s *Server) fileText(a *Artifact, n int, name string, limit int) (text string, size int, err error) {
	b, size, err := s.st.fileBytes(a.ID, n, name, limit)
	if errors.Is(err, errNotFound) {
		return "", 0, oerr("not_found", "%s has no file %q at version %d: read without path lists its files", a.ID, name, n)
	}
	if err != nil {
		return "", 0, err
	}
	if size > len(b) { // not half a character at the end
		for len(b) > 0 && !utf8.RuneStart(b[len(b)-1]) {
			b = b[:len(b)-1]
		}
		b = b[:max(len(b)-1, 0)]
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return "", 0, oerr("invalid_argument", "%s is not a text file (%s, %d bytes): replace it with upload", name, fileType(name), size)
	}
	return string(b), size, nil
}

const filesNote = "The page loads its files by relative path. read (id, path) shows a text one, edit (id, base_version, path, edits) changes it, upload (id, base_version, files, remove) adds, replaces or removes files."

// listFiles adds the files version n of page a has to a tool's result.
func (s *Server) listFiles(a *Artifact, n int, out map[string]any) error {
	if a.Kind != kindHTML {
		return nil
	}
	fs, err := pageFiles(s.st.db, a.ID, n)
	if len(fs) > 0 {
		out["files"], out["files_note"] = fs, filesNote
	}
	return err
}
