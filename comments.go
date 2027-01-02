package main

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Comments let people discuss a document in its margin. A thread starts on
// a span of the text and holds the replies under it.
//
// A thread is pinned to the version it was written on and to its span of that
// version's markdown. Neither ever changes. To show it on a later version,
// the span is carried through the deltas between versions (anchor.go), and
// the markdown is then found on the page (doctext.go). docs/src/internals/comments.md has
// the model and what it guarantees.
//
// On a live document a thread is pinned to its words' first and last
// character instead (A, B): characters keep their ids for good, so the
// thread follows its words as people edit, with no versions involved. The
// editor places it (web/live.js); docs/src/internals/live-comments.md has the details.
//
// Both kinds of document have them: web/comments.js draws them, and the
// shell carries them between it and this API.
//
// On an html page a thread is on an element: its id is in the page, in the
// element's data-vitrine-comment (htmlanchor.go). The shell draws those
// threads itself, in a side panel: the page's own scripts run in its frame.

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
	A         string `json:"a,omitempty"`        // on a live document (Version 0): the words' first and last character; on a page: see pathRE
	B         string `json:"b,omitempty"`        // on a page: the data-vitrine-key of the item it is on, which the page's script draws
	Flow      string `json:"flow,omitempty"`     // on a live text of a page (flows.go): its name; A and B are then as on a live document
	At        *int   `json:"at,omitempty"`       // on an html page: the ordinal of its element in the version asked about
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
	c.quote, c.src_start, c.src_end, c.anchor_a, c.anchor_b, c.flow, c.resolved_at, c.edited_at, c.created_at`

func scanComment(sc interface{ Scan(...any) error }) (Comment, error) {
	var c Comment
	var name, email string
	err := sc.Scan(&c.ID, &c.Parent, &c.AuthorID, &name, &email, &c.Body, &c.Version, &c.Quote, &c.Start, &c.End, &c.A, &c.B, &c.Flow, &c.Resolved, &c.Edited, &c.CreatedAt)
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
	if c.ID == "" {
		c.ID = newCommentID()
	}
	c.CreatedAt = now()
	_, err := s.db.Exec(`INSERT INTO comments(id, artifact_id, parent_id, author_id, body, version, quote, src_start, src_end, anchor_a, anchor_b, flow, resolved_at, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,0,?)`, c.ID, aid, c.Parent, c.AuthorID, c.Body, c.Version, c.Quote, c.Start, c.End, c.A, c.B, c.Flow, c.CreatedAt)
	return err
}

// newCommentID: ids sort in the order comments were made, even within a
// second. They are plain enough to go in an html attribute's value as they are.
func newCommentID() string {
	return "c_" + strconv.FormatInt(time.Now().UnixNano(), 36) + randID(3)
}

// onlyAnchors: did every version after from, up to to, only add a thread's
// id to an element, or change the words of the page's flows (which are not
// in its HTML)? Then the elements' ordinals in from are still right.
func (s *Store) onlyAnchors(aid string, from, to int) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM versions WHERE artifact_id=? AND n>? AND n<=? AND (note=? OR length(html)=0)`, aid, from, to, anchorNote).Scan(&n)
	return n == to-from, err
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
	if !isDoc(a.Kind) && a.Kind != kindHTML || !mayComment(acc) {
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
	// a thread written on a later version is not about this one
	cs, later := []Comment{}, map[string]bool{}
	for _, c := range all {
		if c.Parent == "" && c.Version > n {
			later[c.ID] = true
		} else if !later[c.Parent] {
			cs = append(cs, c)
		}
	}
	if a.Kind == kindHTML {
		els, err := s.st.pageAnchors(a.ID, n)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		for i := range cs {
			if at, ok := els[cs[i].ID]; ok && cs[i].Parent == "" && cs[i].Flow == "" { // (a page may name one on its words: their quote is not for its scripts)
				cs[i].At = &at
			} else {
				cs[i].Gone = cs[i].Parent == ""
			}
		}
		if err := s.placeInFlows(a, acc, cs); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	} else if err := s.st.placeAll(a.ID, n, cs); err != nil {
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
		A       string `json:"a"` // on a live document, in place of version, start, end and quote; on a page, see Comment.A
		B       string `json:"b"`
		At      *int   `json:"at"`   // on an html page, in place of start and end: the element's ordinal in version
		Flow    string `json:"flow"` // or on words of this live text of it, with A and B as on a live document, and quote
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
	if c.Parent == "" && a.Kind == kindHTML && req.Flow == "" {
		if req.At == nil {
			writeJSON(w, 400, map[string]string{"error": "pick an element of the page to comment on"})
			return
		}
		if len(req.A) > 1000 || req.A != "" && !pathRE.MatchString(req.A) {
			writeJSON(w, 400, map[string]string{"error": "bad element path"})
			return
		}
		if len(req.B) > 200 || strings.ContainsFunc(req.B, unicode.IsControl) {
			writeJSON(w, 400, map[string]string{"error": "bad data-vitrine-key: up to 200 bytes of text"})
			return
		}
		c.A, c.B = req.A, req.B
		if !s.anchorHTML(w, ss, a, c, req.Version, *req.At, req.Quote) {
			return
		}
	} else if c.Parent == "" && (a.Kind == kindLive || a.Kind == kindHTML) {
		if a.Kind == kindLive {
			req.Flow = ""
		} else if err := s.flowFor(a, acc, a.Head, req.Flow); err != nil {
			writeJSON(w, 404, map[string]string{"error": "the page has no such text any more"})
			return
		}
		// The editor sends the words' first and last character. They are the
		// server's once the editor's edits are: it sends them after those.
		la, ok := parseLID(req.A)
		lb, ok2 := parseLID(req.B)
		if !ok || !ok2 {
			writeJSON(w, 400, map[string]string{"error": "select up to 10000 characters of the document to comment on"})
			return
		}
		d, err := s.liveLock(flowKey(a.ID, req.Flow))
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		q, ok := d.m.span(la, lb)
		ok = ok && d.m.visibleChar(la) && d.m.visibleChar(lb)
		d.mu.Unlock()
		if !ok || req.Flow != "" && s.flowNow(a.ID, acc, req.Flow) != nil {
			writeJSON(w, 409, map[string]string{"error": "that text changed meanwhile; select it again"})
			return
		}
		if utf8.RuneCountInString(q) > maxCommentChars {
			writeJSON(w, 400, map[string]string{"error": "select up to 10000 characters of the document to comment on"})
			return
		}
		// what the person was shown as the words came from the page, whose scripts may have made it up
		if a.Kind == kindHTML && q != req.Quote {
			writeJSON(w, 409, map[string]string{"error": "The words picked are other ones now: look at them again, then send.", "quote": q})
			return
		}
		c.Version, c.A, c.B, c.Quote, c.Flow = 0, la.String(), lb.String(), q, req.Flow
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

// Threads on pages, per page and per person: tokens a second, and at most;
// a thread takes 1 + its page's MiB. About 180 small threads an hour, or 10
// on a 16 MiB page.
const anchorRate, anchorBurst = 0.05, 40.0

// anchorHTML writes thread c's id into element at of an html page, as a new
// version, for a thread written on version v; false after answering with an
// error. The thread is then on the new version. at is the element's ordinal
// in v: versions since that only added threads keep it right. Anything else
// may have moved the element: the reader picks again.
func (s *Server) anchorHTML(w http.ResponseWriter, ss *Session, a *Artifact, c *Comment, v, at int, quote string) bool {
	quote = strings.TrimSpace(wsRE.ReplaceAllString(noNUL(quote), " "))
	if r := []rune(quote); len(r) > maxQuote {
		quote = string(r[:maxQuote]) + "…"
	}
	c.ID, c.Quote = newCommentID(), quote
	// Each thread stores the whole page again: commenters may not fill the
	// store with them, on one page or across many. Before the lock, so a
	// refused one costs nobody a wait.
	var size int
	if err := s.st.db.QueryRow(`SELECT size FROM versions WHERE artifact_id=? AND n=?`, a.ID, a.Head).Scan(&size); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return false
	}
	cost := min(1+float64(size)/(1<<20), anchorBurst)
	// the person's first: one out of tokens must not use up the page's for everyone
	if !s.allowN("anchors:"+ss.User.ID, anchorRate, anchorBurst, cost) || !s.allowN("anchor:"+a.ID, anchorRate, anchorBurst, cost) {
		writeJSON(w, 429, map[string]string{"error": "too many comments on pages, wait a little"})
		return false
	}
	// ponytail: one lock for every page, and one replica; per page, and a
	// retry on the version conflict across replicas, if that ever queues
	s.anchorMu.Lock()
	defer s.anchorMu.Unlock()
	na, err := s.st.artifact(a.ID) // as it is now: threads may have gone in while this one waited
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "not_found"})
		return false
	}
	*a = *na
	for try := 0; ; try++ {
		if v < 1 || v > a.Head || at < 0 {
			writeJSON(w, 400, map[string]string{"error": "pick an element of the page to comment on"})
			return false
		}
		if ok, err := s.st.onlyAnchors(a.ID, v, a.Head); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return false
		} else if !ok {
			writeJSON(w, 409, map[string]string{"error": "the page changed meanwhile; pick the element again"})
			return false
		}
		src, err := s.st.versionHTML(a.ID, a.Head)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return false
		}
		html, err := anchorThread(src, at, c.ID)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return false
		}
		if len(html) > s.cfg.MaxVersionBytes { // else the agent's next edit would be refused, for this
			writeJSON(w, 409, map[string]string{"error": "the page is as big as a page may be: it takes no more comments"})
			return false
		}
		na, err := s.writeHTML(a, a.Head, html, nil, nil, "user:"+ss.User.Email, anchorNote)
		if err == errConflict && try < 5 { // an agent's write came first: see whether it moved anything
			*a = *na
			continue
		}
		if err == errConflict {
			writeJSON(w, 409, map[string]string{"error": "the page is changing; pick the element again"})
			return false
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return false
		}
		*a = *na
		c.Version, c.At = na.Head, &at
		s.hub.headChanged(na, true)
		return true
	}
}

// pageTags is what vitrine reads from the tags of a page.
type pageTags struct {
	threads map[string]int // which element holds each thread (threadElements)
	flows   []string       // the live texts it has a place for (flowsIn)
}

// pageTags reads the tags of version n of page aid. Versions never change,
// and a new thread has every viewer ask at once: the last few are kept.
// ponytail: emptied when full; an LRU if they ever miss
func (s *Store) pageTags(aid string, n int) (pageTags, error) {
	v, err := htmlVersion(s.db, aid, n) // the same for every version that changed only words
	if err != nil {
		return pageTags{}, err
	}
	k := aid + "/" + strconv.Itoa(v)
	s.tagsMu.Lock()
	t, ok := s.tags[k]
	s.tagsMu.Unlock()
	if ok {
		return t, nil
	}
	src, err := s.versionHTML(aid, v)
	if err != nil {
		return pageTags{}, err
	}
	t = pageTags{threadElements(src), flowsIn(src)}
	s.tagsMu.Lock()
	defer s.tagsMu.Unlock()
	if s.tags == nil || len(s.tags) >= 64 {
		s.tags = map[string]pageTags{}
	}
	s.tags[k] = t
	return t, nil
}

func (s *Store) pageAnchors(aid string, n int) (map[string]int, error) {
	t, err := s.pageTags(aid, n)
	return t.threads, err
}

// warnDropped tells the agent that wrote the head of page a which open
// threads it took off the page, if any: they show as gone from then on.
func (s *Server) warnDropped(a *Artifact, out map[string]any) {
	if a.Kind != kindHTML || a.Head < 2 {
		return
	}
	cs, err := s.st.comments(a.ID)
	if err != nil || !slices.ContainsFunc(cs, func(c Comment) bool { return c.Parent == "" && c.Resolved == 0 }) {
		return
	}
	was, err := s.st.pageAnchors(a.ID, a.Head-1)
	if err != nil {
		return
	}
	now, err := s.st.pageAnchors(a.ID, a.Head)
	if err != nil {
		return
	}
	var gone []string
	for _, c := range cs {
		_, before := was[c.ID]
		_, after := now[c.ID]
		if c.Parent == "" && c.Flow == "" && c.Resolved == 0 && before && !after {
			gone = append(gone, c.ID)
		}
	}
	if len(gone) > 0 {
		out["warning"] = "This version took open comment threads off the page: " + strings.Join(gone, ", ") +
			". People now see them as no longer in the page. If the content they are about is still there, put each id back in the data-vitrine-comment attribute of the element that shows it (edit, with the new version as base_version)."
	}
}

// placeInFlows says which threads on the live texts of page a are on words
// that changed or are gone (their text has no place on the page: gone too).
func (s *Server) placeInFlows(a *Artifact, acc Access, cs []Comment) error {
	var tags pageTags
	models := map[string]*LModel{}
	for i := range cs {
		c := &cs[i]
		if c.Flow == "" || c.Parent != "" {
			continue
		}
		m, ok := models[c.Flow]
		if !ok {
			if tags.flows == nil {
				var err error
				if tags, err = s.st.pageTags(a.ID, a.Head); err != nil {
					return err
				}
			}
			if slices.Contains(tags.flows, c.Flow) {
				d, err := s.liveLock(flowKey(a.ID, c.Flow))
				if err != nil {
					return err
				}
				m = d.m.clone()
				d.mu.Unlock()
				if s.flowNow(a.ID, acc, c.Flow) != nil {
					m = nil
				}
			}
			models[c.Flow] = m // nil: no place
		}
		c.Gone, c.Changed = true, false
		if m == nil && acc.Level < lvEdit {
			c.Quote = "" // its words are for editors only now
		}
		la, ok := parseLID(c.A)
		lb, ok2 := parseLID(c.B)
		if m != nil && ok && ok2 {
			q, _ := m.span(la, lb)
			c.Gone, c.Changed = q == "", q != "" && q != c.Quote
		}
	}
	return nil
}

// agentThread is an open thread, as an agent reads it.
type agentThread struct {
	ID        string         `json:"id"`                   // on a page: in the data-vitrine-comment of the element it is on
	Flow      string         `json:"flow,omitempty"`       // on a page, or: it is on words of this live text of it
	Block     string         `json:"block,omitempty"`      // in a live document or text: the block its words begin in
	LastBlock string         `json:"last_block,omitempty"` // and the one they end in, if that is another
	Line      int            `json:"line,omitempty"`       // in a markdown document: the line of the markdown its words begin on, from 1
	Words     string         `json:"words,omitempty"`      // the words it was written on
	Changed   bool           `json:"changed,omitempty"`    // they read otherwise now
	Now       string         `json:"now,omitempty"`        // changed, in a document: how they read now (the first maxQuote characters)
	Element   string         `json:"element,omitempty"`
	Key       string         `json:"key,omitempty"`    // it is on the item the page's script draws with this data-vitrine-key
	Inside    string         `json:"inside,omitempty"` // it is on an element the page's script made in that one: this CSS selector from it
	Comments  []agentComment `json:"comments"`
	pos       int            // where it is in its document, page or flow: what they are listed by
}

type agentComment struct {
	Author string `json:"author"`
	Body   string `json:"body"`
	At     int64  `json:"created_at"`
}

// isOpen: c starts a thread that is not resolved.
func isOpen(c Comment) bool { return c.Parent == "" && c.Resolved == 0 }

// agentThreads lists the open threads of cs that place finds a place for
// (nil: it has none), with their replies, in the order they are in the text.
func agentThreads(cs []Comment, place func(c Comment) *agentThread) []agentThread {
	by := map[string]*agentThread{}
	var ts []*agentThread
	for _, c := range cs {
		if !isOpen(c) {
			continue
		}
		if t := place(c); t != nil {
			t.ID = c.ID
			by[c.ID], ts = t, append(ts, t)
		}
	}
	for _, c := range cs {
		if t := by[cmp.Or(c.Parent, c.ID)]; t != nil {
			t.Comments = append(t.Comments, agentComment{c.Author, c.Body, c.CreatedAt})
		}
	}
	slices.SortStableFunc(ts, func(a, b *agentThread) int {
		return cmp.Or(cmp.Compare(a.Flow, b.Flow), cmp.Compare(a.pos, b.pos))
	})
	out := make([]agentThread, len(ts))
	for i, t := range ts {
		out[i] = *t
	}
	return out
}

// reads says what the words of t are now.
func (t *agentThread) reads(now string) {
	if t.Changed = now != t.Words; !t.Changed {
		return
	}
	if r := []rune(now); len(r) > maxQuote {
		now = string(r[:maxQuote]) + "…"
	}
	t.Now = now
}

// pageThreads lists the open threads on version n of page a: on its elements,
// in the order they are in the page, then on its live texts as they are now.
func (s *Server) pageThreads(a *Artifact, acc Access, n int) ([]agentThread, error) {
	cs, err := s.st.comments(a.ID)
	if err != nil {
		return nil, err
	}
	els, err := s.st.pageAnchors(a.ID, n)
	if err != nil {
		return nil, err
	}
	if err := s.placeInFlows(a, acc, cs); err != nil {
		return nil, err
	}
	return agentThreads(cs, func(c Comment) *agentThread {
		if at, ok := els[c.ID]; ok && c.Flow == "" {
			return &agentThread{Element: c.Quote, Key: c.B, Inside: c.A, pos: at}
		} else if c.Flow != "" && !c.Gone {
			return &agentThread{Flow: c.Flow, Words: c.Quote, Changed: c.Changed}
		}
		return nil
	}), nil
}

// docThreads lists the open threads on version n of a markdown document,
// whose markdown is src. Those whose words are gone from it are left out, as
// are those written on a later version.
func (s *Server) docThreads(a *Artifact, n int, src string) ([]agentThread, error) {
	all, err := s.st.comments(a.ID)
	if err != nil {
		return nil, err
	}
	var cs []Comment // the replies too: agentThreads drops those of no thread here
	open := false
	for _, c := range all {
		if c.Parent != "" || isOpen(c) && c.Version <= n {
			cs, open = append(cs, c), open || c.Parent == ""
		}
	}
	if !open { // nothing to render the document for
		return nil, nil
	}
	if err := s.st.placeAll(a.ID, n, cs); err != nil {
		return nil, err
	}
	page, err := s.st.page(a.ID, n)
	if err != nil {
		return nil, err
	}
	return agentThreads(cs, func(c Comment) *agentThread {
		if c.Gone {
			return nil
		}
		t := &agentThread{Words: c.Quote, pos: c.Span[0]}
		t.reads(string(utf16.Decode(page.text[c.Span[0]:c.Span[1]])))
		if from, _, ok := page.source(c.Span[0], c.Span[1]); ok {
			t.Line = 1 + strings.Count(src[:from], "\n")
		}
		return t
	}), nil
}

// liveThreads lists the open threads of cs on live text m, whose blocks are
// bs: those with words in a block that shown has (nil: in any). Those whose
// words are all deleted are left out.
func liveThreads(m *LModel, bs []lblock, cs []Comment, shown map[int]bool) []agentThread {
	var ends [][2]lid
	idx := map[string]int{} // thread id: its place in ends
	for _, c := range cs {
		a, ok := parseLID(c.A)
		b, ok2 := parseLID(c.B)
		if isOpen(c) && ok && ok2 {
			idx[c.ID] = len(ends)
			ends = append(ends, [2]lid{a, b})
		}
	}
	if len(ends) == 0 {
		return nil
	}
	ends = m.visibleEnds(ends)
	type place struct{ block, pos int }
	at := map[lid]place{}
	for _, e := range ends {
		at[e[0]], at[e[1]] = place{}, place{}
	}
	pos := 0
	for i := range bs {
		for _, ch := range bs[i].chars {
			if _, ok := at[ch.id]; ok {
				at[ch.id] = place{i, pos}
			}
			pos++
		}
	}
	return agentThreads(cs, func(c Comment) *agentThread {
		i, ok := idx[c.ID]
		if !ok || ends[i] == ([2]lid{}) {
			return nil
		}
		first, last := at[ends[i][0]], at[ends[i][1]]
		if shown != nil {
			in := false
			for b := first.block; b <= last.block && !in; b++ {
				in = shown[b]
			}
			if !in {
				return nil
			}
		}
		t := &agentThread{Flow: c.Flow, Block: bs[first.block].id.String(), Words: c.Quote, pos: first.pos}
		if last.block != first.block {
			t.LastBlock = bs[last.block].id.String()
		}
		now, _ := m.span(ends[i][0], ends[i][1])
		t.reads(now)
		return t
	})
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
