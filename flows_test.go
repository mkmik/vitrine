package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const flowPage = `<h1>Sales</h1><section><live-text flow="story"></live-text><live-text flow="story" order="2"></live-text></section><aside><live-text flow="notes"></live-text></aside>`

// typeAt writes text at the start of a live text, as a person's browser would.
func (s *Server) typeAt(t *testing.T, key, sess string, seq int, text, by string) {
	t.Helper()
	d, err := s.liveLock(key)
	must(t, err)
	defer d.mu.Unlock()
	op := fmt.Sprintf(`{"op":"ins","id":"%s.%d","after":"0.0","items":[{"t":%q}]}`, sess, seq*100, text)
	_, rej, err := s.commit(d, []pushOp{push(sess, seq, op)}, by, false)
	must(t, err)
	if len(rej) > 0 {
		t.Fatalf("typing: %+v", rej)
	}
}

func TestFlowNames(t *testing.T) {
	src := `<live-text></live-text><!-- <live-text flow="no"> --><script>"<live-text flow='js'>"</script><LIVE-TEXT Flow=story order=2></LIVE-TEXT>
		<template><live-text flow="tpl"></live-text></template><live-text flow="story"></live-text><live-texts flow="x"></live-texts>`
	if got := flowsIn(src); !slices.Equal(got, []string{"text", "story", "tpl"}) {
		t.Fatalf("flows: %v", got)
	}
	s := &Server{cfg: &Config{MaxVersionBytes: 1 << 20}}
	for _, bad := range []string{"a b", "-a", "a/b", "é", strings.Repeat("a", 49)} {
		if s.checkContent(kindHTML, `<live-text flow="`+bad+`"></live-text>`) == nil {
			t.Fatalf("%q is let in", bad)
		}
	}
	var many strings.Builder
	for i := range maxFlows + 1 {
		fmt.Fprintf(&many, `<live-text flow="f%d"></live-text>`, i)
	}
	if s.checkContent(kindHTML, many.String()) == nil {
		t.Fatal("too many flows are let in")
	}
}

// What a page's versions hold: its HTML, and each flow's words at the time.
func TestFlowVersions(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		a, warn, err := s.opCreatePage(p, kindHTML, "Page", "", flowPage, map[string]string{"story": "# One\n\nwalrus\n", "extra": "narwhal\n"}, nil)
		must(t, err)
		if len(warn) != 1 || !strings.Contains(warn[0], `"extra"`) {
			t.Fatalf("words without a box: %v", warn)
		}
		texts := func(n int) map[string]string {
			m, err := flowTexts(st.db, a.ID, n)
			must(t, err)
			return m
		}
		if m := texts(1); m["story"] != "# One\n\nwalrus\n" || m["extra"] != "narwhal\n" || len(m) != 3 {
			t.Fatalf("version 1: %q", m)
		}
		if d, err := s.liveDoc(a.ID + "/nope"); err != errNotFound {
			t.Fatalf("a flow the page never named: %v %v", d, err)
		}
		if _, err := s.liveDoc(a.ID); err == nil {
			t.Fatal("a page is a live document")
		}

		// someone types: a version of the words alone, at the next checkpoint
		s.typeAt(t, a.ID+"/story", "sess1234", 1, "New ", "user:bob@example.com")
		s.liveTick(time.Now().Add(liveIdleSave+time.Second), false)
		a, _ = st.artifact(a.ID)
		if a.Head != 2 || texts(2)["story"] != "# New One\n\nwalrus\n" || texts(1)["story"] != "# One\n\nwalrus\n" {
			t.Fatalf("version %d: %q", a.Head, texts(a.Head))
		}
		if h, err := st.versionHTML(a.ID, 2); err != nil || h != flowPage {
			t.Fatalf("the page of version 2: %v %q", err, h)
		}
		if v, err := htmlVersion(st.db, a.ID, 2); err != nil || v != 1 {
			t.Fatalf("html version: %d %v", v, err)
		}
		if _, err := st.versionHTML(a.ID, 3); err != errNotFound {
			t.Fatalf("version 3: %v", err)
		}
		vs, _ := st.versions(a.ID)
		if vs[0].Size != len(flowPage) || vs[0].Author != "user:bob@example.com" || !strings.HasPrefix(vs[0].Note, "story: ") {
			t.Fatalf("version 2: %+v", vs[0])
		}

		// an agent on version 1 edits and rewrites the page: only words changed since
		a, err = s.opEdit(p, a.ID, 1, []Edit{{"Sales", "Sales 2026"}}, nil)
		must(t, err)
		s.typeAt(t, a.ID+"/story", "sess1234", 2, "Very ", "user:bob@example.com")
		s.liveTick(time.Now().Add(liveIdleSave+time.Second), false)
		if _, _, err = s.opRewrite(p, a.ID, 1, kindHTML, "<p>x</p>", nil, nil); err == nil {
			t.Fatal("a rewrite from before another's edit")
		}
		noStory := `<h1>Sales</h1><live-text flow="notes"></live-text><live-text flow="late"></live-text>`
		a, _, err = s.opRewrite(p, a.ID, 3, kindHTML, noStory, nil, nil)
		must(t, err)
		if a.Head != 5 {
			t.Fatalf("head %d", a.Head)
		}
		out := map[string]any{}
		s.warnUnplaced(a, out)
		if fmt.Sprint(out["unplaced_flows"]) != "[story]" {
			t.Fatalf("the agent is not told of the box it took: %v", out)
		}

		// its words are kept, and only editors see it listed
		names := func(level int, n int, follow bool) string {
			fs, err := s.pageFlows(a, Access{Level: level}, n, follow)
			must(t, err)
			var out []string
			for _, f := range fs {
				out = append(out, f.Flow)
			}
			return strings.Join(out, " ")
		}
		if e, v := names(lvEdit, 5, true), names(lvView, 5, true); e != "notes late extra story" || v != "notes late" {
			t.Fatalf("listed: editors %q, viewers %q", e, v)
		}
		if v := names(lvView, 1, false); v != "story notes" {
			t.Fatalf("listed at version 1: %q", v)
		}
		if s.flowFor(a, Access{Level: lvView}, 5, "story") == nil || s.flowFor(a, Access{Level: lvEdit}, 5, "story") != nil {
			t.Fatal("who may read a flow without a box")
		}

		// a search finds the words the page shows, and no others
		found := func(q string) int {
			items, err := st.listFor(u, q, 10, 0, ListFilter{})
			must(t, err)
			return len(items)
		}
		if found("walrus") != 0 || found("narwhal") != 0 {
			t.Fatal("found by the words of a flow without a box")
		}

		// restore: the page and its words at version 1; a flow it did not have keeps its words
		s.typeAt(t, a.ID+"/late", "sess1234", 1, "kept", "user:bob@example.com") // unsaved: it gets a version first
		if _, err := s.opRestore(a.ID, 1, 4, "user:bob@example.com"); err == nil {
			t.Fatal("restored over a version nobody saw")
		}
		a, err = s.opRestore(a.ID, 1, 5, "user:bob@example.com")
		must(t, err)
		if m := texts(a.Head); a.Head != 7 || m["story"] != "# One\n\nwalrus\n" || strings.TrimSpace(m["late"]) != "kept" {
			t.Fatalf("restored: version %d, %q", a.Head, m)
		}
		if md, _ := s.liveMarkdown(a.ID + "/story"); md != "# One\n\nwalrus\n" {
			t.Fatalf("the live text after a restore: %q", md)
		}
		if h, _ := st.versionHTML(a.ID, a.Head); h != flowPage || found("walrus") != 1 {
			t.Fatalf("the page after a restore: %q", h)
		}
		s.liveTick(time.Now().Add(time.Hour), true) // nothing is left unsaved
		if b, _ := st.artifact(a.ID); b.Head != a.Head {
			t.Fatalf("a restore was saved twice: %d", b.Head)
		}

		// a restore that waits for a text while an agent writes the page doesn't undo that
		race, _, err := s.opCreatePage(p, kindHTML, "Race", "", flowPage, map[string]string{"story": "one"}, nil)
		must(t, err)
		_, err = st.writeVersion(race.ID, 1, flowPage+"<p>two", nil, nil, "x", "")
		must(t, err)
		d, err := s.liveLock(race.ID + "/story")
		must(t, err)
		done := make(chan error)
		go func() { _, err := s.opRestore(race.ID, 1, 2, "x"); done <- err }()
		time.Sleep(100 * time.Millisecond) // it checked its base, and waits for d
		_, err = st.writeVersion(race.ID, 2, flowPage+"<p>three", nil, nil, "x", "")
		must(t, err)
		d.mu.Unlock()
		if oe, ok := errors.AsType[*opError](<-done); !ok || oe.Code != "conflict" {
			t.Fatalf("restored over a version nobody saw: %v", oe)
		}

		// a restart in the middle of an edit: the words are there, and get their version
		s.typeAt(t, a.ID+"/story", "sess1234", 3, "Again ", "user:bob@example.com")
		s2, err := newServer(s.cfg, st)
		must(t, err)
		if md, _ := s2.liveMarkdown(a.ID + "/story"); md != "# Again One\n\nwalrus\n" {
			t.Fatalf("after a restart: %q", md)
		}
		s2.liveTick(time.Now(), true)
		if b, _ := st.artifact(a.ID); b.Head != a.Head+1 {
			t.Fatalf("after a restart: version %d", b.Head)
		}

		// and the first thing after it may be new HTML
		cold, _, err := s.opCreatePage(p, kindHTML, "Cold", "", flowPage, map[string]string{"story": "draft"}, nil)
		must(t, err)
		s.typeAt(t, cold.ID+"/story", "sess1234", 1, "new ", "user:bob@example.com")
		s3, err := newServer(s.cfg, st)
		must(t, err)
		cold, _, err = s3.opRewrite(p, cold.ID, 1, kindHTML, flowPage+"<p>more", nil, nil)
		must(t, err)
		if m, _ := flowTexts(st.db, cold.ID, cold.Head); m["story"] != "new draft\n" {
			t.Fatalf("new HTML after a restart: version %d has %q", cold.Head, m)
		}

		// a version of the HTML has the words of its moment, saved before or not: a restore brings them back
		now, _, err := s.opCreatePage(p, kindHTML, "Now", "", flowPage, map[string]string{"story": "draft", "notes": "n"}, nil)
		must(t, err)
		s.typeAt(t, now.ID+"/story", "sess1234", 1, "New ", "user:bob@example.com")
		v, _, err := s.opRewrite(p, now.ID, 1, kindHTML, flowPage+"<p>v2", nil, nil)
		must(t, err)
		s.typeAt(t, now.ID+"/story", "sess1234", 2, "Later ", "user:bob@example.com")
		s.typeAt(t, now.ID+"/notes", "sess1234", 1, "Later ", "user:bob@example.com")
		if m, err := flowTexts(st.db, now.ID, v.Head); err != nil || m["story"] != "New draft\n" {
			t.Fatalf("version %d has %q, %v", v.Head, m, err)
		}
		// a restore that can't be stored changes nothing: here another replica wrote the next edit of a flow
		d, err = s.liveDoc(now.ID + "/story")
		must(t, err)
		_, err = st.db.Exec(`INSERT INTO live_ops(artifact_id, rev, sess, seq, op, author, created_at) VALUES(?,?,?,?,?,?,?)`, d.id, d.rev+1, "other123", 1, "{}", "x", 1)
		must(t, err)
		s.liveTick(time.Now(), true)
		was, _ := st.artifact(now.ID)
		if _, err := s.opRestore(now.ID, 1, was.Head, "x"); err == nil {
			t.Fatal("restored over another replica's edit")
		}
		for f, want := range map[string]string{"story": "Later New draft\n", "notes": "Later n\n"} {
			if md, err := s.liveMarkdown(now.ID + "/" + f); err != nil || md != want {
				t.Fatalf("%s after a restore that failed: %q, %v", f, md, err)
			}
		}
		if b, _ := st.artifact(now.ID); b.Head != was.Head {
			t.Fatalf("a restore that failed made version %d", b.Head)
		}
		_, err = s.opRestore(now.ID, v.Head, was.Head, "x")
		must(t, err)
		if md, _ := s.liveMarkdown(now.ID + "/story"); md != "New draft\n" {
			t.Fatalf("restored: %q", md)
		}

		// no number stands for "whatever is there now"
		if _, _, err := s.opRewrite(p, now.ID, -1, kindHTML, "x", nil, nil); err == nil {
			t.Fatal("rewrote with base_version -1")
		}

		// names are kept, so there is an end to new ones
		for i := 0; ; i++ {
			var src strings.Builder
			for j := range maxFlows {
				fmt.Fprintf(&src, "<live-text flow=f%d></live-text>", i*maxFlows+j)
			}
			b, _ := st.artifact(now.ID)
			if _, _, err := s.opRewrite(p, now.ID, b.Head, kindHTML, src.String(), nil, nil); err != nil {
				if names, _ := flowNames(st.db, now.ID); len(names) > maxFlowsOld || len(names) < maxFlowsOld-maxFlows {
					t.Fatalf("%d names, then %v", len(names), err)
				}
				break
			}
		}

		// sharing first saves what is typed: viewers get no words deleted before
		s2.typeAt(t, a.ID+"/story", "sess1234", 4, "Secret ", "user:bob@example.com")
		s2.liveTick(time.Now(), true)
		_, err = s2.liveUpdate(p, a.ID+"/story", []UpdateOp{{Op: "delete", Find: "Secret"}})
		must(t, err)
		b, _ := st.artifact(a.ID)
		_, err = s2.opShare(b, "carol@example.com", "view", 0)
		must(t, err)
		if c, _ := st.artifact(a.ID); c.Head != b.Head+1 || strings.Contains(texts(c.Head)["story"], "Secret") {
			t.Fatalf("shared: %d %q", c.Head, texts(c.Head))
		}

		// deleted, with everything its flows had
		other, _, err := s2.opCreatePage(p, kindHTML, "Other", "", flowPage, nil, nil)
		must(t, err)
		s2.typeAt(t, other.ID+"/story", "sess1234", 1, "x", "user:bob@example.com")
		must(t, st.deleteArtifact(a.ID))
		s2.hub.artifactDeleted(a.ID)
		for _, tb := range []string{"flows", "live_ops", "live_snaps"} {
			var gone, kept int
			must(t, st.db.QueryRow(`SELECT COUNT(*) FROM `+tb+` WHERE artifact_id LIKE ?`, a.ID+"%").Scan(&gone))
			must(t, st.db.QueryRow(`SELECT COUNT(*) FROM `+tb+` WHERE artifact_id LIKE ?`, other.ID+"%").Scan(&kept))
			if gone != 0 || kept == 0 {
				t.Fatalf("%s after a delete: %d left, %d of another page", tb, gone, kept)
			}
		}
		if _, err := s2.liveDoc(a.ID + "/story"); err != errNotFound {
			t.Fatalf("a deleted page's flow: %v", err)
		}
	})
}

// Agents read and change a page's flows by name.
func TestFlowMCP(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		p := &Principal{User: u, Label: "agent:Claude"}
		out, _, isErr := call(t, s, p, "create", map[string]any{"title": "Page", "html": flowPage, "flows": map[string]string{"story": "# One\n\nwalrus\n"}})
		if isErr || fmt.Sprint(out["flows"]) != "[story notes]" {
			t.Fatalf("create: %v", out)
		}
		id := out["id"].(string)
		if out, _, isErr := call(t, s, p, "create", map[string]any{"markdown": "# x", "flows": map[string]string{"story": "x"}}); !isErr {
			t.Fatalf("a document with flows: %v", out)
		}
		out, html, isErr := call(t, s, p, "read", map[string]any{"id": id})
		fs, _ := out["flows"].([]any)
		if isErr || html != flowPage || len(fs) != 2 || fs[0].(map[string]any)["starts"] != "# One walrus" {
			t.Fatalf("read: %v", out)
		}
		out, doc, isErr := call(t, s, p, "read", map[string]any{"id": id, "flow": "story"})
		ids, _ := blockIDs(doc)
		if isErr || out["rev"] != 0.0 || out["flow"] != "story" || len(ids) != 2 {
			t.Fatalf("read a flow: %v %s", out, doc)
		}
		if out, _, isErr := call(t, s, p, "read", map[string]any{"id": id, "flow": "nope"}); !isErr || !strings.Contains(fmt.Sprint(out), "it has notes, story") {
			t.Fatalf("read a flow it doesn't have: %v", out)
		}
		if out, _, isErr := call(t, s, p, "update", map[string]any{"id": id, "ops": []map[string]any{{"op": "delete", "find": "x"}}}); !isErr || !strings.Contains(fmt.Sprint(out), "notes, story") {
			t.Fatalf("update a page: %v", out)
		}
		out, _, isErr = call(t, s, p, "update", map[string]any{"id": id, "flow": "story", "ops": []map[string]any{{"op": "replace", "find": "walrus", "with": "two walruses"}}})
		if isErr || out["rev"] == 0.0 || out["flow"] != "story" || out["id"] != id {
			t.Fatalf("update: %v", out)
		}
		if a, _ := st.artifact(id); a.Head != 1 {
			t.Fatalf("an update made version %d at once", a.Head)
		}
		out, _, isErr = call(t, s, p, "rewrite", map[string]any{"id": id, "flow": "story", "markdown": "# Two\n", "base_version": out["rev"]})
		if isErr {
			t.Fatalf("rewrite a flow: %v", out)
		}
		if _, doc, _ := call(t, s, p, "read", map[string]any{"id": id, "flow": "story", "version": 1}); doc != "# One\n\nwalrus\n" {
			t.Fatalf("a flow at version 1: %q", doc)
		}
		if _, doc, _ := call(t, s, p, "read", map[string]any{"id": id, "flow": "story"}); !strings.Contains(doc, "># Two</b>") {
			t.Fatalf("after a rewrite: %q", doc)
		}
		// the page's own edits leave the words alone
		out, _, isErr = call(t, s, p, "edit", map[string]any{"id": id, "base_version": 1, "edits": []map[string]any{{"old_text": "Sales", "new_text": "Sold"}}})
		if isErr || out["note"] != nil || out["unplaced_flows"] != nil {
			t.Fatalf("edit after others' words: %v", out)
		}
		out, _, _ = call(t, s, p, "edit", map[string]any{"id": id, "base_version": out["version"], "edits": []map[string]any{{"old_text": `<section><live-text flow="story"></live-text><live-text flow="story" order="2"></live-text></section>`, "new_text": ""}}})
		if fmt.Sprint(out["unplaced_flows"]) != "[story]" {
			t.Fatalf("an edit that takes the last box: %v", out)
		}
	})
}

// Who gets what over the socket: a page's scripts see all of it.
func TestFlowWebSocket(t *testing.T) {
	srv := httptest.NewServer(nil)
	defer srv.Close()
	st, err := openStore(filepath.Join(t.TempDir(), "v.db"))
	must(t, err)
	defer st.close()
	s, err := newServer(&Config{BaseURL: srv.URL, Auth: "dev", Addr: "127.0.0.1:0", MaxVersionBytes: 1 << 20}, st)
	must(t, err)
	srv.Config.Handler = s.routes()
	cookie := func(name string) string {
		u, _ := st.upsertUser("dev|"+name, name+"@example.com", name)
		tok, _, err := st.createSession(u.ID, time.Hour)
		must(t, err)
		return tok
	}
	ownerTok := cookie("ann")
	owner, _ := st.userByEmail("ann@example.com")
	p := &Principal{User: owner, Label: "agent:ann's laptop"}
	a, _, err := s.opCreatePage(p, kindHTML, "Page", "", flowPage, map[string]string{"story": "hello\n"}, nil)
	must(t, err)
	st.setGrant(a.ID, Grant{Audience: "email:bob@example.com", Level: "edit"})
	st.setGrant(a.ID, Grant{Audience: "email:carol@example.com", Level: "view"})
	bobTok, carolTok := cookie("bob"), cookie("carol")
	ann, bob, carol := dialLive(t, srv.URL, a.ID, ownerTok), dialLive(t, srv.URL, a.ID, bobTok), dialLive(t, srv.URL, a.ID, carolTok)

	for _, m := range []map[string]any{{"op": "live.join"}, {"op": "live.join", "flow": "nope"}, {"op": "live.join", "flow": "../x"}, {"op": "live.push", "flow": "nope", "ops": []pushOp{}}} {
		if r := ann.call(m); r["error"] == nil {
			t.Fatalf("%v: %v", m, r)
		}
	}
	for _, c := range []*wsClient{ann, bob, carol} {
		for _, f := range []string{"story", "notes"} {
			if r := c.call(map[string]any{"op": "live.join", "flow": f, "sessions": []string{"annsess1"}}); r["error"] != nil {
				t.Fatalf("join %s: %v", f, r)
			}
		}
	}
	if r := carol.call(map[string]any{"op": "live.push", "flow": "story", "ops": []pushOp{push("carolse1", 1, `{"op":"del","spans":[["0",1,2]]}`)}}); r["error"] == nil {
		t.Fatal("a viewer wrote")
	}
	ins := `{"op":"ins","id":"annsess1.0","after":"0.0","items":[{"t":"Oh, "}]}`
	if r := ann.call(map[string]any{"op": "live.push", "flow": "story", "ops": []pushOp{push("annsess1", 1, ins)}}); r["result"] != true {
		t.Fatal(r)
	}
	for _, c := range []*wsClient{ann, bob, carol} {
		if ev := c.next("live.ops"); ev["flow"] != "story" || len(ev["ops"].([]any)) != 1 {
			t.Fatalf("ops: %v", ev)
		}
	}
	// deleted words are history: not for a page's scripts, not even an editor's
	if r := ann.call(map[string]any{"op": "live.push", "flow": "story", "ops": []pushOp{push("annsess1", 2, `{"op":"del","spans":[["annsess1",0,2]]}`)}}); r["result"] != true {
		t.Fatal(r)
	}
	r := bob.call(map[string]any{"op": "live.join", "flow": "story", "since": 0})["result"].(map[string]any)
	if b, _ := json.Marshal(r["state"]); r["ops"] != nil || strings.Contains(string(b), "Oh") || !strings.Contains(string(b), "hello") {
		t.Fatalf("an editor's page after a delete: %v", r)
	}
	// a cursor has no name, unless the page may know people's
	bob.call(map[string]any{"op": "live.cursor", "flow": "story", "a": "annsess1.2", "h": "annsess1.2"})
	peer := func(ev map[string]any) map[string]any { return ev["peers"].([]any)[0].(map[string]any) }
	if x := peer(ann.next("live.cursors")); x["name"] != "" || x["uid"] != nil || x["a"] != "annsess1.2" {
		t.Fatalf("a cursor on a page: %v", x)
	}
	_, err = s.liveUpdate(p, a.ID+"/story", []UpdateOp{{Op: "insert", Markdown: ptr("from the agent")}})
	must(t, err)
	if ev := ann.next("live.cursors"); strings.Contains(fmt.Sprint(ev), "laptop") || !strings.Contains(fmt.Sprint(ev), "Agent") {
		t.Fatalf("an agent's cursor on a page: %v", ev)
	}
	st.setCapabilities(a.ID, json.RawMessage(`{"user":{"scopes":["profile"]}}`))
	a, _ = st.artifact(a.ID)
	s.hub.artifactChanged(a)
	ann.next("head")
	bob.call(map[string]any{"op": "live.leave", "flow": "story"})
	bob.call(map[string]any{"op": "live.join", "flow": "story"})
	bob.call(map[string]any{"op": "live.cursor", "flow": "story", "a": "annsess1.2", "h": "annsess1.2"})
	for i := 0; ; i++ {
		if ev := ann.next("live.cursors"); strings.Contains(fmt.Sprint(ev), "name:bob") {
			break
		} else if i > 3 {
			t.Fatalf("a named cursor: %v", ev)
		}
	}
	d, _ := s.liveDoc(a.ID + "/story")
	if h := ann.call(map[string]any{"op": "live.hash", "flow": "story", "rev": d.rev, "hash": d.m.hash()}); h["result"].(map[string]any)["ok"] != true {
		t.Fatal(h)
	}

	// saved: the viewers hear of a head whose page they have
	s.liveTick(time.Now(), true)
	ev := carol.next("head")
	for ev["head"] == 1.0 {
		ev = carol.next("head")
	}
	if ev["head"] != 2.0 || ev["page"] != 1.0 {
		t.Fatalf("head after typing: %v", ev)
	}
	vs, _ := st.versions(a.ID)
	if vs[0].Author != "user:ann@example.com (through the page), agent:ann's laptop" {
		t.Fatalf("author: %q", vs[0].Author)
	}

	// a viewer whose shell came with the version before the words' gets the page all the same
	get := func(tok, path string) (int, string, http.Header) {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("Cookie", sessionCookie+"="+tok)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b), res.Header
	}
	code, body, h := get(carolTok, "/c/"+a.ID+"/1?k="+frameKey(a))
	if code != 200 || !strings.Contains(body, "from the agent") || strings.Contains(h.Get("Cache-Control"), "immutable") {
		t.Fatalf("the frame of an earlier version of the same page: %d %s", code, h.Get("Cache-Control"))
	}
	if _, body, h := get(bobTok, "/c/"+a.ID+"/1?k="+frameKey(a)); strings.Contains(body, "from the agent") || !strings.Contains(body, `"hello"`) || !strings.Contains(h.Get("Cache-Control"), "immutable") {
		t.Fatal("an editor's frame of version 1 shows later words")
	}
	if code, body, _ := get(carolTok, "/a/"+a.ID+"/source?flow=story"); code != 200 || body != ", hello\n\nfrom the agent\n" {
		t.Fatalf("source: %d %q", code, body)
	}

	// a restore to a page without the box: viewers don't hear the words it brings back
	hid, _, err := s.opCreatePage(p, kindHTML, "Hid", "", `<live-text flow="notes"></live-text>`, map[string]string{"story": "hidden", "notes": "n"}, nil)
	must(t, err)
	st.setGrant(hid.ID, Grant{Audience: "email:carol@example.com", Level: "view"})
	hid, _, err = s.opRewrite(p, hid.ID, 1, kindHTML, flowPage, nil, nil)
	must(t, err)
	_, err = s.opRewriteFlow(p, hid, "story", 0, "shown")
	must(t, err)
	carolHid, annHid := dialLive(t, srv.URL, hid.ID, carolTok), dialLive(t, srv.URL, hid.ID, ownerTok)
	for _, c := range []*wsClient{carolHid, annHid} {
		if r := c.call(map[string]any{"op": "live.join", "flow": "story"}); r["error"] != nil {
			t.Fatal(r)
		}
	}
	hid, _ = st.artifact(hid.ID)
	_, err = s.opRestore(hid.ID, 1, hid.Head, "x")
	must(t, err)
	if ev := annHid.next("live.ops"); !strings.Contains(fmt.Sprint(ev), "hidden") {
		t.Fatalf("an editor after the restore: %v", ev)
	}
	for ev := <-carolHid.evs; ev["ev"] != "head"; ev = <-carolHid.evs {
		if ev["ev"] == "live.ops" {
			t.Fatalf("a viewer got %v", ev)
		}
	}
	// who sees a fixed version isn't told the flows of later ones
	st.setGrant(hid.ID, Grant{Audience: "email:carol@example.com", Level: "view", Pinned: 1})
	if ev := dialLive(t, srv.URL, hid.ID, carolTok).next("hello"); ev["flows"] != nil {
		t.Fatalf("a pinned view: %v", ev)
	}

	// the page loses its box: viewers hear no more of that text, editors do
	a, _, err = s.opRewrite(p, a.ID, 2, kindHTML, `<live-text flow="notes"></live-text>`, nil, nil)
	must(t, err)
	if len(d.conns) != 2 {
		t.Fatalf("%d still in a text the page doesn't show", len(d.conns))
	}
	if r := carol.call(map[string]any{"op": "live.join", "flow": "story"}); r["error"] == nil {
		t.Fatal("a viewer joined a text the page doesn't show")
	}
	if r := bob.call(map[string]any{"op": "live.join", "flow": "story"}); r["error"] != nil {
		t.Fatalf("an editor: %v", r)
	}
	if code, _, _ := get(carolTok, "/a/"+a.ID+"/source?flow=story"); code != 404 {
		t.Fatalf("a viewer reads a text the page doesn't show: %d", code)
	}
	// the shell loads a page whose texts joined before it was shown
	carol.call(map[string]any{"op": "frame.reset", "keep": true})
	nd, _ := s.liveDoc(a.ID + "/notes")
	if len(nd.conns) != 3 {
		t.Fatalf("%d in notes", len(nd.conns))
	}
	carol.call(map[string]any{"op": "frame.reset"})
	if len(nd.conns) != 2 {
		t.Fatalf("%d in notes after a reload", len(nd.conns))
	}
	// a store that fails for a moment is no "not found": on that the browser would give up on the text
	_, err = st.db.Exec(`ALTER TABLE artifacts RENAME TO artifacts_x`)
	must(t, err)
	r = carol.call(map[string]any{"op": "live.join", "flow": "notes"})
	_, err = st.db.Exec(`ALTER TABLE artifacts_x RENAME TO artifacts`)
	must(t, err)
	if e, _ := r["error"].(map[string]any); e["code"] != "unavailable" {
		t.Fatalf("a join while the store fails: %v", r)
	}
}

// Threads on the words of a flow follow them, as on a live document.
func TestFlowComments(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		bob := mkUser(t, st, "bob")
		h := s.routes()
		req := func(u *User, method, path string, body any) (int, map[string]any) {
			tok, csrf, err := st.createSession(u.ID, 3600e9)
			must(t, err)
			b, _ := json.Marshal(body)
			r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
			r.Header.Set("X-CSRF", csrf)
			r.Header.Set("Origin", "https://x")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var out map[string]any
			json.Unmarshal(w.Body.Bytes(), &out)
			return w.Code, out
		}
		p := &Principal{User: u, Label: "agent:Claude"}
		a, _, err := s.opCreatePage(p, kindHTML, "Page", "", flowPage, map[string]string{"story": "The walrus eats clams.\n", "extra": "narwhal\n"}, nil)
		must(t, err)
		st.setGrant(a.ID, Grant{Audience: "email:bob@example.com", Level: "interact"})
		base := "/api/artifacts/" + a.ID + "/comments"
		id := func(key, word string) (string, string) {
			d, err := s.liveLock(key)
			must(t, err)
			defer d.mu.Unlock()
			b := d.m.blocks()[0]
			i := strings.Index(b.text(), word)
			return b.chars[i].id.String(), b.chars[i+len(word)-1].id.String()
		}
		x, y := id(a.ID+"/story", "walrus")
		code, out := req(bob, "POST", base, map[string]any{"body": "which one?", "flow": "story", "a": x, "b": y, "quote": "not what it says"})
		if code != 409 || out["quote"] != "walrus" {
			t.Fatalf("a comment on other words than the person saw: %d %v", code, out)
		}
		code, out = req(bob, "POST", base, map[string]any{"body": "which one?", "flow": "story", "a": x, "b": y, "quote": "walrus"})
		c, _ := out["comment"].(map[string]any)
		if code != 200 || c["quote"] != "walrus" || c["flow"] != "story" || c["version"] != 0.0 {
			t.Fatalf("comment: %d %v", code, out)
		}
		if b, _ := st.artifact(a.ID); b.Head != 1 {
			t.Fatalf("a comment on words made version %d", b.Head)
		}
		x2, y2 := id(a.ID+"/extra", "narwhal")
		if code, out := req(bob, "POST", base, map[string]any{"body": "x", "flow": "extra", "a": x2, "b": y2}); code != 404 {
			t.Fatalf("on a text the page doesn't show: %d %v", code, out)
		}
		if code, _ := req(bob, "POST", base, map[string]any{"body": "x", "flow": "story", "a": "nope", "b": y}); code != 400 {
			t.Fatalf("bad ids: %d", code)
		}
		list := func() map[string]any {
			code, out := req(bob, "GET", base, nil)
			cs, _ := out["comments"].([]any)
			if code != 200 || len(cs) != 1 {
				t.Fatalf("list: %d %v", code, out)
			}
			return cs[0].(map[string]any)
		}
		if c := list(); c["gone"] != nil || c["changed"] != nil {
			t.Fatalf("fresh: %v", c)
		}
		res, _, _ := call(t, s, p, "read", map[string]any{"id": a.ID})
		if ts := res["comments"].([]any); len(ts) != 1 || ts[0].(map[string]any)["flow"] != "story" || ts[0].(map[string]any)["words"] != "walrus" {
			t.Fatalf("an agent reads: %v", res["comments"])
		}
		// a page that puts the thread's id on an element doesn't get its words for that
		_, _, err = s.opRewrite(p, a.ID, 1, kindHTML, fmt.Sprintf(`<h1 data-vitrine-comment="%s">x</h1>`, c["id"])+flowPage, nil, nil)
		must(t, err)
		if c := list(); c["at"] != nil || c["gone"] != nil {
			t.Fatalf("a thread on words, taken for one on an element: %v", c)
		}
		// all of a long quote counts, not its start only
		long := strings.Repeat("one ", 500) + "old"
		pl, _, err := s.opCreatePage(p, kindHTML, "Long", "", flowPage, map[string]string{"story": long}, nil)
		must(t, err)
		st.setGrant(pl.ID, Grant{Audience: "email:bob@example.com", Level: "interact"})
		lx, ly := id(pl.ID+"/story", long)
		_, err = s.liveUpdate(p, pl.ID+"/story", []UpdateOp{{Op: "replace", Find: "one old", With: ptr("one very old")}})
		must(t, err)
		if code, out := req(bob, "POST", "/api/artifacts/"+pl.ID+"/comments", map[string]any{"body": "x", "flow": "story", "a": lx, "b": ly, "quote": long}); code != 409 || !strings.HasSuffix(fmt.Sprint(out["quote"]), "very old") {
			t.Fatalf("a comment on a long text that changed at its end: %d", code)
		}
		_, err = s.liveUpdate(p, a.ID+"/story", []UpdateOp{{Op: "insert", At: "start", Markdown: ptr("Intro.")}, {Op: "replace", Find: "rus eats", With: ptr("ter eats")}})
		must(t, err)
		if c := list(); c["changed"] != true || c["gone"] != nil {
			t.Fatalf("changed words: %v", c)
		}
		_, err = s.liveUpdate(p, a.ID+"/story", []UpdateOp{{Op: "replace", Find: "The walter eats clams.", With: ptr("Fish.")}})
		must(t, err)
		if c := list(); c["gone"] != true || c["quote"] != "walrus" {
			t.Fatalf("deleted words: %v", c)
		}
		// words of a text the page doesn't show are for editors
		b, _ := st.artifact(a.ID)
		_, _, err = s.opRewrite(p, a.ID, b.Head, kindHTML, "<p>No text", nil, nil)
		must(t, err)
		if c := list(); c["gone"] != true || c["quote"] != nil {
			t.Fatalf("a thread on a text without a place: %v", c)
		}
		st.setGrant(a.ID, Grant{Audience: "email:bob@example.com", Level: "edit"})
		if c := list(); c["quote"] != "walrus" {
			t.Fatalf("an editor: %v", c)
		}
	})
}

// A copy of a page, by hand or into another database, has its flows' words.
func TestFlowCopies(t *testing.T) {
	src, err := openStore(filepath.Join(t.TempDir(), "src.db"))
	must(t, err)
	defer src.close()
	s, u := liveServer(t, src)
	p := &Principal{User: u, Label: "agent:Claude"}
	// more texts without a box than a page may have boxes for
	html, words := "", map[string]string{}
	for i := range maxFlows {
		n := fmt.Sprintf("f%d", i)
		html += fmt.Sprintf("<live-text flow=%s></live-text>", n)
		words[n] = n
	}
	if err := s.checkFlows(html+flowPage, nil); err == nil {
		t.Fatalf("a page with %d flows", maxFlows+1)
	}
	words["story"] = "s"
	if err := s.checkFlows(flowPage, words); err != nil {
		t.Fatal(err)
	}
	a, _, err := s.opCreatePage(p, kindHTML, "Page", "", flowPage, map[string]string{"story": "walrus\n", "extra": "narwhal\n"}, nil)
	must(t, err)
	s.typeAt(t, a.ID+"/story", "sess1234", 1, "New ", "user:bob@example.com")
	bob := mkUser(t, src, "bob")
	src.setGrant(a.ID, Grant{Audience: "email:bob@example.com", Level: "view"})
	for _, who := range []*User{u, bob} {
		tok, csrf, err := src.createSession(who.ID, time.Hour)
		must(t, err)
		r := httptest.NewRequest("POST", "/api/artifacts/"+a.ID+"/duplicate", strings.NewReader("{}"))
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		r.Header.Set("X-CSRF", csrf)
		r.Header.Set("Origin", "https://x")
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		id, _ := out["id"].(string)
		m, err := flowTexts(src.db, id, 1)
		must(t, err)
		if m["story"] != "New walrus\n" || (m["extra"] != "") != (who == u) {
			t.Fatalf("%s's copy: %d %v %q", who.Email, w.Code, out, m)
		}
	}
	pg, err := openStore(pgDatabase(t))
	must(t, err)
	defer pg.close()
	s.liveTick(time.Now(), true)
	_, err = migrateStore(src, pg)
	must(t, err)
	if m, err := flowTexts(pg.db, a.ID, 2); err != nil || m["story"] != "New walrus\n" {
		t.Fatalf("copied to postgres: %v %q", err, m)
	}
	pu, _ := pg.userByEmail(u.Email)
	if items, err := pg.listFor(pu, "walrus", 10, 0, ListFilter{}); err != nil || len(items) != 2 {
		t.Fatalf("search after a copy: %v %d", err, len(items))
	}
	if items, _ := pg.listFor(pu, "narwhal", 10, 0, ListFilter{}); len(items) != 0 {
		t.Fatalf("found by words without a box: %d", len(items))
	}
}

// The guide has every topic it says it has, and the boot of a page says whether it has live texts.
func TestFlowsGuideAndFrame(t *testing.T) {
	cfg := &Config{}
	for _, k := range guideTopics {
		if s := guideText(k, cfg); len(s) < 200 || strings.HasPrefix(s, "unknown") {
			t.Errorf("guide topic %s: %q", k, s)
		}
	}
	st, err := openStore(filepath.Join(t.TempDir(), "v.db"))
	must(t, err)
	defer st.close()
	s, u := liveServer(t, st)
	page, err := s.st.createPage(u.ID, kindHTML, "Page", "", flowPage, map[string]string{"story": "A walrus </script> here"}, nil, "test")
	must(t, err)
	js, err := s.flowJS(page, 1)
	must(t, err)
	if !strings.Contains(js, "LiveCore = function") || !strings.Contains(js, `"story":[[`) || strings.Contains(js[:strings.Index(js, "\n")], "</script") {
		t.Errorf("the frame's script starts %q", js[:min(len(js), 300)])
	}
	plain, err := s.st.createArtifact(u.ID, kindHTML, "Plain", "", "<p>no live-text here", nil, "test")
	must(t, err)
	if js, err := s.flowJS(plain, 1); err != nil || js != "" {
		t.Errorf("a page without live texts gets a script of %d bytes, %v", len(js), err)
	}
}
