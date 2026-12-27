package main

import (
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestUpload(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, u := liveServer(t, st)
		h := s.routes()
		principal := func(u *User) (*Principal, string) {
			pat, err := st.createPAT(u.ID, "cli")
			must(t, err)
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("Authorization", "Bearer "+pat)
			p, ok := s.bearer(r)
			if !ok {
				t.Fatal("no principal")
			}
			return p, pat
		}
		p, _ := principal(u)
		ask := func(p *Principal, args map[string]any) string {
			t.Helper()
			out, _, isErr := call(t, s, p, "upload", args)
			if isErr {
				t.Fatalf("upload: %v", out)
			}
			return regexp.MustCompile(`vup_\w+`).FindString(out["command"].(string))
		}
		send := func(tok, body string) (int, map[string]any) {
			t.Helper()
			r := httptest.NewRequest("POST", "/api/v1/upload", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+tok)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var out struct{ Result map[string]any }
			must(t, json.Unmarshal(w.Body.Bytes(), &out))
			return w.Code, out.Result
		}
		want := func(what, tok, body string, code int, e string) {
			t.Helper()
			if c, out := send(tok, body); c != code || out["error"] != e {
				t.Fatalf("%s: %d %v, want %d %s", what, c, out, code, e)
			}
		}

		// a new page, byte for byte, and only once
		page := "<!doctype html>\r\n<p>\"é\u2028 & <b>x</b></p>\n"
		tok := ask(p, map[string]any{"kind": "html", "title": "Big", "description": "d", "capabilities": map[string]any{"db": map[string]any{}}})
		c, out := send(tok, page)
		if c != 200 || out["title"] != "Big" || out["description"] != "d" || out["capabilities"].(map[string]any)["db"] == nil {
			t.Fatalf("create: %d %v", c, out)
		}
		id := out["id"].(string)
		if got, err := st.versionHTML(id, 1); err != nil || got != page {
			t.Fatalf("stored %q, %v", got, err)
		}
		want("used twice", tok, page, 401, "invalid_upload")
		want("no token", "", page, 401, "invalid_upload")

		// a new version keeps the title; a stale base is refused
		next := map[string]any{"id": id, "base_version": 1}
		stale := ask(p, next)
		if c, out := send(ask(p, next), "<p>two</p>"); c != 200 || out["version"] != 2.0 {
			t.Fatalf("rewrite: %d %v", c, out)
		}
		if a, _ := st.artifact(id); a.Title != "Big" || a.Description != "d" {
			t.Fatalf("rewrite changed the title or description: %+v", a)
		}
		want("stale", stale, "<p>three</p>", 400, "conflict")

		// documents
		for _, kind := range []string{kindMarkdown, kindLive} {
			c, out := send(ask(p, map[string]any{"kind": kind}), "# Notes\n\nhello\n")
			if c != 200 || out["kind"] != kind || out["title"] != "Notes" {
				t.Fatalf("%s: %d %v", kind, c, out)
			}
		}

		if c, out := send(ask(p, map[string]any{"kind": "html", "title": "t", "files": []string{}}), "<p>x"); c != 200 {
			t.Fatalf("an empty list of files: %d %v", c, out)
		}

		// what is not a page
		html := map[string]any{"kind": "html", "title": "t"}
		want("empty", ask(p, html), "", 400, "invalid_argument")
		want("not UTF-8", ask(p, html), "<p>\xff</p>", 400, "invalid_argument")
		want("too large", ask(p, html), strings.Repeat("x", s.cfg.MaxVersionBytes+1), 413, "too_large")

		// expired
		tok = ask(p, html)
		s.uploads[hashToken(tok)].expires = time.Now().Add(-time.Second)
		want("expired", tok, page, 401, "invalid_upload")

		// refused before there is anything to send
		bob, err := st.upsertUser("dev|bob", "bob@example.com", "Bob")
		must(t, err)
		pb, _ := principal(bob)
		for _, args := range []map[string]any{{}, {"kind": "pdf"}, {"kind": "html"}, {"id": id}, {"id": id, "base_version": 1, "flow": "story"}, {"kind": "html", "title": "t", "flows": map[string]any{"story": "x"}}} {
			if out, _, isErr := call(t, s, p, "upload", args); !isErr || out["error"] != "invalid_argument" {
				t.Fatalf("%v: %v", args, out)
			}
		}
		next["base_version"] = 2
		if out, _, isErr := call(t, s, pb, "upload", next); !isErr || out["error"] != "not_found" {
			t.Fatalf("someone else's: %v", out)
		}

		// access taken back between the command and the file
		must(t, st.setGrant(id, Grant{Audience: "email:bob@example.com", Level: "edit"}))
		tok = ask(pb, next)
		must(t, st.setGrant(id, Grant{Audience: "email:bob@example.com", Level: "none"}))
		want("unshared", tok, page, 400, "not_found")

		// the agent's token revoked in between; an OAuth one only renewed is fine
		tok = ask(p, html)
		must(t, st.revokeToken(u.ID, p.TokenID))
		want("revoked", tok, page, 401, "invalid_upload")
		at, err := st.insertToken("access", u.ID, "c", "f_1", time.Hour)
		must(t, err)
		_, err = st.insertToken("refresh", u.ID, "c", "f_1", time.Hour)
		must(t, err)
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+at)
		po, _ := s.bearer(r)
		tok, tok2 := ask(po, html), ask(po, html)
		_, err = st.db.Exec(`DELETE FROM tokens WHERE id=?`, po.TokenID)
		must(t, err)
		if c, out := send(tok, page); c != 200 {
			t.Fatalf("renewed: %d %v", c, out)
		}
		_, err = st.db.Exec(`DELETE FROM tokens WHERE family='f_1'`)
		must(t, err)
		want("family revoked", tok2, page, 401, "invalid_upload")

		// the cap drops the user's oldest, nobody else's
		first := ask(pb, html)
		pc, _ := principal(u)
		mine := ask(pc, html)
		for range uploadsPerUser {
			ask(pb, html)
		}
		want("over the cap", first, page, 401, "invalid_upload")
		if c, out := send(mine, page); c != 200 {
			t.Fatalf("another user's: %d %v", c, out)
		}
	})
}
