package main

import (
	"bytes"
	"crypto/rand"
	"html"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	ghtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
)

// docMap is the text that comments point into, as a document's page shows
// it, and where each character of it came from in the markdown.
//
// The page (web/md.js, textIndex) reads the text of #doc without diagram
// sources: each run of HTML whitespace becomes one space, with none at
// either end, counted in UTF-16 units like JavaScript strings. Both sides
// must agree to the unit. Threads are kept in markdown offsets, because the
// versions are markdown and so are the deltas between them (anchor.go). They
// are shown in page offsets.
type docMap struct {
	text     []uint16
	from, to []int // per unit of text: the bytes of the markdown it came from; -1 if the renderer wrote it (a footnote's number, ...)
}

// docText is the text of a document's page.
func docText(src string) []uint16 { return textMap(src).text }

// The map comes from rendering the document again with marks in its text.
// Before the text of each node that shows markdown, a mark says where that
// markdown is: markOpen, then t<start>,<stop> per piece (h<start>,<stop> for
// raw HTML), then markClose. After the text, an empty mark ends it. The marks
// go through the sanitizer like any text and are taken out here; what is left
// is exactly the page's text. markOpen holds a key only this process knows,
// so a document can't write one, even with &#xE000;.
var markOpen = "\uE000" + rand.Text()

const markClose = '\uE001'

// marker wraps the HTML renderer's own functions for those nodes.
type marker map[ast.NodeKind]renderer.NodeRendererFunc

func (m marker) Register(k ast.NodeKind, f renderer.NodeRendererFunc) { m[k] = f }

func (m marker) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	for _, k := range []ast.NodeKind{ast.KindText, ast.KindCodeSpan, ast.KindAutoLink, ast.KindCodeBlock, ast.KindFencedCodeBlock, ast.KindHTMLBlock} {
		f := m[k]
		r.Register(k, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
			if entering {
				w.WriteString(markOpen + where(src, n) + string(markClose))
			}
			st, err := f(w, src, n, entering)
			if !entering {
				w.WriteString(markOpen + string(markClose))
			}
			return st, err
		})
	}
}

var mdMarked = sync.OnceValue(func() goldmark.Markdown {
	m := marker{}
	ghtml.NewRenderer(ghtml.WithUnsafe()).RegisterFuncs(m)
	return newMarkdown(renderer.WithNodeRenderers(util.Prioritized(m, 100))) // before the HTML renderer's (1000)
})

// where says where in src the text of node n is.
func where(src []byte, n ast.Node) string {
	var b []byte
	piece := func(k byte, s, e int) {
		b = append(b, k)
		b = strconv.AppendInt(b, int64(s), 10)
		b = append(b, ',')
		b = strconv.AppendInt(b, int64(e), 10)
	}
	switch n := n.(type) {
	case *ast.Text:
		piece('t', n.Segment.Start, n.Segment.Stop)
	case *ast.CodeSpan:
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			if t, ok := c.(*ast.Text); ok {
				piece('t', t.Segment.Start, t.Segment.Stop)
			}
		}
	case *ast.AutoLink: // its label is right at (or just after the < at) its position
		l, p := n.Label(src), n.Pos()
		if p >= 0 && p <= len(src) {
			if i := bytes.Index(src[p:min(len(src), p+len(l)+2)], l); i >= 0 {
				piece('t', p+i, p+i+len(l))
			}
		}
	case *ast.HTMLBlock:
		if ls := n.Lines(); ls.Len() > 0 {
			e := ls.At(ls.Len() - 1).Stop
			if n.HasClosure() {
				e = n.ClosureLine.Stop
			}
			piece('h', ls.At(0).Start, e)
		}
	default: // code blocks
		for i := 0; i < n.Lines().Len(); i++ {
			l := n.Lines().At(i)
			piece('t', l.Start, l.Stop)
		}
	}
	return string(b)
}

// src is a character of the markdown, at src[from:to].
type srcChar struct {
	r        rune
	from, to int
}

func appendChars(out []srcChar, b []byte, off int) []srcChar {
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		out = append(out, srcChar{r, off + i, off + i + n})
		i += n
	}
	return out
}

// expect lists the characters of markdown that a mark says come next.
func expect(src []byte, mark string) []srcChar {
	var out []srcChar
	for len(mark) > 0 {
		k := mark[0]
		end := strings.IndexAny(mark[1:], "th") + 1
		if end == 0 {
			end = len(mark)
		}
		se := strings.SplitN(mark[1:end], ",", 2)
		mark = mark[end:]
		s, err1 := strconv.Atoi(se[0])
		e, err2 := strconv.Atoi(se[len(se)-1])
		if err1 != nil || err2 != nil || len(se) != 2 || s < 0 || e < s || e > len(src) {
			continue
		}
		if k == 't' {
			out = appendChars(out, src[s:e], s)
		} else {
			out = append(out, htmlChars(src, s, e)...)
		}
	}
	return out
}

// hiddenTags are the elements whose text the sanitizer drops (bluemonday's
// default list; mdPolicy allows none of them).
var hiddenTags = map[string]bool{"frame": true, "frameset": true, "iframe": true, "noembed": true, "noframes": true,
	"noscript": true, "nostyle": true, "object": true, "script": true, "style": true}

// htmlChars lists the text characters of raw HTML src[s:e], as its tags do not show.
func htmlChars(src []byte, s, e int) []srcChar {
	var out []srcChar
	z := xhtml.NewTokenizer(bytes.NewReader(src[s:e]))
	for off, hidden := s, 0; ; {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			return out
		}
		raw := z.Raw()
		switch tt {
		case xhtml.TextToken:
			if hidden == 0 {
				out = appendChars(out, raw, off)
			}
		case xhtml.StartTagToken:
			if name, _ := z.TagName(); hiddenTags[string(name)] {
				hidden++
			}
		case xhtml.EndTagToken:
			if name, _ := z.TagName(); hiddenTags[string(name)] && hidden > 0 {
				hidden--
			}
		}
		off += len(raw)
	}
}

// take finds the markdown of page character c among the characters expected
// next (from *k on): the very next one, a backslash escape or a character
// reference written there, or else a little further on if the renderer
// changed some other text on the way. Whitespace is only ever the next one.
func take(exp []srcChar, k *int, c rune) (int, int) {
	if i := *k; i < len(exp) && exp[i].r != c {
		if exp[i].r == '\\' && i+1 < len(exp) && exp[i+1].r == c { // \*
			*k = i + 2
			return exp[i].from, exp[i+1].to
		}
		if exp[i].r == '&' { // &amp; &#42; &#x2A;
			var ref []rune
			for j := i; j < min(len(exp), i+40); j++ {
				if ref = append(ref, exp[j].r); exp[j].r == ';' {
					if r, _ := utf8.DecodeRuneInString(html.UnescapeString(string(ref))); r == c && j > i+1 {
						*k = j + 1
						return exp[i].from, exp[j].to
					}
					break
				}
			}
		}
	}
	lim := min(len(exp), *k+16)
	if isHTMLSpace(c) {
		lim = min(len(exp), *k+1)
	}
	for i := *k; i < lim; i++ {
		if exp[i].r == c || isHTMLSpace(c) && isHTMLSpace(exp[i].r) {
			*k = i + 1
			return exp[i].from, exp[i].to
		}
	}
	return -1, -1
}

func isHTMLSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' }

// textMap is the text of a document's page, with where each character came from.
func textMap(src string) docMap {
	var b bytes.Buffer
	if err := mdMarked().Convert([]byte(src), &b); err != nil { // the page shows the source as is (markdownBody)
		mark := markOpen + "t0," + strconv.Itoa(len(src)) + string(markClose)
		return readText("<pre>"+mark+html.EscapeString(src)+"</pre>", []byte(src))
	}
	return readText(mdPolicy().Sanitize(b.String()), []byte(src))
}

// readText reads the text of rendered HTML, and where it came from in src if
// the HTML carries marks (src != nil).
func readText(h string, src []byte) docMap {
	var m docMap
	sp := true // what came last was a space, or nothing yet
	add := func(r rune, from, to int) {
		var u [2]uint16
		n := 1
		if r1, r2 := utf16.EncodeRune(r); r1 != utf8.RuneError {
			u[0], u[1], n = uint16(r1), uint16(r2), 2
		} else {
			u[0] = uint16(r)
		}
		for i := range n {
			m.text = append(m.text, u[i])
			m.from = append(m.from, from)
			m.to = append(m.to, to)
		}
	}
	var exp []srcChar
	k, skip := 0, 0 // k: into exp; skip: depth in a diagram's <code>
	z := xhtml.NewTokenizer(strings.NewReader(h))
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			if sp && len(m.text) > 0 { // a space at the end
				m.text, m.from, m.to = m.text[:len(m.text)-1], m.from[:len(m.from)-1], m.to[:len(m.to)-1]
			}
			return m
		case xhtml.TextToken:
			t := string(z.Text())
			for i := 0; i < len(t); {
				if src != nil && strings.HasPrefix(t[i:], markOpen) {
					j := strings.IndexRune(t[i:], markClose)
					if j < 0 {
						j = len(t) - i
					}
					exp, k = expect(src, t[i+len(markOpen):i+j]), 0
					i += j + utf8.RuneLen(markClose)
					continue
				}
				r, n := utf8.DecodeRuneInString(t[i:])
				i += n
				if skip > 0 {
					continue
				}
				from, to := -1, -1
				if src != nil {
					from, to = take(exp, &k, r)
				}
				if isHTMLSpace(r) {
					if !sp {
						add(' ', from, to)
					}
					sp = true
					continue
				}
				add(r, from, to)
				sp = false
			}
		case xhtml.StartTagToken:
			if name, attrs := z.TagName(); string(name) == "code" && (skip > 0 || attrs && isMermaid(z)) {
				skip++
			}
		case xhtml.EndTagToken:
			if name, _ := z.TagName(); string(name) == "code" && skip > 0 {
				skip--
			}
		}
	}
}

func isMermaid(z *xhtml.Tokenizer) bool {
	for {
		k, v, more := z.TagAttr()
		if string(k) == "class" && strings.Contains(" "+string(v)+" ", " language-mermaid ") {
			return true
		}
		if !more {
			return false
		}
	}
}

// source is the markdown of page text s..e: from where its first character
// came from to where its last did (characters the renderer wrote do not count).
func (m docMap) source(s, e int) (int, int, bool) {
	a, b := -1, -1
	for i := s; i < e; i++ {
		if m.from[i] < 0 {
			continue
		}
		if a < 0 || m.from[i] < a {
			a = m.from[i]
		}
		b = max(b, m.to[i])
	}
	return a, b, a >= 0
}

// span is where markdown a..b shows on the page: from the first character of
// the page made from it to the last one before other markdown shows (the page
// is in the markdown's order but for footnotes, shown at the end). False if
// none is: s == e is then where it would be, the page character made from the
// markdown right after a.
func (m docMap) span(a, b int) (int, int, bool) {
	s, e := -1, -1
	for i, c := range m.text {
		if c == ' ' || m.from[i] < 0 {
			continue
		}
		if m.from[i] < a || m.to[i] > b {
			if s >= 0 {
				break
			}
			continue
		}
		if s < 0 {
			s = i
		}
		e = i + 1
	}
	if s >= 0 {
		return s, e, true
	}
	p, best := len(m.text), -1
	for i, f := range m.from {
		if f >= a && (best < 0 || f < best) {
			p, best = i, f
		}
	}
	return p, p, false
}
