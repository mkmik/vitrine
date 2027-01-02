package main

// Live documents on the server: the one copy everyone edits, the order of
// operations (rev), storage, the WebSocket messages browsers use, cursors,
// and checkpoints into the artifact's ordinary versions. See docs/src/internals/live.md.
//
// ponytail: the live copy lives in this process, like rooms. A second
// replica would refuse to write (revs are unique per artifact) and reload,
// but views on one replica would not see edits made through the other.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const kindLive = "live"

const (
	liveSnapEvery    = 500              // a snapshot every this many revs
	liveRecent       = 2000             // ops kept in memory for views catching up
	liveRecentBytes  = 8 << 20          // and at most this many bytes of them
	livePushMax      = 500              // ops in one push
	liveUpdateWork   = 4_000_000        // one update's steps times the document's characters and runs, plus its ops times the runs
	liveJoinSessions = 1024             // sessions one join asks about: a browser's, and those of edits it kept offline
	liveIdleSave     = 20 * time.Second // a checkpoint once nobody has typed for this long
	liveMaxUnsaved   = 5 * time.Minute  // or once changes are this old
	liveEvictIdle    = 10 * time.Minute // forget a document nobody has open
	liveAgentCursor  = 15 * time.Second // how long an agent's cursor shows where it wrote
	liveMaxChars     = 1 << 20          // characters in a live document (or MaxVersionBytes, if lower)
	liveMaxItems     = 4                // items, deleted ones too, per character of that limit
	// ponytail: every operation scans the runs (pieces of the sequence whose
	// items are alike), so their number is capped; a tree of runs lifts it
	liveMaxRuns = 200_000
)

// liveLimit is the most characters a live document may show.
func (s *Server) liveLimit() int { return min(s.cfg.MaxVersionBytes, liveMaxChars) }

// ---- storage ----

type liveLogged struct {
	Rev  int             `json:"rev"`
	Sess string          `json:"sess"`
	Seq  int             `json:"seq"`
	Op   json.RawMessage `json:"op"`
	By   string          `json:"-"` // the session's owner (stored as author: liveOwners)
}

type liveSnap struct {
	Runs []json.RawMessage `json:"runs"`
	Seqs map[string]int    `json:"seqs"`
}

// liveSnapshot returns the newest snapshot at or before rev (rev < 0: the newest).
func (s *Store) liveSnapshot(id string, rev int) (int, *liveSnap, error) {
	q := `SELECT rev, data FROM live_snaps WHERE artifact_id=? ORDER BY rev DESC LIMIT 1`
	args := []any{id}
	if rev >= 0 {
		q = `SELECT rev, data FROM live_snaps WHERE artifact_id=? AND rev<=? ORDER BY rev DESC LIMIT 1`
		args = append(args, rev)
	}
	var n int
	var b []byte
	if err := s.db.QueryRow(q, args...).Scan(&n, &b); err == sql.ErrNoRows {
		return 0, nil, errNotFound
	} else if err != nil {
		return 0, nil, err
	}
	raw, err := gunz(b)
	if err != nil {
		return 0, nil, err
	}
	var sn liveSnap
	if err := json.Unmarshal(raw, &sn); err != nil {
		return 0, nil, err
	}
	return n, &sn, nil
}

func (s *Store) liveOps(id string, after, upto int) ([]liveLogged, error) {
	rows, err := s.db.Query(`SELECT rev, sess, seq, op FROM live_ops WHERE artifact_id=? AND rev>? AND rev<=? ORDER BY rev`, id, after, upto)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []liveLogged
	for rows.Next() {
		var l liveLogged
		var op string
		if err := rows.Scan(&l.Rev, &l.Sess, &l.Seq, &op); err != nil {
			return nil, err
		}
		l.Op = json.RawMessage(op)
		out = append(out, l)
	}
	return out, rows.Err()
}

// liveOwners says who wrote each session's operations.
func (s *Store) liveOwners(id string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT sess, author FROM live_ops WHERE artifact_id=? AND length(sess) < 16`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var sess, by string
		if err := rows.Scan(&sess, &by); err != nil {
			return nil, err
		}
		out[sess] = by
	}
	return out, rows.Err()
}

// liveAppend stores ops and, if given, a snapshot, all or nothing. A rev
// someone else already wrote is errConflict.
func (s *Store) liveAppend(id string, ops []liveLogged, snapRev int, snap *liveSnap) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := liveAppend(tx, id, ops, snapRev, snap); err != nil {
		return err
	}
	return tx.Commit()
}

func liveAppend(tx *Tx, id string, ops []liveLogged, snapRev int, snap *liveSnap) error {
	t := now()
	for _, l := range ops {
		if _, err := tx.Exec(`INSERT INTO live_ops(artifact_id, rev, sess, seq, op, author, created_at) VALUES(?,?,?,?,?,?,?)`,
			id, l.Rev, l.Sess, l.Seq, string(l.Op), l.By, t); err != nil {
			if isUnique(err) {
				return errConflict
			}
			return err
		}
	}
	if snap != nil {
		b, _ := json.Marshal(snap)
		if _, err := tx.Exec(`INSERT INTO live_snaps(artifact_id, rev, data) VALUES(?,?,?)`, id, snapRev, gz(b)); err != nil {
			if isUnique(err) {
				return errConflict
			}
			return err
		}
	}
	return nil
}

// liveAt rebuilds a document as it was at rev, from the newest snapshot
// before it and the ops after.
func (s *Store) liveAt(id string, rev int) (*LModel, map[string]int, int, error) {
	n, sn, err := s.liveSnapshot(id, rev)
	if err != nil {
		return nil, nil, 0, err
	}
	m, err := loadLModel(sn.Runs)
	if err != nil {
		return nil, nil, 0, err
	}
	seqs := sn.Seqs
	if seqs == nil {
		seqs = map[string]int{}
	}
	ops, err := s.liveOps(id, n, rev)
	if err != nil {
		return nil, nil, 0, err
	}
	for _, l := range ops {
		var op LOp
		if json.Unmarshal(l.Op, &op) == nil {
			m.apply(&op)
		}
		if len(l.Sess) != serverSessLen {
			seqs[l.Sess] = max(seqs[l.Sess], l.Seq)
		}
		n = l.Rev
	}
	return m, seqs, n, nil
}

// ---- the live copy ----

type liveCursor struct {
	Peer  string `json:"peer"`
	Name  string `json:"name"`
	UID   string `json:"uid,omitempty"`
	A     string `json:"a"`
	H     string `json:"h"`
	Agent bool   `json:"agent,omitempty"`
	until time.Time
}

type liveDoc struct {
	mu      sync.Mutex
	id      string // its key: the artifact's id, or "<artifact id>/<flow>" (flows.go)
	aid     string
	flow    string // of a page; "": a live document
	m       *LModel
	rev     int
	seqs    map[string]int
	owners  map[string]string // who writes each session (commitAs's owner): nobody else may
	recent  []liveLogged
	recentB int            // bytes of recent's operations
	size    int            // at least mdSize (exact when last measured, plus what came since)
	failed  map[string]int // each session's newest refused edit (pushOp.G)
	hash    string
	hashRev int // rev+1 that hash is of (0: none)
	snapRev int
	conns   map[*wsConn]*liveCursor
	agents  map[string]*liveCursor
	broken  atomic.Bool // a write failed or the artifact went: load it again

	cpMD    string    // markdown of the newest version
	authors []string  // who changed it since
	changed time.Time // newest change not in a version yet (zero: none)
	since   time.Time // oldest such change
	used    time.Time
}

type liveDocs struct {
	mu      sync.Mutex
	docs    map[string]*liveDoc
	loading map[string]chan struct{} // closed when the load is done
}

// liveDoc returns an artifact's live copy, loading it if needed: one load
// per document at a time, outside the lock every document's lookup takes.
func (s *Server) liveDoc(id string) (*liveDoc, error) {
	for {
		s.live.mu.Lock()
		if d := s.live.docs[id]; d != nil && !d.broken.Load() {
			s.live.mu.Unlock()
			return d, nil
		}
		if ch := s.live.loading[id]; ch != nil {
			s.live.mu.Unlock()
			<-ch
			continue
		}
		ch := make(chan struct{})
		s.live.loading[id] = ch
		s.live.mu.Unlock()
		return s.liveLoad(id, ch)
	}
}

// liveDocsOf lists the live texts of artifact aid that are in memory, its
// flows' too, once those being loaded are.
// ponytail: looks at every loaded text of every artifact; an index by artifact if that shows
func (s *Server) liveDocsOf(aid string) []*liveDoc {
	mine := func(key string) bool { return key == aid || strings.HasPrefix(key, aid+"/") }
	for {
		var ds []*liveDoc
		var load chan struct{}
		s.live.mu.Lock()
		for k, d := range s.live.docs {
			if mine(k) {
				ds = append(ds, d)
			}
		}
		for k, ch := range s.live.loading {
			if mine(k) {
				load = ch
			}
		}
		s.live.mu.Unlock()
		if load == nil {
			return ds
		}
		<-load
	}
}

func (s *Server) liveLoad(id string, done chan struct{}) (d *liveDoc, err error) {
	defer func() {
		if r := recover(); r != nil { // odd stored content: an error, and the next one tries again
			log.Printf("live %s: loading: %v", id, r)
			d, err = nil, fmt.Errorf("could not load live document %s", id)
		}
		s.live.mu.Lock()
		delete(s.live.loading, id)
		if err == nil && d != nil {
			s.live.docs[id] = d
		}
		s.live.mu.Unlock()
		close(done)
	}()
	aid, flow, _ := strings.Cut(id, "/")
	a, err := s.st.artifact(aid)
	if err != nil {
		return nil, err
	}
	var md string // the newest version's words
	switch {
	case flow != "" && a.Kind == kindHTML:
		texts, err := flowTexts(s.st.db, aid, a.Head, flow)
		if err != nil {
			return nil, err
		}
		has := false
		if md, has = texts[flow]; !has {
			return nil, errNotFound
		}
	case flow == "" && a.Kind == kindLive:
		if md, err = s.st.versionHTML(id, a.Head); err != nil {
			return nil, err
		}
	default:
		return nil, oerr("invalid_argument", "%s is not a live document", aid)
	}
	d = &liveDoc{id: id, aid: aid, flow: flow, conns: map[*wsConn]*liveCursor{}, agents: map[string]*liveCursor{}, used: time.Now()}
	start := liveFromMarkdown(md)
	d.cpMD = start.markdown() // as markdown() writes it, to compare with (set again below)
	m, seqs, rev, err := s.st.liveAt(id, maxCounter)
	if err == errNotFound {
		// a new document (or one copied or restored as markdown): its first
		// version is the start, rev 0
		m, seqs, rev = start, map[string]int{}, 0
		err = s.st.liveAppend(id, nil, 0, &liveSnap{Runs: rawRuns(m), Seqs: seqs})
		if err == errConflict { // another load won: use its start
			m, seqs, rev, err = s.st.liveAt(id, maxCounter)
		}
	}
	if err == nil {
		d.owners, err = s.st.liveOwners(id)
	}
	if err != nil {
		return nil, err
	}
	d.m, d.seqs, d.rev, d.snapRev = m, seqs, rev, rev
	d.size, d.failed = m.mdSize(), map[string]int{}
	// edits stored but not yet in a version (a restart came first)? Not if
	// it reads as the head, as written or read back (markdown() is not a
	// fixed point of every input)
	if now := d.m.markdown(); now == md || now == d.cpMD {
		d.cpMD = now
	} else {
		d.changed, d.since = time.Now(), time.Now()
	}
	return d, nil
}

// liveLock returns the document with d.mu held, loading it again if a
// failed write closed the copy while this waited for it (that copy is
// ahead of the store). The caller unlocks d.mu.
func (s *Server) liveLock(id string) (*liveDoc, error) {
	for range 3 {
		d, err := s.liveDoc(id)
		if err != nil {
			return nil, err
		}
		d.mu.Lock()
		if !d.broken.Load() {
			return d, nil
		}
		d.mu.Unlock()
	}
	return nil, oerr("unavailable", "the document was closed, try again")
}

func rawRuns(m *LModel) []json.RawMessage {
	st := m.state()
	out := make([]json.RawMessage, len(st))
	for i, r := range st {
		out[i], _ = json.Marshal(r)
	}
	return out
}

// pushOp is one operation from a browser: its session, its number in that
// session (from 1, for deduplication), and the operation. The operations of
// one edit share G, the seq of the first.
type pushOp struct {
	Sess string          `json:"sess"`
	Seq  int             `json:"seq"`
	Op   json.RawMessage `json:"op"`
	G    int             `json:"g,omitempty"`
}

type pushReject struct {
	Sess  string `json:"sess"`
	Seq   int    `json:"seq"`
	Error string `json:"error"`
	code  string
}

// commit applies operations in order, stores them and sends them to every
// view. Operations already applied (a resend after a lost reply) are
// skipped; invalid ones are rejected without stopping the rest. The
// operations of one edit sent together (same session and G) apply all or
// none, and the caps are checked on where they end, not on the way; once
// one edit's operations are refused, its later ones are too. server: the
// server wrote them (one edit, checked whole; nothing resends them, so
// their session isn't tracked). The caller holds d.mu.
func (s *Server) commit(d *liveDoc, ops []pushOp, by string, server bool) ([]liveLogged, []pushReject, error) {
	return s.commitAs(d, ops, by, by, server)
}

// commitAs is commit with the sessions' owner apart from by, the name the
// versions credit: a user's id, which stays when their email changes.
func (s *Server) commitAs(d *liveDoc, ops []pushOp, by, owner string, server bool) ([]liveLogged, []pushReject, error) {
	if d.broken.Load() {
		return nil, nil, errors.New("the document was closed, load it again")
	}
	logged, rejects := s.plan(d, ops, owner, server)
	if len(logged) == 0 {
		return nil, rejects, nil
	}
	snap := d.snapDue()
	if err := s.st.liveAppend(d.id, logged, d.rev, snap); err != nil {
		// the copy is ahead of the store: drop it, views load it again
		s.liveDrop(d)
		return nil, nil, err
	}
	d.committed(logged, snap, by)
	return logged, rejects, nil
}

// plan is commitAs up to the store: d has the operations it returns, which
// are still to be stored and then sent (committed), or d dropped.
func (s *Server) plan(d *liveDoc, ops []pushOp, owner string, server bool) ([]liveLogged, []pushReject) {
	var logged []liveLogged
	var rejects []pushReject
	limit := s.liveLimit()
	// ponytail: deleted items stay forever (no compaction), so their number is
	// capped too, at liveMaxItems times the size limit; compact to lift it
	maxItems := liveMaxItems * limit
	vis, items := d.m.visibleChars(), d.m.items() // kept up to date below (vis: at most)
	for i := 0; i < len(ops); {
		j := i + 1
		for ops[i].G > 0 && j < len(ops) && ops[j].Sess == ops[i].Sess && ops[j].G == ops[i].G {
			j++
		}
		unit, sess, g := ops[i:j], ops[i].Sess, ops[i].G
		i = j
		admitted := false
		refuse := func(k int, code, msg string) { // the reason goes on operation k, kept short (it may quote the input)
			if len(msg) > 200 {
				msg = strings.ToValidUTF8(msg[:200], "") + "…"
			}
			rejects = append(rejects, pushReject{sess, unit[k].Seq, msg, code})
			for x, p := range unit {
				if x != k {
					rejects = append(rejects, pushReject{sess, p.Seq, "refused with the rest of its edit", code})
				}
			}
			if g > 0 && admitted && !server { // only a session this writer may use, one entry each
				d.failed[sess] = g
			}
		}
		bad := !sessRE.MatchString(sess) || server != (len(sess) == serverSessLen)
		for k, p := range unit {
			bad = bad || p.Seq < 1 || p.Seq > maxCounter || k > 0 && p.Seq <= unit[k-1].Seq
		}
		if bad {
			refuse(0, "invalid_argument", "bad session or seq")
			continue
		}
		if unit = slices.DeleteFunc(slices.Clone(unit), func(p pushOp) bool { return p.Seq <= d.seqs[sess] }); len(unit) == 0 {
			continue // applied before
		}
		o, owned := d.owners[sess] // a new one was let in by liveAdmit
		switch {
		case owned && o != owner:
			refuse(0, "not_permitted", "that session is someone else's")
			continue
		case g > 0 && d.failed[sess] == g:
			refuse(0, "invalid_argument", "the rest of this edit was refused")
			continue
		}
		admitted = true
		lops := make([]LOp, len(unit))
		n, grow, pieces, at, fmts := 0, 0, 0, -1, false // items it adds, at most how much it adds to mdSize and to the runs
		var err error
		for k, p := range unit {
			op := &lops[k]
			if err = json.Unmarshal(p.Op, op); err == nil {
				err = op.validate()
			}
			if err == nil && op.Op == "ins" && !strings.HasPrefix(op.ID, sess+".") {
				err = errors.New("new items' ids must be in the operation's session")
			}
			if err != nil {
				at = k
				break
			}
			for x := range op.Items {
				n += op.Items[x].size()
			}
			grow += op.grows()
			pieces += len(op.Items) + 2*len(op.Spans) + 1
			fmts = fmts || op.Op == "fmt"
		}
		if at >= 0 {
			refuse(at, "invalid_argument", err.Error())
			continue
		}
		if vis+n > limit {
			vis = d.m.visibleChars() // deletes may have lowered it
		}
		// it might pass a cap: try it on a copy, and measure (a format always:
		// grows can't bound it); an edit of several operations goes on a copy
		// too, so that it applies whole or not at all
		near := fmts || vis+n > limit || items+n > maxItems || len(d.m.runs)+pieces > liveMaxRuns || d.size+grow > s.cfg.MaxVersionBytes
		m := d.m
		if near || len(lops) > 1 {
			m = m.clone() // ponytail: O(runs) per edit of several operations; copy-on-write runs if it shows
		}
		for k := range lops { // naming only what exists keeps what is stored to what changes
			op := &lops[k]
			if (op.Op == "del" || op.Op == "fmt") && !m.covers(op.Spans) || !m.apply(op) && (op.Op == "ins" || op.Op == "set") {
				at = k
				break
			}
		}
		if at >= 0 {
			refuse(at, "invalid_argument", "it names an item the document doesn't have, or reuses an id")
			continue
		}
		size := d.size + grow
		if near { // over a cap is refused only if the edit takes it further
			v := m.visibleChars()
			size = m.mdSize()
			switch {
			case v > limit && v > d.m.visibleChars():
				err = fmt.Errorf("the document would be over %d characters", limit)
			case n > 0 && items+n > maxItems:
				err = errors.New("the document's edit history is too long to add more; copy it into a new document")
			case len(m.runs) > max(liveMaxRuns, len(d.m.runs)):
				err = errors.New("the document is in too many pieces to change; copy it into a new document")
			case size > max(s.cfg.MaxVersionBytes, d.m.mdSize()):
				err = fmt.Errorf("the document would be over %d bytes as markdown", s.cfg.MaxVersionBytes)
			}
			if err != nil {
				refuse(len(lops)-1, "too_large", err.Error())
				continue
			}
			vis = v
		} else {
			vis += n
		}
		d.m, d.size, items = m, size, items+n
		for k := range lops {
			raw, _ := json.Marshal(&lops[k])
			d.rev++
			logged = append(logged, liveLogged{Rev: d.rev, Sess: sess, Seq: unit[k].Seq, Op: raw, By: owner})
		}
		if !server {
			d.seqs[sess] = unit[len(unit)-1].Seq
			d.owners[sess] = owner
		}
	}
	return logged, rejects
}

// snapDue is the snapshot to store with the operations up to d.rev, if it is time for one.
func (d *liveDoc) snapDue() *liveSnap {
	if d.rev/liveSnapEvery == d.snapRev/liveSnapEvery {
		return nil
	}
	return &liveSnap{Runs: rawRuns(d.m), Seqs: copySeqs(d.seqs)}
}

// committed: logged is stored, with snap. It is sent to every view.
func (d *liveDoc) committed(logged []liveLogged, snap *liveSnap, by string) {
	if snap != nil {
		d.snapRev = d.rev
	}
	d.recent = append(d.recent, logged...)
	for _, l := range logged {
		d.recentB += len(l.Op)
	}
	k := 0
	for k < len(d.recent)-1 && (len(d.recent)-k > liveRecent || d.recentB > liveRecentBytes) {
		d.recentB -= len(d.recent[k].Op)
		k++
	}
	if k > 0 {
		d.recent = append([]liveLogged(nil), d.recent[k:]...)
	}
	t := time.Now()
	if d.changed.IsZero() {
		d.since = t
	}
	d.changed, d.used = t, t
	if by != "" && !contains(d.authors, by) {
		d.authors = append(d.authors, by)
	}
	b, _ := json.Marshal(d.event("live.ops", map[string]any{"ops": logged}))
	for c := range d.conns {
		c.pushRaw(b)
	}
}

// event is a message to d's views: it names the flow, on a page.
func (d *liveDoc) event(ev string, m map[string]any) map[string]any {
	m["ev"] = ev
	if d.flow != "" {
		m["flow"] = d.flow
	}
	return m
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func copySeqs(m map[string]int) map[string]int {
	c := make(map[string]int, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}

// serverOps commits operations the server wrote (agents, restores): all
// of them or, if one would fail, none.
func (s *Server) serverOps(d *liveDoc, w *opWriter, ops []LOp, by string) ([]liveLogged, error) {
	logged, rejects, err := s.commit(d, serverPushes(w, ops), by, true)
	if err != nil {
		return nil, err
	}
	return logged, refused(rejects)
}

func serverPushes(w *opWriter, ops []LOp) []pushOp {
	ops = splitSpans(ops)
	pushes := make([]pushOp, len(ops))
	for i := range ops {
		raw, _ := json.Marshal(&ops[i])
		pushes[i] = pushOp{Sess: w.sess, Seq: i + 1, Op: raw, G: 1} // one edit: all or none
	}
	return pushes
}

// refused is why operations the server wrote were refused, if they were.
func refused(rejects []pushReject) error {
	if len(rejects) > 0 {
		r := rejects[0]
		if r.code == "too_large" {
			return oerr(r.code, "%s", r.Error)
		}
		return oerr(r.code, "operation %d: %s", r.Seq-1, r.Error)
	}
	return nil
}

// ---- WebSocket messages ----

func (s *Server) liveCursors(d *liveDoc, to *wsConn) []*liveCursor {
	out := []*liveCursor{} // copies: a reply may be encoded after d.mu is let go
	for c, cur := range d.conns {
		if c != to && cur.A != "" {
			x := *cur
			if d.flow != "" && !c.maySayName() {
				x.Name = ""
			}
			out = append(out, &x)
		}
	}
	t := time.Now()
	for _, cur := range d.agents {
		if t.After(cur.until) {
			continue // liveTick takes it away, and tells everyone
		}
		x := *cur
		out = append(out, &x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Peer < out[j].Peer })
	return out
}

// broadcastCursors sends everyone but skip the others' cursors, listed once.
func (s *Server) broadcastCursors(d *liveDoc, skip *wsConn) {
	all := s.liveCursors(d, nil)
	for c, own := range d.conns {
		if c == skip {
			continue
		}
		peers := all
		if own.A != "" {
			peers = slices.DeleteFunc(slices.Clone(all), func(x *liveCursor) bool { return x.Peer == own.Peer })
		}
		c.push(d.event("live.cursors", map[string]any{"peers": peers}))
	}
}

// liveRemoveConn takes c out of d; the others hear of it only if it had a cursor
// (viewers never do).
func (s *Server) liveRemoveConn(d *liveDoc, c *wsConn) {
	if cur, ok := d.conns[c]; ok {
		delete(d.conns, c)
		if cur.A != "" {
			s.broadcastCursors(d, nil)
		}
	}
}

// liveDrop closes a document's live copy: views load it again from the
// store, if it is still there. The caller holds d.mu.
func (s *Server) liveDrop(d *liveDoc) {
	d.broken.Store(true)
	for c := range d.conns {
		c.push(d.event("live.reset", map[string]any{}))
	}
	d.conns = map[*wsConn]*liveCursor{}
	s.live.mu.Lock()
	if s.live.docs[d.id] == d {
		delete(s.live.docs, d.id)
	}
	s.live.mu.Unlock()
}

// liveForget drops a deleted artifact's live copies, so nothing writes to them.
func (s *Server) liveForget(id string) {
	for _, d := range s.liveDocsOf(id) { // one whose load read the artifact before it went finishes, then goes
		d.mu.Lock()
		s.liveDrop(d)
		d.mu.Unlock()
	}
	// a push that took d.mu before us stored its rows after the delete; none can now (no artifact to load)
	if err := liveRemove(s.st.db, id); err != nil {
		log.Printf("live %s: removing after delete: %v", id, err)
	}
}

// liveAdmit says how many of ops go in: a new session is let in a few at a
// time (each is kept for good, with its owner and last seq), and ops stop at
// the first of one not let in. The caller holds d.mu.
func (s *Server) liveAdmit(d *liveDoc, ops []pushOp, by string) int {
	in := map[string]bool{}
	for k, p := range ops {
		if _, ok := d.owners[p.Sess]; ok || in[p.Sess] {
			continue
		}
		if !s.allow("sess:"+by, 0.1, 64) {
			return k
		}
		in[p.Sess] = true
	}
	return len(ops)
}

// liveLeave takes a view out of its live texts when it closes or loads another page.
func (s *Server) liveLeave(c *wsConn) {
	if c.kind == kindMarkdown {
		return
	}
	for _, d := range s.liveDocsOf(c.aid) {
		d.mu.Lock()
		s.liveRemoveConn(d, c)
		d.mu.Unlock()
	}
}

// liveKey is whom a connection's rate limits count: its user, or for
// anonymous viewers their address (a new socket would start afresh).
func liveKey(c *wsConn) string {
	if c.user != nil {
		return c.user.ID
	}
	return "ip:" + c.ip
}

// maySayName: may the page c shows know who its viewers are? Its own scripts see its flows' cursors.
func (c *wsConn) maySayName() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.caps.UserScope("profile")
}

func (c *wsConn) access() Access {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.acc
}

func (c *wsConn) live(m *wsMsg) {
	s := c.h.s
	// before anything that costs: a document not in memory is loaded below
	if !s.allow("lv:"+liveKey(c), 100, 300) {
		c.reply(m.ID, nil, dbErr("resource_exhausted", "too many requests, slow down"))
		return
	}
	if acc := c.access(); acc.Pinned > 0 || acc.Level == lvNone {
		c.reply(m.ID, nil, dbErr("not_permitted", "this view shows a fixed version"))
		return
	}
	if (m.Flow != "") != (c.kind == kindHTML) || m.Flow != "" && !flowRE.MatchString(m.Flow) {
		c.reply(m.ID, nil, dbErr("invalid_argument", "no such live text"))
		return
	}
	d, err := s.liveDoc(flowKey(c.aid, m.Flow))
	if err == errNotFound {
		c.reply(m.ID, nil, dbErr("not_found", "it was deleted, or the page has no such text"))
		return
	}
	if err != nil {
		c.reply(m.ID, nil, dbErr("invalid_argument", "%v", err))
		return
	}
	// what to send once d.mu is let go: encoding a whole state is too slow to hold it for
	var after func()
	d.mu.Lock()
	defer func() {
		d.mu.Unlock()
		if after != nil {
			after()
		}
	}()
	// access as it is now, under d.mu: a change since is followed by its
	// liveLeave, which waits for d.mu and so undoes whatever this does
	acc := c.access()
	if acc.Pinned > 0 || acc.Level == lvNone {
		c.reply(m.ID, nil, dbErr("not_permitted", "this view shows a fixed version"))
		return
	}
	if d.broken.Load() {
		c.reply(m.ID, nil, dbErr("unavailable", "the document was closed, try again"))
		return
	}
	if d.flow != "" && d.conns[c] == nil {
		// under d.mu: what takes the page's place for this flow waits for it, and then sends viewers out (writeHTML)
		if err := s.flowNow(d.aid, acc, d.flow); err != nil {
			// "not_found" makes the browser give up on the text: not for a store that fails for a moment
			if _, ok := errors.AsType[*opError](err); ok || errors.Is(err, errNotFound) {
				c.reply(m.ID, nil, dbErr("not_found", "the page has no flow %q", d.flow))
			} else {
				c.reply(m.ID, nil, dbErr("unavailable", "the page could not be read, try again"))
			}
			return
		}
	}
	switch m.Op {
	case "live.leave":
		s.liveRemoveConn(d, c)
		c.reply(m.ID, true, nil)
	case "live.join":
		if len(m.Sessions) > liveJoinSessions {
			c.reply(m.ID, nil, dbErr("invalid_argument", "at most %d sessions", liveJoinSessions))
			return
		}
		rate, burst := 1.0, 5.0
		if d.flow != "" { // a page joins all its flows as it opens
			rate, burst = 5, 3*maxFlows
		}
		if !s.allow("join:"+liveKey(c), rate, burst) {
			c.reply(m.ID, nil, dbErr("resource_exhausted", "too many joins, slow down"))
			return
		}
		if _, in := d.conns[c]; !in {
			c.mu.Lock()
			cur := &liveCursor{Peer: c.peer}
			c.mu.Unlock()
			if c.user != nil {
				cur.Name = c.user.DisplayName() // on a page, only if it may know (liveCursors)
				if d.flow == "" {
					cur.UID = c.user.ID
				}
			}
			d.conns[c] = cur
		}
		d.used = time.Now()
		out := map[string]any{"rev": d.rev, "cursors": s.liveCursors(d, c),
			// the caps, so an editor refuses a whole edit rather than have part of it refused
			"max": map[string]int{"chars": s.liveLimit(), "items": liveMaxItems * s.liveLimit(), "runs": liveMaxRuns}}
		seqs := map[string]int{}
		for _, sess := range m.Sessions {
			seqs[sess] = d.seqs[sess]
		}
		out["seqs"] = seqs
		since := -1
		if m.Since != nil {
			since = *m.Since
		}
		// the operations since, if they are all in memory; viewers get the
		// state instead: operations can hold text deleted before they came
		history := acc.Level >= lvEdit && d.flow == "" // not a page's scripts either, whoever looks at it
		if n := len(d.recent); since >= 0 && since <= d.rev && (since == d.rev || n > 0 && d.recent[0].Rev <= since+1 && history) {
			ops := []liveLogged{}
			for _, l := range d.recent {
				if l.Rev > since {
					ops = append(ops, l)
				}
			}
			out["ops"] = ops
		} else if history {
			out["state"] = d.m.state()
		} else {
			out["state"] = d.m.redacted() // deleted text is history, which viewers don't see
		}
		after = func() { c.reply(m.ID, out, nil) } // state() and redacted() share nothing the model changes later
	case "live.push":
		if acc.Level < lvEdit || c.user == nil {
			c.reply(m.ID, nil, dbErr("not_permitted", "you can't edit this document"))
			return
		}
		if len(m.Ops) > livePushMax {
			c.reply(m.ID, nil, dbErr("invalid_argument", "at most %d operations at a time", livePushMax))
			return
		}
		// charged per operation: each one scans the document
		if !s.allowN("live:"+liveKey(c), 100, 1000, float64(max(1, len(m.Ops)))) {
			c.reply(m.ID, nil, dbErr("resource_exhausted", "too many edits, slow down"))
			return
		}
		k := s.liveAdmit(d, m.Ops, "uid:"+c.user.ID)
		by := "user:" + c.user.Email
		if d.flow != "" { // the page's own scripts could have sent it too
			by += " (through the page)"
		}
		_, rejects, err := s.commitAs(d, m.Ops[:k], by, "uid:"+c.user.ID, false)
		if err != nil {
			log.Printf("live %s: %v", d.id, err)
			c.reply(m.ID, nil, dbErr("unavailable", "the edit was not saved, try again"))
			return
		}
		for _, r := range rejects {
			c.push(d.event("live.reject", map[string]any{"sess": r.Sess, "seq": r.Seq, "error": r.Error}))
		}
		if k < len(m.Ops) { // the rest is kept, and sent again in a while
			c.reply(m.ID, nil, dbErr("resource_exhausted", "too many new editing sessions, try again later"))
			return
		}
		c.reply(m.ID, true, nil)
	case "live.cursor":
		cur := d.conns[c]
		if cur == nil || acc.Level < lvEdit || len(m.A) > 40 || len(m.H) > 40 {
			c.reply(m.ID, nil, dbErr("invalid_argument", "join first"))
			return
		}
		if !s.allow("cursor:"+liveKey(c), 20, 40) {
			c.reply(m.ID, true, nil)
			return
		}
		cur.A, cur.H = m.A, m.H
		c.reply(m.ID, true, nil)
		s.broadcastCursors(d, c)
	case "live.hash":
		if d.conns[c] == nil || !s.allow("hash:"+liveKey(c), 1, 3) || m.Rev != d.rev {
			c.reply(m.ID, map[string]any{"rev": d.rev}, nil)
			return
		}
		if d.hashRev != d.rev+1 { // once per rev, however many ask
			d.hashRev, d.hash = d.rev+1, d.m.hash()
		}
		c.reply(m.ID, map[string]any{"rev": d.rev, "ok": m.Hash == d.hash}, nil)
	default:
		c.reply(m.ID, nil, dbErr("invalid_argument", "unknown op"))
	}
}

// ---- checkpoints: the live copy into the artifact's versions ----

func (s *Server) liveLoop() {
	for range time.Tick(5 * time.Second) {
		s.liveTick(time.Now(), false)
	}
}

// liveTick writes a version for each document whose changes have settled,
// and forgets documents nobody has open. all: write every pending change.
func (s *Server) liveTick(t time.Time, all bool) {
	s.live.mu.Lock()
	docs := make([]*liveDoc, 0, len(s.live.docs))
	for _, d := range s.live.docs {
		docs = append(docs, d)
	}
	s.live.mu.Unlock()
	for _, d := range docs {
		d.mu.Lock()
		if d.broken.Load() { // its copy may hold edits the store refused
			d.mu.Unlock()
			continue
		}
		if !d.changed.IsZero() && (all || t.Sub(d.changed) >= liveIdleSave || t.Sub(d.since) >= liveMaxUnsaved) {
			s.checkpoint(d, "")
		}
		gone := false // an agent's cursor that showed where it wrote
		for k, cur := range d.agents {
			if t.After(cur.until) {
				delete(d.agents, k)
				gone = true
			}
		}
		if gone {
			s.broadcastCursors(d, nil)
		}
		if len(d.conns) == 0 && d.changed.IsZero() && t.Sub(d.used) >= liveEvictIdle {
			s.liveDrop(d)
		}
		d.mu.Unlock()
	}
}

// checkpoint writes the document as a new version if it changed. The caller holds d.mu.
func (s *Server) checkpoint(d *liveDoc, note string) error {
	if d.broken.Load() {
		return errors.New("the document was closed, load it again")
	}
	md := d.m.markdown()
	if md == d.cpMD && note == "" {
		d.changed, d.authors = time.Time{}, nil
		return nil
	}
	by := strings.Join(d.authors, ", ")
	if by == "" {
		by = "live"
	}
	if note == "" {
		note = "live edits to r" + strconv.Itoa(d.rev)
	}
	html, texts := &md, map[string]string(nil)
	if d.flow != "" {
		html, texts = nil, map[string]string{d.flow: md}
		note = d.flow + ": " + note
	}
	na, err := s.st.writePage(d.aid, anyBase, html, texts, nil, nil, by, note)
	if err == errNotFound {
		s.liveDrop(d)
		return err
	}
	if err != nil {
		log.Printf("live %s: checkpoint: %v", d.id, err)
		return err
	}
	d.saved(md)
	s.hub.artifactChanged(na)
	return nil
}

// saved notes that the newest version says md, which d does. The caller holds d.mu.
func (d *liveDoc) saved(md string) { d.cpMD, d.changed, d.authors = md, time.Time{}, nil }

// ---- what other parts of the server ask of live documents ----

// liveMarkdown is the document as it is now.
func (s *Server) liveMarkdown(id string) (string, error) {
	d, err := s.liveLock(id)
	if err != nil {
		return "", err
	}
	m := d.m.clone() // written outside d.mu: anyone who may read it may ask, as often as they like
	d.mu.Unlock()
	return m.markdown(), nil
}

// threadEnds are the first and last characters of the open threads on a
// live text, read before its lock is taken: a thread added meanwhile
// isn't in them. ponytail: if they can't be read, no thread's words are kept first.
func (s *Server) threadEnds(id string) [][2]lid {
	aid, flow, _ := strings.Cut(id, "/")
	cs, _ := s.st.comments(aid)
	var out [][2]lid
	for _, c := range cs {
		a, ok := parseLID(c.A)
		b, ok2 := parseLID(c.B)
		if c.Flow == flow && c.Parent == "" && c.Resolved == 0 && ok && ok2 { // open ones
			out = append(out, [2]lid{a, b})
		}
	}
	return out
}

// liveReplace makes the document say md (restore, rewrite), if it is still
// at baseRev, or its newest version is still baseHead (either may be nil).
// It returns the rev that says md.
func (s *Server) liveReplace(id, md, by, note string, baseRev, baseHead *int) (int, error) {
	threads := s.threadEnds(id)
	d, err := s.liveLock(id)
	if err != nil {
		return 0, err
	}
	defer d.mu.Unlock()
	if baseRev != nil && *baseRev != d.rev {
		return 0, &opError{Code: "conflict", Msg: fmt.Sprintf("base_version %d is not the document's rev: it is %d. Read it again; or change parts of it with update, which needs no base.", *baseRev, d.rev),
			Data: map[string]any{"rev": d.rev}}
	}
	if baseHead != nil {
		a, err := s.st.artifact(d.aid)
		if err != nil {
			return 0, err
		}
		if a.Head != *baseHead {
			return 0, conflictErr(a, *baseHead)
		}
	}
	if !d.changed.IsZero() {
		if err := s.checkpoint(d, ""); err != nil { // what people wrote before keeps its own version
			return 0, err
		}
	}
	w := newOpWriter()
	if _, err := s.serverOps(d, w, replaceOps(d.m, parseLiveMD(md), w, d.m.threadWords(threads)...), by); err != nil {
		return 0, err
	}
	rev := d.rev
	d.authors = []string{by}
	if err := s.checkpoint(d, note); err != nil {
		return rev, fmt.Errorf("the document says it now (rev %d), but its version was not saved: %w; it is saved with the next edits", rev, err)
	}
	return rev, nil
}

// agentName is how an agent's cursor is labeled.
func agentName(label string) string {
	n := strings.TrimPrefix(label, "agent:")
	if n == "" || n == "agent" {
		return "Agent"
	}
	return n
}

// ---- MCP: read and update ----

type liveReadArgs struct {
	Outline  bool   `json:"outline"`
	Block    string `json:"block"`
	Find     string `json:"find"`
	SinceRev *int   `json:"since_rev"`
	AtRev    *int   `json:"at_rev"`
}

// liveRead writes the document for an agent: one line per block,
// <b id=... h=...>markdown</b>, inside <doc rev=...>. cs are the comments to
// list with it, for a reader who may see them: of these, the open threads on
// this text (with block or find, on the blocks shown).
func (s *Server) liveRead(id string, ra liveReadArgs, cs ...Comment) (map[string]any, string, error) {
	d, err := s.liveLock(id)
	if err != nil {
		return nil, "", err
	}
	m, rev := d.m.clone(), d.rev
	d.mu.Unlock()
	if ra.AtRev != nil {
		if *ra.AtRev < 0 || *ra.AtRev > rev {
			return nil, "", oerr("invalid_argument", "at_rev must be 0 to %d", rev)
		}
		if m, _, _, err = s.st.liveAt(id, *ra.AtRev); err != nil {
			return nil, "", err
		}
		rev = *ra.AtRev
	}
	bs := m.blocks()
	mds := blockMD(bs)
	var old map[string]string
	if ra.SinceRev != nil {
		if *ra.SinceRev < 0 || *ra.SinceRev > rev {
			return nil, "", oerr("invalid_argument", "since_rev must be 0 to %d", rev)
		}
		om, _, _, err := s.st.liveAt(id, *ra.SinceRev)
		if err != nil {
			return nil, "", err
		}
		old = map[string]string{}
		for _, b := range om.blocks() {
			old[b.id.String()] = blockHash(&b)
		}
	}
	var w strings.Builder
	fmt.Fprintf(&w, "<doc rev=\"%d\" blocks=\"%d\">\n", rev, len(bs))
	shown, found := 0, false
	var in map[int]bool // the blocks whose threads to list; nil: all
	if ra.Block != "" || ra.Find != "" {
		in = map[int]bool{}
	}
	find := strings.ToLower(unescapeB(ra.Find)) // as update's (escapeB)
	for i := range bs {
		b := &bs[i]
		h := blockHash(b)
		was, existed := "", false
		if old != nil {
			was, existed = old[b.id.String()]
			delete(old, b.id.String()) // still here: not gone
		}
		if ra.Block != "" && b.id.String() != ra.Block {
			continue
		}
		found = true
		if find != "" && !strings.Contains(strings.ToLower(b.findable()), find) {
			continue
		}
		if in != nil {
			in[i] = true // though it is the same as at since_rev: a comment doesn't change its block
		}
		if existed && was == h {
			continue
		}
		body := mds[i]
		if ra.Outline && b.at["type"] != "h" {
			if r := []rune(strings.SplitN(body, "\n", 2)[0]); len(r) > 100 || strings.Contains(body, "\n") {
				body = string(r[:min(len(r), 100)]) + " …"
			}
		}
		fmt.Fprintf(&w, "<b id=\"%s\" h=\"%s\">%s</b>\n", b.id, h, escapeB(body))
		shown++
	}
	if old != nil && ra.Block == "" { // one block: it is there, or block_gone below
		gone := make([]string, 0, len(old))
		for k := range old {
			gone = append(gone, k)
		}
		sort.Strings(gone)
		for _, k := range gone {
			fmt.Fprintf(&w, "<gone id=\"%s\"/>\n", k)
		}
	}
	w.WriteString("</doc>")
	if ra.Block != "" && !found {
		return nil, "", &opError{Code: "block_gone", Msg: "no block " + ra.Block}
	}
	out := map[string]any{"rev": rev, "blocks": len(bs), "listed": shown}
	_, flow, _ := strings.Cut(id, "/")
	cs = slices.DeleteFunc(cs, func(c Comment) bool { return c.Parent == "" && c.Flow != flow }) // (a reply doesn't say its thread's flow)
	if ts := liveThreads(m, bs, cs, in); len(ts) > 0 {
		out["comments"] = ts
	}
	return out, w.String(), nil
}

// liveUpdate runs an agent's update steps, all or none, and returns what each wrote.
// read shows a block's "</b>" as "<\/b>", so the block ends at its own
// </b>, and one backslash more on "<\/b>", "<\\/b>"...; an agent copies a
// block back from there, so update, rewrite and create take one off (an embed's HTML
// is full of </b>). So does all else that shows agents a live document's
// markdown (update's results, guard_mismatch, a version), to copy from too.
var escB, unescB = regexp.MustCompile(`<(\\*)/([bB])>`), regexp.MustCompile(`<\\(\\*)/([bB])>`)

func escapeB(s string) string   { return escB.ReplaceAllString(s, `<\${1}/$2>`) }
func unescapeB(s string) string { return unescB.ReplaceAllString(s, `<${1}/$2>`) }

func (s *Server) liveUpdate(p *Principal, id string, steps []UpdateOp) (map[string]any, error) {
	for i := range steps {
		st := &steps[i]
		st.Find = unescapeB(st.Find)
		for _, t := range []*string{st.With, st.Markdown} {
			if t != nil {
				*t = unescapeB(*t)
			}
		}
	}
	if len(steps) == 0 {
		return nil, oerr("invalid_argument", "ops is empty")
	}
	if len(steps) > 100 {
		return nil, oerr("invalid_argument", "at most 100 ops per call")
	}
	threads, ts := s.threadEnds(id), &threadSet{work: liveUpdateWork}
	d, err := s.liveLock(id)
	if err != nil {
		return nil, err
	}
	defer d.mu.Unlock()
	// ponytail: every step reads the whole document, and every op it writes
	// scans its runs, under d.mu: capped at about a tenth of a second of that;
	// plan on a copy outside the lock to lift it
	work := 0
	tooBig := func(i int) error {
		return oerr("too_large", "this document is too big for this update in one call (stopped at op %d, nothing was applied): send fewer ops, or ones that touch fewer blocks, per call", i)
	}
	at := map[int]map[string]string{} // block hashes per rev, each rev rebuilt once per call
	hashAt := func(rev int, bid string) (string, bool) {
		if rev < 0 || rev > d.rev {
			return "", false
		}
		hs := at[rev]
		if hs == nil {
			if len(at) >= 4 { // each is a rebuild, under d.mu
				return "", false
			}
			m, _, _, err := s.st.liveAt(id, rev)
			if err != nil {
				return "", false
			}
			hs = map[string]string{}
			for _, b := range m.blocks() {
				hs[b.id.String()] = blockHash(&b)
			}
			at[rev] = hs
		}
		h, ok := hs[bid]
		return h, ok
	}
	// plan every step on a copy, so a later step sees the earlier ones and a
	// refused step leaves the document as it was
	plan := d.m.clone()
	w := newOpWriter()
	var all []LOp
	touched := make([][]LOp, len(steps))
	for i := range steps {
		if work += plan.visibleChars() + len(plan.runs); work > liveUpdateWork { // as it is after the steps before
			return nil, tooBig(i)
		}
		if steps[i].Op == "replace" && len(threads) > 0 { // the threads' words as they are now
			if work += len(threads); work > liveUpdateWork {
				return nil, tooBig(i)
			}
			ts.ends = plan.threadWords(threads)
		}
		ops, err := planUpdate(plan, &steps[i], w, hashAt, ts)
		ops = splitSpans(ops)
		if err != nil {
			if oe, ok := err.(*opError); ok {
				oe.Msg = fmt.Sprintf("op %d: %s (nothing was applied)", i, oe.Msg)
				return nil, oe
			}
			return nil, fmt.Errorf("op %d: %w", i, err)
		}
		if work += len(ops) * len(plan.runs); work > liveUpdateWork { // each op scans the runs
			return nil, tooBig(i)
		}
		for k := range ops {
			if err := ops[k].validate(); err != nil {
				return nil, oerr("invalid_argument", "op %d: %v (nothing was applied)", i, err)
			}
			plan.apply(&ops[k])
		}
		// past the cap the next step would scan it all: refuse now (commit would at the end)
		if v := plan.visibleChars(); v > s.liveLimit() && v > d.m.visibleChars() {
			return nil, oerr("too_large", "op %d: the document would be over %d characters (nothing was applied)", i, s.liveLimit())
		}
		touched[i] = ops
		all = append(all, ops...)
	}
	if _, err := s.serverOps(d, w, all, p.Label); err != nil {
		return nil, err
	}
	// what each step wrote, as it reads now
	bs := d.m.blocks()
	mds := blockMD(bs)
	results := make([]map[string]any, len(steps))
	var last string
	for i, ops := range touched {
		hit := touchedBlocks(d.m, bs, ops)
		out := []map[string]any{}
		for _, k := range hit {
			out = append(out, map[string]any{"id": bs[k].id.String(), "h": blockHash(&bs[k]), "markdown": escapeB(mds[k])})
			last = bs[k].id.String()
		}
		results[i] = map[string]any{"op": i, "blocks": out}
	}
	if last != "" {
		k, _ := blockAt(bs, last)
		end := lastItem(bs, k)
		name := agentName(p.Label)
		if d.flow != "" { // the page's own scripts see it (live.join), and a token's name can say whose it is
			name = "Agent"
		}
		d.agents[p.Label] = &liveCursor{Peer: "agent-" + w.sess, Name: name, A: bs[k].id.String(), H: end.String(), Agent: true, until: time.Now().Add(liveAgentCursor)}
		s.broadcastCursors(d, nil)
	}
	out := map[string]any{"id": d.aid, "url": s.artifactURL(d.aid), "rev": d.rev, "results": results}
	if d.flow != "" {
		out["flow"] = d.flow
	}
	return out, nil
}

// touchedBlocks lists the visible blocks an op list wrote to, in order:
// where it added, changed or deleted items (deleted words count for the
// block they were in; a deleted block is gone).
func touchedBlocks(m *LModel, bs []lblock, ops []LOp) []int {
	var spans []lspan
	for _, op := range ops {
		switch op.Op {
		case "ins":
			id, _ := parseLID(op.ID)
			n := 0
			for i := range op.Items {
				n += op.Items[i].size()
			}
			spans = append(spans, lspan{id.s, id.c, id.c + n})
			if a, ok := parseLID(op.After); ok {
				spans = append(spans, lspan{a.s, a.c, a.c + 1})
			}
		case "set":
			id, _ := parseLID(op.ID)
			spans = append(spans, lspan{id.s, id.c, id.c + 1})
		case "fmt", "del":
			spans = append(spans, op.Spans...)
		}
	}
	by := bySession(spans)
	at := make(map[lid]int, len(bs))
	for i := range bs {
		at[bs[i].id] = i
	}
	var out []int
	// cur: the visible block items are in; dead: these ops deleted the last
	// marker, so the deleted text after it went with its block
	cur, dead := -1, false
	for _, r := range m.runs {
		l := by[r.s]
		k := firstTo(l, r.c)
		hit := k < len(l) && l[k].from < r.c+r.n()
		if r.b != nil {
			dead = r.d && hit
			if i, ok := at[lid{r.s, r.c}]; ok && !r.d {
				cur = i
			}
			hit = hit && !r.d
		} else if r.d && dead {
			hit = false
		}
		if hit && cur >= 0 && (len(out) == 0 || out[len(out)-1] != cur) {
			out = append(out, cur)
		}
	}
	return out
}

// livePage is the editor a live document opens in, inside the sandboxed frame.
func livePage(title, nonce string) string {
	css, _ := webFS.ReadFile("web/md.css")
	lcss, _ := webFS.ReadFile("web/live.css")
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</title><style>`)
	b.Write(css)
	b.Write(lcss)
	b.WriteString(`</style></head><body class="live"><div class="lbar" id="lbar" hidden></div><main class="md" id="doc"><p class="loading">Loading…</p></main>`)
	for _, f := range []string{"pm.js", "live_model.js", "live_core.js", "comments.js", "live.js"} {
		js, _ := webFS.ReadFile("web/" + f)
		b.WriteString(`<script nonce="` + nonce + `">`)
		b.WriteString(strings.ReplaceAll(string(js), "</script", "<\\/script"))
		b.WriteString(`</script>`)
	}
	b.WriteString(`</body></html>`)
	return b.String()
}
