package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func lop(t *testing.T, s string) *LOp {
	t.Helper()
	var op LOp
	if err := json.Unmarshal([]byte(s), &op); err != nil {
		t.Fatal(err)
	}
	if err := op.validate(); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return &op
}

// visText is the visible document as "type:text" per block, for checks.
func visText(m *LModel) string {
	var out []string
	for _, b := range m.blocks() {
		out = append(out, fmt.Sprintf("%v:%s", b.at["type"], b.text()))
	}
	return strings.Join(out, "|")
}

func TestLiveModelApply(t *testing.T) {
	m := newLModel()
	if visText(m) != "p:" || m.markdown() != "\n" {
		t.Fatalf("empty: %q %q", visText(m), m.markdown())
	}
	apply := func(s string) bool { return m.apply(lop(t, s)) }
	if !apply(`{"op":"ins","id":"aaaaaa.0","after":"0.0","items":[{"t":"hello"}]}`) || visText(m) != "p:hello" {
		t.Fatal(visText(m))
	}
	// inside a run: after the "e"
	apply(`{"op":"ins","id":"bbbbbb.0","after":"aaaaaa.1","items":[{"t":"X"}]}`)
	if visText(m) != "p:heXllo" {
		t.Fatal(visText(m))
	}
	// the same id again, or an unknown anchor: nothing
	if apply(`{"op":"ins","id":"bbbbbb.0","after":"0.0","items":[{"t":"Y"}]}`) || apply(`{"op":"ins","id":"bbbbbb.5","after":"zzzzzz.9","items":[{"t":"Y"}]}`) {
		t.Fatal("applied a bad insert")
	}
	// delete "l" and "l": tombstones stay, and still anchor inserts
	apply(`{"op":"del","spans":[["aaaaaa",2,4]]}`)
	if visText(m) != "p:heXo" {
		t.Fatal(visText(m))
	}
	apply(`{"op":"ins","id":"bbbbbb.1","after":"aaaaaa.3","items":[{"t":"L"}]}`)
	if visText(m) != "p:heXLo" {
		t.Fatal(visText(m))
	}
	// deleting again changes nothing; the root marker never goes
	if apply(`{"op":"del","spans":[["aaaaaa",2,4]]}`) {
		t.Fatal("deleted twice")
	}
	apply(`{"op":"del","spans":[["0",0,1]]}`)
	if len(m.blocks()) != 1 {
		t.Fatal("root deleted")
	}
	// a new block, then attributes and marks
	apply(`{"op":"ins","id":"cccccc.0","after":"aaaaaa.4","items":[{"b":{"type":"h","level":2}},{"t":"Title","m":{"em":true}}]}`)
	if visText(m) != "p:heXLo|h:Title" {
		t.Fatal(visText(m))
	}
	apply(`{"op":"set","id":"0.0","attrs":{"type":"quote"}}`)
	apply(`{"op":"fmt","spans":[["aaaaaa",0,2]],"mark":"strong","val":true}`)
	apply(`{"op":"fmt","spans":[["cccccc",1,3]],"mark":"em"}`)
	if got := m.markdown(); got != "> **he**XLo\n\n## Ti*tle*\n" {
		t.Fatalf("%q", got)
	}
	// set on a character, fmt on a marker: nothing
	if apply(`{"op":"set","id":"aaaaaa.0","attrs":{"type":"h"}}`) || apply(`{"op":"fmt","spans":[["cccccc",0,1]],"mark":"em","val":true}`) {
		t.Fatal("applied to the wrong kind of item")
	}
	// a clone is independent, and hashes match while they agree
	c := m.clone()
	if c.hash() != m.hash() {
		t.Fatal("clone hash")
	}
	c.apply(lop(t, `{"op":"del","spans":[["cccccc",0,1]]}`))
	if c.hash() == m.hash() || visText(m) != "quote:heXLo|h:Title" || visText(c) != "quote:heXLoTitle" {
		t.Fatalf("%s / %s", visText(m), visText(c))
	}
	// state round trip
	var rows []json.RawMessage
	b, _ := json.Marshal(m.state())
	json.Unmarshal(b, &rows)
	m2, err := loadLModel(rows)
	if err != nil || m2.hash() != m.hash() || len(m2.runs) != len(m.runs) {
		t.Fatalf("state: %v", err)
	}
}

func TestLiveModelNormalizes(t *testing.T) {
	m := newLModel()
	m.apply(lop(t, `{"op":"ins","id":"aaaaaa.0","after":"0.0","items":[{"t":"abcdef"}]}`))
	m.apply(lop(t, `{"op":"fmt","spans":[["aaaaaa",2,4]],"mark":"em","val":true}`))
	if len(m.runs) != 4 {
		t.Fatalf("runs %d", len(m.runs))
	}
	m.apply(lop(t, `{"op":"fmt","spans":[["aaaaaa",0,6]],"mark":"em"}`))
	if len(m.runs) != 2 {
		t.Fatalf("not merged: %d runs", len(m.runs))
	}
}

func TestLiveValidate(t *testing.T) {
	for _, s := range []string{
		`{"op":"ins","id":"0.5","after":"0.0","items":[{"t":"x"}]}`,               // the root session is the server's
		`{"op":"ins","id":"AB.1","after":"0.0","items":[{"t":"x"}]}`,              // bad session
		`{"op":"ins","id":"aaaaaa.1","after":"0.0","items":[]}`,                   // nothing
		`{"op":"ins","id":"aaaaaa.1","after":"0.0","items":[{"t":"x","b":{}}]}`,   // both
		`{"op":"ins","id":"aaaaaa.1","after":"0.0","items":[{"t":"a\u0000"}]}`,    // control character
		`{"op":"ins","id":"aaaaaa.1","after":"0.0","items":[{"b":{"type":"x"}}]}`, // unknown type
		`{"op":"ins","id":"aaaaaa.1","after":"0.0","items":[{"b":{"level":9}}]}`,
		`{"op":"ins","id":"aaaaaa.1","after":"0.0","items":[{"b":{"color":"red"}}]}`,
		`{"op":"ins","id":"aaaaaa.1","after":"0.0","items":[{"t":"x","m":{"link":"javascript:alert(1)"}}]}`,
		`{"op":"ins","id":"aaaaaa.1","after":"0.0","items":[{"t":"x","m":{"strong":"yes"}}]}`,
		`{"op":"ins","id":"aaaaaa.2147483647","after":"0.0","items":[{"t":"xy"}]}`, // counter overflow
		`{"op":"del","spans":[]}`,
		`{"op":"del","spans":[["aaaaaa",3,3]]}`,
		`{"op":"fmt","spans":[["aaaaaa",0,1]],"mark":"blink","val":true}`,
		`{"op":"set","id":"aaaaaa.1","attrs":{}}`,
		`{"op":"set","id":"aaaaaa.1","attrs":{"depth":9}}`,
		`{"op":"set","id":"aaaaaa.1","attrs":{"nope":null}}`,
		`{"op":"move"}`,
	} {
		var op LOp
		if json.Unmarshal([]byte(s), &op) == nil && op.validate() == nil {
			t.Errorf("accepted %s", s)
		}
	}
	op := lop(t, `{"op":"set","id":"aaaaaa.1","attrs":{"level":2.0,"checked":null}}`)
	if op.Attrs["level"] != 2 {
		t.Fatalf("level not an int: %T", op.Attrs["level"])
	}
}

func TestLiveEffAttrs(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		text bool
		prev int
		want string
	}{
		{`{"type":"hr"}`, true, -1, `{type=p;}`},
		{`{"type":"quote","list":"bullet","depth":0}`, false, -1, `{depth=0;list=bullet;type=p;}`},
		{`{"type":"p","list":"bullet","depth":5}`, false, 1, `{depth=2;list=bullet;type=p;}`},
		{`{"type":"p","list":"bullet","depth":3}`, false, -1, `{depth=0;list=bullet;type=p;}`},
		{`{"type":"code","list":"check","depth":0,"checked":true}`, false, -1, `{depth=0;list=bullet;type=code;}`},
		{`{"type":"p","list":"bullet","checked":true}`, false, -1, `{depth=0;list=bullet;type=p;}`},
		{`{"type":"h"}`, false, -1, `{level=1;type=h;}`},
		{`{}`, false, -1, `{type=p;}`},
	} {
		var raw map[string]any
		json.Unmarshal([]byte(tc.raw), &raw)
		var w strings.Builder
		canon(&w, effAttrs(raw, tc.text, tc.prev))
		if w.String() != tc.want {
			t.Errorf("%s: got %s want %s", tc.raw, w.String(), tc.want)
		}
	}
}

// ---- convergence: browsers and the server, simulated ----

// simClient is a browser: the server's state as last confirmed, its own
// operations the server has not confirmed yet, and what it shows (both).
type simClient struct {
	sess    string
	next    int // next counter
	seq     int
	conf    *LModel
	pending []pushOp
	local   *LModel
	sent    int // pending[:sent] went to the server
	inbox   []liveLogged
}

func newSimClient(sess string, conf *LModel) *simClient {
	return &simClient{sess: sess, conf: conf.clone(), local: conf.clone()}
}

// edit makes one random local change, as a browser would.
func (c *simClient) edit(r *rand.Rand) {
	bs := c.local.blocks()
	var items []lid // visible items, in order
	for _, b := range bs {
		items = append(items, b.id)
		for _, ch := range b.chars {
			items = append(items, ch.id)
		}
	}
	var op LOp
	switch r.IntN(10) {
	case 0, 1, 2, 3: // type
		n := 1 + r.IntN(4)
		op = LOp{Op: "ins", ID: lid{c.sess, c.next}.String(), After: items[r.IntN(len(items))].String(), Items: []LItem{{T: strings.Repeat(string(rune('a'+r.IntN(26))), n)}}}
		c.next += n
	case 4: // new block
		op = LOp{Op: "ins", ID: lid{c.sess, c.next}.String(), After: items[r.IntN(len(items))].String(), Items: []LItem{{B: map[string]any{"type": "p"}}, {T: "n"}}}
		c.next += 2
	case 5, 6: // delete a few
		i := r.IntN(len(items))
		j := min(len(items), i+1+r.IntN(5))
		op = LOp{Op: "del", Spans: spansOf(items[i:j])}
	case 7: // format
		i := r.IntN(len(items))
		j := min(len(items), i+1+r.IntN(5))
		op = LOp{Op: "fmt", Spans: spansOf(items[i:j]), Mark: []string{"strong", "em", "code"}[r.IntN(3)]}
		if r.IntN(2) == 0 {
			op.Val = true
		}
	default: // a block's kind
		b := bs[r.IntN(len(bs))]
		attrs := []map[string]any{{"type": "h", "level": 2}, {"type": "p", "level": nil}, {"list": "bullet", "depth": 0}, {"list": nil, "depth": nil}, {"type": "quote"}}
		op = LOp{Op: "set", ID: b.id.String(), Attrs: attrs[r.IntN(len(attrs))]}
	}
	if err := op.validate(); err != nil {
		panic(err)
	}
	raw, _ := json.Marshal(&op)
	c.seq++
	c.pending = append(c.pending, pushOp{Sess: c.sess, Seq: c.seq, Op: raw})
	c.local.apply(&op)
}

// receive takes the server's operations in order: they go on the confirmed
// state, its own leave pending, and what it shows is rebuilt on top.
func (c *simClient) receive() {
	for _, l := range c.inbox {
		var op LOp
		json.Unmarshal(l.Op, &op)
		c.conf.apply(&op)
		if l.Sess == c.sess {
			k := slices.IndexFunc(c.pending, func(p pushOp) bool { return p.Seq == l.Seq })
			if k != 0 {
				panic("own operation out of order")
			}
			c.pending = c.pending[1:]
			c.sent--
		}
	}
	c.inbox = nil
	c.local = c.conf.clone()
	for _, p := range c.pending {
		var op LOp
		json.Unmarshal(p.Op, &op)
		c.local.apply(&op)
	}
}

// simServer applies pushes in arrival order and fans them out.
type simServer struct {
	m    *LModel
	rev  int
	seqs map[string]int
}

func (s *simServer) push(cs []*simClient, ops []pushOp) {
	for _, p := range ops {
		if p.Seq <= s.seqs[p.Sess] {
			continue
		}
		var op LOp
		json.Unmarshal(p.Op, &op)
		if err := op.validate(); err != nil {
			panic(err)
		}
		if !s.m.apply(&op) && (op.Op == "ins" || op.Op == "set") {
			panic("a browser's insert did not apply: " + string(p.Op))
		}
		s.rev++
		s.seqs[p.Sess] = p.Seq
		raw, _ := json.Marshal(&op)
		for _, c := range cs {
			c.inbox = append(c.inbox, liveLogged{Rev: s.rev, Sess: p.Sess, Seq: p.Seq, Op: raw})
		}
	}
}

// Any interleaving of edits, sends and receipts ends with every browser
// showing what the server has.
func TestLiveConvergence(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 1))
		start := liveFromMarkdown("# Doc\n\nfirst paragraph\n\n- a\n- b\n")
		srv := &simServer{m: start.clone(), seqs: map[string]int{}}
		var cs []*simClient
		for i := range 2 + r.IntN(3) {
			cs = append(cs, newSimClient(fmt.Sprintf("client%d", i), start))
		}
		for range 200 {
			c := cs[r.IntN(len(cs))]
			switch r.IntN(4) {
			case 0, 1:
				c.edit(r)
			case 2: // send what is unsent; sometimes resend everything (a reconnect)
				from := c.sent
				if r.IntN(5) == 0 {
					from = 0
				}
				srv.push(cs, c.pending[from:])
				c.sent = len(c.pending)
			case 3:
				c.receive()
			}
		}
		for _, c := range cs {
			srv.push(cs, c.pending[c.sent:])
			c.sent = len(c.pending)
		}
		for _, c := range cs {
			c.receive()
			if len(c.pending) != 0 {
				t.Fatalf("seed %d: %s still has %d pending", seed, c.sess, len(c.pending))
			}
			if c.local.hash() != srv.m.hash() || c.local.markdown() != srv.m.markdown() {
				t.Fatalf("seed %d: %s diverged\n%s\n---\n%s", seed, c.sess, c.local.markdown(), srv.m.markdown())
			}
		}
		if srv.m.runs[0].s != rootSess || srv.m.runs[0].d {
			t.Fatalf("seed %d: lost the root", seed)
		}
		// the markdown of whatever came out reads back as the same blocks
		md := srv.m.markdown()
		if liveFromMarkdown(md).markdown() != md {
			t.Fatalf("seed %d: markdown not stable:\n%s", seed, md)
		}
	}
}

// ---- the server's live copy ----

func liveServer(t *testing.T, st *Store) (*Server, *User) {
	t.Helper()
	s, err := newServer(&Config{BaseURL: "https://x", Auth: "dev", Addr: "127.0.0.1:0", MaxVersionBytes: 1 << 20}, st)
	must(t, err)
	u, err := st.upsertUser("dev|owner", "owner@example.com", "Owner")
	must(t, err)
	return s, u
}

func push(sess string, seq int, op string) pushOp {
	return pushOp{Sess: sess, Seq: seq, Op: json.RawMessage(op)}
}

func TestLiveDocStore(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "", "", "# Notes\n\nhello\n", nil)
		must(t, err)
		if a.Title != "Notes" || a.Kind != kindLive {
			t.Fatalf("%+v", a)
		}
		d, err := s.liveDoc(a.ID)
		must(t, err)
		if d.rev != 0 || visText(d.m) != "h:Notes|p:hello" {
			t.Fatalf("rev %d %s", d.rev, visText(d.m))
		}
		hello := d.m.blocks()[1].chars[4].id.String() // the "o"
		d.mu.Lock()
		logged, rejects, err := s.commit(d, []pushOp{
			push("browser1", 1, `{"op":"ins","id":"browser1.0","after":"`+hello+`","items":[{"t":" world"}]}`),
			push("browser1", 1, `{"op":"ins","id":"browser1.0","after":"`+hello+`","items":[{"t":" again"}]}`), // a resend: skipped
			push("browser1", 2, `{"op":"ins","id":"browser1.0","after":"0.0","items":[{"t":"x"}]}`),            // reuses an id
			push("browser1", 3, `{"op":"set","id":"nosuch.1","attrs":{"type":"h"}}`),                           // no such block
			push("BAD", 4, `{"op":"del","spans":[["0",0,1]]}`),
			push("browser1", 5, `{"op":"fmt","spans":[["browser1",1,6]],"mark":"em","val":true}`),
		}, "user:owner@example.com", false)
		d.mu.Unlock()
		must(t, err)
		if len(logged) != 2 || len(rejects) != 3 || d.rev != 2 {
			t.Fatalf("logged %d rejects %v rev %d", len(logged), rejects, d.rev)
		}
		if got := d.m.markdown(); got != "# Notes\n\nhello *world*\n" {
			t.Fatalf("%q", got)
		}
		// many single-character pushes: snapshots every liveSnapEvery revs
		after := "browser1.5"
		d.mu.Lock()
		for i := range 2*liveSnapEvery + 10 {
			id := fmt.Sprintf("browser2.%d", i)
			_, rj, err := s.commit(d, []pushOp{push("browser2", i+1, `{"op":"ins","id":"`+id+`","after":"`+after+`","items":[{"t":"!"}]}`)}, "user:owner@example.com", false)
			must(t, err)
			if len(rj) > 0 {
				t.Fatal(rj)
			}
			after = id
		}
		hash, rev := d.m.hash(), d.rev
		d.mu.Unlock()
		var snaps int
		st.db.QueryRow(`SELECT COUNT(*) FROM live_snaps WHERE artifact_id=?`, a.ID).Scan(&snaps)
		if snaps != 3 {
			t.Fatalf("%d snapshots", snaps)
		}
		// the store rebuilds any rev, and a reload from it matches the copy in memory
		m, seqs, n, err := st.liveAt(a.ID, 2)
		must(t, err)
		if n != 2 || m.markdown() != "# Notes\n\nhello *world*\n" || seqs["browser1"] != 5 {
			t.Fatalf("at 2: %d %q %v", n, m.markdown(), seqs)
		}
		s.live.mu.Lock()
		delete(s.live.docs, a.ID)
		s.live.mu.Unlock()
		d2, err := s.liveDoc(a.ID)
		must(t, err)
		if d2 == d || d2.m.hash() != hash || d2.rev != rev || d2.seqs["browser2"] != 2*liveSnapEvery+10 {
			t.Fatalf("reload: rev %d vs %d", d2.rev, rev)
		}
		// a write the store refuses (a rev someone else took) drops the copy
		_, err = st.db.Exec(`INSERT INTO live_ops(artifact_id, rev, sess, seq, op, author, created_at) VALUES(?,?,?,?,?,?,?)`, a.ID, rev+1, "other1", 1, `{}`, "x", 0)
		must(t, err)
		d2.mu.Lock()
		_, _, err = s.commit(d2, []pushOp{push("browser3", 1, `{"op":"del","spans":[["browser2",0,1]]}`)}, "", false)
		d2.mu.Unlock()
		if err == nil || !d2.broken.Load() {
			t.Fatal("a conflicting write was not refused")
		}
		if d3, _ := s.liveDoc(a.ID); d3 == d2 {
			t.Fatal("kept a broken copy")
		}
	})
}

func TestLiveCheckpoint(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "start\n", nil)
		must(t, err)
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		s.commit(d, []pushOp{push("browser1", 1, `{"op":"ins","id":"browser1.0","after":"0.0","items":[{"t":"re"}]}`)}, "user:ann@example.com", false)
		d.mu.Unlock()
		s.liveTick(time.Now(), false) // too soon
		if a2, _ := st.artifact(a.ID); a2.Head != 1 {
			t.Fatal("saved too soon")
		}
		s.liveTick(time.Now().Add(liveIdleSave), false)
		a2, _ := st.artifact(a.ID)
		if a2.Head != 2 {
			t.Fatalf("head %d", a2.Head)
		}
		md, _ := st.versionHTML(a.ID, 2)
		vs, _ := st.versions(a.ID)
		if md != "restart\n" || vs[0].Author != "user:ann@example.com" {
			t.Fatalf("%q %+v", md, vs[0])
		}
		// nothing new: no version; idle and closed: forgotten
		s.liveTick(time.Now().Add(liveIdleSave), true)
		if a3, _ := st.artifact(a.ID); a3.Head != 2 {
			t.Fatal("saved an unchanged document")
		}
		s.liveTick(time.Now().Add(liveEvictIdle), false)
		if s.live.docs[a.ID] != nil {
			t.Fatal("idle document kept")
		}
		// restore writes the old text through the live copy
		na, err := s.opRestore(a.ID, 1, 2, "user:ann@example.com")
		must(t, err)
		if na.Head != 3 {
			t.Fatalf("head %d", na.Head)
		}
		if md, _ := s.liveMarkdown(a.ID); md != "start\n" {
			t.Fatalf("%q", md)
		}
		if _, err := s.opRestore(a.ID, 1, 2, "x"); err == nil {
			t.Fatal("restore with an old base")
		}
		// deleting drops the copy; nothing writes to it after
		d, _ = s.liveDoc(a.ID)
		must(t, st.deleteArtifact(a.ID))
		s.hub.artifactDeleted(a.ID)
		if !d.broken.Load() || s.live.docs[a.ID] != nil {
			t.Fatal("deleted document kept")
		}
		var n int
		st.db.QueryRow(`SELECT COUNT(*) FROM live_ops WHERE artifact_id=?`, a.ID).Scan(&n)
		if n != 0 {
			t.Fatalf("%d ops left", n)
		}
	})
}

// ---- agents: read and update over MCP ----

// call runs a tool and returns its JSON result and any second content part.
func call(t *testing.T, s *Server, p *Principal, name string, args map[string]any) (map[string]any, string, bool) {
	t.Helper()
	b, _ := json.Marshal(args)
	res := s.callTool(p, nil, name, b)
	var out map[string]any
	json.Unmarshal([]byte(res.Content[0]["text"].(string)), &out)
	extra := ""
	if len(res.Content) > 1 {
		extra = res.Content[1]["text"].(string)
	}
	return out, extra, res.IsError
}

// blockIDs reads the ids and hashes out of a read.
func blockIDs(doc string) (ids, hs []string) {
	for _, ln := range strings.Split(doc, "\n") {
		if strings.HasPrefix(ln, `<b id="`) {
			f := strings.SplitN(ln, `"`, 5)
			ids, hs = append(ids, f[1]), append(hs, f[3])
		}
	}
	return
}

func TestLiveMCP(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		out, _, isErr := call(t, s, p, "create", map[string]any{"live": true, "markdown": "# Plan\n\nWe ship on **Friday**.\n\n<?pending risks?>\n\n- one\n- two\n"})
		if isErr || out["kind"] != kindLive {
			t.Fatalf("create: %v", out)
		}
		id := out["id"].(string)
		if _, _, isErr := call(t, s, p, "create", map[string]any{"live": true, "html": "<p>x</p>"}); !isErr {
			t.Fatal("a live page")
		}

		out, doc, isErr := call(t, s, p, "read", map[string]any{"id": id})
		if isErr || out["rev"] != 0.0 || out["blocks"] != 5.0 {
			t.Fatalf("read: %v", out)
		}
		ids, hs := blockIDs(doc)
		if len(ids) != 5 || ids[0] != "0.0" || !strings.Contains(doc, `>We ship on **Friday**.</b>`) || !strings.Contains(doc, `>- one</b>`) {
			t.Fatalf("doc:\n%s", doc)
		}

		upd := func(ops ...map[string]any) (map[string]any, bool) {
			out, _, isErr := call(t, s, p, "update", map[string]any{"id": id, "ops": ops})
			return out, isErr
		}
		// words: replace keeps the marks of what it replaces
		if out, isErr := upd(map[string]any{"op": "replace", "find": "Friday", "with": "Monday"}); isErr {
			t.Fatal(out)
		}
		md, _ := s.liveMarkdown(id)
		if !strings.Contains(md, "We ship on **Monday**.") {
			t.Fatal(md)
		}
		for _, tc := range []struct {
			op   map[string]any
			code string
		}{
			{map[string]any{"op": "replace", "find": "Tuesday", "with": "x"}, "find_none"},
			{map[string]any{"op": "delete", "find": "e"}, "find_ambiguous"},
			{map[string]any{"op": "replace", "block": ids[1], "markdown": "x"}, "missing_guard"},
			{map[string]any{"op": "replace", "block": ids[1], "markdown": "x", "if_hash": hs[1]}, "guard_mismatch"}, // changed by the replace above
			{map[string]any{"op": "delete", "block": "nosuch.1", "force": true}, "block_gone"},
			{map[string]any{"op": "set", "block": ids[0], "attrs": map[string]any{"type": "nope"}}, "invalid_argument"},
			{map[string]any{"op": "format", "find": "Plan", "mark": "link", "value": "javascript:x"}, "invalid_argument"},
			{map[string]any{"op": "insert", "markdown": "x", "after": "nosuch.1"}, "block_gone"},
		} {
			out, isErr := upd(tc.op)
			if !isErr || out["error"] != tc.code {
				t.Errorf("%v: %v", tc.op, out)
			}
		}
		// a failing step undoes the ones before it
		before, _ := s.liveMarkdown(id)
		if _, isErr := upd(map[string]any{"op": "insert", "markdown": "added", "at": "end"}, map[string]any{"op": "delete", "find": "nothing like this"}); !isErr {
			t.Fatal("bad batch applied")
		}
		if after, _ := s.liveMarkdown(id); after != before {
			t.Fatal("a refused batch changed the document")
		}
		// blocks: the placeholder needs no guard; if_rev guards against changes since a read
		out, isErr = upd(
			map[string]any{"op": "replace", "block": ids[2], "markdown": "## Risks\n\nNone."},
			map[string]any{"op": "set", "block": ids[3], "attrs": map[string]any{"list": "check"}},
			map[string]any{"op": "format", "find": "Plan", "mark": "em", "value": true},
			map[string]any{"op": "insert", "markdown": "Intro.", "after": ids[0]},
			map[string]any{"op": "insert", "markdown": "# Top", "at": "start"},
		)
		if isErr {
			t.Fatal(out)
		}
		md, _ = s.liveMarkdown(id)
		want := "# Top\n\n# *Plan*\n\nIntro.\n\nWe ship on **Monday**.\n\n## Risks\n\nNone.\n\n- [ ] one\n- two\n"
		if md != want {
			t.Fatalf("got\n%s\nwant\n%s", md, want)
		}
		rev := int(out["rev"].(float64))
		res := out["results"].([]any)
		if len(res) != 5 || len(res[0].(map[string]any)["blocks"].([]any)) != 2 {
			t.Fatalf("results %v", res)
		}
		_, doc, _ = call(t, s, p, "read", map[string]any{"id": id})
		ids, hs = blockIDs(doc)
		if out, isErr := upd(map[string]any{"op": "delete", "block": ids[2], "if_rev": rev}); isErr {
			t.Fatal(out)
		}
		// the first block changed in the batch's last step
		if out, _ := upd(map[string]any{"op": "replace", "block": ids[0], "markdown": "x", "if_rev": rev - 1}); out["error"] != "guard_mismatch" {
			t.Fatalf("if_rev before a change: %v", out)
		}
		if out, isErr := upd(map[string]any{"op": "replace", "blocks": []string{ids[0], ids[1]}, "markdown": "# Plan", "if_hash": hs[0] + "x", "force": true}); isErr {
			t.Fatal(out)
		}
		md, _ = s.liveMarkdown(id)
		if !strings.HasPrefix(md, "# Plan\n\nWe ship") {
			t.Fatal(md)
		}
		// since_rev: what changed, and what went
		out, doc, _ = call(t, s, p, "read", map[string]any{"id": id, "since_rev": rev})
		if !strings.Contains(doc, "<gone id=") || strings.Contains(doc, "None.") {
			t.Fatalf("since_rev:\n%s", doc)
		}
		// at_rev, find, block, outline
		_, doc, _ = call(t, s, p, "read", map[string]any{"id": id, "at_rev": 0})
		if !strings.Contains(doc, "Friday") {
			t.Fatal(doc)
		}
		_, doc, _ = call(t, s, p, "read", map[string]any{"id": id, "find": "monday"})
		if strings.Count(doc, "<b ") != 1 {
			t.Fatal(doc)
		}
		if out, _, isErr := call(t, s, p, "read", map[string]any{"id": id, "block": "nosuch.1"}); !isErr || out["error"] != "block_gone" {
			t.Fatal(out)
		}
		// edit is refused; rewrite takes the rev; read of an old version is its markdown
		if out, _, isErr := call(t, s, p, "edit", map[string]any{"id": id, "base_version": 1, "edits": []map[string]any{{"old_text": "a", "new_text": "b"}}}); !isErr || !strings.Contains(out["message"].(string), "update") {
			t.Fatal(out)
		}
		out, doc, _ = call(t, s, p, "read", map[string]any{"id": id})
		cur := int(out["rev"].(float64))
		if out, _, isErr := call(t, s, p, "rewrite", map[string]any{"id": id, "base_version": cur - 1, "markdown": "new"}); !isErr || out["error"] != "conflict" {
			t.Fatal(out)
		}
		out, _, isErr = call(t, s, p, "rewrite", map[string]any{"id": id, "base_version": cur, "markdown": "# New\n\ntext"})
		if isErr || out["rev"] == nil {
			t.Fatal(out)
		}
		if md, _ := s.liveMarkdown(id); md != "# New\n\ntext\n" {
			t.Fatal(md)
		}
		out, doc, _ = call(t, s, p, "read", map[string]any{"id": id, "version": 1})
		if out["rev"] != nil || !strings.Contains(doc, "Friday") {
			t.Fatalf("old version: %v %s", out, doc)
		}
		// update is for live documents only; a viewer can't
		page, _, _ := call(t, s, p, "create", map[string]any{"markdown": "# x"})
		if out, _, isErr := call(t, s, p, "update", map[string]any{"id": page["id"], "ops": []map[string]any{{"op": "delete", "find": "x"}}}); !isErr || out["error"] != "invalid_argument" {
			t.Fatal(out)
		}
		bob, _ := st.upsertUser("dev|bob", "bob@example.com", "Bob")
		st.setGrant(id, Grant{Audience: "email:bob@example.com", Level: "view"})
		pb := &Principal{User: bob, Label: "agent"}
		if _, doc, isErr := call(t, s, pb, "read", map[string]any{"id": id}); isErr || !strings.Contains(doc, "text") {
			t.Fatal("viewer read")
		}
		if out, _, isErr := call(t, s, pb, "update", map[string]any{"id": id, "ops": []map[string]any{{"op": "delete", "find": "text"}}}); !isErr || out["error"] != "not_permitted" {
			t.Fatal(out)
		}
		// an agent's cursor shows where it wrote
		d, _ := s.liveDoc(id)
		if d.agents["agent:Claude"] == nil {
			t.Fatal("no agent cursor")
		}
	})
}

// ---- browsers over the WebSocket ----

type wsClient struct {
	t    *testing.T
	c    *websocket.Conn
	id   int
	evs  chan map[string]any
	res  chan map[string]any
	stop context.CancelFunc
}

func dialLive(t *testing.T, base, aid, cookie string) *wsClient {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h := http.Header{"Origin": {base}, "Cookie": {sessionCookie + "=" + cookie}}
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/ws/"+aid, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(8 << 20)
	w := &wsClient{t: t, c: c, evs: make(chan map[string]any, 100), res: make(chan map[string]any, 10), stop: cancel}
	go func() {
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			var m map[string]any
			json.Unmarshal(b, &m)
			if m["re"] != nil {
				w.res <- m
			} else {
				w.evs <- m
			}
		}
	}()
	t.Cleanup(func() { cancel(); c.CloseNow() })
	return w
}

func (w *wsClient) call(m map[string]any) map[string]any {
	w.t.Helper()
	w.id++
	m["id"] = w.id
	b, _ := json.Marshal(m)
	if err := w.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		w.t.Fatal(err)
	}
	select {
	case r := <-w.res:
		return r
	case <-time.After(5 * time.Second):
		w.t.Fatal("no reply to", m["op"])
	}
	return nil
}

// next waits for the next event named ev, skipping others.
func (w *wsClient) next(ev string) map[string]any {
	w.t.Helper()
	for {
		select {
		case m := <-w.evs:
			if m["ev"] == ev {
				return m
			}
		case <-time.After(5 * time.Second):
			w.t.Fatal("no event", ev)
			return nil
		}
	}
}

func TestLiveWebSocket(t *testing.T) {
	srv := httptest.NewServer(nil)
	defer srv.Close()
	st, err := openStore(filepath.Join(t.TempDir(), "v.db"))
	must(t, err)
	defer st.close()
	s, err := newServer(&Config{BaseURL: srv.URL, Auth: "dev", Addr: "127.0.0.1:0", MaxVersionBytes: 1 << 20}, st)
	must(t, err)
	srv.Config.Handler = s.routes()
	cookie := func(email string) string {
		u, _ := st.upsertUser("dev|"+email, email, strings.Split(email, "@")[0])
		tok, _, err := st.createSession(u.ID, time.Hour)
		must(t, err)
		return tok
	}
	owner := cookie("ann@example.com")
	ownerU, _ := st.userByEmail("ann@example.com")
	a, _, err := s.opCreate(&Principal{User: ownerU, Label: "user"}, kindLive, "Doc", "", "hello\n", nil)
	must(t, err)
	st.setGrant(a.ID, Grant{Audience: "email:bob@example.com", Level: "edit"})
	st.setGrant(a.ID, Grant{Audience: "email:carol@example.com", Level: "view"})
	st.setGrant(a.ID, Grant{Audience: "email:dave@example.com", Level: "view", Pinned: 1})

	ann := dialLive(t, srv.URL, a.ID, owner)
	bob := dialLive(t, srv.URL, a.ID, cookie("bob@example.com"))
	carol := dialLive(t, srv.URL, a.ID, cookie("carol@example.com"))
	dave := dialLive(t, srv.URL, a.ID, cookie("dave@example.com"))

	j := ann.call(map[string]any{"op": "live.join", "sessions": []string{"annsess1"}})
	r := j["result"].(map[string]any)
	if r["rev"] != 0.0 || r["state"] == nil || r["seqs"].(map[string]any)["annsess1"] != 0.0 {
		t.Fatalf("join: %v", j)
	}
	bob.call(map[string]any{"op": "live.join", "since": 0})
	carol.call(map[string]any{"op": "live.join"})
	if r := dave.call(map[string]any{"op": "live.join"}); r["error"] == nil {
		t.Fatal("a pinned viewer joined the live document")
	}

	// ann types; everyone gets it, in order, with her session and seq
	o := ann.call(map[string]any{"op": "live.push", "ops": []pushOp{push("annsess1", 1, `{"op":"ins","id":"annsess1.0","after":"0.0","items":[{"t":"Oh, "}]}`)}})
	if o["result"] != true {
		t.Fatal(o)
	}
	for _, c := range []*wsClient{ann, bob, carol} {
		ev := c.next("live.ops")
		ops := ev["ops"].([]any)
		if len(ops) != 1 || ops[0].(map[string]any)["rev"] != 1.0 || ops[0].(map[string]any)["sess"] != "annsess1" {
			t.Fatalf("ops: %v", ev)
		}
	}
	// a resend is skipped; a bad op is rejected to its sender only
	ann.call(map[string]any{"op": "live.push", "ops": []pushOp{push("annsess1", 1, `{"op":"ins","id":"annsess1.0","after":"0.0","items":[{"t":"Oh, "}]}`), push("annsess1", 2, `{"op":"ins","id":"annsess1.0","after":"0.0","items":[{"t":"dup"}]}`)}})
	if ev := ann.next("live.reject"); ev["seq"] != 2.0 {
		t.Fatal(ev)
	}
	// viewers can't write or show a cursor
	if r := carol.call(map[string]any{"op": "live.push", "ops": []pushOp{push("carolse1", 1, `{"op":"del","spans":[["annsess1",0,1]]}`)}}); r["error"] == nil {
		t.Fatal("a viewer wrote")
	}
	if r := carol.call(map[string]any{"op": "live.cursor", "a": "0.0", "h": "0.0"}); r["error"] == nil {
		t.Fatal("a viewer's cursor")
	}
	// cursors go to the others
	bob.call(map[string]any{"op": "live.cursor", "a": "annsess1.2", "h": "annsess1.2"})
	ev := ann.next("live.cursors")
	peers := ev["peers"].([]any)
	if len(peers) != 1 || peers[0].(map[string]any)["a"] != "annsess1.2" || peers[0].(map[string]any)["name"] != "bob" {
		t.Fatalf("cursors: %v", ev)
	}
	// nobody pushes under someone else's session, nor past the counters
	if r := bob.call(map[string]any{"op": "live.push", "ops": []pushOp{
		push("annsess1", 3, `{"op":"del","spans":[["annsess1",0,1]]}`),
		push("bobsess1", 1<<40, `{"op":"del","spans":[["annsess1",0,1]]}`),
	}}); r["result"] != true {
		t.Fatal(r)
	}
	for _, want := range []string{"someone else's", "bad session or seq"} {
		if ev := bob.next("live.reject"); !strings.Contains(ev["error"].(string), want) {
			t.Fatalf("want %q: %v", want, ev)
		}
	}
	// a viewer catching up gets the state (no deleted text), never the operations
	if r := carol.call(map[string]any{"op": "live.join", "since": 0})["result"].(map[string]any); r["state"] == nil || r["ops"] != nil {
		t.Fatalf("viewer since: %v", r)
	}
	if r := carol.call(map[string]any{"op": "live.join", "sessions": make([]string, liveJoinSessions+1)}); r["error"] == nil {
		t.Fatal("too many sessions")
	}
	// a late joiner since rev 0 gets the ops, not the state; the hash agrees
	late := dialLive(t, srv.URL, a.ID, owner)
	j = late.call(map[string]any{"op": "live.join", "since": 0})
	r = j["result"].(map[string]any)
	if r["state"] != nil || len(r["ops"].([]any)) != 1 {
		t.Fatalf("since: %v", r)
	}
	d, _ := s.liveDoc(a.ID)
	if h := late.call(map[string]any{"op": "live.hash", "rev": 1, "hash": d.m.hash()}); h["result"].(map[string]any)["ok"] != true {
		t.Fatal(h)
	}
	// bob leaves: ann's cursor list empties
	bob.stop()
	if ev := ann.next("live.cursors"); len(ev["peers"].([]any)) != 0 {
		t.Fatal(ev)
	}
	// a viewer, who has no cursor, leaves: nobody is told
	carol.call(map[string]any{"op": "live.leave"})
	late.call(map[string]any{"op": "live.cursor", "a": "annsess1.1", "h": "annsess1.1"})
	if ev := ann.next("live.cursors"); len(ev["peers"].([]any)) != 1 {
		t.Fatalf("after a viewer left: %v", ev)
	}
	// a viewer pinned to the head gets a page, unpinned the editor: a cached
	// copy of one never answers for the other
	daveTok := cookie("dave@example.com")
	frame := func(etag string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", srv.URL+"/c/"+a.ID+"/0", nil)
		req.Header.Set("Cookie", sessionCookie+"="+daveTok)
		req.Header.Set("Sec-Fetch-Dest", "iframe")
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}
	res, body := frame("")
	if res.StatusCode != 200 || strings.Contains(body, `id="lbar"`) {
		t.Fatalf("pinned frame: %d", res.StatusCode)
	}
	st.setGrant(a.ID, Grant{Audience: "email:dave@example.com", Level: "view"})
	if res, body := frame(res.Header.Get("ETag")); res.StatusCode != 200 || !strings.Contains(body, `id="lbar"`) {
		t.Fatalf("unpinned frame: %d", res.StatusCode)
	}
}

// ---- the browser's copy of the model agrees ----

// shapeIDs writes blocks with ids, attributes and per-character marks, as
// testdata/live_model_check.js does.
func shapeIDs(m *LModel) string {
	var out []string
	for _, b := range m.blocks() {
		var w strings.Builder
		w.WriteString(b.id.String())
		canon(&w, b.at)
		for _, c := range b.chars {
			w.WriteRune(c.ch)
			canon(&w, c.m)
		}
		out = append(out, w.String())
	}
	return strings.Join(out, "\n")
}

func TestLiveModelMatchesJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	type step struct {
		Op      json.RawMessage  `json:"op"`
		Changed bool             `json:"changed"`
		Hash    string           `json:"hash"`
		Shape   *string          `json:"shape,omitempty"`
		Spans   []map[string]any `json:"spans,omitempty"`
	}
	type tcase struct {
		Start [][]any `json:"start"`
		Steps []step  `json:"steps"`
	}
	var v struct {
		Cases []tcase          `json:"cases"`
		Eff   []map[string]any `json:"eff"`
		Hrefs []map[string]any `json:"hrefs"`
	}
	for _, h := range []string{"https://x.co", "http://x.co/a b", "https://x.co/(p)", "HTTPS://X.CO", "https:x.co", "https:///x.co",
		"http://?x", "http://", "mailto:a@b.co", "MAILTO:a@b.co", "mailto:", "mailto:?to=a@b.co", "mailto://x", "mailto:#x",
		"javascript:alert(1)", "data:text/html,x", "https://x.co/%zz", "https://x.co/%41", "https://x.co/\u0001", "ftp://x.co",
		"https://x.co/" + strings.Repeat("é", 1100), "https://x.co/" + strings.Repeat("a", 2030), "//x.co", "x.co", "https://x.co:80/a?b=c#d", "https://example.org\\path", "https://example.org/a\\b", "https://x.co/?q=\\", "https://x.co/#\\", "https://example.com/?q=%zz", "https://x.co/#%4", "https://x.co/?a=%41", "https://bücher.de/ä", "http://x.co:99999", "https://[::1]/", "https://ex%61mple.com", "https://us%61er@x.co/", "http://[fe80::1%25en0]/", "https://a@b@x%2eco", "https://josé@example.com/", "https://x.co/@a?b@c#@", "https://%C3%A9.com/", "HTTPS://%41.co", "https://example.com ", " https://x.co", "https://x.co/\u00a0", "mailto:a@b.co ", "https://{region}.api.example.com/v1", "https://a{b.com/", "https://a`b.com/", "https://ex<a>mple.com/", "https://a^b.co", "https://a|b.co", "https://a\"b.co", "https://a}b.co", "https://a'b.co", "https://a~b.co", "https://a!b.co/", "https://a$b.co", "https://a=b.co", "https://a b.co"} {
		v.Hrefs = append(v.Hrefs, map[string]any{"h": h, "ok": validHref(h)})
	}
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 3))
		start := liveFromMarkdown("# Doc 🦭\n\nfirst *paragraph*\n\n- a\n  - b\n\n```go\nx\n```\n")
		c := newSimClient("client1", start)
		tc := tcase{Start: start.state()}
		for i := range 150 {
			before := c.local.clone()
			c.edit(r) // makes an op and applies it: undo that, the step applies it
			c.local = before
			p := c.pending[len(c.pending)-1]
			c.pending = c.pending[:len(c.pending)-1]
			var op LOp
			json.Unmarshal(p.Op, &op)
			if i%7 == 6 { // spans in any order, overlapping, over deleted items too
				var ids []lid
				for _, run := range c.local.runs {
					for k := range run.n() {
						if r.IntN(3) == 0 {
							ids = append(ids, lid{run.s, run.c + k})
						}
					}
				}
				if len(ids) > 0 {
					sp := spansOf(ids)
					sp = append(sp, lspan{s: ids[0].s, from: ids[0].c, to: ids[0].c + 3})
					r.Shuffle(len(sp), func(i, j int) { sp[i], sp[j] = sp[j], sp[i] })
					op = LOp{Op: "fmt", Spans: sp, Mark: "strike", Val: true}
					if i%14 == 13 {
						op = LOp{Op: "del", Spans: sp}
					}
				}
			}
			if i%10 == 9 { // sometimes another session's text, or an op naming nothing
				op = LOp{Op: "ins", ID: fmt.Sprintf("other%d.%d", seed, i), After: "nosuch1.5", Items: []LItem{{T: "é😀x"}}}
				if i%20 == 19 {
					op.After = c.local.blocks()[0].id.String()
				}
			}
			raw, _ := json.Marshal(&op)
			s := step{Op: raw, Changed: c.local.apply(&op), Hash: c.local.hash()}
			if i%3 == 0 {
				sh := shapeIDs(c.local)
				s.Shape = &sh
				var ids []lid // deleted items and markers too
				for _, run := range c.local.runs {
					for k := range run.n() {
						ids = append(ids, lid{run.s, run.c + k})
					}
				}
				for range 4 {
					a, b := ids[r.IntN(len(ids))], ids[r.IntN(len(ids))]
					txt, ok := c.local.span(a, b)
					s.Spans = append(s.Spans, map[string]any{"a": a.String(), "b": b.String(), "text": txt, "ok": ok})
				}
			}
			tc.Steps = append(tc.Steps, s)
		}
		v.Cases = append(v.Cases, tc)
	}
	for _, raw := range []string{`{"type":"hr"}`, `{"type":"quote","list":"bullet","depth":0}`, `{"type":"p","list":"ordered","depth":5}`,
		`{"type":"code","list":"check","checked":true,"lang":"go"}`, `{"type":"h","level":9}`, `{"type":"pending","intent":"x"}`, `{"type":"pending","intent":"a;b=1;\\c"}`, `{"type":"zz","list":"zz"}`} {
		var m map[string]any
		json.Unmarshal([]byte(raw), &m)
		for _, txt := range []bool{false, true} {
			for _, prev := range []int{-1, 0, 3} {
				var w strings.Builder
				canon(&w, effAttrs(m, txt, prev))
				v.Eff = append(v.Eff, map[string]any{"raw": m, "text": txt, "prev": prev, "want": w.String()})
			}
		}
	}
	f := filepath.Join(t.TempDir(), "vectors.json")
	b, _ := json.Marshal(v)
	must(t, os.WriteFile(f, b, 0o644))
	out, err := exec.Command(node, "testdata/live_model_check.js", f).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Fixes from review: server batches are all or none, big inserts are
// chunked, markers need a type, viewers get no deleted text, edits stored
// before a restart still reach a version, and filtered since_rev reads.
func TestLiveReviewFixes(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "# Title\n\nkeep this\n\nsecret words\n", nil)
		must(t, err)

		// a rewrite bigger than one insert may hold
		long := strings.Repeat("abcdefghij", 2500) // 25000 characters
		if _, err := s.liveReplace(a.ID, "# Big\n\n"+long+"\n", "agent:Claude", "", nil, nil); err != nil {
			t.Fatal(err)
		}
		if md, _ := s.liveMarkdown(a.ID); md != "# Big\n\n"+long+"\n" {
			t.Fatalf("big rewrite: %d bytes", len(md))
		}
		// a batch with a bad operation changes nothing
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		rev := d.rev
		w := newOpWriter()
		ops := append(deleteBlocksOps(d.m.blocks(), 1, 2), LOp{Op: "set", ID: "nosuch.1", Attrs: map[string]any{"type": "h"}})
		_, err = s.serverOps(d, w, ops, "agent:Claude")
		after := d.rev
		d.mu.Unlock()
		if err == nil || after != rev {
			t.Fatalf("partial batch: %v, rev %d -> %d", err, rev, after)
		}
		for _, bad := range []string{
			`{"op":"ins","id":"x123456.0","after":"0.0","items":[{"b":{}}]}`,
			`{"op":"set","id":"0.0","attrs":{"type":null}}`,
		} {
			var op LOp
			must(t, json.Unmarshal([]byte(bad), &op))
			if op.validate() == nil {
				t.Errorf("accepted %s", bad)
			}
		}

		// a fragmented document: more spans than one delete may name
		var frag strings.Builder
		for i := 0; i < 25000; i++ {
			frag.WriteString("ab")
		}
		_, err = s.liveReplace(a.ID, frag.String()+"\n", "agent:Claude", "", nil, nil)
		must(t, err)
		d.mu.Lock()
		var dead []lid
		for i, c := range d.m.blocks()[0].chars {
			if i%2 == 1 {
				dead = append(dead, c.id)
			}
		}
		_, err = s.serverOps(d, newOpWriter(), []LOp{{Op: "del", Spans: spansOf(dead)}}, "agent:Claude")
		d.mu.Unlock()
		must(t, err)
		if _, err := s.liveReplace(a.ID, "short\n", "agent:Claude", "", nil, nil); err != nil {
			t.Fatalf("rewriting a fragmented document: %v", err)
		}

		// deleted text: an editor's state has it, a viewer's doesn't, and both hash alike
		_, err = s.liveReplace(a.ID, "# Title\n\nkeep this\n\nsecret words\n", "agent:Claude", "", nil, nil)
		must(t, err)
		_, err = s.liveUpdate(p, a.ID, []UpdateOp{{Op: "delete", Find: "secret words"}})
		must(t, err)
		d.mu.Lock()
		full, _ := json.Marshal(d.m.state())
		red, _ := json.Marshal(d.m.redacted())
		h := d.m.hash()
		d.mu.Unlock()
		if !strings.Contains(string(full), "secret") || strings.Contains(string(red), "secret") {
			t.Fatalf("redacted: %s", red)
		}
		var rows []json.RawMessage
		must(t, json.Unmarshal(red, &rows))
		if m, err := loadLModel(rows); err != nil || m.hash() != h {
			t.Fatalf("redacted state hashes differently: %v", err)
		}
		art, _ := st.artifact(a.ID)
		_, err = s.opShare(art, "viewer@example.com", "view", 0)
		must(t, err)
		vu, _ := st.upsertUser("dev|viewer", "viewer@example.com", "Viewer")
		if _, _, isErr := call(t, s, &Principal{User: vu, Label: "agent:x"}, "read", map[string]any{"id": a.ID, "at_rev": 0}); !isErr {
			t.Fatal("a viewer read history with at_rev")
		}

		// since_rev with a filter: blocks that are still there are not gone
		out, doc, _ := call(t, s, p, "read", map[string]any{"id": a.ID})
		r0 := int(out["rev"].(float64))
		_, err = s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: "keep", With: ptr("kept")}})
		must(t, err)
		_, doc, _ = call(t, s, p, "read", map[string]any{"id": a.ID, "since_rev": r0, "find": "Title"})
		if strings.Contains(doc, "<gone") {
			t.Fatalf("survivors reported gone:\n%s", doc)
		}

		// edits stored but not in a version when the server stopped
		d.mu.Lock()
		d.changed = time.Time{} // as if never saved
		d.mu.Unlock()
		s.live.mu.Lock()
		delete(s.live.docs, a.ID)
		s.live.mu.Unlock()
		d, _ = s.liveDoc(a.ID)
		if d.changed.IsZero() {
			t.Fatal("unsaved edits not noticed after a restart")
		}
	})
}

func ptr[T any](v T) *T { return &v }

// One delete or format naming many spans (in any order, overlapping) does
// what naming them one at a time does.
// A thread's words across blocks part where each block does: an empty
// paragraph put between them is a change (review round 13).
func TestLiveSpanBreaks(t *testing.T) {
	m := liveFromMarkdown("A\n\nB\n")
	ids, _ := chars(m)
	if w, _ := m.span(ids[0], ids[1]); w != "A\nB" {
		t.Fatalf("%q", w)
	}
	m.apply(lop(t, `{"op":"ins","id":"zzzzzz.0","after":"`+ids[0].String()+`","items":[{"b":{"type":"p"}}]}`))
	if w, _ := m.span(ids[0], ids[1]); w != "A\n\nB" {
		t.Fatalf("an empty paragraph between: %q", w)
	}
}

func TestLiveSpansOnePass(t *testing.T) {
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 9))
		c := newSimClient("client1", liveFromMarkdown("# Doc\n\nsome *text* here\n\n- a\n- b\n"))
		for range 30 {
			c.edit(r)
		}
		var ids []lid
		for _, run := range c.local.runs {
			for k := range run.n() {
				if r.IntN(2) == 0 {
					ids = append(ids, lid{run.s, run.c + k})
				}
			}
		}
		sp := append(spansOf(ids), spansOf(ids[:len(ids)/2])...)
		r.Shuffle(len(sp), func(i, j int) { sp[i], sp[j] = sp[j], sp[i] })
		for _, op := range []LOp{{Op: "del", Spans: sp}, {Op: "fmt", Spans: sp, Mark: "em", Val: true}} {
			a, b := c.local.clone(), c.local.clone()
			a.apply(&op)
			for _, one := range sp {
				o := op
				o.Spans = []lspan{one}
				b.apply(&o)
			}
			if a.hash() != b.hash() || shapeIDs(a) != shapeIDs(b) {
				t.Fatalf("seed %d %s: one pass differs", seed, op.Op)
			}
		}
	}
}

// Review round 2: all or none at the item cap, del/fmt naming what isn't
// there, the run cap, format over many spans, block reads with filters,
// checkpoints of a non-canonical head, deletes in update results,
// overlapping finds, and a share saving unsaved edits first.
func TestLiveRound2(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}

		// a head not in markdown()'s own form is no edit
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "* keep me\n", nil)
		must(t, err)
		for range 2 {
			d, err := s.liveDoc(a.ID)
			must(t, err)
			if !d.changed.IsZero() {
				t.Fatal("a non-canonical head counted as an edit")
			}
			s.live.mu.Lock()
			delete(s.live.docs, a.ID) // and again after a restart
			s.live.mu.Unlock()
		}

		// at the item cap a rewrite fails whole: no delete without its insert
		s.cfg.MaxVersionBytes = 1000 // 4000 items
		for i := 0; ; i++ {
			if i > 10 {
				t.Fatal("never reached the item cap")
			}
			d, _ := s.liveDoc(a.ID)
			before, _ := s.liveMarkdown(a.ID)
			d.mu.Lock()
			rev := d.rev
			d.mu.Unlock()
			if _, err := s.liveReplace(a.ID, strings.Repeat(string(rune('a'+i)), 900)+"\n", "agent:Claude", "", nil, nil); err == nil {
				continue
			}
			after, _ := s.liveMarkdown(a.ID)
			d.mu.Lock()
			rev2 := d.rev
			d.mu.Unlock()
			if after != before || rev2 != rev {
				t.Fatalf("a refused rewrite changed the document: %q -> %q, rev %d -> %d", before, after, rev, rev2)
			}
			break
		}
		s.cfg.MaxVersionBytes = 1 << 20

		// del and fmt must name items the document has
		b, _, err := s.opCreate(p, kindLive, "Doc2", "", "# T\n\nhello world\n", nil)
		must(t, err)
		d, _ := s.liveDoc(b.ID)
		d.mu.Lock()
		_, rej, err := s.commit(d, []pushOp{
			push("abcdef", 1, `{"op":"del","spans":[["zzzzzz",0,5]]}`),
			push("abcdef", 2, `{"op":"fmt","spans":[["0",0,1],["zzzzzz",0,1]],"mark":"em","val":true}`),
		}, "user:x", false)
		rev := d.rev
		d.mu.Unlock()
		if err != nil || len(rej) != 2 || rev != 0 {
			t.Fatalf("del/fmt of missing items: %v %v rev %d", err, rej, rev)
		}

		// deletes show in update results; overlapping matches all count
		res, err := s.liveUpdate(p, b.ID, []UpdateOp{{Op: "delete", Find: " world"}})
		must(t, err)
		if bl := res["results"].([]map[string]any)[0]["blocks"].([]map[string]any); len(bl) != 1 || bl[0]["markdown"] != "hello" {
			t.Fatalf("delete results: %v", bl)
		}
		_, err = s.liveUpdate(p, b.ID, []UpdateOp{{Op: "insert", Markdown: ptr("ééé")}})
		must(t, err)
		if _, err := s.liveUpdate(p, b.ID, []UpdateOp{{Op: "delete", Find: "éé"}}); err == nil || !strings.Contains(err.Error(), "2 times") {
			t.Fatalf("overlapping matches: %v", err)
		}
		_, err = s.liveUpdate(p, b.ID, []UpdateOp{{Op: "replace", Find: "éé", Nth: 2, With: ptr("x")}})
		must(t, err)
		if md, _ := s.liveMarkdown(b.ID); !strings.HasSuffix(md, "\n\néx\n") {
			t.Fatalf("nth overlapping match: %q", md)
		}
		if _, err := s.liveUpdate(p, b.ID, []UpdateOp{{Op: "format", Find: "hello", Mark: "em"}}); err == nil {
			t.Fatal("format without value")
		}

		// a block read with since_rev: unchanged is not gone
		out, _, isErr := call(t, s, p, "read", map[string]any{"id": b.ID})
		_, doc, isErr2 := call(t, s, p, "read", map[string]any{"id": b.ID, "block": "0.0", "since_rev": out["rev"]})
		if isErr || isErr2 || strings.Contains(doc, "<b ") {
			t.Fatalf("block read since now: %v %s", isErr2, doc)
		}

		// sharing saves edits not in a version yet: the head is what viewers may read
		d, _ = s.liveDoc(b.ID)
		d.mu.Lock()
		first := d.m.blocks()[1].chars[0].id
		_, rej, err = s.commit(d, []pushOp{push("abcdef", 1, fmt.Sprintf(`{"op":"del","spans":[[%q,%d,%d]]}`, first.s, first.c, first.c+1))}, "user:owner@example.com", false)
		changed := !d.changed.IsZero()
		d.mu.Unlock()
		if err != nil || len(rej) != 0 || !changed {
			t.Fatalf("edit: %v %v", err, rej)
		}
		art, _ := st.artifact(b.ID)
		_, err = s.opShare(art, "viewer@example.com", "view", 0)
		must(t, err)
		art2, _ := st.artifact(b.ID)
		head, _ := st.versionHTML(b.ID, art2.Head)
		live, _ := s.liveMarkdown(b.ID)
		if art2.Head == art.Head || head != live {
			t.Fatalf("share did not save first: head %d -> %d, %q vs %q", art.Head, art2.Head, head, live)
		}

		// format over more spans than one operation names: split, not refused
		c, _, err := s.opCreate(p, kindLive, "Doc3", "", strings.Repeat("ab", 25000)+"\n", nil)
		must(t, err)
		d, _ = s.liveDoc(c.ID)
		d.mu.Lock()
		var dead []lid
		for i, ch := range d.m.blocks()[0].chars {
			if i%2 == 1 {
				dead = append(dead, ch.id)
			}
		}
		_, err = s.serverOps(d, newOpWriter(), []LOp{{Op: "del", Spans: spansOf(dead)}}, "agent:Claude")
		d.mu.Unlock()
		must(t, err)
		if _, err := s.liveUpdate(p, c.ID, []UpdateOp{{Op: "format", Block: "0.0", Mark: "strong", Value: true}}); err != nil {
			t.Fatalf("format of a fragmented block: %v", err)
		}
		if md, _ := s.liveMarkdown(c.ID); md != "**"+strings.Repeat("a", 25000)+"**\n" {
			t.Fatalf("format of a fragmented block: %.40q", md)
		}

		// the run cap: an edit that would cut the document into too many pieces is refused, whole
		s.cfg.MaxVersionBytes = 16 << 20 // runs, not bytes
		e, _, err := s.opCreate(p, kindLive, "Doc4", "", "x\n", nil)
		must(t, err)
		d, _ = s.liveDoc(e.ID)
		d.mu.Lock()
		defer d.mu.Unlock()
		after, refused := "0.0", false
		for k := 0; k < 30 && !refused; k++ {
			var op strings.Builder
			fmt.Fprintf(&op, `{"op":"ins","id":"runsess.%d","after":%q,"items":[`, k*10000, after)
			for i := range 10000 {
				if i > 0 {
					op.WriteByte(',')
				}
				if i%2 == 0 {
					op.WriteString(`{"t":"a","m":{"em":true}}`)
				} else {
					op.WriteString(`{"t":"a"}`)
				}
			}
			op.WriteString(`]}`)
			h := d.m.hash()
			_, rej, err := s.commit(d, []pushOp{push("runsess", k+1, op.String())}, "user:x", false)
			must(t, err)
			if refused = len(rej) > 0; refused && (d.m.hash() != h || !strings.Contains(rej[0].Error, "pieces")) {
				t.Fatalf("run cap: %v, changed %v", rej, d.m.hash() != h)
			}
			after = fmt.Sprintf("runsess.%d", k*10000+9999)
		}
		if !refused || len(d.m.runs) > liveMaxRuns {
			t.Fatalf("run cap not kept: %d runs", len(d.m.runs))
		}
	})
}

// Review round 3: a share loads the document to save its unsaved edits,
// create checks the live caps, hashes don't depend on how runs are cut,
// server sessions aren't tracked, stored operations carry only their own
// fields, deletes in a merged paragraph show in results, and empty
// paragraphs between others survive markdown.
func TestLiveRound3(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}

		// edits stored but never saved as a version (a crash), and the document not in memory
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "# T\n\nsecret\n", nil)
		must(t, err)
		_, err = s.liveUpdate(p, a.ID, []UpdateOp{{Op: "delete", Find: "secret"}})
		must(t, err)
		s.live.mu.Lock()
		delete(s.live.docs, a.ID)
		s.live.mu.Unlock()
		art, _ := st.artifact(a.ID)
		_, err = s.opShare(art, "viewer@example.com", "view", 0)
		must(t, err)
		art2, _ := st.artifact(a.ID)
		if head, _ := st.versionHTML(a.ID, art2.Head); strings.Contains(head, "secret") {
			t.Fatalf("a viewer may read deleted text in the head: %q", head)
		}

		// server sessions are not tracked, in memory or after a reload
		d, _ := s.liveDoc(a.ID)
		for range 2 {
			d.mu.Lock()
			for k := range d.seqs {
				if len(k) == serverSessLen {
					t.Fatalf("server session %s tracked", k)
				}
			}
			n := len(d.owners)
			d.mu.Unlock()
			if n != 0 {
				t.Fatalf("owners: %d", n)
			}
			s.live.mu.Lock()
			delete(s.live.docs, a.ID)
			s.live.mu.Unlock()
			d, _ = s.liveDoc(a.ID)
		}
		// and a browser may not use one
		d.mu.Lock()
		_, rej, _ := s.commit(d, []pushOp{push(strings.Repeat("a", serverSessLen), 1, `{"op":"set","id":"0.0","attrs":{"type":"p"}}`)}, "user:x", false)
		// only an operation's own fields are kept
		logged, _, _ := s.commit(d, []pushOp{push("abcdef", 1, `{"op":"set","id":"0.0","attrs":{"type":"p"},"items":[{"t":"`+strings.Repeat("x", 1000)+`"}],"spans":[["0",0,1]]}`)}, "user:x", false)
		d.mu.Unlock()
		if len(rej) != 1 || len(logged) != 1 || len(logged[0].Op) > 100 {
			t.Fatalf("server-length session %v; stored op %s", rej, logged[0].Op)
		}

		// create checks what a live document may hold
		s.cfg.MaxVersionBytes = 4 << 20
		if _, _, err := s.opCreate(p, kindLive, "Big", "", strings.Repeat("a", liveMaxChars+1)+"\n", nil); err == nil {
			t.Fatal("a live document over the character cap")
		}
		if _, _, err := s.opCreate(p, kindLive, "Bits", "", strings.Repeat("*a*b", liveMaxRuns/2+1)+"\n", nil); err == nil {
			t.Fatal("a live document over the run cap")
		}
		s.cfg.MaxVersionBytes = 1 << 20

		// the same characters hash alike however runs are cut
		one, err := loadLModel([]json.RawMessage{json.RawMessage(`["0",0,"",{"type":"p"},null,0]`), json.RawMessage(`["abcdef",0,"xy",null,{"link":"https://x.co"},0]`)})
		must(t, err)
		two, err := loadLModel([]json.RawMessage{json.RawMessage(`["0",0,"",{"type":"p"},null,0]`), json.RawMessage(`["abcdef",0,"x",null,{"link":"https://x.co"},0]`), json.RawMessage(`["abcdef",1,"y",null,{"link":"https://x.co"},0]`)})
		must(t, err)
		if one.hash() != two.hash() || blockHash(&one.blocks()[0]) != blockHash(&two.blocks()[0]) {
			t.Fatal("hash depends on runs")
		}

		// a word deleted from a paragraph merged into the one before still names that block
		b, _, err := s.opCreate(p, kindLive, "Doc2", "", "first\n\nsecond words\n", nil)
		must(t, err)
		d, _ = s.liveDoc(b.ID)
		d.mu.Lock()
		_, err = s.serverOps(d, newOpWriter(), []LOp{{Op: "del", Spans: spansOf([]lid{d.m.blocks()[1].id})}}, "agent:Claude")
		d.mu.Unlock()
		must(t, err)
		res, err := s.liveUpdate(p, b.ID, []UpdateOp{{Op: "delete", Find: " words"}})
		must(t, err)
		if bl := res["results"].([]map[string]any)[0]["blocks"].([]map[string]any); len(bl) != 1 || bl[0]["markdown"] != "firstsecond" {
			t.Fatalf("delete in a merged paragraph: %v", bl)
		}

		// empty paragraphs between others stay; at the ends they go
		m := liveFromMarkdown("a\n\n<!---->\n\n> <!---->\n\nb\n")
		if got := len(m.blocks()); got != 4 {
			t.Fatalf("blocks: %d", got)
		}
		if md := m.markdown(); md != "a\n\n<!---->\n\n> <!---->\n\nb\n" {
			t.Fatalf("markdown: %q", md)
		}
		if md := liveFromMarkdown("<!---->\n\na\n\n<!---->\n").markdown(); md != "a\n" {
			t.Fatalf("empty at the ends: %q", md)
		}
	})
}

// A reload is no edit even when the head's markdown does not read back to
// itself exactly (markdown() is not a fixed point of every input).
func TestLiveReloadNotFixedPoint(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		var bs []pblock
		for seed := range uint64(3000) {
			r := rand.New(rand.NewPCG(seed, 7))
			b := randBlocks(r)
			if md := docOf(b).markdown(); liveFromMarkdown(md).markdown() != md {
				bs = b
				break
			}
		}
		if bs == nil {
			t.Skip("every generated document is a fixed point")
		}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "x\n", nil)
		must(t, err)
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		w := newOpWriter()
		_, err = s.serverOps(d, w, replaceAllOps(d.m, bs, w), "agent:Claude")
		if err == nil {
			err = s.checkpoint(d, "")
		}
		d.mu.Unlock()
		must(t, err)
		for range 3 {
			s.live.mu.Lock()
			delete(s.live.docs, a.ID)
			s.live.mu.Unlock()
			d, err := s.liveDoc(a.ID)
			must(t, err)
			if !d.changed.IsZero() {
				t.Fatal("a reload counted as an edit")
			}
		}
	})
}

// Review round 4: one edit's operations stand or fall together, new
// sessions are rate-limited, the markdown size is capped, and a copy a
// failed write closed is never read.
func TestLiveRound4(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		s.cfg.MaxVersionBytes = 4000
		a, _, err := s.opCreate(p, kindLive, "Doc", "", strings.Repeat("x", 100)+"\n", nil)
		must(t, err)
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		cs := d.m.blocks()[0].chars
		span := func(i, j int) string { return fmt.Sprintf(`[[%q,%d,%d]]`, cs[i].id.s, cs[i].id.c, cs[j].id.c+1) }
		link := func(c string) string { return `"https://x.co/` + strings.Repeat(c, 1990) + `"` }

		// a replacement whose insert is refused keeps what it would have deleted
		_, rej, err := s.commit(d, []pushOp{
			{Sess: "editor1", Seq: 1, G: 1, Op: json.RawMessage(fmt.Sprintf(`{"op":"ins","id":"editor1.0","after":%q,"items":[{"t":%q}]}`, cs[0].id.String(), strings.Repeat("y", 4000)))},
			{Sess: "editor1", Seq: 2, G: 1, Op: json.RawMessage(`{"op":"del","spans":` + span(0, 9) + `}`)},
		}, "user:x", false)
		if err != nil || len(rej) != 2 || len([]rune(d.m.blocks()[0].text())) != 100 {
			t.Fatalf("group: %v %v %q", err, rej, d.m.blocks()[0].text())
		}

		// links count toward the size of the markdown
		_, rej, err = s.commit(d, []pushOp{
			push("editor1", 3, `{"op":"fmt","spans":`+span(0, 49)+`,"mark":"link","val":`+link("a")+`}`),
			push("editor1", 4, `{"op":"fmt","spans":`+span(50, 99)+`,"mark":"link","val":`+link("b")+`}`),
		}, "user:x", false)
		if err != nil || len(rej) != 1 || rej[0].Seq != 4 || !strings.Contains(rej[0].Error, "bytes") {
			t.Fatalf("markdown size: %v %v", err, rej)
		}
		if md := d.m.markdown(); len(md) > s.cfg.MaxVersionBytes {
			t.Fatalf("markdown %d bytes", len(md))
		}

		// new sessions: a burst, then one now and then
		var pushes []pushOp
		for i := range 70 {
			pushes = append(pushes, push(fmt.Sprintf("many%04d", i), 1, `{"op":"set","id":"0.0","attrs":{"type":"p"}}`))
		}
		if k := s.liveAdmit(d, pushes, "user:y"); k < 60 || k > 64 {
			t.Fatalf("new sessions let in: %d", k)
		}

		// a copy closed by a failed write, ahead of the store, is not what readers get
		before := d.m.markdown()
		s.liveDrop(d)
		d.m.apply(&LOp{Op: "ins", ID: "ghost1.0", After: "0.0", Items: []LItem{{T: "ghost"}}})
		d.mu.Unlock()
		if md, err := s.liveMarkdown(a.ID); err != nil || md != before {
			t.Fatalf("read a closed copy: %v %q", err, md)
		}

		// placeholder intents read from markdown are ones validate takes
		long := strings.Repeat("w", 499) + " tail"
		s.cfg.MaxVersionBytes = 1 << 20
		b, _, err := s.opCreate(p, kindLive, "P", "", "<?pending a\tb?>\n", nil)
		must(t, err)
		if _, err := s.liveUpdate(p, b.ID, []UpdateOp{
			{Op: "insert", At: "start", Markdown: ptr("hi")},
			{Op: "insert", At: "end", Markdown: ptr("<?pending c\td?>\n\n<?pending " + long + "?>")},
		}); err != nil {
			t.Fatal(err)
		}
		md, _ := s.liveMarkdown(b.ID)
		if !strings.Contains(md, "<?pending a b?>") || !strings.Contains(md, "<?pending c d?>") || !strings.Contains(md, strings.Repeat("w", 499)+"?>") {
			t.Fatalf("intents: %q", md)
		}
	})
}

// Review round 5: an edit's operations sent together apply whole, the caps
// checked where it ends; a refused edit of someone else's session doesn't
// mark that session's edits; cutting a link counts toward the size.
func TestLiveRound5(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		s.cfg.MaxVersionBytes = 4000
		a, _, err := s.opCreate(p, kindLive, "Doc", "", strings.Repeat("a", 3000)+"\n", nil)
		must(t, err)
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		defer d.mu.Unlock()
		cs := d.m.blocks()[0].chars
		ins := func(id, after string, t string) string {
			return fmt.Sprintf(`{"op":"ins","id":%q,"after":%q,"items":[{"t":%q}]}`, id, after, t)
		}
		del := fmt.Sprintf(`{"op":"del","spans":[[%q,%d,%d]]}`, cs[0].id.s, cs[0].id.c, cs[2999].id.c+1)
		last := cs[2999].id.String()

		// replacing 3000 characters with 3000 others fits where it ends, not on the way
		_, rej, err := s.commit(d, []pushOp{
			{Sess: "editor1", Seq: 1, G: 1, Op: json.RawMessage(ins("editor1.0", last, strings.Repeat("b", 1500)))},
			{Sess: "editor1", Seq: 2, G: 1, Op: json.RawMessage(ins("editor1.1500", "editor1.1499", strings.Repeat("b", 1500)))},
			{Sess: "editor1", Seq: 3, G: 1, Op: json.RawMessage(del)},
		}, "user:x", false)
		if err != nil || len(rej) != 0 || d.m.blocks()[0].text() != strings.Repeat("b", 3000) {
			t.Fatalf("replace: %v %v", err, rej)
		}
		// one that doesn't fit where it ends: none of it
		h := d.m.hash()
		_, rej, err = s.commit(d, []pushOp{
			{Sess: "editor1", Seq: 4, G: 4, Op: json.RawMessage(ins("editor1.3000", "editor1.2999", strings.Repeat("c", 600)))},
			{Sess: "editor1", Seq: 5, G: 4, Op: json.RawMessage(ins("editor1.3600", "editor1.3599", strings.Repeat("c", 600)))},
		}, "user:x", false)
		if err != nil || len(rej) != 2 || d.m.hash() != h || !strings.Contains(rej[0].Error, "4000") {
			t.Fatalf("too big: %v %v", err, rej)
		}
		// its other parts, sent later, are refused too
		_, rej, _ = s.commit(d, []pushOp{{Sess: "editor1", Seq: 6, G: 4, Op: json.RawMessage(ins("editor1.4200", "editor1.2999", "c"))}}, "user:x", false)
		if len(rej) != 1 || d.m.hash() != h {
			t.Fatalf("rest of a refused edit: %v", rej)
		}
		// someone else's push under this session marks nothing
		_, rej, _ = s.commit(d, []pushOp{{Sess: "editor1", Seq: 7, G: 7, Op: json.RawMessage(ins("editor1.4300", "editor1.2999", "c"))}}, "user:mallory", false)
		if len(rej) != 1 || !strings.Contains(rej[0].Error, "someone else's") {
			t.Fatalf("others' session: %v", rej)
		}
		_, rej, _ = s.commit(d, []pushOp{{Sess: "editor1", Seq: 7, G: 7, Op: json.RawMessage(ins("editor1.4300", "editor1.2999", "!"))}}, "user:x", false)
		if len(rej) != 0 || !strings.HasSuffix(d.m.blocks()[0].text(), "!") {
			t.Fatalf("owner after another's refusal: %v", rej)
		}

		// unlinking the middle of a link writes its address twice: it counts
		b, _, err := s.opCreate(p, kindLive, "Links", "", "x\n", nil)
		must(t, err)
		d2, _ := s.liveDoc(b.ID)
		d2.mu.Lock()
		defer d2.mu.Unlock()
		url := "https://x.co/" + strings.Repeat("u", 1500)
		_, rej, _ = s.commit(d2, []pushOp{push("linker", 1, fmt.Sprintf(`{"op":"ins","id":"linker.0","after":"0.0","items":[{"t":"%s","m":{"link":%q}}]}`, strings.Repeat("l", 9), url))}, "user:x", false)
		if len(rej) != 0 {
			t.Fatal(rej)
		}
		for k := 1; k < 9; k += 2 {
			_, rej, _ = s.commit(d2, []pushOp{push("linker", k/2+2, fmt.Sprintf(`{"op":"fmt","spans":[["linker",%d,%d]],"mark":"link","val":null}`, k, k+1))}, "user:x", false)
			if md := d2.m.markdown(); d2.m.mdSize() > s.cfg.MaxVersionBytes || len(md) > 2*s.cfg.MaxVersionBytes {
				t.Fatalf("after %d cuts: mdSize %d, markdown %d", k, d2.m.mdSize(), len(md))
			}
			if len(rej) > 0 {
				break
			}
		}
		if len(rej) == 0 || !strings.Contains(rej[0].Error, "bytes") {
			t.Fatalf("cutting links: %v", rej)
		}

		// deleted characters between linked ones don't count the link again
		c, _, err := s.opCreate(p, kindLive, "Gaps", "", "x\n", nil)
		must(t, err)
		d3, _ := s.liveDoc(c.ID)
		d3.mu.Lock()
		defer d3.mu.Unlock()
		_, rej, _ = s.commit(d3, []pushOp{push("gapper", 1, fmt.Sprintf(`{"op":"ins","id":"gapper.0","after":"0.0","items":[{"t":"%s","m":{"link":%q}}]}`, strings.Repeat("l", 400), url))}, "user:x", false)
		var spans []string
		for k := 1; k < 400; k += 2 {
			spans = append(spans, fmt.Sprintf(`["gapper",%d,%d]`, k, k+1))
		}
		_, rej2, _ := s.commit(d3, []pushOp{push("gapper", 2, `{"op":"del","spans":[`+strings.Join(spans, ",")+`]}`)}, "user:x", false)
		if len(rej)+len(rej2) > 0 || d3.m.mdSize() > 2*len(d3.m.markdown()) {
			t.Fatalf("gaps: %v %v, mdSize %d for %d bytes", rej, rej2, d3.m.mdSize(), len(d3.m.markdown()))
		}

		// a placeholder read with "?>" in its intent is one validate takes
		e, _, err := s.opCreate(p, kindLive, "Pending", "", "<?pending a ?> b?>\n", nil)
		must(t, err)
		if _, err := s.liveUpdate(p, e.ID, []UpdateOp{{Op: "insert", At: "start", Markdown: ptr("first")}}); err != nil {
			t.Fatal(err)
		}
	})
}

// Review round 6: a link over line breaks is written once per line, and
// counts so; formats are measured; refusals stay short; revoking a pin
// saves unsaved deletions first; a live rewrite takes what a live create does.
func TestLiveRound6(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		s.cfg.MaxVersionBytes = 20000
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "x\n", nil)
		must(t, err)
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		url := "https://x.co/" + strings.Repeat("u", 100)
		lines := strings.Repeat(`a\n`, 300)
		_, rej, _ := s.commit(d, []pushOp{push("breaker", 1, fmt.Sprintf(`{"op":"ins","id":"breaker.0","after":"0.0","items":[{"t":"%s","m":{"link":%q}}]}`, lines, url))}, "user:x", false)
		if len(rej) != 1 || !strings.Contains(rej[0].Error, "bytes") || len(d.m.markdown()) > 2*s.cfg.MaxVersionBytes {
			t.Fatalf("a link over 300 lines: %v, markdown %d", rej, len(d.m.markdown()))
		}

		// two sessions' letters interleaved, linked, then unlinked by one session's span: measured
		var ops []pushOp
		after := "0.0"
		for k := range 40 {
			sess := []string{"left01", "right1"}[k%2]
			id := fmt.Sprintf("%s.%d", sess, k/2)
			ops = append(ops, push(sess, k/2+1, fmt.Sprintf(`{"op":"ins","id":%q,"after":%q,"items":[{"t":"z"}]}`, id, after)))
			after = id
		}
		_, rej, _ = s.commit(d, ops, "user:x", false)
		long := "https://x.co/" + strings.Repeat("v", 1900)
		_, rej2, _ := s.commit(d, []pushOp{push("left01", 21, fmt.Sprintf(`{"op":"fmt","spans":[["left01",0,20],["right1",0,20]],"mark":"link","val":%q}`, long))}, "user:x", false)
		_, rej3, _ := s.commit(d, []pushOp{push("left01", 22, `{"op":"fmt","spans":[["left01",0,20]],"mark":"link","val":null}`)}, "user:x", false)
		if len(rej)+len(rej2) != 0 || len(rej3) != 1 || d.m.mdSize() > s.cfg.MaxVersionBytes {
			t.Fatalf("interleaved: %v %v %v, mdSize %d", rej, rej2, rej3, d.m.mdSize())
		}

		// a refusal doesn't repeat what was sent, nor its reason for each of an edit's operations
		bad := `{"op":"set","id":"0.0","attrs":{"type":"` + strings.Repeat("q", 5000) + `"}}`
		_, rej, _ = s.commit(d, []pushOp{{Sess: "left01", Seq: 23, G: 23, Op: json.RawMessage(bad)}, {Sess: "left01", Seq: 24, G: 23, Op: json.RawMessage(bad)}}, "user:x", false)
		if len(rej) != 2 || len(rej[0].Error) > 210 || len(rej[1].Error) > 50 {
			t.Fatalf("refusals: %d %d", len(rej[0].Error), len(rej[1].Error))
		}
		d.mu.Unlock()

		// revoking: a pin goes, and a broader grant may show the newest version
		b, _, err := s.opCreate(p, kindLive, "Shared", "", "keep\n\nsecret\n", nil)
		must(t, err)
		_, err = s.liveUpdate(p, b.ID, []UpdateOp{{Op: "delete", Find: "secret"}})
		must(t, err)
		b, _ = st.artifact(b.ID)
		head := b.Head
		_, err = s.opShare(b, "dave@example.com", "none", 0)
		must(t, err)
		b, _ = st.artifact(b.ID)
		if md, _ := st.versionHTML(b.ID, b.Head); b.Head == head || strings.Contains(md, "secret") {
			t.Fatalf("revoke: head %d -> %d, %q", head, b.Head, md)
		}

		// markdown with many escapes: a live create takes it, so does a live rewrite
		s.cfg.MaxVersionBytes = 4000
		esc := strings.Repeat(`\*`, 1500) + "\n"
		c, _, err := s.opCreate(p, kindLive, "Stars", "", esc, nil)
		must(t, err)
		if _, _, err := s.opRewrite(p, c.ID, 0, kindMarkdown, esc+"more\n", nil, nil); err != nil {
			t.Fatalf("rewrite: %v", err)
		}
	})
}

// Review round 6, Claude: a load that panics leaves nothing behind; one
// update's planning work is capped by the document's size.
func TestLiveRound6Load(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", strings.Repeat("word ", 20000)+"\n", nil)
		must(t, err)
		steps := make([]UpdateOp, 100)
		for i := range steps {
			steps[i] = UpdateOp{Op: "replace", Find: "word", Nth: i + 1, With: ptr("w")}
		}
		if _, err := s.liveUpdate(p, a.ID, steps); err == nil || !strings.Contains(err.Error(), "per call") {
			t.Fatalf("100 ops on 100k characters: %v", err)
		}
		if _, err := s.liveUpdate(p, a.ID, steps[:2]); err != nil {
			t.Fatal(err)
		}

		// a panic while loading (a nil store here) is an error, and nothing is kept
		s.live.mu.Lock()
		delete(s.live.docs, a.ID)
		s.live.mu.Unlock()
		real := s.st
		s.st = nil
		_, err = s.liveDoc(a.ID)
		s.st = real
		if err == nil || s.live.docs[a.ID] != nil || len(s.live.loading) != 0 {
			t.Fatalf("panicking load: %v", err)
		}
		if _, err := s.liveMarkdown(a.ID); err != nil {
			t.Fatal(err)
		}
	})
}

// Review round 7: one bulk set is charged per block it writes; a line break
// deep in a list is charged its indentation; search shows a reader pinned to
// an older version nothing of the head.
func TestLiveRound7(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", strings.Repeat("a\n\n", 5000), nil)
		must(t, err)
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		var ids []string
		for _, b := range d.m.blocks() {
			ids = append(ids, b.id.String())
		}
		d.mu.Unlock()
		h := map[string]any{"type": "h", "level": 1}
		if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "set", Blocks: ids, Attrs: h}}); err == nil || !strings.Contains(err.Error(), "per call") {
			t.Fatalf("5000 blocks set at once: %v", err)
		}
		if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "set", Blocks: ids[:100], Attrs: h}}); err != nil {
			t.Fatal(err)
		}

		// line breaks in an item eight lists deep: the estimate covers the markdown
		md := ""
		for k := 0; k <= maxDepth; k++ {
			md += strings.Repeat("   ", k) + "1. item\n"
		}
		md = strings.TrimSuffix(md, "\n") + strings.Repeat("\\\n"+strings.Repeat(" ", 27)+"x", 2000) + "\n"
		m := docOf(parseLiveMD(md))
		if got := len(m.markdown()); !strings.Contains(m.markdown(), "x\\\n") || got > m.mdSize() {
			t.Fatalf("markdown %d bytes, estimate %d", got, m.mdSize())
		}

		// search: a reader pinned to v1 finds nothing of v2
		b, _, err := s.opCreate(p, kindMarkdown, "Notes", "", "walrus\n", nil)
		must(t, err)
		r, err := st.upsertUser("r", "reader@example.com", "R")
		must(t, err)
		must(t, st.setGrant(b.ID, Grant{Audience: "email:reader@example.com", Level: "view", Pinned: 1}))
		if items, _ := st.listFor(r, "walrus", 10, 0, ListFilter{}); len(items) != 1 {
			t.Fatalf("pinned to the head: %+v", items)
		}
		_, err = s.opEdit(p, b.ID, 1, []Edit{{OldText: "walrus", NewText: "walrus budget"}}, nil)
		must(t, err)
		if items, _ := st.listFor(r, "budget", 10, 0, ListFilter{}); len(items) != 0 {
			t.Fatalf("v2's words found by a reader of v1: %+v", items)
		}
		if items, _ := st.listFor(u, "budget", 10, 0, ListFilter{}); len(items) != 1 {
			t.Fatalf("the owner finds it: %+v", items)
		}
	})
}

// Review round 8: each step of an update is charged the document as the
// steps before it left it.
func TestLiveRound8(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "seed\n", nil)
		must(t, err)
		steps := []UpdateOp{{Op: "insert", At: "end", Markdown: ptr(strings.Repeat("z", 90000))}}
		for i := range 60 {
			steps = append(steps, UpdateOp{Op: "set", Block: "0.0", Attrs: map[string]any{"type": "h", "level": i%6 + 1}})
		}
		if _, err := s.liveUpdate(p, a.ID, steps); err == nil || !strings.Contains(err.Error(), "per call") {
			t.Fatalf("60 steps after growing the document 90k: %v", err)
		}
		if _, err := s.liveUpdate(p, a.ID, steps[:20]); err != nil {
			t.Fatal(err)
		}
		// a step that takes the plan past the character cap ends the update there
		big := []UpdateOp{{Op: "insert", At: "end", Markdown: ptr(strings.Repeat("word ", s.liveLimit()/5+1))}, steps[1]}
		if _, err := s.liveUpdate(p, a.ID, big); err == nil || !strings.Contains(err.Error(), "op 0: the document would be over") {
			t.Fatalf("over the cap: %v", err)
		}
	})
}

// Review round 9: making a block a heading turns its line breaks into
// spaces, and find reads a heading as one line; an empty live document can
// be duplicated; a rename keeps the search body the last version wrote.
func TestLiveRound9(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "one\\\ntwo\n", nil)
		must(t, err)
		if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "set", Block: "0.0", Attrs: map[string]any{"type": "h", "level": 1}}}); err != nil {
			t.Fatal(err)
		}
		if md, _ := s.liveMarkdown(a.ID); md != "# one two\n" {
			t.Fatalf("heading: %q", md)
		}
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		if txt := d.m.blocks()[0].text(); txt != "one two" {
			t.Fatalf("the heading's text: %q", txt)
		}
		d.mu.Unlock()
		if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: "one two", With: ptr("one two!")}}); err != nil {
			t.Fatal(err)
		}
		// a line break that gets into a heading some other way: find reads it as a space
		d.mu.Lock()
		_, rej, _ := s.commit(d, []pushOp{push("brksess", 1, `{"op":"ins","id":"brksess.0","after":"0.0","items":[{"t":"x\ny"}]}`)}, "user:"+u.ID, false)
		d.mu.Unlock()
		if len(rej) != 0 {
			t.Fatal(rej)
		}
		if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "delete", Find: "x y"}}); err != nil {
			t.Fatal(err)
		}

		// duplicate an empty live document
		e, _, err := s.opCreate(p, kindLive, "Empty", "", "x\n", nil)
		must(t, err)
		if _, err := s.liveUpdate(p, e.ID, []UpdateOp{{Op: "delete", Find: "x"}}); err != nil {
			t.Fatal(err)
		}
		tok, csrf, err := st.createSession(u.ID, 3600e9)
		must(t, err)
		r := httptest.NewRequest("POST", "/api/artifacts/"+e.ID+"/duplicate", strings.NewReader(`{}`))
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		r.Header.Set("X-CSRF", csrf)
		r.Header.Set("Origin", "https://x")
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("duplicate an empty live document: %d %s", w.Code, w.Body)
		}

		// a rename doesn't write an older body into the search index
		b, _, err := s.opCreate(p, kindMarkdown, "Notes", "", "walrus\n", nil)
		must(t, err)
		real, _ := st.versionHTML(b.ID, 1)
		_, err = s.opEdit(p, b.ID, 1, []Edit{{OldText: "walrus", NewText: "narwhal"}}, nil)
		must(t, err)
		st.db.Exec(`UPDATE versions SET html=? WHERE artifact_id=? AND n=2`, gz([]byte(real)), b.ID) // as if read before v2
		title := "Renamed"
		if _, err := st.setMeta(b.ID, &title, nil); err != nil {
			t.Fatal(err)
		}
		if items, _ := st.listFor(u, "walrus", 10, 0, ListFilter{}); len(items) != 0 {
			t.Fatalf("an older body indexed again: %+v", items)
		}
		if items, _ := st.listFor(u, "narwhal", 10, 0, ListFilter{}); len(items) != 1 || items[0].Title != "Renamed" {
			t.Fatalf("the body and the new title: %+v", items)
		}
	})
}

// Review round 10: read's find reads a heading as one line; an agent's
// cursor goes when it expires, idle or not; signing out ends the session's sockets.
func TestLiveRound10(t *testing.T) {
	srv := httptest.NewServer(nil)
	defer srv.Close()
	st, err := openStore(filepath.Join(t.TempDir(), "v.db"))
	must(t, err)
	defer st.close()
	s, err := newServer(&Config{BaseURL: srv.URL, Auth: "dev", Addr: "127.0.0.1:0", MaxVersionBytes: 1 << 20}, st)
	must(t, err)
	srv.Config.Handler = s.routes()
	u, _ := st.upsertUser("dev|ann", "ann@example.com", "ann")
	tok, csrf, err := st.createSession(u.ID, time.Hour)
	must(t, err)
	p := &Principal{User: u, Label: "agent:Claude"}
	a, _, err := s.opCreate(p, kindLive, "Doc", "", "# one\n", nil)
	must(t, err)

	ann := dialLive(t, srv.URL, a.ID, tok)
	ann.call(map[string]any{"op": "live.join", "sessions": []string{"annsess1"}})
	if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: "one", With: ptr("one\ntwo")}}); err != nil {
		t.Fatal(err)
	}
	if res, _, err := s.liveRead(a.ID, liveReadArgs{Find: "one two"}); err != nil || res["listed"] != 1 {
		t.Fatalf("read find in a heading: %v %v", res, err)
	}
	if ev := ann.next("live.cursors"); len(ev["peers"].([]any)) != 1 {
		t.Fatalf("the agent's cursor: %v", ev)
	}
	s.liveTick(time.Now().Add(liveAgentCursor+time.Second), false)
	if ev := ann.next("live.cursors"); len(ev["peers"].([]any)) != 0 {
		t.Fatalf("an expired agent's cursor stays: %v", ev)
	}

	// signing out closes the socket: it writes for no one after
	r, _ := http.NewRequest("POST", srv.URL+"/auth/logout", nil)
	r.Header.Set("Cookie", sessionCookie+"="+tok)
	r.Header.Set("X-CSRF", csrf)
	r.Header.Set("Origin", srv.URL)
	res, err := http.DefaultClient.Do(r)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := ann.c.Write(ctx, websocket.MessageText, []byte(`{"op":"live.cursor","a":"0.0","h":"0.0","id":99}`)); err == nil {
		select {
		case m := <-ann.res:
			t.Fatalf("a signed-out socket answered: %v", m)
		case <-time.After(time.Second):
		}
	}
	for i := 0; ; i++ { // the server lets it go once its reader stops
		s.hub.mu.Lock()
		n := len(s.hub.conns[a.ID])
		s.hub.mu.Unlock()
		if n == 0 {
			break
		}
		if i == 30 {
			t.Fatalf("%d sockets left after signing out", n)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Review round 11: a session stays its user's when their email changes; an
// agent's cursor that expires while someone joins still goes from the others' screens.
func TestLiveRound11(t *testing.T) {
	srv := httptest.NewServer(nil)
	defer srv.Close()
	st, err := openStore(filepath.Join(t.TempDir(), "v.db"))
	must(t, err)
	defer st.close()
	s, err := newServer(&Config{BaseURL: srv.URL, Auth: "dev", Addr: "127.0.0.1:0", MaxVersionBytes: 1 << 20}, st)
	must(t, err)
	srv.Config.Handler = s.routes()
	u, _ := st.upsertUser("sub-ann", "ann@example.com", "ann")
	tok, _, err := st.createSession(u.ID, time.Hour)
	must(t, err)
	p := &Principal{User: u, Label: "agent:Claude"}
	a, _, err := s.opCreate(p, kindLive, "Doc", "", "hello\n", nil)
	must(t, err)

	ann := dialLive(t, srv.URL, a.ID, tok)
	ann.call(map[string]any{"op": "live.join", "sessions": []string{"annsess1"}})
	if r := ann.call(map[string]any{"op": "live.push", "ops": []pushOp{push("annsess1", 1, `{"op":"ins","id":"annsess1.0","after":"0.0","items":[{"t":"a"}]}`)}}); r["result"] != true {
		t.Fatal(r)
	}
	if _, err := st.upsertUser("sub-ann", "ann@new.example.com", "ann"); err != nil {
		t.Fatal(err)
	}
	tok2, _, err := st.createSession(u.ID, time.Hour)
	must(t, err)
	ann2 := dialLive(t, srv.URL, a.ID, tok2)
	ann2.call(map[string]any{"op": "live.join", "sessions": []string{"annsess1"}})
	if r := ann2.call(map[string]any{"op": "live.push", "ops": []pushOp{push("annsess1", 2, `{"op":"ins","id":"annsess1.1","after":"annsess1.0","items":[{"t":"b"}]}`)}}); r["result"] != true {
		t.Fatal(r)
	}
	select {
	case ev := <-ann2.evs:
		if ev["ev"] == "live.reject" {
			t.Fatalf("the same user's session refused after an email change: %v", ev)
		}
	case <-time.After(300 * time.Millisecond):
	}
	if md, _ := s.liveMarkdown(a.ID); md != "abhello\n" {
		t.Fatalf("markdown: %q", md)
	}

	// the agent's cursor expires; someone joins before the tick: the tick still tells the others
	if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: "hello", With: ptr("hi")}}); err != nil {
		t.Fatal(err)
	}
	if ev := ann.next("live.cursors"); len(ev["peers"].([]any)) != 1 {
		t.Fatalf("the agent's cursor: %v", ev)
	}
	d, _ := s.liveDoc(a.ID)
	d.mu.Lock()
	for _, c := range d.agents {
		c.until = time.Now().Add(-time.Second)
	}
	d.mu.Unlock()
	bob := dialLive(t, srv.URL, a.ID, tok2)
	if r := bob.call(map[string]any{"op": "live.join"}); len(r["result"].(map[string]any)["cursors"].([]any)) != 0 {
		t.Fatalf("an expired cursor in a join: %v", r)
	}
	s.liveTick(time.Now(), false)
	if ev := ann.next("live.cursors"); len(ev["peers"].([]any)) != 0 {
		t.Fatalf("the expired cursor stays: %v", ev)
	}
}

// Review round 12: a socket whose user's email changed is let go (its
// grants may be gone); a replacement inside a heading is one line.
func TestLiveRound12(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		tok, _, err := st.createSession(u.ID, time.Hour)
		must(t, err)
		c := &wsConn{user: u, tok: tok}
		if s.sessionChanged(c) {
			t.Fatal("a session as it was")
		}
		if _, err := st.upsertUser("dev|owner", "new@example.com", "Owner"); err != nil {
			t.Fatal(err)
		}
		if !s.sessionChanged(c) {
			t.Fatal("the email changed")
		}
		st.deleteSession(tok)
		if !s.sessionChanged(&wsConn{user: u, tok: tok}) || s.sessionChanged(&wsConn{}) {
			t.Fatal("signed out / anonymous")
		}

		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "# one\n", nil)
		must(t, err)
		if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: "one", With: ptr("one\ntwo")}}); err != nil {
			t.Fatal(err)
		}
		d, _ := s.liveDoc(a.ID)
		d.mu.Lock()
		txt := d.m.blocks()[0].text()
		d.mu.Unlock()
		if txt != "one two" {
			t.Fatalf("the heading's text: %q", txt)
		}
	})
}

func TestLiveRound13(t *testing.T) {
	// code and a link over "a]: foo" starting a paragraph or a list item
	for _, at := range []map[string]any{{"type": "p"}, {"type": "p", "list": "bullet", "depth": 0}} {
		m := docOf([]pblock{{attrs: at, segs: []LItem{{T: "a]: foo", M: map[string]any{"code": true, "link": "https://x.co"}}}}})
		md := m.markdown()
		if shape(liveFromMarkdown(md)) != shape(m) {
			t.Fatalf("%q does not read back", md)
		}
	}

	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "one\n\ntwo\n", nil)
		must(t, err)
		_, txt, err := s.liveRead(a.ID, liveReadArgs{})
		must(t, err)
		ids := regexp.MustCompile(`<b id="([^"]+)"`).FindAllStringSubmatch(txt, -1)
		first := ids[0][1]
		if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "delete", Block: ids[1][1], Force: true}}); err != nil {
			t.Fatal(err)
		}
		_, txt, err = s.liveRead(a.ID, liveReadArgs{Block: first, SinceRev: ptr(0)})
		must(t, err)
		if strings.Contains(txt, "<gone") {
			t.Fatalf("a read of one block lists others gone: %s", txt)
		}
		if _, txt, _ = s.liveRead(a.ID, liveReadArgs{SinceRev: ptr(0)}); !strings.Contains(txt, "<gone") {
			t.Fatalf("a whole read misses the deleted block: %s", txt)
		}
	})
}

func TestLiveRound14(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		out, _, _ := call(t, s, p, "create", map[string]any{"live": true, "title": "Doc", "markdown": "First\n"})
		id := out["id"].(string)
		// a saved copy's note does not offer a base_version that would pass for the live document
		out, _, isErr := call(t, s, p, "read", map[string]any{"id": id, "version": 1})
		if note, _ := out["note"].(string); isErr || strings.Contains(note, "base_version 1") || !strings.Contains(note, "without a version") {
			t.Fatalf("a live version's note: %v", out)
		}

		// the database down for a moment is not "signed out" or "not found": sockets stay, pages say try again
		tok, _, err := st.createSession(u.ID, time.Hour)
		must(t, err)
		st.close()
		if s.sessionChanged(&wsConn{user: u, tok: tok}) {
			t.Fatal("a socket closed while the database is down")
		}
		for _, path := range []string{"/a/" + id, "/ws/" + id} {
			r := httptest.NewRequest("GET", path, nil)
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
			r.Header.Set("Origin", "https://x")
			w := httptest.NewRecorder()
			s.routes().ServeHTTP(w, r)
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s while the database is down: %d", path, w.Code)
			}
		}
	})
}

// An agent's replace keeps the characters the old and new words share at
// either end, so a thread on them stays on them (review round 1).
// An agent's replace keeps what the old and new words share at either end
// only if it is more than chance (4 characters, or all the old words), and
// the new words, kept ones too, take the marks of the first (review round 3).
func TestLiveUpdateReplaceChance(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nBring the walrus. Visit [Paris](https://example.com/paris) soon. I love New York. Go home now. Walk to Rome. Eat Ice cream. See Old Paris, New Paris and New City. Fly to [Rio](https://example.com/rio) today. Trains from New Oslo, New Bergen and Old Bergen run. Buses from New Lima run. Ships sail every day.\n", nil)
		must(t, err)
		d, _ := s.liveLock(a.ID)
		ids, rs := chars(d.m)
		at := func(w string) (lid, lid) {
			i := len([]rune(string(rs)[:strings.Index(string(rs), w)]))
			return ids[i], ids[i+len([]rune(w))-1]
		}
		ta, tb := at("Bring the walrus.")
		na, nb := at("New York")
		ga, gb := at("Go")
		ra, rb := at("Rome")
		ia, ib := at("Ice cream")
		pa, pb := at("New Paris")
		ba, bb := at("New Bergen")
		la, lb := at("New Lima")
		ea, eb := at("every day")
		d.mu.Unlock()
		with := func(w string) *string { return &w }
		for _, c := range [][2]string{{"Bring the walrus.", "Take a cab."}, {"Visit Paris", "Avoid Paris"}, {"New York", "New Jersey and New York"}, {"Go home", "Go away"}, {"Rome", "old Rome today"}, {"Ice cream", "Ice tea, Ice cream and cream"}, {"Old Paris, New Paris and New City", "New Paris"},
			{"Fly to Rio today", "Rio"}, {"Trains from New Oslo, New Bergen and Old Bergen run", "Trains from New Bergen run"},
			{"Buses from New Lima run", "Buses from New Quito, New Lima and Old Lima run"},
			{"Ships sail every day.", "Ships sail every week, every day and some day."}} {
			if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: c[0], With: with(c[1])}}); err != nil {
				t.Fatalf("%q: %v", c[0], err)
			}
		}
		d, _ = s.liveLock(a.ID)
		w, _ := d.m.span(ta, tb)
		ny, _ := d.m.span(na, nb)
		gw, _ := d.m.span(ga, gb)
		rw, _ := d.m.span(ra, rb)
		iw, _ := d.m.span(ia, ib)
		pw, _ := d.m.span(pa, pb)
		bw, _ := d.m.span(ba, bb)
		lw, _ := d.m.span(la, lb)
		ew, _ := d.m.span(ea, eb)
		d.mu.Unlock()
		if rw != "Rome" { // all of the old words once in the new: kept whole (review round 7)
			t.Errorf("a thread on Rome is on %q", rw)
		}
		if iw != "Ice cream" { // and in pieces too: the place that has them whole (review round 8)
			t.Errorf("a thread on Ice cream is on %q", iw)
		}
		if bw != "New Bergen" || lw != "New Lima" || ew != "every day" { // the ends meet inside words once between them (review round 10)
			t.Errorf("threads on New Bergen, New Lima and every day are on %q, %q and %q", bw, lw, ew)
		}
		if pw != "New Paris" { // all of the new words once in the old (review round 9)
			t.Errorf("a thread on New Paris is on %q", pw)
		}
		if gw != "Go" { // a short shared start that is a whole word (review round 6)
			t.Errorf("a thread on Go is on %q", gw)
		}
		if w != "" {
			t.Errorf("a thread on the replaced sentence is on %q", w)
		}
		if ny != "New York" { // words added before all of them: they stay whole (review round 4)
			t.Errorf("a thread on New York is on %q", ny)
		}
		if md, _ := s.liveMarkdown(a.ID); md != "# Doc\n\nTake a cab. Avoid Paris soon. I love New Jersey and New York. Go away now. Walk to old Rome today. Eat Ice tea, Ice cream and cream. See New Paris. Rio. Trains from New Bergen run. Buses from New Quito, New Lima and Old Lima run. Ships sail every week, every day and some day.\n" {
			t.Errorf("%q", md)
		}
	})
}

// An agent's replace keeps a thread on words the new words hold once, as
// they were, whatever else they share (review round 11).
func TestLiveUpdateReplaceThreads(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nFlights from New York are delayed. Parisian artists met in Paris.\n", nil)
		must(t, err)
		d, _ := s.liveLock(a.ID)
		ids, rs := chars(d.m)
		at := func(w string) (lid, lid) {
			i := len([]rune(string(rs)[:strings.LastIndex(string(rs), w)]))
			return ids[i], ids[i+len([]rune(w))-1]
		}
		na, nb := at("New York")
		pa, pb := at("Paris")
		d.mu.Unlock()
		for _, e := range [][2]lid{{na, nb}, {pa, pb}} {
			must(t, st.addComment(a.ID, &Comment{AuthorID: u.ID, Body: "?", A: e[0].String(), B: e[1].String()}))
		}
		with := func(w string) *string { return &w }
		for _, c := range [][2]string{{"Flights from New York are delayed.", "Flights from New Jersey, New York and Old York are canceled."}, {"Parisian artists met in Paris", "Paris"}} {
			if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: c[0], With: with(c[1])}}); err != nil {
				t.Fatalf("%q: %v", c[0], err)
			}
		}
		d, _ = s.liveLock(a.ID)
		nw, _ := d.m.span(na, nb)
		pw, _ := d.m.span(pa, pb)
		d.mu.Unlock()
		if nw != "New York" || pw != "Paris" {
			t.Errorf("threads on New York and Paris are on %q and %q", nw, pw)
		}
		if md, _ := s.liveMarkdown(a.ID); md != "# Doc\n\nFlights from New Jersey, New York and Old York are canceled. Paris.\n" {
			t.Errorf("%q", md)
		}

		// the same words for words: every thread keeps them, not only the longest (review round 12)
		b, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nVisit Paris and Rome.\n\nGo to [Oslo](https://example.com/o) now\n", nil)
		must(t, err)
		d, _ = s.liveLock(b.ID)
		ids, rs = chars(d.m)
		pa, pb = at("Paris")
		ra, rb := at("Rome")
		code := d.m.blocks()[2].id.String()
		d.mu.Unlock()
		for _, e := range [][2]lid{{pa, pb}, {ra, rb}} {
			must(t, st.addComment(b.ID, &Comment{AuthorID: u.ID, Body: "?", A: e[0].String(), B: e[1].String()}))
		}
		if _, err := s.liveUpdate(p, b.ID, []UpdateOp{{Op: "replace", Find: "Visit Paris and Rome.", With: with("Visit Paris and Rome.")}}); err != nil {
			t.Fatal(err)
		}
		d, _ = s.liveLock(b.ID)
		pw, _ = d.m.span(pa, pb)
		rw, _ := d.m.span(ra, rb)
		d.mu.Unlock()
		if pw != "Paris" || rw != "Rome" {
			t.Errorf("replaced by the same words: threads on Paris and Rome are on %q and %q", pw, rw)
		}
		// two threads, edits before, between and after them: both keep their words (review round 12)
		c, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nWe met in New York, then Boston today.\n", nil)
		must(t, err)
		d, _ = s.liveLock(c.ID)
		ids, rs = chars(d.m)
		ya, yb := at("York")
		ba, bb := at("Boston")
		d.mu.Unlock()
		for _, e := range [][2]lid{{ya, yb}, {ba, bb}} {
			must(t, st.addComment(c.ID, &Comment{AuthorID: u.ID, Body: "?", A: e[0].String(), B: e[1].String()}))
		}
		for _, f := range [][2]string{{"New York, then Boston", "Old York, so Boston"}, {"We met in Old York, so Boston today.", "Old York and Boston!"}} {
			if _, err := s.liveUpdate(p, c.ID, []UpdateOp{{Op: "replace", Find: f[0], With: with(f[1])}}); err != nil {
				t.Fatal(err)
			}
			d, _ = s.liveLock(c.ID)
			yw, _ := d.m.span(ya, yb)
			bw, _ := d.m.span(ba, bb)
			d.mu.Unlock()
			if yw != "York" || bw != "Boston" {
				t.Errorf("%q -> %q: threads on York and Boston are on %q and %q", f[0], f[1], yw, bw)
			}
		}
		// a thread whose last character went: its words are those still there (review round 13)
		for _, how := range []string{"update", "rewrite"} {
			e, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nParisian artists met in Paris.\n", nil)
			must(t, err)
			d, _ = s.liveLock(e.ID)
			ids, rs = chars(d.m)
			pa, pb = at("Paris.")
			d.mu.Unlock()
			must(t, st.addComment(e.ID, &Comment{AuthorID: u.ID, Body: "?", A: pa.String(), B: pb.String()}))
			if _, err := s.liveUpdate(p, e.ID, []UpdateOp{{Op: "replace", Find: "Paris.", With: with("Paris")}}); err != nil {
				t.Fatal(err)
			}
			if how == "update" {
				_, err = s.liveUpdate(p, e.ID, []UpdateOp{{Op: "replace", Find: "Parisian artists met in Paris", With: with("Paris")}})
			} else {
				d, _ = s.liveLock(e.ID)
				rev := d.rev
				d.mu.Unlock()
				_, _, err = s.opRewrite(p, e.ID, rev, kindMarkdown, "# Doc\n\nParis\n", nil, nil)
			}
			must(t, err)
			d, _ = s.liveLock(e.ID)
			pw, _ = d.m.span(pa, pb)
			d.mu.Unlock()
			if pw != "Paris" {
				t.Errorf("%s after its last character went: the thread on Paris is on %q", how, pw)
			}
		}
		// marks a code block hides are the kept words' too: replaced, they go (review round 12)
		for _, step := range []UpdateOp{{Op: "set", Block: code, Attrs: map[string]any{"type": "code"}},
			{Op: "replace", Find: "Go to Oslo", With: with("Fly to Oslo")},
			{Op: "set", Block: code, Attrs: map[string]any{"type": "p"}}} {
			if _, err := s.liveUpdate(p, b.ID, []UpdateOp{step}); err != nil {
				t.Fatal(err)
			}
		}
		if md, _ := s.liveMarkdown(b.ID); md != "# Doc\n\nVisit Paris and Rome.\n\nFly to Oslo now\n" {
			t.Errorf("after a code block: %q", md)
		}
		// a thread that goes on past what is replaced keeps its words at that end (review round 13)
		g, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nParisian artists met in Paris today. We saw New York.\n", nil)
		must(t, err)
		d, _ = s.liveLock(g.ID)
		ids, rs = chars(d.m)
		pa, pb = at("Paris today")
		na, nb = at("We saw New")
		d.mu.Unlock()
		for _, e := range [][2]lid{{pa, pb}, {na, nb}} {
			must(t, st.addComment(g.ID, &Comment{AuthorID: u.ID, Body: "?", A: e[0].String(), B: e[1].String()}))
		}
		for _, f := range [][2]string{{"Parisian artists met in Paris", "Paris"}, {"New York", "Newark and New York"}} {
			if _, err := s.liveUpdate(p, g.ID, []UpdateOp{{Op: "replace", Find: f[0], With: with(f[1])}}); err != nil {
				t.Fatal(err)
			}
		}
		d, _ = s.liveLock(g.ID)
		pw, _ = d.m.span(pa, pb)
		nw, _ = d.m.span(na, nb)
		d.mu.Unlock()
		if pw != "Paris today" || nw != "We saw New" {
			t.Errorf("threads past what is replaced: on %q and %q", pw, nw)
		}
		// blocks replaced with markdown keep what stays, as a rewrite does (review round 13)
		f, _, err := s.opCreate(p, kindLive, "Doc", "", "# Plan\n\nWe ship on Friday. Payment is due Monday.\n", nil)
		must(t, err)
		d, _ = s.liveLock(f.ID)
		ids, rs = chars(d.m)
		ya, yb = at("Payment is due Monday")
		la, lb := at("Plan")
		bs := d.m.blocks()
		head, para := bs[0].id.String(), bs[1].id.String()
		d.mu.Unlock()
		for _, e := range [][2]lid{{ya, yb}, {la, lb}} {
			must(t, st.addComment(f.ID, &Comment{AuthorID: u.ID, Body: "?", A: e[0].String(), B: e[1].String()}))
		}
		for _, r := range []UpdateOp{{Op: "replace", Block: para, Markdown: with("We ship on **Thursday**. Payment is due Monday.\n"), Force: true},
			{Op: "replace", Block: head, Markdown: with("## Plan B\n"), Force: true}} {
			if _, err := s.liveUpdate(p, f.ID, []UpdateOp{r}); err != nil {
				t.Fatal(err)
			}
		}
		d, _ = s.liveLock(f.ID)
		yw, _ := d.m.span(ya, yb)
		lw, _ := d.m.span(la, lb)
		d.mu.Unlock()
		if yw != "Payment is due Monday" || lw != "Plan" {
			t.Errorf("blocks replaced: threads on Payment is due Monday and Plan are on %q and %q", yw, lw)
		}
		if md, _ := s.liveMarkdown(f.ID); md != "## Plan B\n\nWe ship on **Thursday**. Payment is due Monday.\n" {
			t.Errorf("blocks replaced: %q", md)
		}
		// the same markdown again, by a rewrite or a block replace: nothing changes (review round 14)
		md, _ := s.liveMarkdown(f.ID)
		d, _ = s.liveLock(f.ID)
		rev := d.rev
		para = d.m.blocks()[1].id.String()
		d.mu.Unlock()
		_, _, err = s.opRewrite(p, f.ID, rev, kindMarkdown, md, nil, nil)
		must(t, err)
		_, err = s.liveUpdate(p, f.ID, []UpdateOp{{Op: "replace", Block: para, Markdown: with("We ship on **Thursday**. Payment is due Monday.\n"), Force: true}})
		must(t, err)
		d, _ = s.liveLock(f.ID)
		yw, _ = d.m.span(ya, yb)
		lw, _ = d.m.span(la, lb)
		rev2 := d.rev
		d.mu.Unlock()
		if yw != "Payment is due Monday" || lw != "Plan" || rev2 != rev {
			t.Errorf("the same markdown: threads on %q and %q, rev %d -> %d", yw, lw, rev, rev2)
		}
		// a thread from one block into the next, its first block replaced: what
		// stays of it at that block's end keeps it (review round 14)
		h, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nParisian artists met in Paris\n\ntoday\n", nil)
		must(t, err)
		d, _ = s.liveLock(h.ID)
		ids, rs = chars(d.m)
		pa, _ = at("Paris")
		_, tb := at("today")
		para = d.m.blocks()[1].id.String()
		d.mu.Unlock()
		must(t, st.addComment(h.ID, &Comment{AuthorID: u.ID, Body: "?", A: pa.String(), B: tb.String()}))
		_, err = s.liveUpdate(p, h.ID, []UpdateOp{{Op: "replace", Block: para, Markdown: with("Paris\n"), Force: true}})
		must(t, err)
		d, _ = s.liveLock(h.ID)
		pw, _ = d.m.span(pa, tb)
		d.mu.Unlock()
		if pw != "Paris\ntoday" {
			t.Errorf("a thread into the next block, its first block replaced: on %q", pw)
		}
		// a thread's whole words, in the new words twice, once whole: they stay there (review round 15)
		for _, how := range []string{"update", "rewrite"} {
			e, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nParis is nice.\n", nil)
			must(t, err)
			d, _ = s.liveLock(e.ID)
			ids, rs = chars(d.m)
			pa, pb = at("Paris")
			rev := d.rev
			d.mu.Unlock()
			must(t, st.addComment(e.ID, &Comment{AuthorID: u.ID, Body: "?", A: pa.String(), B: pb.String()}))
			if how == "update" {
				_, err = s.liveUpdate(p, e.ID, []UpdateOp{{Op: "replace", Find: "Paris is nice.", With: with("Parisian food is good. Visit Paris.")}})
			} else {
				_, _, err = s.opRewrite(p, e.ID, rev, kindMarkdown, "# Doc\n\nParisian food is good. Visit Paris.\n", nil, nil)
			}
			must(t, err)
			d, _ = s.liveLock(e.ID)
			ids, rs = chars(d.m)
			pw, _ = d.m.span(pa, pb)
			k := slices.Index(ids, pa)
			d.mu.Unlock()
			if pw != "Paris" || k < 6 || string(rs[k-6:k]) != "Visit " {
				t.Errorf("%s: the thread on Paris is on %q at %d of %q", how, pw, k, string(rs))
			}
		}
		// words the old text has twice: the new text's one is not taken for
		// the thread's, what stays stays (review round 16)
		for _, how := range []string{"update", "rewrite"} {
			for _, c := range [][2]string{{"One file, two files", "One file, two "}, {"One file, two", ""}} {
				e, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nOne file, two file\n", nil)
				must(t, err)
				d, _ = s.liveLock(e.ID)
				ids, rs = chars(d.m)
				pa, pb = at("file")
				rev := d.rev
				d.mu.Unlock()
				must(t, st.addComment(e.ID, &Comment{AuthorID: u.ID, Body: "?", A: pa.String(), B: pb.String()}))
				if how == "update" {
					_, err = s.liveUpdate(p, e.ID, []UpdateOp{{Op: "replace", Find: "One file, two file", With: with(c[0])}})
				} else {
					_, _, err = s.opRewrite(p, e.ID, rev, kindMarkdown, "# Doc\n\n"+c[0]+"\n", nil, nil)
				}
				must(t, err)
				d, _ = s.liveLock(e.ID)
				ids, rs = chars(d.m)
				pw, _ = d.m.span(pa, pb)
				before := ""
				if k := slices.Index(ids, pa); k >= 3 {
					before = string(rs[3:k])
				}
				d.mu.Unlock()
				if want := map[bool]string{true: "file", false: ""}[c[1] != ""]; pw != want || before != c[1] {
					t.Errorf("%s to %q: the thread on the second file is on %q after %q", how, c[0], pw, before)
				}
			}
		}
		// found words that begin inside a word: whole words are as in the document (review round 17)
		{
			e, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nThe profile was uploaded. Please attach a file.\n", nil)
			must(t, err)
			d, _ = s.liveLock(e.ID)
			ids, rs = chars(d.m)
			pa, pb = at("file")
			d.mu.Unlock()
			must(t, st.addComment(e.ID, &Comment{AuthorID: u.ID, Body: "?", A: pa.String(), B: pb.String()}))
			_, err = s.liveUpdate(p, e.ID, []UpdateOp{{Op: "replace", Find: "file was uploaded. Please attach a file", With: with("file was archived. Get the file ready")}})
			must(t, err)
			d, _ = s.liveLock(e.ID)
			ids, rs = chars(d.m)
			pw, _ = d.m.span(pa, pb)
			k := slices.Index(ids, pa)
			d.mu.Unlock()
			if pw != "file" || k < 8 || string(rs[k-8:k]) != "Get the " {
				t.Errorf("found words from inside a word: the thread on file is on %q at %d of %q", pw, k, string(rs))
			}
		}
		// steps of one update see the threads as the steps before left them (review round 14)
		k, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nParisian artists met in Paris. recently\n", nil)
		must(t, err)
		d, _ = s.liveLock(k.ID)
		ids, rs = chars(d.m)
		pa, pb = at("Paris.")
		d.mu.Unlock()
		must(t, st.addComment(k.ID, &Comment{AuthorID: u.ID, Body: "?", A: pa.String(), B: pb.String()}))
		_, err = s.liveUpdate(p, k.ID, []UpdateOp{{Op: "replace", Find: ".", With: with("")}, {Op: "replace", Find: "Parisian artists met in Paris recently", With: with("Paris")}})
		must(t, err)
		d, _ = s.liveLock(k.ID)
		pw, _ = d.m.span(pa, pb)
		d.mu.Unlock()
		if pw != "Paris" {
			t.Errorf("its end deleted by an earlier step: the thread on Paris is on %q", pw)
		}
	})
}

// Threads on one character each, many in one session, all keep their words
// (review round 14).
func TestLiveThreadWordsOneCharacter(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		a, _, err := s.opCreate(&Principal{User: u, Label: "agent:Claude"}, kindLive, "Doc", "", "# Doc\n\n"+strings.Repeat("2 ", 60)+"\n", nil)
		must(t, err)
		d, _ := s.liveLock(a.ID)
		defer d.mu.Unlock()
		ids, _ := chars(d.m)
		var th [][2]lid
		for i := 3; i < len(ids); i += 2 {
			th = append(th, [2]lid{ids[i], ids[i]})
		}
		rand.New(rand.NewPCG(1, 2)).Shuffle(len(th), func(i, j int) { th[i], th[j] = th[j], th[i] })
		if got := d.m.threadWords(th); len(got) != len(th) {
			t.Errorf("%d threads on one character each: %d found", len(th), len(got))
		}
	})
}

// Finding threads' words costs about the text and the threads, not both
// multiplied (review round 12).
func TestLiveThreadInCost(t *testing.T) {
	or := []rune(strings.Repeat("ab", 50000))
	ids := make([]lid, len(or))
	for i := range ids {
		ids[i] = lid{"s", i}
	}
	var threads [][2]lid
	for i := range 20000 {
		threads = append(threads, [2]lid{ids[len(ids)-1-i], ids[len(ids)-1-i]})
	}
	t0 := time.Now()
	threadIn(ids, or, or, 0, 0, &threadSet{ends: threads, work: liveUpdateWork})
	if d := time.Since(t0); d > 300*time.Millisecond*slow {
		t.Fatalf("20000 threads in 100000 characters: %v", d)
	}
}

func TestLiveUpdateReplaceKeeps(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nThe walrus eats clams.\n", nil)
		must(t, err)
		d, _ := s.liveLock(a.ID)
		cs := d.m.blocks()[1].chars
		ta, tb := cs[11].id, cs[20].id // "eats clams"
		rev := d.rev
		d.mu.Unlock()
		words := func() string {
			d, _ := s.liveLock(a.ID)
			defer d.mu.Unlock()
			w, _ := d.m.span(ta, tb)
			return w
		}
		with := func(w string) *string { return &w }
		if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: "clams", With: with("clams")}}); err != nil {
			t.Fatal(err)
		}
		if d, _ := s.liveDoc(a.ID); d.rev != rev || words() != "eats clams" {
			t.Fatalf("the same words: rev %d, %q", d.rev, words())
		}
		for _, c := range [][3]string{
			{"eats clams", "eats mussels", "eats mussels"}, // what they share stays, the rest goes inside
			{"walrus", "Walrus", "eats mussels"},
			// right after them, where their last character went: in them, as typed there (review round 3)
			{"mussels", "mussels too", "eats mussels too"},
			{"The", "Indeed the", "eats mussels too"},
			{"eats mussels too", "", ""},
		} {
			if _, err := s.liveUpdate(p, a.ID, []UpdateOp{{Op: "replace", Find: c[0], With: with(c[1])}}); err != nil {
				t.Fatalf("%q: %v", c[0], err)
			}
			if w := words(); w != c[2] {
				t.Fatalf("%q -> %q: the thread's words are %q", c[0], c[1], w)
			}
		}
		if md, _ := s.liveMarkdown(a.ID); md != "# Doc\n\nIndeed the Walrus .\n" {
			t.Fatalf("%q", md)
		}
	})
}

// an embed's </b> comes out of read as <\/b>; what an agent copies back from
// there means </b>, in update and in rewrite
func TestLiveEmbedEscapedB(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		out, _, isErr := call(t, s, p, "create", map[string]any{"title": "E", "live": true, "markdown": "```embed\n<b>1</b>\n```\n"})
		if isErr {
			t.Fatalf("create: %v", out)
		}
		id := out["id"].(string)
		_, doc, _ := call(t, s, p, "read", map[string]any{"id": id})
		ids, hs := blockIDs(doc)
		if !strings.Contains(doc, `<b>1<\/b>`) || len(ids) != 1 {
			t.Fatalf("read:\n%s", doc)
		}
		if out, _, isErr := call(t, s, p, "update", map[string]any{"id": id, "ops": []map[string]any{
			{"op": "replace", "block": ids[0], "if_hash": hs[0], "markdown": "```embed\n<b>2<\\/b> <b>x<\\/b>\n```"},
			{"op": "replace", "find": "<b>x<\\/b>", "with": "<b>3<\\/b>"},
		}}); isErr {
			t.Fatalf("update: %v", out)
		}
		if md, _ := s.liveMarkdown(id); md != "```embed\n<b>2</b> <b>3</b>\n```\n" {
			t.Fatalf("after update: %q", md)
		}
		out, _, _ = call(t, s, p, "read", map[string]any{"id": id})
		if out, _, isErr := call(t, s, p, "rewrite", map[string]any{"id": id, "base_version": out["rev"], "markdown": "```embed\n<b>4<\\/b>\n```\n"}); isErr {
			t.Fatalf("rewrite: %v", out)
		}
		if md, _ := s.liveMarkdown(id); md != "```embed\n<b>4</b>\n```\n" {
			t.Fatalf("after rewrite: %q", md)
		}
		// a real <\/b> (a regex in a script) is written <\\/b>, and comes out of read so, and back
		out, _, _ = call(t, s, p, "read", map[string]any{"id": id})
		call(t, s, p, "rewrite", map[string]any{"id": id, "base_version": out["rev"], "markdown": "```embed\n<B>5</B><script>/<\\\\/b>/</script>\n```\n"})
		_, doc, _ = call(t, s, p, "read", map[string]any{"id": id})
		if !strings.Contains(doc, `<B>5<\/B><script>/<\\/b>/</script>`) {
			t.Fatalf("read:\n%s", doc)
		}
		ids, hs = blockIDs(doc)
		body := doc[strings.Index(doc, "```embed") : strings.LastIndex(doc, "```")+3]
		if out, _, isErr := call(t, s, p, "update", map[string]any{"id": id, "ops": []map[string]any{
			{"op": "replace", "block": ids[0], "if_hash": hs[0], "markdown": strings.Replace(body, "5", "6", 1)},
		}}); isErr {
			t.Fatalf("update: %v", out)
		}
		if md, _ := s.liveMarkdown(id); md != "```embed\n<B>6</B><script>/<\\/b>/</script>\n```\n" {
			t.Fatalf("after a copied block: %q", md)
		}
		// and create, for a document copied from a read
		out, _, _ = call(t, s, p, "create", map[string]any{"title": "F", "live": true, "markdown": "```embed\n<b>7<\\/b>\n```\n"})
		if md, _ := s.liveMarkdown(out["id"].(string)); md != "```embed\n<b>7</b>\n```\n" {
			t.Fatalf("create: %q", md)
		}
	})
}
