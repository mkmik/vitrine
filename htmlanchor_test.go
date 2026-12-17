package main

import (
	"encoding/json"
	"fmt"

	"golang.org/x/net/html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTagElements(t *testing.T) {
	src := `<!doctype html><html><head><title>a <b> title</title><style>p>b{}</style></head>` +
		`<body><!-- <i> --><p class=x>one<br/>two</p><script>if (a<b) document.write("<div>")</script>` +
		`<svg><circle r=1 /></svg><textarea><span></textarea><DIV/data-x=1>end</DIV></body></html>`
	got := tagElements(src)
	want := `<!doctype html><html data-vitrine-at="0"><head data-vitrine-at="1"><title data-vitrine-at="2">a <b> title</title><style data-vitrine-at="3">p>b{}</style></head>` +
		`<body data-vitrine-at="4"><!-- <i> --><p data-vitrine-at="5" class=x>one<br data-vitrine-at="6"/>two</p><script data-vitrine-at="7">if (a<b) document.write("<div>")</script>` +
		`<svg data-vitrine-at="8"><circle data-vitrine-at="9" r=1 /></svg><textarea data-vitrine-at="10"><span></textarea><DIV data-vitrine-at="11"/data-x=1>end</DIV></body></html>`
	if got != want {
		t.Fatalf("tagElements:\n%s\nwant\n%s", got, want)
	} // in svg CDATA is text: the tokenizer's tag there gets no ordinal (it would show); template contents count but get none
	src = `<svg><![CDATA[ a > b <tspan>c</tspan> ]]><title>t <b>x</b></title><style>.a{}</style>` +
		`<foreignObject><style>p<b{}</style></foreignObject></svg><template><li>x</li></template><ul></ul><math><mi><textarea><i></textarea></mi></math>`
	want = `<svg data-vitrine-at="0"><![CDATA[ a > b <tspan>c</tspan> ]]><title data-vitrine-at="2">t <b>x</b></title><style data-vitrine-at="3">.a{}</style>` +
		`<foreignObject data-vitrine-at="4"><style data-vitrine-at="5">p<b{}</style></foreignObject></svg><template data-vitrine-at="6"><li>x</li></template><ul data-vitrine-at="8"></ul>` +
		`<math data-vitrine-at="9"><mi data-vitrine-at="10"><textarea data-vitrine-at="11"><i></textarea></mi></math>`
	if got := tagElements(src); got != want {
		t.Fatalf("tagElements in svg:\n%s\nwant\n%s", got, want)
	}
}

// Whatever the page, no ordinal ends up where the browser has text: in a
// script, a comment, an attribute's value. html.Parse builds the tree as
// browsers do.
func TestOrdinalsOnlyOnElements(t *testing.T) {
	js := `<script>for(i=0;i<n;i++){} var s = "</p><b>";</script>`
	for _, src := range []string{
		`<div><svg viewBox="0 0 1 1"><path d="M0 0"></div>` + js,
		`<svg><p>x</p></svg>` + js, `<template><svg></template>` + js, `<p><svg></p>` + js, `<table><svg></table>` + js,
		`<select><svg></select>` + js, `<svg></br>` + js, `<svg></p>` + js,
		`<math><annotation-xml encoding="text/html"><script>a<b</script></annotation-xml></math>` + js,
		`<svg><![CDATA[ <tspan>a</tspan> ]]><style>a<b{}</style><script>if(a<b)x()</script></svg>` + js,
		`<svg><title><style>a<b</style></title></svg>` + js, `<noscript><p>x</p></noscript>` + js,
		`<textarea><p></textarea><title><b></title><xmp><i></xmp>` + js, `<!--<p>--><p title="<b>">` + js,
		`<svg><style><a title="</style><rect>">x</a></style></svg>` + js,
	} {
		out := tagElements(src)
		doc, _ := html.Parse(strings.NewReader(out))
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if (n.Type == html.TextNode || n.Type == html.CommentNode) && strings.Contains(n.Data, atAttr) {
				t.Errorf("%s: an ordinal in %q\n%s", src, n.Data, out)
			}
			for _, a := range n.Attr {
				if strings.Contains(a.Val, atAttr) {
					t.Errorf("%s: an ordinal in an attribute's value\n%s", src, out)
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		if !strings.Contains(out, `for(i=0;i<n;i++){} var s = "</p><b>";</script>`) {
			t.Errorf("%s: the script changed\n%s", src, out)
		}
		if !strings.Contains(out, atAttr) {
			t.Errorf("%s: no ordinals at all\n%s", src, out)
		}
	}
}

func TestAnchorThread(t *testing.T) {
	src := `<div><p class="a">x</p><p data-vitrine-comment='c_1' title=" data-vitrine-comment=z">y</p><p data-vitrine-comment="">z</p></div>`
	out, err := anchorThread(src, 1, "c_2")
	must(t, err)
	if want := `<div><p data-vitrine-comment="c_2" class="a">x</p>`; !strings.HasPrefix(out, want) {
		t.Fatalf("new attribute: %s", out)
	}
	out, err = anchorThread(out, 2, "c_3")
	must(t, err)
	if !strings.Contains(out, `<p data-vitrine-comment="c_1 c_3" title=" data-vitrine-comment=z">y</p>`) {
		t.Fatalf("added to a list: %s", out)
	}
	out, err = anchorThread(out, 3, "c_4")
	must(t, err)
	if !strings.Contains(out, `<p data-vitrine-comment="c_4">z</p>`) {
		t.Fatalf("an empty list: %s", out)
	}
	if got := threadElements(out); len(got) != 4 || got["c_2"] != 1 || got["c_1"] != 2 || got["c_3"] != 2 || got["c_4"] != 3 {
		t.Fatalf("threadElements: %v", got)
	}
	// the attribute only inside another one's value: refused, not written there
	if _, err := anchorThread(`<p title=' data-vitrine-comment=z' data-vitrine-comment=c_1>`, 0, "c_2"); err == nil {
		t.Fatalf("a lookalike in a value was taken for the attribute")
	}
	// other ways to write it
	for in, want := range map[string]string{
		`<p class="a"data-vitrine-comment="c_1">`: `<p class="a"data-vitrine-comment="c_1 c_2">`,
		`<p/data-vitrine-comment='c_1'>`:          `<p/data-vitrine-comment="c_1 c_2">`,
		`<p data-vitrine-comment>`:                `<p data-vitrine-comment="c_2">`,
		`<p DATA-VITRINE-COMMENT = c_1 id=x>`:     `<p DATA-VITRINE-COMMENT="c_1 c_2" id=x>`,
	} {
		if out, err := anchorThread(in, 0, "c_2"); err != nil || out != want {
			t.Fatalf("%s: %s %v", in, out, err)
		}
	}
	if _, err := anchorThread(`<p data-vitrine-comment-x=1 data-vitrine-comment=c_1>`, 0, "c_2"); err != nil {
		t.Fatalf("a longer name first: %v", err)
	}
	// the attribute written as text in the page: it is not an ordinal
	lit := `<p>x</p><p>The viewer writes <code>&lt;div data-vitrine-at="1"&gt;</code></p><div title='data-vitrine-at="0"'>y</div>`
	if out := tagElements(lit); !strings.Contains(out, `<div data-vitrine-at="3" title=`) {
		t.Fatalf("a page about ordinals: %s", out)
	}
	// an ordinal in svg that would close an attribute's quotes early
	q := `<svg><style><a title="</style><rect>">x</a></style></svg>`
	if out := tagElements(q); strings.Contains(out, `<rect data`) {
		t.Fatalf("an ordinal in an attribute's value: %s", out)
	}
	if _, err := anchorThread(q, 2, "c_2"); err == nil {
		t.Fatalf("an element in an attribute's value took a thread")
	}
	// <template/> opens a template too
	if _, err := anchorThread(`<template/><li>x</li></template>`, 1, "c_2"); err == nil {
		t.Fatalf("an element of <template/> took a thread")
	}
	// too deep for the parser, or too many elements: none at all
	for _, big := range []string{strings.Repeat("<div>", 520) + "x", strings.Repeat("<b></b>", maxElements+1)} {
		if out := tagElements(big); out != big {
			t.Fatalf("a page too big got ordinals")
		}
		if _, err := anchorThread(big, 3, "c_2"); err == nil {
			t.Fatalf("a page too big took a thread")
		}
	}
	// not inside a template, nor where the browser has text: the frame may send any number
	page := `<template><li>x</li></template><svg><![CDATA[ <tspan>a</tspan> ]]></svg>` // template 0, li 1, svg 2, "tspan" 3
	for _, n := range []int{1, 3} {
		if _, err := anchorThread(page, n, "c_2"); err == nil {
			t.Fatalf("element %d took a thread", n)
		}
	}
	if _, err := anchorThread(page, 2, "c_2"); err != nil {
		t.Fatalf("the svg: %v", err)
	}
	if _, err := anchorThread(src, 9, "c_2"); err == nil {
		t.Fatalf("no such element")
	}
}

// A thread on an element of a page: its id goes into the page as a new
// version, the thread is where the id is, agents read it, and the page
// changing under a reader asks them to pick again.
func TestPageComments(t *testing.T) {
	each(t, func(t *testing.T, st *Store) {
		s, owner := liveServer(t, st)
		h := s.routes()
		cookies := map[string][2]string{}
		for _, u := range []*User{owner, mkUser(t, st, "bob"), mkUser(t, st, "carol")} {
			tok, csrf, err := st.createSession(u.ID, 3600e9)
			must(t, err)
			cookies[strings.TrimSuffix(u.Email, "@example.com")] = [2]string{tok, csrf}
		}
		req := func(who, method, path string, body any) (int, map[string]any) {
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
		a, _, err := s.opCreate(p, kindHTML, "Page", "", `<h1>Sales</h1><section><h2>Q1</h2><p>Up 5%</p></section>`, nil)
		must(t, err)
		st.setGrant(a.ID, Grant{Audience: "email:bob@example.com", Level: "interact"})
		st.setGrant(a.ID, Grant{Audience: "email:carol@example.com", Level: "view"})
		base := "/api/artifacts/" + a.ID + "/comments"
		// <h1> 0, <section> 1, <h2> 2, <p> 3
		if code, _ := req("carol", "POST", base, map[string]any{"body": "x", "version": 1, "at": 3}); code != 403 {
			t.Fatalf("a viewer comments: %d", code)
		}
		for _, bad := range []map[string]any{{"body": "x", "version": 1, "at": 9}, {"body": "x", "version": 1, "at": -1}, {"body": "x", "version": 2, "at": 1}} {
			if code, _ := req("bob", "POST", base, bad); code != 400 {
				t.Fatalf("%v: %d", bad, code)
			}
		}
		code, out := req("bob", "POST", base, map[string]any{"body": "only 5%?", "version": 1, "at": 3, "quote": "  Up\n5% "})
		c, _ := out["comment"].(map[string]any)
		if code != 200 || c["quote"] != "Up 5%" || c["version"] != 2.0 || c["at"] != 3.0 {
			t.Fatalf("bob comments: %d %v", code, out)
		}
		tid := c["id"].(string)
		src, _ := st.versionHTML(a.ID, 2)
		if want := `<p data-vitrine-comment="` + tid + `">Up 5%</p>`; !strings.Contains(src, want) {
			t.Fatalf("the id is not in the page: %s", src)
		}
		// a second reader still on version 1: only a thread was added since, the ordinals hold
		code, out = req("owner", "POST", base, map[string]any{"body": "and Q1?", "version": 1, "at": 2, "quote": "Q1"})
		if code != 200 || out["comment"].(map[string]any)["version"] != 3.0 {
			t.Fatalf("on the version before a thread: %d %v", code, out)
		}
		vs, _ := st.versions(a.ID)
		if vs[0].Note != anchorNote || vs[0].Author != "user:owner@example.com" {
			t.Fatalf("version: %+v", vs[0])
		}
		if code, _ := req("bob", "POST", base, map[string]any{"body": "agreed", "parent": tid}); code != 200 {
			t.Fatalf("reply: %d", code)
		}
		// its author changes its words, with no new version; the owner may not
		if code, out := req("bob", "POST", base+"/"+tid, map[string]any{"body": "only 5%??"}); code != 200 || out["comment"].(map[string]any)["body"] != "only 5%??" {
			t.Fatalf("edit: %d %v", code, out)
		}
		if code, _ := req("owner", "POST", base+"/"+tid, map[string]any{"body": "x"}); code != 403 {
			t.Fatalf("the owner edits bob's comment: %d", code)
		}
		if vs2, _ := st.versions(a.ID); len(vs2) != len(vs) {
			t.Fatalf("an edited comment made a version: %d", len(vs2))
		}
		// threads are where their ids are
		code, out = req("bob", "GET", base, nil)
		list, _ := out["comments"].([]any)
		if code != 200 || len(list) != 3 || list[0].(map[string]any)["at"] != 3.0 || list[1].(map[string]any)["at"] != 2.0 {
			t.Fatalf("list: %d %v", code, out)
		}
		// an agent reads them, keeps one id on its element and drops the other
		res, html, isErr := call(t, s, p, "read", map[string]any{"id": a.ID})
		ts, _ := res["comments"].([]any)
		if isErr || len(ts) != 2 || ts[0].(map[string]any)["id"] == tid || len(ts[1].(map[string]any)["comments"].([]any)) != 2 {
			t.Fatalf("read: %v", res)
		}
		if strings.Contains(html, atAttr) {
			t.Fatalf("the ordinals are stored: %s", html)
		}
		// an edit based before the threads came applies to the page with them
		if res, _, _ := call(t, s, p, "edit", map[string]any{"id": a.ID, "base_version": 1, "edits": []map[string]any{{"old_text": "<p>Up", "new_text": "<p>Down"}}}); !strings.Contains(fmt.Sprint(res), "data-vitrine-comment") {
			t.Fatalf("an edit that misses a tag with a thread's id says why: %v", res)
		}
		if res, _, isErr := call(t, s, p, "edit", map[string]any{"id": a.ID, "base_version": 1, "edits": []map[string]any{{"old_text": "Sales", "new_text": "Sales 2026"}}}); isErr || res["version"] != 4.0 || res["warning"] != nil || !strings.Contains(fmt.Sprint(res["note"]), "after version 1") {
			t.Fatalf("edit on the version before the threads: %v", res)
		}
		if res, _, _ := call(t, s, p, "edit", map[string]any{"id": a.ID, "base_version": 1, "edits": []map[string]any{{"old_text": "Q1", "new_text": "Q2"}}}); res["error"] != "conflict" {
			t.Fatalf("an edit based before an agent's version: %v", res)
		}
		cur, _ := st.versionHTML(a.ID, 4)
		moved := strings.Replace(strings.Replace(cur, `<h2 data-vitrine-comment="`, `<h2 x="`, 1), "<h1>Sales 2026</h1>", "", 1)
		res, _, isErr = call(t, s, p, "rewrite", map[string]any{"id": a.ID, "base_version": 4, "html": moved})
		if w, _ := res["warning"].(string); isErr || !strings.Contains(w, ts[0].(map[string]any)["id"].(string)) || strings.Contains(w, tid) {
			t.Fatalf("rewrite: %v", res)
		}
		code, out = req("bob", "GET", base, nil)
		list = out["comments"].([]any)
		if list[0].(map[string]any)["at"] != 2.0 || list[1].(map[string]any)["gone"] != true {
			t.Fatalf("after the rewrite: %v", out)
		}
		// a reader on a version before the rewrite: the elements may have moved
		if code, out := req("bob", "POST", base, map[string]any{"body": "x", "version": 3, "at": 1}); code != 409 {
			t.Fatalf("an element of a replaced page: %d %v", code, out)
		}
		// the frame serves each element with its ordinal, the source as stored
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/c/"+a.ID+"/5", nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookies["bob"][0]})
		h.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), `<p data-vitrine-at="2" data-vitrine-comment="`+tid+`">`) {
			t.Fatalf("frame: %s", w.Body.String())
		}
		// people commenting at once all get their threads in
		codes := make(chan int, 8)
		for i := range 8 {
			go func() {
				code, _ := req("owner", "POST", base, map[string]any{"body": fmt.Sprint("at once ", i), "version": 5, "at": i % 3})
				codes <- code
			}()
		}
		for range 8 {
			if code := <-codes; code != 200 {
				t.Fatalf("commenting at once: %d", code)
			}
		}
		if res, _, _ := call(t, s, p, "read", map[string]any{"id": a.ID}); len(res["comments"].([]any)) != 9 {
			t.Fatalf("after commenting at once: %v", res["comments"])
		}
		// an element the page's script made: the way to it from its element goes with the thread
		for _, bad := range []string{"span", "span:nth-child(0)", "span:nth-child(1) > ", "span:nth-child(1),b", "a.b:nth-child(1)"} {
			if code, _ := req("bob", "POST", base, map[string]any{"body": "x", "version": 13, "at": 2, "a": bad}); code != 400 {
				t.Fatalf("path %q: %d", bad, code)
			}
		}
		path := "g:nth-child(3) > *:nth-child(1) > text:nth-child(12)"
		if code, out := req("bob", "POST", base, map[string]any{"body": "this box", "version": 13, "at": 2, "a": path, "quote": "Scheduler"}); code != 200 || out["comment"].(map[string]any)["a"] != path {
			t.Fatalf("on a drawn element: %d %v", code, out)
		}
		// an item the script names: the thread keeps its key
		for _, bad := range []string{strings.Repeat("k", 201), "a\nb"} {
			if code, _ := req("bob", "POST", base, map[string]any{"body": "x", "version": 14, "at": 2, "b": bad}); code != 400 {
				t.Fatalf("key %q: %d", bad, code)
			}
		}
		if code, out := req("bob", "POST", base, map[string]any{"body": "the scheduler", "version": 14, "at": 2, "a": path, "b": "client scheduler", "quote": "Scheduler"}); code != 200 || out["comment"].(map[string]any)["b"] != "client scheduler" {
			t.Fatalf("on an item: %d %v", code, out)
		}
		res, _, _ = call(t, s, p, "read", map[string]any{"id": a.ID})
		if ts := fmt.Sprint(res["comments"]); !strings.Contains(ts, "inside:"+path) || !strings.Contains(ts, "key:client scheduler") {
			t.Fatalf("an agent reads where they are: %v", res["comments"])
		}
	})
}
