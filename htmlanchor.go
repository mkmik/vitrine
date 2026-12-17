package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// Comments on an html page sit on elements, not words. A page is the agent's
// own HTML, often drawn by its scripts, so vitrine does not try to follow
// text through versions. The thread's id goes into the page itself instead,
// as an attribute of the element it is about:
//
//	<section data-vitrine-comment="c_x1 c_y2">
//
// Agents see it when they read the page, and keep it on the element when
// they change or move it (the guide asks them to). The thread is wherever its
// id is in the version shown; with no element holding it, it is gone.
//
// To know which element a reader picked, the frame serves every element
// start tag of the source with its ordinal (data-vitrine-at="7"). Elements
// that scripts make have none: the picker takes the nearest one that has.
// Adding a thread writes the id into that same start tag of the source, as a
// new version. Attributes don't change the tags' order, so the ordinals the
// frame has stay right on that version (anchorNote marks it).

const (
	atAttr     = "data-vitrine-at"
	threadAttr = "data-vitrine-comment"
	anchorNote = "comment" // a version that only added a thread's id to an element
	maxQuote   = 300       // characters of an element's text kept with its thread
)

// startTags calls fn with each element start tag of src, in order: its
// ordinal, where it is in src, the token, and whether it is inside a
// <template>. The tokenizer reads script, style, textarea and the like as
// text, as browsers do in html. It is not the browser's tree builder,
// though: in svg and math, where those are elements and CDATA is text, it may
// take text for a tag. badOrdinals finds those.
func startTags(src string, fn func(n, start, end int, t html.Token, tpl bool) bool) {
	z := html.NewTokenizer(strings.NewReader(src))
	off, n, tpl := 0, 0, 0
	for {
		tt := z.Next()
		if tt == html.ErrorToken { // the end
			return
		}
		raw := len(z.Raw())
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if !fn(n, off, off+raw, t, tpl > 0) {
				return
			}
			n++
			if t.Data == "template" { // <template/> opens one too
				tpl++
			}
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == "template" && tpl > 0 {
				tpl--
			}
		}
		off += raw
	}
}

// nameEnd: where the tag name of the start tag raw ("<div ...>") ends.
func nameEnd(raw string) int {
	i := 1
	for i < len(raw) && !strings.ContainsRune(" \t\n\f\r/>", rune(raw[i])) {
		i++
	}
	return i
}

// tagWith writes each element start tag of src with its ordinal, but those
// in skip and inside a <template> (its copies would all have it: they take
// their container).
func tagWith(src string, skip map[int]bool) string {
	var b strings.Builder
	b.Grow(len(src) + len(src)/8)
	last := 0
	startTags(src, func(n, s, e int, _ html.Token, tpl bool) bool {
		if tpl || skip[n] {
			return true
		}
		i := s + nameEnd(src[s:e])
		b.WriteString(src[last:i])
		b.WriteString(` ` + atAttr + `="` + strconv.Itoa(n) + `"`)
		last = i
		return true
	})
	b.WriteString(src[last:])
	return b.String()
}

// maxElements: a page with more element tags than this gets no ordinals, and
// takes no threads: finding them is a few parses of the whole page.
const maxElements = 50000

// badOrdinals: the start tags of src the tokenizer saw where a browser does
// not see an element (text in svg CDATA, say), so the frame must not give
// them an ordinal: it would show in the page, or break a script. The html
// parser builds the tree as browsers do: an ordinal not on an element of it,
// as the element's own attribute, was not on an element. Leaving one out can
// change what follows, so again, a few times. nil: none at all (a page too
// big, too deep for the parser, or still unsure after that).
func badOrdinals(src string) map[int]bool {
	var tagged []int // start tags given an ordinal: not in a template
	startTags(src, func(n, _, _ int, _ html.Token, tpl bool) bool {
		if !tpl {
			tagged = append(tagged, n)
		}
		return len(tagged) <= maxElements
	})
	if len(tagged) > maxElements {
		return nil
	}
	skip := map[int]bool{}
	for range 4 {
		doc, err := html.Parse(strings.NewReader(tagWith(src, skip)))
		if err != nil {
			return nil
		}
		on := map[int]bool{} // the ordinals elements have
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if v, ok := attrOf(n.Attr, atAttr); ok && n.Type == html.ElementNode {
				if k, err := strconv.Atoi(v); err == nil && strconv.Itoa(k) == v {
					on[k] = true
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		done := true
		for _, k := range tagged {
			if !skip[k] && !on[k] {
				skip[k], done = true, false
			}
		}
		if done {
			return skip
		}
	}
	return nil
}

// tagElements gives the elements of src their ordinals, for the frame.
func tagElements(src string) string {
	skip := badOrdinals(src)
	if skip == nil {
		return src
	}
	return tagWith(src, skip)
}

// threadAttrRE finds the thread attribute in a start tag, and its value if it
// has one; anchorThread checks the result with the tokenizer, so a lookalike
// inside another attribute's value can't fool it.
var threadAttrRE = regexp.MustCompile(`(?i)[\s/"']` + threadAttr + `(\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'=<>` + "`" + `]+)|[\s/>]|$)`)

// pathRE: the way from an element with an ordinal down to one the page's
// script made, as the frame writes it (web/pick.js): each step a child by its
// place, with its tag name when that is a plain one. The frame runs it with
// querySelector as it is.
var pathRE = regexp.MustCompile(`^` + pathStep + `(?: > ` + pathStep + `)*$`)

const pathStep = `(?:\*|[A-Za-z][A-Za-z0-9-]*):nth-child\([1-9][0-9]{0,5}\)`

// anchorThread adds thread id to the element of start tag n of src.
func anchorThread(src string, n int, id string) (string, error) {
	s, e, attrs, tpl := -1, -1, []html.Attribute(nil), false
	startTags(src, func(i, a, b int, t html.Token, in bool) bool {
		if i == n {
			s, e, attrs, tpl = a, b, t.Attr, in
		}
		return i < n
	})
	// only an element the frame gives an ordinal (tagElements): the frame is the page's, and may say any number
	if skip := badOrdinals(src); s < 0 || tpl || skip == nil || skip[n] {
		return "", fmt.Errorf("the page has no element %d", n)
	}
	raw, ids := src[s:e], []string{id}
	var tag string
	old, had := attrOf(attrs, threadAttr)
	if had {
		m := threadAttrRE.FindStringSubmatchIndex(raw)
		if m == nil {
			return "", fmt.Errorf("can't add a comment to that element")
		}
		ids = append(strings.Fields(old), id)
		v := `="` + strings.Join(ids, " ") + `"`
		if strings.Contains(raw[m[2]:m[3]], "=") { // replace the value
			tag = raw[:m[2]] + v + raw[m[3]:]
		} else { // a name alone
			tag = raw[:m[2]] + v + raw[m[2]:]
		}
	} else {
		i := nameEnd(raw)
		tag = raw[:i] + ` ` + threadAttr + `="` + id + `"` + raw[i:]
	}
	// the tag must read back as the same element with the new list, and nothing else changed
	ok := false
	startTags(tag, func(_, _, _ int, t html.Token, _ bool) bool {
		got, _ := attrOf(t.Attr, threadAttr)
		ok = got == strings.Join(ids, " ") && len(t.Attr) == len(attrs)+boolInt(!had)
		return false
	})
	if !ok {
		return "", fmt.Errorf("can't add a comment to that element")
	}
	return src[:s] + tag + src[e:], nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func attrOf(attrs []html.Attribute, name string) (string, bool) {
	for _, a := range attrs {
		if a.Namespace == "" && a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

// threadElements says which element of src holds each thread: thread id ->
// the ordinal of its start tag. An id on several elements is on the first.
func threadElements(src string) map[string]int {
	out := map[string]int{}
	startTags(src, func(n, _, _ int, t html.Token, _ bool) bool {
		if v, ok := attrOf(t.Attr, threadAttr); ok {
			for _, id := range strings.Fields(v) {
				if _, seen := out[id]; !seen {
					out[id] = n
				}
			}
		}
		return true
	})
	return out
}
