package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Comments let people discuss a document in its margin. A thread starts on
// a span of the text and holds the replies under it.
//
// A thread is pinned to the version it was written on and to its span of that
// version's markdown. Neither ever changes. To show it on a later version,
// the span is carried through the deltas between versions (anchor.go), and
// the markdown is then found on the page (doctext.go). docs/comments.md has
// the model and what it guarantees.
//
// On a live document a thread is pinned to its words' first and last
// character instead (A, B): characters keep their ids for good, so the
// thread follows its words as people edit, with no versions involved. The
// editor places it (web/live.js); docs/live.md has the details.
//
// Both kinds of document have them: web/comments.js draws them, and the
// shell carries them between it and this API.

type Comment struct {
	ID        string `json:"id"`
	Parent    string `json:"parent,omitempty"` // the thread's first comment; "" for that one
	AuthorID  string `json:"author_id"`
	Author    string `json:"author"` // display name
	Body      string `json:"body"`
	Version   int    `json:"version"`         // the version it was written on
	Quote     string `json:"quote,omitempty"` // the words it was written on, as the page showed them
	Start     int    `json:"-"`               // Start..End: the bytes of Version's markdown they came from
	End       int    `json:"-"`
	A         string `json:"a,omitempty"` // on a live document (Version 0): the words' first and last character
	B         string `json:"b,omitempty"`
	Resolved  int64  `json:"resolved,omitempty"` // when the thread was resolved; 0 = open
	Edited    int64  `json:"edited,omitempty"`   // when the body was last changed; 0 = never
	CreatedAt int64  `json:"created_at"`
	// where the thread is on the page of the version the reader asked about
	// (UTF-16 offsets of its text). Gone: its words are, and Span is empty,
	// at the place they were.
	Span    *[2]int `json:"span,omitempty"`
	Gone    bool    `json:"gone,omitempty"`
	Changed bool    `json:"changed,omitempty"` // the words there are not Quote any more
}

// mayComment: comments are a conversation among the people working on a
// document, so they need a signed-in interactor or more ("Commenter" in the
// share dialog), on the live document: a share pinned to a version is a
// frozen copy, and comments quote text from later versions.
func mayComment(acc Access) bool {
	return acc.User != nil && acc.Level >= lvInteract && acc.Pinned == 0
}

const (
	maxCommentChars = 10000
	commentGrace    = 15 * 60 // seconds a version takes comments from non-editors after a newer one came
)

// ---- store ----

const commentCols = `c.id, c.parent_id, c.author_id, COALESCE(u.name, ''), COALESCE(u.email, ''), c.body, c.version,
	c.quote, c.src_start, c.src_end, c.anchor_a, c.anchor_b, c.resolved_at, c.edited_at, c.created_at`

func scanComment(sc interface{ Scan(...any) error }) (Comment, error) {
	var c Comment
	var name, email string
	err := sc.Scan(&c.ID, &c.Parent, &c.AuthorID, &name, &email, &c.Body, &c.Version, &c.Quote, &c.Start, &c.End, &c.A, &c.B, &c.Resolved, &c.Edited, &c.CreatedAt)
	c.Author = (&User{Name: name, Email: email}).DisplayName()
	return c, err
}

// comments lists every comment on an artifact, oldest first: threads and
// their replies, resolved ones included.
func (s *Store) comments(aid string) ([]Comment, error) {
	rows, err := s.db.Query(`SELECT `+commentCols+` FROM comments c LEFT JOIN users u ON u.id=c.author_id
		WHERE c.artifact_id=? ORDER BY c.id`, aid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Comment{}
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) comment(aid, id string) (*Comment, error) {
	c, err := scanComment(s.db.QueryRow(`SELECT `+commentCols+` FROM comments c LEFT JOIN users u ON u.id=c.author_id
		WHERE c.artifact_id=? AND c.id=?`, aid, id))
	if err == sql.ErrNoRows {
		return nil, errNotFound
	}
	return &c, err
}

// addComment stores c, filling in its id and time. A reply's parent must be
// a thread (not another reply) on the same artifact.
func (s *Store) addComment(aid string, c *Comment) error {
	if c.Parent != "" {
		// ponytail: a reply racing its thread's deletion can outlive it; it is never shown, and goes with the artifact
		var p string
		if err := s.db.QueryRow(`SELECT parent_id FROM comments WHERE artifact_id=? AND id=?`, aid, c.Parent).Scan(&p); err == sql.ErrNoRows || err == nil && p != "" {
			return errNotFound
		} else if err != nil {
			return err
		}
	}
	// ids sort in the order comments were made, even within a second
	c.ID, c.CreatedAt = "c_"+strconv.FormatInt(time.Now().UnixNano(), 36)+randID(3), now()
	_, err := s.db.Exec(`INSERT INTO comments(id, artifact_id, parent_id, author_id, body, version, quote, src_start, src_end, anchor_a, anchor_b, resolved_at, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,0,?)`, c.ID, aid, c.Parent, c.AuthorID, c.Body, c.Version, c.Quote, c.Start, c.End, c.A, c.B, c.CreatedAt)
	return err
}

// resolveComment resolves a thread, or opens it again.
func (s *Store) resolveComment(aid, id string, resolved bool) error {
	var at int64
	if resolved {
		at = now()
	}
	res, err := s.db.Exec(`UPDATE comments SET resolved_at=? WHERE artifact_id=? AND id=? AND parent_id=''`, at, aid, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return nil
}

// editComment changes a comment's words.
func (s *Store) editComment(aid, id, body string) (int64, error) {
	at := now()
	res, err := s.db.Exec(`UPDATE comments SET body=?, edited_at=? WHERE artifact_id=? AND id=?`, body, at, aid, id)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, errNotFound
	}
	return at, nil
}

// deleteComment deletes a reply, or a thread with its replies.
func (s *Store) deleteComment(aid, id string) error {
	res, err := s.db.Exec(`DELETE FROM comments WHERE artifact_id=? AND (id=? OR parent_id=?)`, aid, id, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return nil
}

// deltas returns how each version after from, up to to, became itself
// (deltas()[0] is version from+1's). Each is worked out the first time it is
// needed and then kept. From then on it is part of the history: a better
// diffSource later changes nothing already worked out.
func (s *Store) deltas(aid string, from, to int) ([]delta, error) {
	out, have, err := s.storedDeltas(aid, from, to)
	if err != nil || !slices.Contains(have, false) {
		return out, err
	}
	// Viewers ask for a new version's comments all at once: one works its
	// delta out, the others then read it.
	s.workMu.Lock()
	defer s.workMu.Unlock()
	if out, have, err = s.storedDeltas(aid, from, to); err != nil {
		return nil, err
	}
	var prev string // version v-1's source, once read
	for v := from + 1; v <= to; v++ {
		if have[v-from-1] {
			prev = ""
			continue
		}
		var err error
		if prev == "" {
			if prev, err = s.versionHTML(aid, v-1); err != nil {
				return nil, err
			}
		}
		next, err := s.versionHTML(aid, v)
		if err != nil {
			return nil, err
		}
		out[v-from-1] = diffSource(prev, next)
		data, _ := json.Marshal(out[v-from-1])
		if _, err := s.db.Exec(`INSERT INTO deltas(artifact_id, version, data) VALUES(?,?,?) ON CONFLICT(artifact_id, version) DO NOTHING`, aid, v, string(data)); err != nil {
			return nil, err
		}
		prev = next
	}
	// another server may have stored some first: theirs are the history
	stored, have, err := s.storedDeltas(aid, from, to)
	if err != nil {
		return nil, err
	}
	for i := range have {
		if have[i] {
			out[i] = stored[i]
		}
	}
	return out, nil
}

// storedDeltas reads the deltas of versions from+1..to that are kept; have[i]: out[i] is one.
func (s *Store) storedDeltas(aid string, from, to int) (out []delta, have []bool, err error) {
	out, have = make([]delta, max(to-from, 0)), make([]bool, max(to-from, 0))
	rows, err := s.db.Query(`SELECT version, data FROM deltas WHERE artifact_id=? AND version>? AND version<=?`, aid, from, to)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v int
		var data string
		if err := rows.Scan(&v, &data); err != nil {
			return nil, nil, err
		}
		if json.Unmarshal([]byte(data), &out[v-from-1]) == nil {
			have[v-from-1] = true
		}
	}
	return out, have, rows.Err()
}

// replacedAt is when version n stopped being the latest: when n+1 was written.
func (s *Store) replacedAt(aid string, n int) (int64, error) {
	var t int64
	err := s.db.QueryRow(`SELECT created_at FROM versions WHERE artifact_id=? AND n=?`, aid, n+1).Scan(&t)
	return t, err
}

// page is version n's page text and where it came from. Versions never
// change, and a new comment has every viewer ask for the same one at once:
// one works it out, the others then read it, and the last few are kept.
// ponytail: one lock for every document's work, and the kept pages emptied
// when full; per document and an LRU if they ever queue or miss
func (s *Store) page(aid string, n int) (docMap, error) {
	k := aid + "/" + strconv.Itoa(n)
	kept := func() (docMap, bool) {
		s.pagesMu.Lock()
		defer s.pagesMu.Unlock()
		m, ok := s.pages[k]
		return m, ok
	}
	if m, ok := kept(); ok {
		return m, nil
	}
	s.workMu.Lock()
	defer s.workMu.Unlock()
	if m, ok := kept(); ok {
		return m, nil
	}
	src, err := s.versionHTML(aid, n)
	if err != nil {
		return docMap{}, err
	}
	m := textMap(src)
	const keep = 4 << 20 // characters of page kept, about 18 bytes each
	s.pagesMu.Lock()
	defer s.pagesMu.Unlock()
	if s.pages == nil || s.pagesSize+len(m.text) > keep {
		s.pages, s.pagesSize = map[string]docMap{}, 0
	}
	if len(m.text) <= keep {
		s.pages[k], s.pagesSize = m, s.pagesSize+len(m.text)
	}
	return m, nil
}

// placeAll sets where each thread written on version n or before is on version n's page.
func (s *Store) placeAll(aid string, n int, cs []Comment) error {
	page, err := s.page(aid, n)
	if err != nil {
		return err
	}
	first := n
	for _, c := range cs {
		if c.Parent == "" {
			first = min(first, c.Version)
		}
	}
	ds, err := s.deltas(aid, first, n)
	if err != nil {
		return err
	}
	for i := range cs {
		c := &cs[i]
		if c.Parent != "" || c.Version > n {
			continue
		}
		a, b := c.Start, c.End
		for v := c.Version + 1; v <= n; v++ {
			a, b = ds[v-first-1].span(a, b)
		}
		s, e, ok := page.span(a, b)
		c.Span, c.Gone = &[2]int{s, e}, !ok
		c.Changed = ok && string(utf16.Decode(page.text[s:e])) != c.Quote
	}
	return nil
}

// ---- UI API ----

// commentTarget loads the artifact of a comment call, for a caller who may comment on it.
func (s *Server) commentTarget(w http.ResponseWriter, r *http.Request) (*Session, *Artifact, Access) {
	ss, a, acc := s.loadForAPI(w, r, lvInteract)
	if a == nil {
		return nil, nil, acc
	}
	if !isDoc(a.Kind) || !mayComment(acc) {
		writeJSON(w, 403, map[string]string{"error": "not_permitted"})
		return nil, nil, acc
	}
	return ss, a, acc
}

// oldVersionOK: may the caller use version n for comments? An older version
// is fine for a while: the page may have been showing it while a new one
// came out. Only editors may read old versions, so for others not for long:
// whether a quote matches, or where threads are, tells what a version said.
func (s *Server) oldVersionOK(a *Artifact, acc Access, n int) bool {
	if n == a.Head || acc.Level >= lvEdit {
		return true
	}
	t, err := s.st.replacedAt(a.ID, n)
	return err == nil && now()-t <= commentGrace
}

// apiComments lists the comments on version ?v= (default: the latest), each
// thread placed on its page.
func (s *Server) apiComments(w http.ResponseWriter, r *http.Request) {
	_, a, acc := s.commentTarget(w, r)
	if a == nil {
		return
	}
	if a.Kind == kindLive { // the editor places them itself, in the document as it is
		cs, err := s.st.comments(a.ID)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"version": 0, "comments": cs})
		return
	}
	n := a.Head
	if v := r.URL.Query().Get("v"); v != "" {
		if n, _ = strconv.Atoi(v); n < 1 || n > a.Head {
			writeJSON(w, 404, map[string]string{"error": "no such version"})
			return
		}
		if !s.oldVersionOK(a, acc, n) {
			writeJSON(w, 409, map[string]string{"error": "there is a newer version of this document"})
			return
		}
	}
	all, err := s.st.comments(a.ID)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	// a thread written on a later version is not about this one's text
	cs, later := []Comment{}, map[string]bool{}
	for _, c := range all {
		if c.Parent == "" && c.Version > n {
			later[c.ID] = true
		} else if !later[c.Parent] {
			cs = append(cs, c)
		}
	}
	if err := s.st.placeAll(a.ID, n, cs); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"version": n, "comments": cs})
}

// apiCommentAdd starts a thread on text of a version, or replies to one (parent).
func (s *Server) apiCommentAdd(w http.ResponseWriter, r *http.Request) {
	ss, a, acc := s.commentTarget(w, r)
	if a == nil {
		return
	}
	var req struct {
		Body    string `json:"body"`
		Parent  string `json:"parent"`
		Version int    `json:"version"`
		Start   int    `json:"start"`
		End     int    `json:"end"`
		Quote   string `json:"quote"`
		A       string `json:"a"` // on a live document, in place of version, start, end and quote
		B       string `json:"b"`
	}
	if err := readBody(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	c := &Comment{Parent: req.Parent, AuthorID: ss.User.ID, Author: ss.User.DisplayName(), Body: commentBody(w, req.Body), Version: a.Head}
	if c.Body == "" {
		return
	}
	if !s.allow("comment:"+ss.User.ID, 0.5, 20) { // before any work: a wrong quote costs a render too
		writeJSON(w, 429, map[string]string{"error": "too many comments, wait a little"})
		return
	}
	if c.Parent == "" && a.Kind == kindLive {
		// The editor sends the words' first and last character. They are the
		// server's once the editor's edits are: it sends them after those.
		la, ok := parseLID(req.A)
		lb, ok2 := parseLID(req.B)
		if !ok || !ok2 {
			writeJSON(w, 400, map[string]string{"error": "select up to 10000 characters of the document to comment on"})
			return
		}
		d, err := s.liveLock(a.ID)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		q, ok := d.m.span(la, lb)
		ok = ok && d.m.visibleChar(la) && d.m.visibleChar(lb)
		d.mu.Unlock()
		if !ok {
			writeJSON(w, 409, map[string]string{"error": "that text changed meanwhile; select it again"})
			return
		}
		if utf8.RuneCountInString(q) > maxCommentChars {
			writeJSON(w, 400, map[string]string{"error": "select up to 10000 characters of the document to comment on"})
			return
		}
		c.Version, c.A, c.B, c.Quote = 0, la.String(), lb.String(), q
	} else if c.Parent == "" {
		// The page sends the version it shows, where the words are in its text,
		// and the words. Page and server read the text alike, so the words must
		// be right there.
		if req.Version < 1 || req.Version > a.Head || req.Quote == "" || utf8.RuneCountInString(req.Quote) > maxCommentChars {
			writeJSON(w, 400, map[string]string{"error": "select up to 10000 characters of the document to comment on"})
			return
		}
		if !s.oldVersionOK(a, acc, req.Version) {
			writeJSON(w, 409, map[string]string{"error": "there is a newer version of this document; comment on that one"})
			return
		}
		page, err := s.st.page(a.ID, req.Version)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if req.Start < 0 || req.End > len(page.text) || req.Start >= req.End || string(utf16.Decode(page.text[req.Start:req.End])) != req.Quote {
			writeJSON(w, 400, map[string]string{"error": "that text is not in the document; select it again"})
			return
		}
		// the words as they will be shown: without what the renderer wrote at
		// either end (a footnote's number), and up to a footnote's text
		from, to, ok := page.source(req.Start, req.End)
		s, e, ok2 := page.span(from, to)
		if !ok || !ok2 {
			writeJSON(w, 400, map[string]string{"error": "that text can't take a comment; select some words"})
			return
		}
		c.Version, c.Start, c.End, c.Quote = req.Version, from, to, string(utf16.Decode(page.text[s:e]))
		c.Span = &[2]int{s, e}
	}
	if err := s.st.addComment(a.ID, c); err != nil {
		if err == errNotFound {
			writeJSON(w, 404, map[string]string{"error": "that thread is gone"})
		} else {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
		}
		return
	}
	s.hub.commentsChanged(a.ID)
	writeJSON(w, 200, map[string]any{"comment": c})
}

// commentBody is a comment's words as sent, trimmed; "" after answering 400 when there are none or too many.
func commentBody(w http.ResponseWriter, body string) string {
	b := strings.TrimSpace(noNUL(body))
	if b == "" || utf8.RuneCountInString(b) > maxCommentChars {
		writeJSON(w, 400, map[string]string{"error": "a comment needs 1 to 10000 characters"})
		return ""
	}
	return b
}

// commentMine loads the comment {cid} for a change only its author or an
// editor may make; mine: the caller wrote it.
func (s *Server) commentMine(w http.ResponseWriter, r *http.Request) (a *Artifact, c *Comment, mine bool) {
	ss, a, acc := s.commentTarget(w, r)
	if a == nil {
		return nil, nil, false
	}
	c, err := s.st.comment(a.ID, r.PathValue("cid"))
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "not_found"})
		return nil, nil, false
	}
	if mine = c.AuthorID == ss.User.ID; !mine && acc.Level < lvEdit {
		writeJSON(w, 403, map[string]string{"error": "not_permitted"})
		return nil, nil, false
	}
	if !s.allow("comment:"+ss.User.ID, 0.5, 20) { // each change has every viewer read the comments again
		writeJSON(w, 429, map[string]string{"error": "too many changes, wait a little"})
		return nil, nil, false
	}
	return a, c, mine
}

// apiCommentSet resolves a thread ({"resolved": true}) or opens it again
// (false), or changes a comment's words ({"body": "…"}), which only its
// author may: an editor may tidy up threads, not put words in people's mouths.
func (s *Server) apiCommentSet(w http.ResponseWriter, r *http.Request) {
	a, c, mine := s.commentMine(w, r)
	if a == nil {
		return
	}
	var req struct {
		Resolved *bool   `json:"resolved"`
		Body     *string `json:"body"`
	}
	if err := readBody(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	var err error
	switch {
	case req.Body != nil:
		if !mine {
			writeJSON(w, 403, map[string]string{"error": "only its author may change a comment"})
			return
		}
		if c.Body = commentBody(w, *req.Body); c.Body == "" {
			return
		}
		c.Edited, err = s.st.editComment(a.ID, c.ID, c.Body)
	case req.Resolved != nil:
		if c.Parent != "" {
			writeJSON(w, 400, map[string]string{"error": "resolve the thread, not a reply"})
			return
		}
		err = s.st.resolveComment(a.ID, c.ID, *req.Resolved)
	default:
		writeJSON(w, 400, map[string]string{"error": "nothing to change"})
		return
	}
	if err == errNotFound {
		writeJSON(w, 404, map[string]string{"error": "that comment is gone"})
		return
	} else if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.hub.commentsChanged(a.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "comment": c})
}

func (s *Server) apiCommentDelete(w http.ResponseWriter, r *http.Request) {
	a, c, _ := s.commentMine(w, r)
	if a == nil {
		return
	}
	if err := s.st.deleteComment(a.ID, c.ID); err != nil && err != errNotFound {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.hub.commentsChanged(a.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// commentsChanged tells the viewers who see a document's comments to fetch them again.
func (h *Hub) commentsChanged(aid string) {
	for _, c := range h.connsOf(aid) {
		c.mu.Lock()
		acc := c.acc
		c.mu.Unlock()
		if mayComment(acc) {
			c.push(map[string]any{"ev": "comments"})
		}
	}
}
