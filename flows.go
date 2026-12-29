package main

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

// Flows are live texts inside an html page. The page says where a text goes,
//
//	<live-text flow="story"></live-text>
//
// and the text itself is stored and edited like a live document (live.go),
// under the key "<artifact id>/<flow>" (ids have no slash). A page has as
// many as it names. Several elements with one name are boxes the same text
// runs through; that is the browser's work (web/flow.js). docs/src/internals/flows.md has
// the whole picture.
//
// A version of a page is its HTML and each flow's words, as markdown. A
// version that changed only words has no HTML of its own (an empty blob): it
// has the one of the version before it (versionHTML). The flows table has a
// flow's text at each version that changed it. A flow starts with the first
// version whose HTML names it, and is kept when a later one doesn't: it then
// shows nowhere, and only editors may read it.

const (
	flowTag     = "live-text"
	defaultFlow = "text" // a <live-text> without a name
	maxFlows    = 50     // on one page
	maxFlowsOld = 500    // and with those it had once, which are kept
)

var (
	flowRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,47}$`)
	hasFlows = regexp.MustCompile(`(?i)<live-text[\s/>]`)
)

// flowKey names a live text: an artifact's own (flow "", a live document), or a flow of a page.
func flowKey(aid, flow string) string {
	if flow == "" {
		return aid
	}
	return aid + "/" + flow
}

// flowsIn lists the flows the page src has a place for, in its order. One in
// a <template> counts: the page's scripts may make its boxes from there.
func flowsIn(src string) []string {
	if !hasFlows.MatchString(src) {
		return nil
	}
	var out []string
	startTags(src, func(_, _, _ int, t html.Token, _ bool) bool {
		if t.Data == flowTag {
			name, _ := attrOf(t.Attr, "flow")
			if name = cmp.Or(name, defaultFlow); !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		return true
	})
	return out
}

// checkFlows validates the flows page src names, and the first words a new
// one comes with (texts).
func (s *Server) checkFlows(src string, texts map[string]string) error {
	names := flowsIn(src)
	if len(names) > maxFlows {
		return oerr("invalid_argument", "a page may have at most %d flows; this has %d", maxFlows, len(names))
	}
	for n, md := range texts {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
		if strings.TrimSpace(md) == "" {
			continue
		}
		if err := s.checkContent(kindLive, md); err != nil {
			if oe, ok := err.(*opError); ok {
				oe.Msg = "flow " + n + ": " + oe.Msg
			}
			return err
		}
	}
	if len(names) > maxFlowsOld { // (a copy comes with the ones that have no place any more)
		return oerr("invalid_argument", "a page may have words for at most %d flows; this has %d", maxFlowsOld, len(names))
	}
	for _, n := range names {
		if !flowRE.MatchString(n) {
			return oerr("invalid_argument", "bad flow name %q: use 1 to 48 letters, digits, _ and -, the first a letter or digit", n)
		}
	}
	return nil
}

// ---- store ----

// flowNames lists every flow page aid has had a place for, by name.
func flowNames(q querier, aid string) ([]string, error) {
	rows, err := q.Query(`SELECT DISTINCT flow FROM flows WHERE artifact_id=? ORDER BY flow`, aid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// flowTexts gives the words of each flow page aid had at version n, as
// markdown. only: of just that one.
func flowTexts(q querier, aid string, n int, only ...string) (map[string]string, error) {
	which, args := "", []any{aid, n}
	if len(only) > 0 {
		which, args = " AND flow=?", append(args, only[0])
	}
	// (the newest version of each worked out once, not once for each row)
	rows, err := q.Query(`SELECT f.flow, f.data FROM
		(SELECT flow, MAX(version) AS v FROM flows WHERE artifact_id=? AND version<=?`+which+` GROUP BY flow) m
		JOIN flows f ON f.artifact_id=? AND f.flow=m.flow AND f.version=m.v`, append(args, aid)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name string
		var b []byte
		if err := rows.Scan(&name, &b); err != nil {
			return nil, err
		}
		md, err := gunz(b)
		if err != nil {
			return nil, err
		}
		out[name] = string(md)
	}
	return out, rows.Err()
}

// putFlows stores what page a's head, with the HTML src, changed in its
// flows: texts, and no words for each flow it is the first to name.
func putFlows(tx *Tx, a *Artifact, src string, texts map[string]string) error {
	put := map[string]string{}
	if names := flowsIn(src); len(names) > 0 {
		have, err := flowNames(tx, a.ID)
		if err != nil {
			return err
		}
		for _, n := range names {
			if !slices.Contains(have, n) {
				put[n] = ""
			}
		}
		if len(have)+len(put) > maxFlowsOld {
			return oerr("invalid_argument", "this page has had %d flows, and may not have more than %d in all: use the names of old ones again, or start a new page", len(have), maxFlowsOld)
		}
	}
	for n, md := range texts {
		put[n] = md
	}
	for n, md := range put {
		if _, err := tx.Exec(`INSERT INTO flows(artifact_id, flow, version, data) VALUES(?,?,?,?)`, a.ID, n, a.Head, gz([]byte(md))); err != nil {
			return err
		}
	}
	return nil
}

// searchText is what a search finds a's head by: src's text, and the words
// of the flows it has a place for.
func searchText(q querier, a *Artifact, src string) (string, error) {
	if a.Kind != kindHTML {
		return plainText(src), nil
	}
	names := flowsIn(src)
	if len(names) == 0 {
		return plainText(src), nil
	}
	var b strings.Builder
	for _, n := range names { // each by itself, so that a "<" in one can't reach the next; the words first, as a long body is cut
		if b.Len() > maxIndexed {
			return b.String(), nil
		}
		texts, err := flowTexts(q, a.ID, a.Head, n)
		if err != nil {
			return "", err
		}
		b.WriteString(plainText(texts[n]) + " ")
	}
	return b.String() + plainText(src), nil
}

// htmlVersion is the version whose HTML version n of a page has: n, or the
// newest before it that didn't change only words.
func htmlVersion(q querier, aid string, n int) (int, error) {
	var v int
	err := q.QueryRow(`SELECT COALESCE(MAX(n), 0) FROM versions WHERE artifact_id=? AND n<=? AND length(html)>0`, aid, n).Scan(&v)
	return v, err
}

// onlyWords: did every version of page aid after from, up to to, change only
// the words of its flows? Then its HTML is from's.
func onlyWords(q querier, aid string, from, to int) (bool, error) {
	v, err := htmlVersion(q, aid, to)
	return err == nil && v <= from, err
}

// flowStates are the words of version n of page aid as its boxes load them,
// for the flows named: each a document's state (LModel.state).
func (s *Store) flowStates(aid string, n int, names []string) (map[string][][]any, error) {
	texts, err := flowTexts(s.db, aid, n)
	if err != nil {
		return nil, err
	}
	out := map[string][][]any{}
	for _, name := range names {
		out[name] = liveFromMarkdown(texts[name]).state()
	}
	return out, nil
}

// ---- what the rest of the server asks of flows ----

// flowInfo is a flow of a page, listed.
type flowInfo struct {
	Flow   string `json:"flow"`
	Rev    *int   `json:"rev,omitempty"` // as it is now
	Chars  int    `json:"chars"`
	Starts string `json:"starts,omitempty"` // its first words
	Hidden bool   `json:"unplaced,omitempty"`
	md     string
}

// pageFlows lists the flows of version n of page a (follow: as they are now):
// those its HTML names, in its order, then for editors the others that have words.
func (s *Server) pageFlows(a *Artifact, acc Access, n int, follow bool) ([]flowInfo, error) {
	if a.Kind != kindHTML {
		return nil, nil
	}
	tags, err := s.st.pageTags(a.ID, n)
	if err != nil {
		return nil, err
	}
	texts, err := flowTexts(s.st.db, a.ID, n)
	if err != nil || len(texts) == 0 {
		return nil, err
	}
	names := slices.Clone(tags.flows)
	if acc.Level >= lvEdit {
		for _, k := range slices.Sorted(maps.Keys(texts)) {
			if !slices.Contains(names, k) {
				names = append(names, k)
			}
		}
	}
	var out []flowInfo
	for i, k := range names {
		f := flowInfo{Flow: k, Hidden: i >= len(tags.flows), md: texts[k]}
		if follow {
			d, err := s.liveLock(flowKey(a.ID, k))
			if err != nil {
				return nil, err
			}
			m, rev := d.m.clone(), d.rev
			d.mu.Unlock()
			if s.flowNow(a.ID, acc, k) != nil {
				continue
			}
			f.md, f.Rev = m.markdown(), &rev
		}
		r := []rune(strings.TrimSpace(f.md))
		f.Chars = len(r)
		if f.Hidden && f.Chars == 0 {
			continue
		}
		f.Starts = strings.Join(strings.Fields(string(r[:min(len(r), 80)])), " ")
		out = append(out, f)
	}
	return out, nil
}

// flowFor checks that someone with access acc may read flow name of version n
// of page a: one its HTML has a place for, or for editors any it has had.
func (s *Server) flowFor(a *Artifact, acc Access, n int, name string) error {
	if a.Kind != kindHTML {
		return oerr("invalid_argument", "%s is a %s artifact: only pages (html) have flows", a.ID, a.Kind)
	}
	tags, err := s.st.pageTags(a.ID, n)
	if err != nil {
		return err
	}
	names := tags.flows
	if slices.Contains(names, name) {
		return nil
	}
	if acc.Level >= lvEdit {
		if names, err = flowNames(s.st.db, a.ID); err != nil {
			return err
		}
		if slices.Contains(names, name) {
			return nil
		}
	}
	have := "it has none"
	if len(names) > 0 {
		have = "it has " + strings.Join(names, ", ")
	}
	return oerr("not_found", "page %s has no flow %q: %s. A flow starts when the page's HTML names it: <live-text flow=%q></live-text>", a.ID, name, have, name)
}

// flowNow is flowFor on the page as it is now. For who may only see the page,
// ask after reading a flow's words as they are now: once its place is gone,
// what editors write in it is not for them.
func (s *Server) flowNow(aid string, acc Access, flow string) error {
	a, err := s.st.artifact(aid)
	if err != nil {
		return err
	}
	return s.flowFor(a, acc, a.Head, flow)
}

// liveHold runs f with every live text of a locked and its unsaved edits
// written as a version: until f is done, nobody edits.
func (s *Server) liveHold(a *Artifact, f func(ds []*liveDoc) error) error {
	var keys []string
	switch a.Kind {
	case kindLive:
		keys = []string{a.ID}
	case kindHTML:
		names, err := flowNames(s.st.db, a.ID)
		if err != nil {
			return err
		}
		for _, n := range names {
			keys = append(keys, flowKey(a.ID, n))
		}
	}
	slices.Sort(keys) // two of these can't wait for each other
	var ds []*liveDoc
	defer func() {
		for _, d := range ds {
			d.mu.Unlock()
		}
	}()
	for _, k := range keys {
		d, err := s.liveLock(k)
		if err != nil {
			return err
		}
		ds = append(ds, d)
		if !d.changed.IsZero() {
			if err := s.checkpoint(d, ""); err != nil {
				return fmt.Errorf("saving %s: %w", k, err)
			}
		}
	}
	return f(ds)
}

// writeHTML is writeVersion for new HTML of page a: the version has the words
// its flows have right now, and who may only see the page hears no more of
// those it has no place for.
// ponytail: loads every flow, as one may have unsaved words from before a restart; ask the store which, if pages with hundreds are common
func (s *Server) writeHTML(a *Artifact, base int, src string, title, desc *string, author, note string, with ...func(*Tx, *Artifact) error) (*Artifact, error) {
	var na *Artifact
	err := s.liveHold(a, func(ds []*liveDoc) (err error) {
		if na, err = s.st.writePage(a.ID, max(base, 0), &src, nil, title, desc, author, note, with...); err == nil {
			s.viewersOut(ds, src)
		}
		return err
	})
	return na, err
}

// restorePage makes page a's HTML src and the words of its flows what they
// were at version n, and its files, as one new version: all of it or, if
// something fails, nothing. A flow n didn't have keeps its words.
// errConflict, with the page as it is now: its HTML changed since a was read.
func (s *Server) restorePage(a *Artifact, n int, src, author, note string) (*Artifact, error) {
	texts, err := flowTexts(s.st.db, a.ID, n)
	if err != nil {
		return nil, err
	}
	threads := map[string][][2]lid{}
	for name := range texts {
		threads[name] = s.threadEnds(flowKey(a.ID, name))
	}
	var na *Artifact
	err = s.liveHold(a, func(ds []*liveDoc) error {
		var err error
		if na, err = s.st.artifact(a.ID); err != nil {
			return err
		}
		if same, err := onlyWords(s.st.db, a.ID, a.Head, na.Head); err != nil {
			return err
		} else if !same { // before any words change; writePage makes sure
			return errConflict
		}
		type change struct {
			d      *liveDoc
			logged []liveLogged
			snap   *liveSnap
		}
		var changes []change
		done, put := false, map[string]string{}
		defer func() {
			for _, c := range changes {
				if !done { // its copy is ahead of the store
					s.liveDrop(c.d)
				}
			}
		}()
		for _, d := range ds {
			md, ok := texts[d.flow]
			if !ok || md == d.cpMD {
				continue
			}
			w := newOpWriter()
			logged, rejects := s.plan(d, serverPushes(w, replaceOps(d.m, parseLiveMD(md), w, d.m.threadWords(threads[d.flow])...)), author, true)
			if err := refused(rejects); err != nil {
				return err
			}
			changes = append(changes, change{d, logged, d.snapDue()})
			put[d.flow] = d.m.markdown()
		}
		na, err = s.st.writePage(a.ID, a.Head, &src, put, nil, nil, author, note, restoreFiles(n), func(tx *Tx, _ *Artifact) error {
			for _, c := range changes {
				if err := liveAppend(tx, c.d.id, c.logged, c.d.rev, c.snap); err != nil {
					return fmt.Errorf("saving %s: %w", c.d.id, err)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		done = true
		s.viewersOut(ds, src) // before they hear the words
		for _, c := range changes {
			if len(c.logged) > 0 {
				c.d.committed(c.logged, c.snap, author)
			}
			c.d.saved(put[c.d.flow])
		}
		return nil
	})
	return na, err
}

// viewersOut: who may only see the page, whose HTML is src now, hears no more
// of those of ds it has no place for. The caller holds their locks.
func (s *Server) viewersOut(ds []*liveDoc, src string) {
	if len(ds) == 0 {
		return
	}
	placed := flowsIn(src)
	for _, d := range ds {
		if slices.Contains(placed, d.flow) {
			continue
		}
		for c := range d.conns {
			if c.access().Level < lvEdit {
				s.liveRemoveConn(d, c)
			}
		}
	}
}

// warnUnplaced tells the agent that wrote the head of page a which flows with
// words in them its HTML took the last box of.
func (s *Server) warnUnplaced(a *Artifact, out map[string]any) {
	if a.Kind != kindHTML || a.Head < 2 {
		return
	}
	was, err := s.st.pageTags(a.ID, a.Head-1)
	if err != nil || len(was.flows) == 0 {
		return
	}
	now, err := s.st.pageTags(a.ID, a.Head)
	if err != nil {
		return
	}
	var gone []string
	for _, n := range was.flows {
		if slices.Contains(now.flows, n) {
			continue
		}
		if md, err := s.liveMarkdown(flowKey(a.ID, n)); err == nil && strings.TrimSpace(md) != "" {
			gone = append(gone, n)
		}
	}
	if len(gone) > 0 {
		out["unplaced_flows"] = gone
		out["flows_note"] = fmt.Sprintf(`This version has no <live-text> for these flows any more: %s. Their words are kept, but the page shows them nowhere. If people should see them, put a box with that name back.`, strings.Join(gone, ", "))
	}
}
