package main

import (
	"encoding/json"
	"fmt"
	"html"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

func u16(s string) []uint16  { return utf16.Encode([]rune(s)) }
func ustr(u []uint16) string { return string(utf16.Decode(u)) }

func TestDocText(t *testing.T) {
	got := ustr(docText("# Title &amp; more\n\nSome *text*  here 🦭.\n\n```mermaid\ngraph LR\n A-->B\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n    code\n    block\n"))
	want := "Title & more Some text here 🦭. a b 1 2 code block"
	if got != want {
		t.Fatalf("docText = %q, want %q", got, want)
	}
}

// The text page and server read is the same with or without the source
// marks, and each character the map gives a source for comes from there.
func TestTextMap(t *testing.T) {
	src := "# Title &amp; more\n\nSome *text*  here 🦭. Escaped \\*stars\\* and &copy; entity, &CounterClockwiseContourIntegral; then &#42;words&#x2A;, `code  span`, https://example.com/x and <https://ex.org>.[^n]\n\n" +
		"| a | b |\n|---|---|\n| 1 | 2 |\n\n- [x] done\n- [ ] todo\n\n    indented code\n\n```go\nfunc main() {}\n```\n\n```mermaid\ngraph LR\n A-->B\n```\n\n" +
		"<details><summary>More</summary>hidden <kbd>Ctrl</kbd> &amp; co</details>\n\n<div>\n<p>raw <b>html</b> block</p>\n<script>alert(1)</script><style>p{}</style>\n</div>\n\n<div><noscript>a f t e r</noscript>after words</div>\n\n" +
		"Term\n: Definition\n\nInline <span title=\"x\">raw</span> html, a <textarea>box</textarea> and <!-- a note -->.\n\nHard  \nbreak and soft\nbreak.\n\n[^n]: The note.\n"
	m := textMap(src)
	if plain := readText(markdownBody(src), nil).text; ustr(m.text) != ustr(plain) {
		t.Fatalf("marks change the text:\n%q\n%q", ustr(m.text), ustr(plain))
	}
	text := []rune(ustr(m.text))
	for i, u := 0, 0; i < len(text); i++ { // u: index of text[i] in m.text (UTF-16)
		if f := m.from[u]; f >= 0 { // the character itself, escaped (\*) or a reference (&copy;)
			r, _ := utf8.DecodeRuneInString(html.UnescapeString(strings.TrimPrefix(src[f:m.to[u]], "\\")))
			if r != text[i] && !(text[i] == ' ' && isHTMLSpace(r)) || len(src[f:m.to[u]]) > 1 && src[f] != '\\' && src[f] != '&' && utf8.RuneLen(r) == 1 {
				t.Errorf("%q at %d comes from %q", text[i], i, src[f:m.to[u]])
			}
		}
		u += len(utf16.Encode([]rune{text[i]}))
	}
	for _, w := range []string{"Title", "text", "🦭.", "*stars*", "code  span", "https://example.com/x", "https://ex.org", "hidden", "Ctrl", "html", "Definition", "box", "break", "1 2", "then *words*", "note.", "main()", "after words"} {
		if w == "code  span" {
			w = "code span"
		}
		i := strings.Index(ustr(m.text), w)
		if i < 0 {
			t.Fatalf("%q not in %q", w, ustr(m.text))
		}
		s := len(u16(ustr(m.text)[:i]))
		e := s + len(u16(w))
		a, b, ok := m.source(s, e)
		if !ok {
			t.Errorf("%q: no source", w)
			continue
		}
		if want, ok := map[string]string{"after words": "after words", "then *words*": "then &#42;words&#x2A;"}[w]; ok && src[a:b] != want {
			t.Errorf("%q comes from %q", w, src[a:b])
		}
		if s2, e2, ok := m.span(a, b); !ok || s2 != s || e2 != e {
			t.Errorf("%q: %d..%d -> %q -> %d..%d", w, s, e, src[a:b], s2, e2)
		}
	}
	// the footnote's number is the renderer's, not the source's
	if i := strings.Index(ustr(m.text), ".1 "); i < 0 || m.from[len(u16(ustr(m.text)[:i]))+1] != -1 {
		t.Errorf("footnote number mapped")
	}
	// footnotes show at the end of the page: a span over where one is written stays in its own run
	fn := textMap("First para[^1].\n\n[^1]: The note.\n\nSecond para.\n")
	if s, e := strings.Index(ustr(fn.text), "para1."), strings.Index(ustr(fn.text), " para. ")+5; true {
		a, b, _ := fn.source(s, e)
		if s2, e2, ok := fn.span(a, b); !ok || s2 != s || e2 != e {
			t.Errorf("across a footnote: %q is %q", ustr(fn.text[s:e]), ustr(fn.text[s2:e2]))
		}
	}
	// a source can't write a mark, even with the characters marks use
	for _, odd := range []string{"a \ue000t0,1\ue001 b", "a &#xE000;t0,1&#xe001; b", "a &#57344;t0,1&#057345; b"} {
		m := textMap(odd)
		if got, want := ustr(m.text), ustr(readText(markdownBody(odd), nil).text); got != want || !strings.HasPrefix(got, "a \ue000t0,1") || m.from[len(m.from)-1] != len(odd)-1 {
			t.Errorf("marks in %q: %q, want %q, mapped %v", odd, got, want, m.from)
		}
	}
}

// validDelta checks that d is a way from a to b: equal text between changes,
// and inside each block that moved.
func validDelta(d delta, a, b string) error {
	check := func(h []change, a, b string) error {
		o, n := 0, 0
		for _, c := range h {
			if c.O0 < o || c.O1 < c.O0 || c.N1 < c.N0 || c.O0-o != c.N0-n || a[o:c.O0] != b[n:c.N0] || c.C0 < c.N0 || c.C1 > c.N1 || c.C1 < c.C0 {
				return fmt.Errorf("change %+v after %d,%d", c, o, n)
			}
			if !utf8.ValidString(a[c.O0:c.O1]) || !utf8.ValidString(b[c.N0:c.N1]) {
				return fmt.Errorf("change %+v cuts a character", c)
			}
			o, n = c.O1, c.N1
		}
		if a[o:] != b[n:] {
			return fmt.Errorf("tails differ after %d,%d", o, n)
		}
		return nil
	}
	if err := check(d.H, a, b); err != nil {
		return err
	}
	for _, m := range d.M {
		if err := check(m.In, a[m.O0:m.O1], b[m.N0:m.N1]); err != nil {
			return fmt.Errorf("move %d..%d: %v", m.O0, m.O1, err)
		}
	}
	return nil
}

func TestDiffSourceValid(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	vocab := strings.Fields("walrus seal tusk ice floe 🦭 krill sea the a of é ée 海 海豹 **bold** - | #")
	seps := []string{" ", " ", " ", "\n", "\n\n", "  "}
	text := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(vocab[r.Intn(len(vocab))])
			b.WriteString(seps[r.Intn(len(seps))])
		}
		return b.String()
	}
	for range 500 {
		a := text(r.Intn(60))
		b := a
		for range r.Intn(6) {
			i := r.Intn(len(b) + 1)
			for i < len(b) && !utf8.RuneStart(b[i]) {
				i++
			}
			j := min(len(b), i+r.Intn(20))
			for j < len(b) && !utf8.RuneStart(b[j]) {
				j++
			}
			b = b[:i] + text(r.Intn(4)) + b[j:]
		}
		if err := validDelta(diffSource(a, b), a, b); err != nil {
			t.Fatalf("%q -> %q: %v", a, b, err)
		}
	}
}

// follow writes a comment on the first words of version from that read q,
// and says where it is on the last version's page.
func follow(t *testing.T, versions []string, from int, q string) (got string, gone, changed bool) {
	page := textMap(versions[from])
	i := strings.Index(ustr(page.text), q)
	if i < 0 {
		t.Fatalf("%q not in %q", q, ustr(page.text))
	}
	s := len(u16(ustr(page.text)[:i]))
	a, b, ok := page.source(s, s+len(u16(q)))
	if !ok {
		t.Fatalf("%q: no source", q)
	}
	for v := from + 1; v < len(versions); v++ {
		d := diffSource(versions[v-1], versions[v])
		if err := validDelta(d, versions[v-1], versions[v]); err != nil {
			t.Fatal(err)
		}
		a, b = d.span(a, b)
	}
	page = textMap(versions[len(versions)-1])
	s, e, ok := page.span(a, b)
	got = ustr(page.text[s:e])
	return got, !ok, ok && got != q
}

// A thread follows its words from the version it was written on to later ones.
func TestSpanAcrossVersions(t *testing.T) {
	v1 := "# Plan\n\nThe walrus 🦭 eats clams at dawn.\n\nSeals sleep on the ice.\n"
	q := "eats clams"
	for _, tc := range []struct {
		name, v2, want string // want: the words the thread is on in v2; "" = gone
		changed        bool
	}{
		{"same", v1, q, false},
		{"text added before", "# Plan\n\nIntro 🦭🦭 words.\n\nThe walrus 🦭 eats clams at dawn.\n\nSeals sleep on the ice.\n", q, false},
		{"text added inside", "# Plan\n\nThe walrus 🦭 eats many clams at dawn.\n\nSeals sleep on the ice.\n", "eats many clams", true},
		{"text added at its edges", "# Plan\n\nThe walrus 🦭 often eats clams daily at dawn.\n\nSeals sleep on the ice.\n", q, false},
		{"words rewritten", "# Plan\n\nThe walrus 🦭 devours mussels at dawn.\n\nSeals sleep on the ice.\n", "devours mussels", true},
		{"words and what follows rewritten", "# Plan\n\nThe walrus 🦭 devours mussels at noon.\n\nSeals sleep on the ice.\n", "devours mussels", true},
		{"marked up", "# Plan\n\nThe walrus 🦭 **eats [clams](https://x.org)** at dawn.\n\nSeals sleep on the ice.\n", q, false},
		{"rewrapped", "# Plan\n\nThe walrus 🦭 eats\nclams at dawn.\n\nSeals sleep on the ice.\n", q, false},
		{"moved", "# Plan\n\nSeals sleep on the ice.\n\nThe walrus 🦭 eats clams at dawn.\n", q, false},
		{"moved and edited", "# Plan\n\nSeals sleep on the ice.\n\nLater, the walrus 🦭 eats clams at noon.\n", q, false},
		{"moved into a list", "# Plan\n\nSeals sleep on the ice.\n\n- The walrus 🦭 eats clams at dawn.\n- Then it naps.\n", q, false},
		{"replaced", "# Plan\n\nThe walrus 🦭 naps at dawn.\n\nSeals sleep on the ice.\n", "naps", true},
		{"paragraph rewritten", "# Plan\n\nA seal naps on a rock by the shore.\n\nSeals sleep on the ice.\n", "A seal naps on a rock by the shore.", true},
		{"gone", "# Plan\n\nThe walrus 🦭 at dawn.\n\nSeals sleep on the ice.\n", "", false},
		{"paragraph gone", "# Plan\n\nSeals sleep on the ice.\n", "", false},
		{"edits around it", "# The plan\n\nThe big walrus 🦭 eats clams at dusk.\n\nSeals sleep on ice.\n", q, false},
		{"the same words elsewhere, its own gone", "# Plan\n\nThe walrus 🦭 at dawn.\n\nSeals sleep on the ice. Walruses? They eats clams.\n", "", false},
	} {
		got, gone, changed := follow(t, []string{v1, tc.v2}, 0, q)
		if gone {
			got = ""
		}
		if got != tc.want || changed != tc.changed {
			t.Errorf("%s: on %q changed=%v, want %q changed=%v", tc.name, got, changed, tc.want, tc.changed)
		}
	}
	// a paragraph that went: its thread goes to the new text in its place, never onto a paragraph that was there
	for _, tc := range []struct{ name, v1, v2, want string }{
		{"a moved one in the new text", "Zebra apples bananas cherries dates elderberry\n\nXylophone quartz marble granite\n\nend\n",
			"Yonder sky clouds rain\n\nZebra apples bananas cherries dates figs\n\nWonder snow ice hail\n\nend\n", "Yonder sky clouds rain"},
		{"a blank line added before it", "Intro words\n\nXylophone quartz marble\n\nend\n\nZebra apples bananas cherries dates elderberry\n",
			"Intro words\n\n\nZebra apples bananas cherries dates figs\n\nYonder sky\n\nend\n", "Yonder sky"},
	} {
		if got, _, _ := follow(t, []string{tc.v1, tc.v2}, 0, "Xylophone"); got != tc.want {
			t.Errorf("%s: on %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The guarantee, against a history where every word is unique so that which
// word is which is known: a thread whose words all survive, still in a row,
// is on exactly them, through any number of versions; one whose words are all
// gone is gone or on new words, never on other words that were there.
func TestSpanFollowsWords(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	n := 0
	word := func() string { n++; return fmt.Sprintf("%c%d", 'a'+rune(r.Intn(26)), n) }
	block := func() []string {
		b := make([]string, 8+r.Intn(5))
		for i := range b {
			b[i] = word()
		}
		return b
	}
	render := func(doc [][]string, wrap, gap map[string]bool) string {
		var b strings.Builder
		for _, blk := range doc {
			for i, w := range blk {
				if i > 0 {
					if wrap[w] {
						b.WriteString("\n")
					} else {
						b.WriteString(" ")
					}
				}
				b.WriteString(w)
			}
			b.WriteString("\n\n")
			if gap[blk[0]] {
				b.WriteString("\n")
			}
		}
		return b.String()
	}
	checked := 0
	for run := range 400 {
		doc := [][]string{block(), block(), block(), block(), block()}
		wrap, gap := map[string]bool{}, map[string]bool{}
		hist := [][][]string{}
		var versions []string
		snap := func() {
			c := make([][]string, len(doc))
			for i := range doc {
				c[i] = append([]string(nil), doc[i]...)
			}
			hist = append(hist, c)
			versions = append(versions, render(doc, wrap, gap))
		}
		snap()
		for range 1 + r.Intn(6) {
			for range 1 + r.Intn(3) {
				b := r.Intn(len(doc))
				switch r.Intn(9) {
				case 0: // a word replaced
					doc[b][r.Intn(len(doc[b]))] = word()
				case 1: // a word added
					i := r.Intn(len(doc[b]) + 1)
					doc[b] = append(doc[b][:i], append([]string{word()}, doc[b][i:]...)...)
				case 2: // a word deleted
					if len(doc[b]) > 7 {
						i := r.Intn(len(doc[b]))
						doc[b] = append(doc[b][:i], doc[b][i+1:]...)
					}
				case 3: // a paragraph added
					i := r.Intn(len(doc) + 1)
					doc = append(doc[:i], append([][]string{block()}, doc[i:]...)...)
				case 4: // a paragraph deleted
					if len(doc) > 3 {
						doc = append(doc[:b], doc[b+1:]...)
					}
				case 5: // a paragraph moved, maybe with a word changed
					blk := doc[b]
					doc = append(doc[:b], doc[b+1:]...)
					i := (b + 2 + r.Intn(len(doc))) % (len(doc) + 1)
					if r.Intn(2) == 0 {
						blk[r.Intn(len(blk))] = word()
					}
					doc = append(doc[:i], append([][]string{blk}, doc[i:]...)...)
				case 6: // rewrapped
					w := doc[b][r.Intn(len(doc[b]))]
					wrap[w] = !wrap[w]
				case 7: // a blank line more or less after a paragraph
					gap[doc[b][0]] = !gap[doc[b][0]]
				case 8: // a paragraph replaced by new ones and another moved there, maybe first
					if o := r.Intn(len(doc)); o != b {
						moved := doc[o]
						doc[b] = nil
						doc = slices.DeleteFunc(doc, func(x []string) bool { return x == nil || &x[0] == &moved[0] })
						i, ins := min(b, len(doc)), [][]string{block(), moved, block()}
						if r.Intn(2) == 0 {
							ins = ins[1:]
						}
						doc = slices.Insert(doc, i, ins...)
						if i > 0 && r.Intn(2) == 0 { // with a blank line more or less before them
							gap[doc[i-1][0]] = !gap[doc[i-1][0]]
						}
					}
				}
			}
			snap()
		}
		last := strings.Fields(strings.Join(func() []string {
			var ws []string
			for _, blk := range doc {
				ws = append(ws, strings.Join(blk, " "))
			}
			return ws
		}(), " | "))
		lastAt := map[string]int{}
		for i, w := range last {
			lastAt[w] = i
		}
		for range 4 {
			v := r.Intn(len(hist))
			blk := hist[v][r.Intn(len(hist[v]))]
			i := r.Intn(len(blk))
			ws := blk[i:min(len(blk), i+1+r.Intn(3))]
			q := strings.Join(ws, " ")
			got, gone, _ := follow(t, versions[v:], 0, q)
			inRow := true
			for k, w := range ws {
				if at, ok := lastAt[w]; !ok || k > 0 && at != lastAt[ws[k-1]]+1 {
					inRow = false
				}
			}
			survivors := 0
			for _, w := range ws {
				if _, ok := lastAt[w]; ok {
					survivors++
				}
			}
			switch {
			case inRow:
				checked++
				if gone || got != q {
					t.Fatalf("run %d: %q written on v%d is on %q (gone %v) in\n%s", run, q, v+1, got, gone, versions[len(versions)-1])
				}
			case survivors == 0 && !gone:
				old := map[string]bool{}
				for _, b := range hist[v] {
					for _, w := range b {
						old[w] = true
					}
				}
				for _, w := range strings.Fields(got) {
					if old[w] {
						t.Fatalf("run %d: %q written on v%d, gone, now on %q", run, q, v+1, got)
					}
				}
			}
		}
	}
	if checked < 300 {
		t.Fatalf("only %d threads checked", checked)
	}
}

func TestComments(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, err := newServer(&Config{BaseURL: "https://x", Auth: "dev", Addr: "127.0.0.1:0"}, st)
		must(t, err)
		h := s.routes()
		users := map[string]*User{}
		cookies := map[string][2]string{}
		for _, n := range []string{"owner", "bob", "carol", "dave", "erin"} {
			u, _ := st.upsertUser("dev|"+n, n+"@example.com", strings.ToUpper(n[:1])+n[1:])
			users[n] = u
			tok, csrf, err := st.createSession(u.ID, 3600e9)
			must(t, err)
			cookies[n] = [2]string{tok, csrf}
		}
		a, _ := st.createArtifact(users["owner"].ID, kindMarkdown, "Doc", "", "# Doc\n\nThe walrus eats clams.\n", nil, "x")
		page, _ := st.createArtifact(users["owner"].ID, kindHTML, "Page", "", "<p>walrus</p>", nil, "x")
		st.setGrant(a.ID, Grant{Audience: "email:bob@example.com", Level: "interact"})
		st.setGrant(a.ID, Grant{Audience: "email:carol@example.com", Level: "view"})
		st.setGrant(a.ID, Grant{Audience: "email:dave@example.com", Level: "interact", Pinned: 1})
		st.setGrant(a.ID, Grant{Audience: "email:erin@example.com", Level: "interact"})
		st.setGrant(page.ID, Grant{Audience: "email:bob@example.com", Level: "interact"})

		call := func(who, method, path string, body any) (int, map[string]any) {
			var r *http.Request
			if body != nil {
				b, _ := json.Marshal(body)
				r = httptest.NewRequest(method, path, strings.NewReader(string(b)))
			} else {
				r = httptest.NewRequest(method, path, nil)
			}
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookies[who][0]})
			r.Header.Set("X-CSRF", cookies[who][1])
			r.Header.Set("Origin", "https://x")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var out map[string]any
			json.Unmarshal(w.Body.Bytes(), &out)
			return w.Code, out
		}
		base := "/api/artifacts/" + a.ID + "/comments"
		text := ustr(docText("# Doc\n\nThe walrus eats clams.\n")) // "Doc The walrus eats clams."
		at := strings.Index(text, "eats clams")
		root := map[string]any{"body": "why clams?", "version": 1, "start": at, "end": at + 10, "quote": "eats clams"}

		for who, want := range map[string]int{"carol": 403, "dave": 403} {
			if code, _ := call(who, "POST", base, root); code != want {
				t.Fatalf("%s may not comment: %d", who, code)
			}
			if code, _ := call(who, "GET", base, nil); code != want {
				t.Fatalf("%s may not read comments: %d", who, code)
			}
		}
		if code, _ := call("bob", "POST", "/api/artifacts/"+page.ID+"/comments", root); code != 400 {
			t.Fatalf("words, not an element, on a page: %d", code)
		}
		if code, _ := call("bob", "POST", base, map[string]any{"body": "x", "version": 1, "start": 0, "end": 3, "quote": "not there"}); code != 400 {
			t.Fatalf("a quote not in the text: %d", code)
		}
		code, out := call("bob", "POST", base, root)
		if code != 200 {
			t.Fatalf("bob comments: %d %v", code, out)
		}
		tid := out["comment"].(map[string]any)["id"].(string)
		if code, out := call("owner", "POST", base, map[string]any{"body": "they are tasty", "parent": tid}); code != 200 {
			t.Fatalf("owner replies: %d %v", code, out)
		} else if code, _ := call("bob", "POST", base, map[string]any{"body": "x", "parent": out["comment"].(map[string]any)["id"]}); code != 404 {
			t.Fatalf("a reply to a reply: %d", code)
		}

		// only its author may change a comment's words
		for who, want := range map[string]int{"owner": 403, "erin": 403} {
			if code, _ := call(who, "POST", base+"/"+tid, map[string]any{"body": "mine now"}); code != want {
				t.Fatalf("%s edits bob's comment: %d", who, code)
			}
		}
		if code, _ := call("bob", "POST", base+"/"+tid, map[string]any{"body": "  "}); code != 400 {
			t.Fatalf("an empty edit: %d", code)
		}
		if code, out := call("bob", "POST", base+"/"+tid, map[string]any{"body": "why not mussels?"}); code != 200 || out["comment"].(map[string]any)["edited"] == nil {
			t.Fatalf("bob edits: %d %v", code, out)
		}

		// a new version: the thread moves with its words
		st.writeVersion(a.ID, 1, "# Doc\n\nIntro.\n\nThe walrus eats clams.\n", nil, nil, "x", "")
		code, out = call("bob", "GET", base, nil)
		cs, _ := out["comments"].([]any)
		if code != 200 || len(cs) != 2 || out["version"].(float64) != 2 {
			t.Fatalf("list: %d %v", code, out)
		}
		c0 := cs[0].(map[string]any)
		span := c0["span"].([]any)
		if t2 := u16(ustr(docText("# Doc\n\nIntro.\n\nThe walrus eats clams.\n"))); ustr(t2[int(span[0].(float64)):int(span[1].(float64))]) != "eats clams" ||
			c0["author"] != "Bob" || c0["quote"] != "eats clams" || c0["body"] != "why not mussels?" || c0["edited"] == nil || cs[1].(map[string]any)["parent"] != tid {
			t.Fatalf("thread in v2: %v", cs)
		}
		if _, out := call("bob", "GET", base+"?v=1", nil); out["comments"].([]any)[0].(map[string]any)["span"].([]any)[0].(float64) != float64(at) {
			t.Fatalf("thread in v1: %v", out)
		}
		// a thread on v2's new words is not listed on v1, whose text it is not about
		intro := map[string]any{"body": "short", "version": 2, "start": 4, "end": 10, "quote": "Intro."}
		if code, out := call("erin", "POST", base, intro); code != 200 {
			t.Fatalf("erin comments on v2: %d %v", code, out)
		}
		if _, out := call("bob", "GET", base+"?v=1", nil); len(out["comments"].([]any)) != 2 {
			t.Fatalf("v1 lists a thread written on v2: %v", out)
		}
		// v3 drops the paragraph: the thread is gone, at the place its words were
		st.writeVersion(a.ID, 2, "# Doc\n\nIntro.\n", nil, nil, "x", "")
		_, out = call("bob", "GET", base, nil)
		c0 = out["comments"].([]any)[0].(map[string]any)
		if span := c0["span"].([]any); c0["gone"] != true || span[0] != span[1] || span[0].(float64) != float64(len("Doc Intro.")) {
			t.Fatalf("gone thread: %v", c0)
		}
		var nd int
		st.db.QueryRow(`SELECT COUNT(*) FROM deltas WHERE artifact_id=?`, a.ID).Scan(&nd)
		if nd != 2 {
			t.Fatalf("%d deltas kept, want 2", nd)
		}

		// resolve and delete: the author or an editor
		if code, _ := call("erin", "POST", base+"/"+tid, map[string]any{"resolved": true}); code != 403 {
			t.Fatalf("erin resolves bob's thread: %d", code)
		}
		if code, _ := call("erin", "DELETE", base+"/"+tid, nil); code != 403 {
			t.Fatalf("erin deletes bob's thread: %d", code)
		}
		if code, _ := call("bob", "POST", base+"/"+tid, map[string]any{"resolved": true}); code != 200 {
			t.Fatalf("bob resolves: %d", code)
		}
		if _, out := call("bob", "GET", base, nil); out["comments"].([]any)[0].(map[string]any)["resolved"] == nil ||
			out["comments"].([]any)[0].(map[string]any)["span"] == nil {
			t.Fatalf("resolved, and still placed (for showing resolved threads): %v", out)
		}
		if code, _ := call("bob", "POST", base+"/"+tid, map[string]any{"resolved": false}); code != 200 {
			t.Fatalf("bob reopens: %d", code)
		}
		if _, out := call("bob", "GET", base, nil); out["comments"].([]any)[0].(map[string]any)["resolved"] != nil {
			t.Fatalf("not reopened: %v", out)
		}
		if code, _ := call("owner", "DELETE", base+"/"+tid, nil); code != 200 {
			t.Fatalf("owner deletes the thread: %d", code)
		}
		if _, out := call("bob", "GET", base, nil); len(out["comments"].([]any)) != 1 { // erin's is left
			t.Fatalf("the thread and its reply are gone: %v", out)
		}
		// what the renderer wrote at either end of a selection is not part of its words
		fdoc, _ := st.createArtifact(users["owner"].ID, kindMarkdown, "Notes", "", "Hello world[^1] end.\n\n[^1]: A note.\n", nil, "x")
		fbase := "/api/artifacts/" + fdoc.ID + "/comments"
		if code, out := call("owner", "POST", fbase, map[string]any{"body": "b", "version": 1, "start": 6, "end": 12, "quote": "world1"}); code != 200 || out["comment"].(map[string]any)["quote"] != "world" {
			t.Fatalf("a footnote's number at the end: %d %v", code, out)
		}
		if _, out := call("owner", "GET", fbase, nil); out["comments"].([]any)[0].(map[string]any)["changed"] != nil {
			t.Fatalf("changed on the version it was written on: %v", out)
		}

		// a version just replaced still takes comments; later only from editors, who may read old versions
		if code, _ := call("erin", "POST", base, intro); code != 200 {
			t.Fatalf("erin comments on v2 just after v3: %d", code)
		}
		st.db.Exec(`UPDATE versions SET created_at=created_at-3600 WHERE artifact_id=? AND n=3`, a.ID)
		if code, _ := call("erin", "POST", base, intro); code != 409 {
			t.Fatalf("erin comments on v2 an hour after v3: %d", code)
		}
		if code, _ := call("owner", "POST", base, intro); code != 200 {
			t.Fatalf("owner comments on an old version: %d", code)
		}
		if code, _ := call("erin", "GET", base+"?v=2", nil); code != 409 {
			t.Fatalf("erin lists v2's comments an hour after v3: %d", code)
		}
		if code, _ := call("owner", "GET", base+"?v=2", nil); code != 200 {
			t.Fatalf("owner lists an old version's comments: %d", code)
		}
		must(t, st.deleteArtifact(a.ID))
		if cs, _ := st.comments(a.ID); len(cs) != 0 {
			t.Fatalf("comments outlive their artifact: %v", cs)
		}
		if st.db.QueryRow(`SELECT COUNT(*) FROM deltas WHERE artifact_id=?`, a.ID).Scan(&nd); nd != 0 {
			t.Fatalf("deltas outlive their artifact")
		}
	})
}

// On a live document a thread names its words' first and last character,
// and follows them through edits, rewrites and restores.
func TestLiveComments(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, owner := liveServer(t, st)
		h := s.routes()
		cookies := map[string][2]string{}
		for _, u := range []*User{owner, mkUser(t, st, "bob"), mkUser(t, st, "carol")} {
			tok, csrf, err := st.createSession(u.ID, 3600e9)
			must(t, err)
			cookies[strings.TrimSuffix(u.Email, "@example.com")] = [2]string{tok, csrf}
		}
		call := func(who, method, path string, body any) (int, map[string]any) {
			b, _ := json.Marshal(body)
			r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookies[who][0]})
			r.Header.Set("X-CSRF", cookies[who][1])
			r.Header.Set("Origin", "https://x")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var out map[string]any
			json.Unmarshal(w.Body.Bytes(), &out)
			return w.Code, out
		}
		p := &Principal{User: owner, Label: "agent:Claude"}
		a, _, err := s.opCreate(p, kindLive, "Doc", "", "# Doc\n\nThe walrus eats clams.\n", nil)
		must(t, err)
		st.setGrant(a.ID, Grant{Audience: "email:bob@example.com", Level: "interact"})
		st.setGrant(a.ID, Grant{Audience: "email:carol@example.com", Level: "view"})
		// ids of characters: block i, from character j, n of them
		ids := func(bi, j, n int) (string, string) {
			d, _ := s.liveLock(a.ID)
			defer d.mu.Unlock()
			cs := d.m.blocks()[bi].chars
			return cs[j].id.String(), cs[j+n-1].id.String()
		}
		base := "/api/artifacts/" + a.ID + "/comments"
		ca, cb := ids(1, 11, 10) // "eats clams"
		if code, _ := call("carol", "POST", base, map[string]any{"body": "x", "a": ca, "b": cb}); code != 403 {
			t.Fatalf("a viewer comments: %d", code)
		}
		code, out := call("bob", "POST", base, map[string]any{"body": "why clams?", "a": ca, "b": cb, "quote": "ignored"})
		if c, _ := out["comment"].(map[string]any); code != 200 || c["quote"] != "eats clams" || c["a"] != ca || c["b"] != cb || c["version"] != 0.0 {
			t.Fatalf("bob comments: %d %v", code, out)
		}
		tid := out["comment"].(map[string]any)["id"].(string)
		// across blocks: a line break where they part
		ha, _ := ids(0, 0, 3)
		_, wb := ids(1, 0, 3)
		if code, out := call("bob", "POST", base, map[string]any{"body": "x", "a": ha, "b": wb}); code != 200 || out["comment"].(map[string]any)["quote"] != "Doc\nThe" {
			t.Fatalf("across blocks: %d %v", code, out)
		}
		for _, bad := range []map[string]any{
			{"a": cb, "b": ca},                 // backwards
			{"a": "0.0", "b": cb},              // a block's marker
			{"a": ca, "b": "nosuchsess.1"},     // not there
			{"a": "x", "b": cb, "want": 400.0}, // not an id
			{"a": "", "b": "", "want": 400.0},  // none
		} {
			want := 409
			if w, ok := bad["want"]; ok {
				want = int(w.(float64))
			}
			if code, out := call("bob", "POST", base, map[string]any{"body": "x", "a": bad["a"], "b": bad["b"]}); code != want {
				t.Fatalf("%v: %d %v", bad, code, out)
			}
		}
		// the list: every thread, as written; the editor places them
		code, out = call("bob", "GET", base+"?v=1", nil)
		if cs, _ := out["comments"].([]any); code != 200 || len(cs) != 2 || cs[0].(map[string]any)["span"] != nil || cs[0].(map[string]any)["a"] != ca {
			t.Fatalf("list: %d %v", code, out)
		}
		// a rewrite that keeps the words keeps their ids, and the thread on them
		rev := func() int { d, _ := s.liveLock(a.ID); defer d.mu.Unlock(); return d.rev }
		if _, _, err := s.opRewrite(p, a.ID, rev(), kindMarkdown, "# Doc\n\nIntro.\n\nThe walrus eats clams!\n", nil, nil); err != nil {
			t.Fatal(err)
		}
		words := func() (string, bool) {
			d, _ := s.liveLock(a.ID)
			defer d.mu.Unlock()
			la, _ := parseLID(ca)
			lb, _ := parseLID(cb)
			return d.m.span(la, lb)
		}
		if w, ok := words(); !ok || w != "eats clams" {
			t.Fatalf("after a rewrite: %q %v", w, ok)
		}
		// one that keeps them once among words like them: the thread stays on them (review round 11)
		if _, _, err := s.opRewrite(p, a.ID, rev(), kindMarkdown, "# Doc\n\nIntro.\n\nThe walrus eats fish, eats clams and old clams?\n", nil, nil); err != nil {
			t.Fatal(err)
		}
		if w, ok := words(); !ok || w != "eats clams" {
			t.Fatalf("after a rewrite among words like them: %q %v", w, ok)
		}
		// deleted words: none left between the two
		if _, _, err := s.opRewrite(p, a.ID, rev(), kindMarkdown, "# Doc\n\nIntro.\n\nThe walrus!\n", nil, nil); err != nil {
			t.Fatal(err)
		}
		if w, ok := words(); !ok || w != "" {
			t.Fatalf("after deleting them: %q %v", w, ok)
		}
		if code, _ := call("bob", "POST", base, map[string]any{"body": "x", "a": ca, "b": cb}); code != 409 {
			t.Fatalf("a thread on deleted words: %d", code)
		}
		// replies, resolve, delete: as on any document
		if code, out := call("owner", "POST", base, map[string]any{"body": "tasty", "parent": tid}); code != 200 {
			t.Fatalf("reply: %d %v", code, out)
		}
		if code, _ := call("bob", "POST", base+"/"+tid, map[string]any{"resolved": true}); code != 200 {
			t.Fatalf("resolve: %d", code)
		}
		if code, _ := call("owner", "DELETE", base+"/"+tid, nil); code != 200 {
			t.Fatalf("delete: %d", code)
		}
		if _, out := call("bob", "GET", base, nil); len(out["comments"].([]any)) != 1 {
			t.Fatalf("after delete: %v", out)
		}
	})
}

// Agents read the open threads on a document with it, if their person may comment.
func TestAgentsReadDocComments(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, owner := liveServer(t, st)
		bob, carol, dave := mkUser(t, st, "bob"), mkUser(t, st, "carol"), mkUser(t, st, "dave")
		agent := func(u *User) *Principal { return &Principal{User: u, Label: "agent:Claude"} }
		p := agent(owner)
		share := func(id string) {
			must(t, st.setGrant(id, Grant{Audience: "email:bob@example.com", Level: "interact"}))
			must(t, st.setGrant(id, Grant{Audience: "email:carol@example.com", Level: "view"}))
			must(t, st.setGrant(id, Grant{Audience: "email:dave@example.com", Level: "interact", Pinned: 1}))
		}
		add := func(aid string, c Comment) string {
			t.Helper()
			c.AuthorID = bob.ID
			must(t, st.addComment(aid, &c))
			return c.ID
		}
		// what read lists, a line per thread: where, words, now, and who said what
		read := func(p *Principal, args map[string]any) string {
			t.Helper()
			out, _, isErr := call(t, s, p, "read", args)
			if isErr {
				t.Fatalf("read %v: %v", args, out)
			}
			var got []string
			cs, _ := out["comments"].([]any)
			for _, c := range cs {
				m := c.(map[string]any)
				ln := ""
				for _, k := range []string{"line", "block", "last_block", "flow", "words", "now"} {
					if m[k] != nil {
						ln += fmt.Sprintf("%s=%v ", k, m[k])
					}
				}
				if (m["changed"] == true) != (m["now"] != nil) {
					t.Fatalf("changed without now, or now without changed: %v", m)
				}
				for _, x := range m["comments"].([]any) {
					ln += fmt.Sprintf("[%v: %v]", x.(map[string]any)["author"], x.(map[string]any)["body"])
				}
				got = append(got, ln)
			}
			return strings.Join(got, "\n")
		}
		is := func(what, got string, want ...string) {
			t.Helper()
			if w := strings.Join(want, "\n"); got != w {
				t.Fatalf("%s:\n%s\nwant:\n%s", what, got, w)
			}
		}

		// a markdown document
		v1 := "# Doc\n\nThe walrus eats **clams** daily.\n\nSeals nap.\n\nBears fish.\n"
		a, _, err := s.opCreate(p, kindMarkdown, "Doc", "", v1, nil)
		must(t, err)
		share(a.ID)
		id := map[string]any{"id": a.ID}
		is("no comments", read(p, id))
		on := func(src, words string, v int, body string) string {
			i := strings.Index(src, words)
			return add(a.ID, Comment{Body: body, Version: v, Start: i, End: i + len(words), Quote: strings.ReplaceAll(words, "**", "")})
		}
		on(v1, "Bears fish", 1, "all of them?")
		clams := on(v1, "eats **clams**", 1, "why clams?")
		add(a.ID, Comment{Body: "they are tasty", Parent: clams})
		on(v1, "Seals nap", 1, "drop this")
		done := on(v1, "walrus", 1, "done")
		add(a.ID, Comment{Body: "yes", Parent: done})
		must(t, st.resolveComment(a.ID, done, true))
		onV1 := []string{"line=3 words=eats clams [Bob: why clams?][Bob: they are tasty]", "line=5 words=Seals nap [Bob: drop this]", "line=7 words=Bears fish [Bob: all of them?]"}
		is("v1", read(p, id), onV1...)
		v2 := "# Doc\n\nIntro.\n\nThe walrus eats **fresh clams** daily.\n\nBears fish.\n"
		_, _, err = s.opRewrite(p, a.ID, 1, kindMarkdown, v2, nil, nil)
		must(t, err)
		on(v2, "Intro", 2, "short")
		onV2 := []string{"line=3 words=Seals nap now=Intro. [Bob: drop this]", "line=3 words=Intro [Bob: short]", "line=5 words=eats clams now=eats fresh clams [Bob: why clams?][Bob: they are tasty]", "line=7 words=Bears fish [Bob: all of them?]"}
		is("v2", read(p, id), onV2...)
		is("an old version: as it was on it, without later threads", read(p, map[string]any{"id": a.ID, "version": 1}), onV1...)
		is("a commenter's agent", read(agent(bob), id), onV2...)
		_, _, err = s.opRewrite(p, a.ID, 2, kindMarkdown, strings.Replace(v2, "Intro.\n\n", "", 1), nil, nil)
		must(t, err)
		is("without the words of two", read(p, id), "line=3 words=eats clams now=eats fresh clams [Bob: why clams?][Bob: they are tasty]", "line=5 words=Bears fish [Bob: all of them?]")
		is("a viewer's agent", read(agent(carol), id))
		is("one pinned to a version", read(agent(dave), id))

		// a live document
		l, _, err := s.opCreate(p, kindLive, "Live", "", "# Doc\n\nThe walrus eats clams.\n\nSeals nap.\n", nil)
		must(t, err)
		share(l.ID)
		id = map[string]any{"id": l.ID}
		blocks := func(key string) []lblock {
			d, err := s.liveLock(key)
			must(t, err)
			defer d.mu.Unlock()
			return d.m.blocks()
		}
		onLive := func(key string, b1 int, w1 string, b2 int, w2, body string) string {
			aid, flow, _ := strings.Cut(key, "/")
			bs := blocks(key)
			i, j := strings.Index(bs[b1].text(), w1), strings.Index(bs[b2].text(), w2)+len(w2)-1
			x, y := bs[b1].chars[i].id, bs[b2].chars[j].id
			d, err := s.liveLock(key)
			must(t, err)
			q, _ := d.m.span(x, y)
			d.mu.Unlock()
			return add(aid, Comment{Body: body, A: x.String(), B: y.String(), Quote: q, Flow: flow})
		}
		bs := blocks(l.ID)
		b0, b1, b2 := bs[0].id.String(), bs[1].id.String(), bs[2].id.String()
		onLive(l.ID, 2, "Seals", 2, "nap", "drop this")
		clams = onLive(l.ID, 1, "eats", 1, "clams", "why clams?")
		add(l.ID, Comment{Body: "they are tasty", Parent: clams})
		onLive(l.ID, 0, "Doc", 1, "The", "a better title?")
		must(t, st.resolveComment(l.ID, onLive(l.ID, 1, "walrus", 1, "walrus", "done"), true))
		title := "block=" + b0 + " last_block=" + b1 + " words=Doc\nThe [Bob: a better title?]"
		why := "block=" + b1 + " words=eats clams [Bob: why clams?][Bob: they are tasty]"
		drop := "block=" + b2 + " words=Seals nap [Bob: drop this]"
		is("live", read(p, id), title, why, drop)
		is("live, a commenter's agent", read(agent(bob), id), title, why, drop)
		is("live, a viewer's agent", read(agent(carol), id))
		is("live, one pinned to a version", read(agent(dave), id))
		is("live, one block", read(p, map[string]any{"id": l.ID, "block": b2}), drop)
		is("live, a block that a thread ends in", read(p, map[string]any{"id": l.ID, "block": b1, "since_rev": 0}), title, why)
		is("live, blocks with some words", read(p, map[string]any{"id": l.ID, "find": "SEALS"}), drop)
		is("live, nothing new", read(p, map[string]any{"id": l.ID, "since_rev": 0}), title, why, drop)
		is("live, as it was", read(p, map[string]any{"id": l.ID, "at_rev": 0}))
		is("live, a saved version", read(p, map[string]any{"id": l.ID, "version": 1}))
		// words added, the first one deleted, all deleted
		_, err = s.liveUpdate(p, l.ID, []UpdateOp{{Op: "replace", Find: "eats clams", With: ptr("eats fresh clams")}, {Op: "delete", Find: "Seals "}, {Op: "delete", Find: "The "}, {Op: "delete", Find: "Doc"}})
		must(t, err)
		is("live, changed", read(p, id), "block="+b1+" words=eats clams now=eats fresh clams [Bob: why clams?][Bob: they are tasty]", "block="+b2+" words=Seals nap now=nap [Bob: drop this]")

		// a live text of a page: its own threads only, with their replies
		pg, _, err := s.opCreatePage(p, kindHTML, "Page", "", flowPage, map[string]string{"story": "The walrus eats clams.\n", "notes": "Seals nap.\n"}, nil)
		must(t, err)
		clams = onLive(pg.ID+"/story", 0, "clams", 0, "clams", "why clams?")
		add(pg.ID, Comment{Body: "they are tasty", Parent: clams})
		onLive(pg.ID+"/notes", 0, "nap", 0, "nap", "when?")
		is("a flow", read(p, map[string]any{"id": pg.ID, "flow": "story"}), "block=0.0 flow=story words=clams [Bob: why clams?][Bob: they are tasty]")
		is("the page", read(p, map[string]any{"id": pg.ID}), "flow=notes words=nap [Bob: when?]", "flow=story words=clams [Bob: why clams?][Bob: they are tasty]")
	})
}

func mkUser(t *testing.T, st *Store, name string) *User {
	t.Helper()
	u, err := st.upsertUser("dev|"+name, name+"@example.com", strings.ToUpper(name[:1])+name[1:])
	must(t, err)
	return u
}
