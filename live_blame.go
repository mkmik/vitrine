package main

// Who wrote what in a live document, for agents: read's blame option (who
// typed each piece of a block, and when) and the by/at that since_rev adds
// (who changed a block since then). It comes from the operation log, which
// keeps every operation with its writer and time.

import (
	"encoding/json"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"
)

// liveLogRow is a stored operation with who wrote it and when.
type liveLogRow struct {
	op  LOp
	who string // the writer as stored: "uid:…", "user:…", "agent:… uid:…"
	at  int64
}

// liveLog is the operations after rev after, up to upto.
func (s *Store) liveLog(id string, after, upto int) ([]liveLogRow, error) {
	rows, err := s.db.Query(`SELECT op, author, created_at FROM live_ops WHERE artifact_id=? AND rev>? AND rev<=? ORDER BY rev`, id, after, upto)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []liveLogRow
	for rows.Next() {
		var r liveLogRow
		var op string
		if err := rows.Scan(&op, &r.who, &r.at); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(op), &r.op) == nil {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// liveStart is who wrote the version a live document started from, and
// when: the newest version made before its first operation.
func (s *Store) liveStart(id string) (string, int64) {
	t := now()
	s.db.QueryRow(`SELECT created_at FROM live_ops WHERE artifact_id=? ORDER BY rev LIMIT 1`, id).Scan(&t)
	var who string
	var at int64
	s.db.QueryRow(`SELECT author, created_at FROM versions WHERE artifact_id=? AND created_at<=? ORDER BY n DESC LIMIT 1`, id, t).Scan(&who, &at)
	return who, at
}

// writerOf maps an item to the stored writer and time of the operation
// that inserted it.
type writerOf map[string][]wspan

type wspan struct {
	from, to int
	who      string
	at       int64
}

func newWriterOf(log []liveLogRow) writerOf {
	w := writerOf{}
	for _, r := range log {
		if r.op.Op != "ins" {
			continue
		}
		id, ok := parseLID(r.op.ID)
		if !ok {
			continue
		}
		n := 0
		for i := range r.op.Items {
			n += r.op.Items[i].size()
		}
		w[id.s] = append(w[id.s], wspan{id.c, id.c + n, r.who, r.at})
	}
	for _, l := range w {
		sort.Slice(l, func(i, j int) bool { return l[i].from < l[j].from })
	}
	return w
}

func (w writerOf) of(id lid) (wspan, bool) {
	l := w[id.s]
	i := sort.Search(len(l), func(i int) bool { return l[i].to > id.c })
	if i < len(l) && l[i].from <= id.c {
		return l[i], true
	}
	return wspan{}, false
}

// names turns stored writers into people's names, looking each up once.
type names struct {
	st   *Store
	seen map[string]string
}

func (n *names) of(who string) string {
	if v, ok := n.seen[who]; ok {
		return v
	}
	label, uid, _ := strings.Cut(who, " uid:")
	if strings.HasPrefix(label, "uid:") {
		label, uid = "", label[4:]
	}
	person := ""
	if uid != "" {
		if u, err := n.st.userByID(uid); err == nil {
			person = u.DisplayName()
		}
	}
	var v string
	switch {
	case strings.HasPrefix(label, "agent"):
		v = agentName(label)
		if person != "" {
			v += " for " + person
		}
	case person != "":
		v = person
	case strings.HasPrefix(label, "user:"):
		v = label[5:]
		if u, err := n.st.userByEmail(v); err == nil {
			v = u.DisplayName()
		}
	case label != "":
		v = label
	default:
		v = "someone"
	}
	n.seen[who] = v
	return v
}

func stamp(at int64) string { return time.Unix(at, 0).UTC().Format(time.RFC3339) }

// blameLine is a block's text in pieces, one per writer in turn:
// <by id=…><w who=… at=…>text</w>…</by>. at is the newest insert in the piece.
func blameLine(b *lblock, w writerOf, nm *names, startWho string, startAt int64) string {
	var out strings.Builder
	fmt.Fprintf(&out, "<by id=\"%s\">", b.id)
	var cur strings.Builder
	who, at := "", int64(0)
	flush := func() {
		if cur.Len() > 0 {
			fmt.Fprintf(&out, "<w who=\"%s\" at=\"%s\">%s</w>", html.EscapeString(nm.of(who)), stamp(at), strings.ReplaceAll(cur.String(), "</w>", "<\\/w>"))
			cur.Reset()
		}
	}
	for _, c := range b.chars {
		sp, ok := w.of(c.id)
		if !ok { // in the document it started as
			sp = wspan{who: startWho, at: startAt}
		}
		if sp.who != who {
			flush()
			who, at = sp.who, 0
		}
		at = max(at, sp.at)
		cur.WriteRune(c.ch)
	}
	flush()
	out.WriteString("</by>")
	return out.String()
}

// changedBy is, for each block, who changed it in log and the newest time:
// the block each touched item sits in now (a deleted block's own marker:
// that block, gone; other deleted items: the block they are hidden in).
func changedBy(m *LModel, log []liveLogRow, nm *names) map[string]*blockChange {
	type seg struct {
		from, to int
		blk      string
	}
	segs := map[string][]seg{}
	cur := rootID.String()
	for _, r := range m.runs {
		blk := cur
		if r.b != nil {
			blk = lid{r.s, r.c}.String()
			if !r.d {
				cur = blk
			}
		}
		segs[r.s] = append(segs[r.s], seg{r.c, r.c + r.n(), blk})
	}
	for _, l := range segs {
		sort.Slice(l, func(i, j int) bool { return l[i].from < l[j].from })
	}
	out := map[string]*blockChange{}
	touch := func(s string, from, to int, r *liveLogRow) {
		l := segs[s]
		for i := sort.Search(len(l), func(i int) bool { return l[i].to > from }); i < len(l) && l[i].from < to; i++ {
			c := out[l[i].blk]
			if c == nil {
				c = &blockChange{}
				out[l[i].blk] = c
			}
			if name := nm.of(r.who); !contains(c.by, name) {
				c.by = append(c.by, name)
			}
			c.at = max(c.at, r.at)
		}
	}
	for i := range log {
		r := &log[i]
		switch r.op.Op {
		case "ins", "set":
			if id, ok := parseLID(r.op.ID); ok {
				n := 1
				if r.op.Op == "ins" {
					n = 0
					for k := range r.op.Items {
						n += r.op.Items[k].size()
					}
				}
				touch(id.s, id.c, id.c+n, r)
			}
		case "del", "fmt":
			for _, sp := range r.op.Spans {
				touch(sp.s, sp.from, sp.to, r)
			}
		}
	}
	return out
}

type blockChange struct {
	by []string
	at int64
}

func (c *blockChange) attrs() string {
	if c == nil {
		return ""
	}
	return fmt.Sprintf(" by=\"%s\" at=\"%s\"", html.EscapeString(strings.Join(c.by, ", ")), stamp(c.at))
}
