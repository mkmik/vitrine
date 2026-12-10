package main

// Live documents as markdown: written out for agents, search, history and
// copying, and read in from what agents send. A live document holds only what
// markdown can say (paragraphs, headings, lists and task lists, quotes, code,
// dividers, bold, italic, code, strikethrough, links), so a document written
// out and read back in is the same document, ids aside.

import (
	"bytes"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// ---- writing markdown ----

// markOrder is the nesting of marks, outermost first.
var markOrder = []string{"link", "strong", "em", "strike", "code"}

var (
	entityRE  = regexp.MustCompile(`&(#?[A-Za-z0-9]+;)`)
	entRefRE  = regexp.MustCompile(`&(#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31});`)
	orderedRE = regexp.MustCompile(`^(\d{1,9})([.)])`)
	taskRE    = regexp.MustCompile(`^(?:#{1,6} )?\[([ xX])\]`)
)

func isAlnum(r rune) bool { return r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) }

// escapeLine escapes markdown syntax in plain text. start: the text begins a line.
func escapeLine(s string, start, heading bool) string {
	var b strings.Builder
	rs := []rune(s)
	k := -1 // r is rs[k]
	for i, r := range s {
		k++
		prev, next := rune(0), rune(0)
		if k > 0 {
			prev = rs[k-1]
		}
		if k+1 < len(rs) {
			next = rs[k+1]
		}
		switch r {
		case '@': // not an email link
			if isAlnum(next) && prev != 0 && !unicode.IsSpace(prev) {
				b.WriteByte('\\')
			}
		case ':': // not a web link, nor a table row
			if strings.HasPrefix(s[i:], "://") || start && i == 0 {
				b.WriteByte('\\')
			}
		case '.': // nor www.
			if k >= 3 && strings.EqualFold(string(rs[k-3:k]), "www") && (k == 3 || !isAlnum(rs[k-4])) {
				b.WriteByte('\\')
			}
		case '\\', '*', '_', '`', '[', ']', '<', '>', '~':
			b.WriteByte('\\')
		case '#':
			if heading || start && i == 0 {
				b.WriteByte('\\')
			}
		case '-', '+', '=', '|': // lists, setext headings, table rows
			if start && i == 0 {
				b.WriteByte('\\')
			}
		}
		b.WriteRune(r)
	}
	out := entityRE.ReplaceAllString(b.String(), `\&$1`)
	if start {
		if m := orderedRE.FindStringSubmatchIndex(out); m != nil {
			out = out[:m[4]] + `\` + out[m[4]:]
		}
	}
	return out
}

type mseg struct {
	text  []rune
	marks map[string]any
}

func commonMarks(a, b map[string]any) map[string]any {
	c := map[string]any{}
	for k, v := range a {
		if b[k] == v {
			c[k] = v
		}
	}
	return c
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' }

// flankSpace is whitespace as markdown's emphasis rules see it (goldmark:
// unicode.IsSpace, which has U+2028 and U+0085; CommonMark: Zs).
func flankSpace(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Zs, r) }

// segments groups characters by marks and moves spaces at a segment's edge
// out of marks that start or end there: "**a **" is not bold in markdown.
func segments(chars []lchar) []mseg {
	var segs []mseg
	for _, c := range chars {
		if n := len(segs); n > 0 && sameMarks(segs[n-1].marks, c.m) {
			segs[n-1].text = append(segs[n-1].text, c.ch)
			continue
		}
		segs = append(segs, mseg{text: []rune{c.ch}, marks: c.m})
	}
	var out []mseg
	for i, sg := range segs {
		if len(sg.marks) == 0 || sg.marks["code"] != nil {
			out = append(out, sg)
			continue
		}
		var prev, next map[string]any
		if i > 0 {
			prev = segs[i-1].marks
		}
		if i+1 < len(segs) {
			next = segs[i+1].marks
		}
		t := sg.text
		a, z := 0, len(t)
		for a < z && flankSpace(t[a]) {
			a++
		}
		for z > a && flankSpace(t[z-1]) {
			z--
		}
		if a == len(t) { // only spaces: a mark goes on over them only if it goes on on both sides
			out = append(out, mseg{t, commonMarks(commonMarks(prev, sg.marks), next)})
			continue
		}
		if a > 0 {
			out = append(out, mseg{t[:a], commonMarks(prev, sg.marks)})
		}
		if z > a {
			out = append(out, mseg{t[a:z], sg.marks})
		}
		if z < len(t) {
			out = append(out, mseg{t[z:], commonMarks(sg.marks, next)})
		}
	}
	return out
}

func codeSpan(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	f := strings.Repeat("`", longest+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") || (strings.HasPrefix(s, " ") && strings.HasSuffix(s, " ") && strings.Trim(s, " \t") != "") {
		s = " " + s + " "
	}
	return f + s + f
}

func linkDest(h string) string {
	h = entityRE.ReplaceAllString(h, `&amp;$1`) // markdown reads entities in an address too (mdDest)
	if strings.ContainsAny(h, " ()<>") {
		return "<" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(h) + ">"
	}
	return h
}

// sep keeps two delimiter runs apart, or a delimiter from a letter, where
// markdown's emphasis rules would read them otherwise ("*a***b**": "a"
// italic, then "b" bold). Readers drop it.
const sep = "<!---->"

// inlineMD writes a block's text with its marks. In a heading a line break
// becomes a space: a heading is one line.
func inlineMD(chars []lchar, heading bool) string {
	for len(chars) > 0 && chars[len(chars)-1].ch == '\n' {
		chars = chars[:len(chars)-1] // markdown has no line break at the end of a block
	}
	// the plain way; else with separators; else each run of text on its own,
	// marks opened and closed around it
	out := writeInline(chars, heading, false, false)
	if !sameInline(chars, out, heading) {
		out = writeInline(chars, heading, true, false)
		if !sameInline(chars, out, heading) {
			out = writeInline(chars, heading, true, true)
			if !sameInline(chars, out, heading) && sameInline(chars, "[]()"+out, heading) {
				out = "[]()" + out // "[`a]: b`](u)" would read as a link definition; readers drop the empty link
			}
		}
	}
	return out
}

// sameInline reports whether md reads back as chars.
func sameInline(chars []lchar, md string, heading bool) bool {
	plain := true
	for _, c := range chars {
		if c.m != nil {
			plain = false
			break
		}
	}
	if plain {
		return true // escaping alone is enough
	}
	bs := parseLiveMD(md)
	if len(bs) != 1 {
		return false
	}
	var got []lchar
	for _, s := range bs[0].segs {
		for _, r := range s.T {
			got = append(got, lchar{ch: r, m: s.M})
		}
	}
	if len(got) != len(chars) {
		return false
	}
	for i, c := range chars {
		ch := c.ch
		if heading && ch == '\n' {
			ch = ' '
		}
		if got[i].ch != ch || !flankSpace(ch) && !sameMarks(got[i].m, c.m) {
			return false
		}
	}
	return true
}

func writeInline(chars []lchar, heading, seps, flat bool) string {
	var b bytes.Buffer
	// a space or tab right before a line break, or at the end, is dropped by
	// readers: write it as a character reference
	keepTrailing := func() {
		if n := b.Len(); n > 0 && isSpace(rune(b.Bytes()[n-1])) {
			c := b.Bytes()[n-1]
			b.Truncate(n - 1)
			b.WriteString("&#" + strconv.Itoa(int(c)) + ";")
		}
	}
	type open struct {
		name string
		val  any
	}
	var stack []open
	started := false // something was written: a separator may go before a delimiter
	closeTo := func(k int, last bool) {
		if seps && len(stack) > k && started {
			if !bytes.HasSuffix(b.Bytes(), []byte(sep)) {
				b.WriteString(sep)
			}
			if !last {
				defer b.WriteString(sep)
			}
		}
		for len(stack) > k {
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch o.name {
			case "link":
				b.WriteString("](" + linkDest(o.val.(string)) + ")")
			case "strong":
				b.WriteString("**")
			case "em":
				b.WriteString("*")
			case "strike":
				b.WriteString("~~")
			}
		}
	}
	lineStart := true
	for _, sg := range segments(chars) {
		// close from the lowest open mark that ends here, reopen the ones
		// above it that go on, then open the new ones
		k := len(stack)
		for i, o := range stack {
			if v, ok := sg.marks[o.name]; !ok || v != o.val || flat {
				k = i
				break
			}
		}
		if sg.marks["code"] == nil && !slices.ContainsFunc(sg.text, func(r rune) bool { return !flankSpace(r) }) {
			// only spaces: no mark can start or end on them, so they take
			// the marks that stay open and no others
			mk := map[string]any{}
			for _, o := range stack[:k] {
				mk[o.name] = o.val
			}
			sg.marks = mk
		}
		keep := append([]open(nil), stack[k:]...)
		closeTo(k, false)
		var want []open
		for _, o := range keep {
			if v, ok := sg.marks[o.name]; ok && v == o.val {
				want = append(want, o)
			}
		}
		for _, name := range markOrder {
			if v, ok := sg.marks[name]; ok && name != "code" && !slices.ContainsFunc(stack, func(o open) bool { return o.name == name }) &&
				!slices.ContainsFunc(want, func(o open) bool { return o.name == name }) {
				want = append(want, open{name, v})
			}
		}
		// (not at a line's start: "<!--" there begins an HTML block)
		if seps && started && !lineStart && len(want) > 0 && !bytes.HasSuffix(b.Bytes(), []byte(sep)) {
			b.WriteString(sep)
		}
		for _, o := range want {
			switch o.name {
			case "link":
				b.WriteString("[")
			case "strong":
				b.WriteString("**")
			case "em":
				b.WriteString("*")
			case "strike":
				b.WriteString("~~")
			}
			stack = append(stack, o)
		}
		if sg.marks["code"] != nil && seps && started && !lineStart && !bytes.HasSuffix(b.Bytes(), []byte(sep)) {
			b.WriteString(sep) // a word right before it can make an email link out of it
		}
		started = true
		if sg.marks["code"] != nil {
			b.WriteString(codeSpan(string(sg.text)))
			lineStart = false
			continue
		}
		// each line of the segment: escape it, keep a leading or trailing
		// space (markdown drops those), and end it with a hard break
		lines := strings.Split(string(sg.text), "\n")
		for i, ln := range lines {
			if i > 0 {
				if heading {
					b.WriteString(" ")
				} else {
					keepTrailing()
					if bytes.HasSuffix(b.Bytes(), []byte(`\`)) {
						b.WriteString(sep) // an escaped backslash right before the break hides it from readers
					}
					b.WriteString("\\\n")
					lineStart = true
				}
			}
			if ln == "" {
				continue
			}
			e := escapeLine(ln, lineStart, heading)
			if lineStart && isSpace(rune(e[0])) {
				e = "&#" + strconv.Itoa(int(e[0])) + ";" + e[1:]
			}
			b.WriteString(e)
			lineStart = false
		}
	}
	closeTo(0, true)
	keepTrailing()
	out := b.String()
	return out
}

func fence(code string) string {
	longest, run := 0, 0
	for _, r := range code {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}

func indentLines(s, first, rest string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		p := rest
		if i == 0 {
			p = first
		}
		if lines[i] != "" || i == 0 {
			lines[i] = p + lines[i]
		} else {
			lines[i] = strings.TrimRight(p, " ")
		}
	}
	return strings.Join(lines, "\n")
}

// blockMD writes each block, list markers and indentation included.
func blockMD(bs []lblock) []string {
	out := make([]string, len(bs))
	type lvl struct {
		kind string
		n    int
		col  int // where this item's text starts
	}
	var lists []lvl // open lists, by depth
	for i, b := range bs {
		t := b.at["type"].(string)
		var body string
		switch t {
		case "h":
			body = strings.Repeat("#", b.at["level"].(int)) + " " + inlineMD(b.chars, true)
		case "code":
			code := b.text()
			f := fence(code)
			lang, _ := b.at["lang"].(string)
			body = f + lang + "\n" + code + "\n" + f
		case "hr":
			body = "---"
		case "pending":
			in, _ := b.at["intent"].(string)
			body = "<?pending " + strings.ReplaceAll(in, "?>", "? >") + "?>"
		default:
			body = inlineMD(b.chars, false)
		}
		list, _ := b.at["list"].(string)
		if list == "" {
			lists = lists[:0]
			if t == "quote" && body != "" {
				body = indentLines(body, "> ", "> ")
			}
			out[i] = body
			continue
		}
		d := b.at["depth"].(int)
		if len(lists) > d+1 {
			lists = lists[:d+1]
		}
		indent := 0
		if d > 0 {
			indent = lists[d-1].col
		}
		if len(lists) == d+1 && (lists[d].kind == list || lists[d].kind != "ordered" && list != "ordered") {
			lists[d].n++
			lists[d].kind = list
		} else {
			lists = append(lists[:d], lvl{kind: list, n: 1})
		}
		if body == "" {
			body = sep // an empty item could not follow a paragraph
		}
		if m := taskRE.FindStringSubmatchIndex(body); m != nil && list != "check" {
			body = body[:m[2]] + "&#" + strconv.Itoa(int(body[m[2]])) + ";" + body[m[3]:] // a link, not a task's checkbox
		}
		var mark string
		switch list {
		case "ordered":
			mark = strconv.Itoa(lists[d].n) + ". "
		case "check":
			mark = "- [ ] "
			if b.at["checked"] == true {
				mark = "- [x] "
			}
		default:
			mark = "- "
		}
		col := indent + len(mark)
		if list == "check" {
			col = indent + 2
		}
		lists[d].col = col
		pad := strings.Repeat(" ", indent)
		out[i] = indentLines(body, pad+mark, strings.Repeat(" ", col))
	}
	return out
}

// joinMD puts blocks together: list items one per line, a quote's
// paragraphs inside one quote, a blank line between anything else.
func joinMD(bs []lblock, mds []string) string {
	var b strings.Builder
	first, last := -1, -1 // the first and last blocks with something to write
	for i := range mds {
		if mds[i] != "" {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	prev := -1
	for i := range bs {
		md := mds[i]
		if md == "" {
			// an empty paragraph or quote: markdown has none, so one between
			// others is an empty comment, which reads back as one; at either
			// end it keeps nothing apart and goes
			if i < first || i > last {
				continue
			}
			md = sep
			if bs[i].at["type"] == "quote" {
				md = "> " + sep
			}
		}
		if prev >= 0 {
			l0, _ := bs[prev].at["list"].(string)
			l1, _ := bs[i].at["list"].(string)
			q := bs[prev].at["type"] == "quote" && bs[i].at["type"] == "quote" && l0 == "" && l1 == ""
			switch {
			case l0 != "" && l1 != "":
				b.WriteString("\n")
			case q:
				b.WriteString("\n>\n")
			default:
				b.WriteString("\n\n")
			}
		}
		b.WriteString(md)
		prev = i
	}
	b.WriteString("\n")
	return b.String()
}

// markdown is the whole document as markdown.
func (m *LModel) markdown() string {
	bs := m.blocks()
	return joinMD(bs, blockMD(bs))
}

// ---- reading markdown ----

var liveMD = goldmark.New(goldmark.WithExtensions(extension.GFM))

var pendingRE = regexp.MustCompile(`(?s)^<\?pending\s*(.*?)\?>\s*$`)

// pblock is a block read from markdown: attributes and marked text.
type pblock struct {
	attrs map[string]any
	segs  []LItem
}

type mdReader struct {
	src []byte
	out []pblock
}

// mdDest decodes a link's address as goldmark's renderer does: escapes, then entities.
func mdDest(b []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(b))))
}

// mdText decodes markdown text: backslash escapes and entities, in one pass,
// so "\\&amp;" stays "&amp;".
func mdText(seg []byte) string {
	resolve := func(x []byte) []byte { // each reference once: "&#38;copy;" is "&copy;"
		return entRefRE.ReplaceAllFunc(x, func(r []byte) []byte {
			if r[1] == '#' {
				return util.ResolveNumericReferences(r)
			}
			return util.ResolveEntityNames(r)
		})
	}
	var b bytes.Buffer
	for len(seg) > 0 {
		i := bytes.IndexByte(seg, '\\')
		if i < 0 || i == len(seg)-1 {
			b.Write(resolve(seg))
			break
		}
		if util.IsPunct(seg[i+1]) {
			b.Write(resolve(seg[:i]))
			b.WriteByte(seg[i+1])
			seg = seg[i+2:]
			continue
		}
		b.Write(resolve(seg[:i+1]))
		seg = seg[i+1:]
	}
	return b.String()
}

func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0xfdd0 && r <= 0xfdef) || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, s)
}

func (rd *mdReader) add(attrs map[string]any, segs []LItem) {
	var clean []LItem
	var last strings.Builder // the text of clean's last, while it grows (+= would copy it each time)
	for _, s := range segs {
		if s.T = cleanText(s.T); s.T == "" {
			continue
		}
		if n := len(clean); n > 0 && sameMarks(clean[n-1].M, s.M) {
			last.WriteString(s.T)
			continue
		}
		if n := len(clean); n > 0 {
			clean[n-1].T = last.String()
		}
		last.Reset()
		last.WriteString(s.T)
		clean = append(clean, s)
	}
	if n := len(clean); n > 0 {
		clean[n-1].T = last.String()
	}
	rd.out = append(rd.out, pblock{attrs: attrs, segs: clean})
}

// inline collects an inline node's text with marks.
func (rd *mdReader) inline(n gast.Node, marks map[string]any, segs *[]LItem) {
	put := func(t string, mk map[string]any) {
		if t != "" {
			*segs = append(*segs, LItem{T: t, M: mk})
		}
	}
	with := func(k string, v any) map[string]any {
		mk := copyMap(marks)
		if mk == nil {
			mk = map[string]any{}
		}
		mk[k] = v
		return mk
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch x := c.(type) {
		case *gast.Text:
			put(mdText(x.Segment.Value(rd.src)), marks)
			if x.HardLineBreak() {
				put("\n", nil)
			} else if x.SoftLineBreak() {
				put(" ", marks)
			}
		case *gast.String:
			put(mdText(x.Value), marks)
		case *gast.CodeSpan:
			var b bytes.Buffer
			for t := x.FirstChild(); t != nil; t = t.NextSibling() {
				if tx, ok := t.(*gast.Text); ok {
					b.Write(tx.Segment.Value(rd.src))
				} else if s, ok := t.(*gast.String); ok {
					b.Write(s.Value)
				}
			}
			put(strings.ReplaceAll(b.String(), "\n", " "), with("code", true)) // as CommonMark shows a code span's line ends
		case *gast.Emphasis:
			k := "em"
			if x.Level >= 2 {
				k = "strong"
			}
			rd.inline(x, with(k, true), segs)
		case *east.Strikethrough:
			rd.inline(x, with("strike", true), segs)
		case *gast.Link:
			if h := mdDest(x.Destination); validHref(h) {
				rd.inline(x, with("link", h), segs)
			} else {
				rd.inline(x, marks, segs)
			}
		case *gast.AutoLink:
			label := string(x.Label(rd.src))
			h := string(x.URL(rd.src))
			if x.AutoLinkType == gast.AutoLinkEmail && !strings.HasPrefix(h, "mailto:") {
				h = "mailto:" + h
			}
			if validHref(h) {
				put(label, with("link", h))
			} else {
				put(label, marks)
			}
		case *gast.Image:
			var alt []LItem
			rd.inline(x, nil, &alt)
			t := ""
			for _, a := range alt {
				t += a.T
			}
			if t == "" {
				t = "image"
			}
			if h := mdDest(x.Destination); validHref(h) {
				put(t, with("link", h))
			} else {
				put(t, marks)
			}
		case *gast.RawHTML:
			if s0 := x.Segments.At(0); x.Segments.Len() == 1 && string(s0.Value(rd.src)) == sep {
				continue
			}
			for i := 0; i < x.Segments.Len(); i++ {
				s := x.Segments.At(i)
				put(string(s.Value(rd.src)), marks)
			}
		case *east.TaskCheckBox:
			// read by the list item
		default:
			rd.inline(c, marks, segs)
		}
	}
}

func (rd *mdReader) lines(n gast.Node) string {
	var b strings.Builder
	ls := n.Lines()
	for i := 0; i < ls.Len(); i++ {
		s := ls.At(i)
		b.Write(s.Value(rd.src))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// listCtx is where a block sits: in a quote, or in a list item at a depth.
type listCtx struct {
	quote   bool
	list    string
	depth   int
	checked bool
}

func (c listCtx) attrs(typ string) map[string]any {
	a := map[string]any{"type": typ}
	if c.list != "" {
		a["list"], a["depth"] = c.list, c.depth
		if c.checked {
			a["checked"] = true
		}
		if typ == "quote" {
			a["type"] = "p"
		}
	} else if c.quote && typ == "p" {
		a["type"] = "quote"
	}
	return a
}

func (rd *mdReader) block(n gast.Node, ctx listCtx) {
	switch x := n.(type) {
	case *gast.Heading:
		var segs []LItem
		rd.inline(x, nil, &segs)
		a := ctx.attrs("h")
		a["level"] = x.Level
		rd.add(a, segs)
	case *gast.Paragraph, *gast.TextBlock:
		var segs []LItem
		rd.inline(x, nil, &segs)
		rd.add(ctx.attrs("p"), segs)
	case *gast.FencedCodeBlock:
		a := ctx.attrs("code")
		if l := string(x.Language(rd.src)); langRE.MatchString(l) && l != "" {
			a["lang"] = l
		}
		rd.add(a, []LItem{{T: rd.lines(x)}})
	case *gast.CodeBlock:
		rd.add(ctx.attrs("code"), []LItem{{T: rd.lines(x)}})
	case *gast.ThematicBreak:
		if ctx.list != "" {
			rd.add(ctx.attrs("p"), []LItem{{T: "---"}})
		} else {
			rd.add(map[string]any{"type": "hr"}, nil)
		}
	case *gast.HTMLBlock:
		raw := rd.lines(x)
		if x.HasClosure() {
			raw += "\n" + string(x.ClosureLine.Value(rd.src))
		}
		if strings.TrimSpace(raw) == sep {
			rd.add(ctx.attrs("p"), nil)
			return
		}
		if m := pendingRE.FindStringSubmatch(strings.TrimSpace(raw)); m != nil && ctx.list == "" {
			a := map[string]any{"type": "pending"}
			// as validate takes it: one line, no tabs, no "?>", trimmed, at most 500 characters
			in := strings.ReplaceAll(strings.Map(func(r rune) rune {
				if r < 0x20 || r == 0x7f {
					return ' '
				}
				return r
			}, cleanText(m[1])), "?>", "? >")
			if r := []rune(strings.TrimSpace(in)); len(r) > 500 {
				in = string(r[:500])
			}
			if in = strings.TrimSpace(in); in != "" {
				a["intent"] = in
			}
			rd.add(a, nil)
			return
		}
		rd.add(ctx.attrs("p"), []LItem{{T: strings.TrimSpace(raw)}})
	case *gast.Blockquote:
		q := ctx
		q.quote = true
		for c := x.FirstChild(); c != nil; c = c.NextSibling() {
			rd.block(c, q)
		}
	case *gast.List:
		kind := "bullet"
		if x.IsOrdered() {
			kind = "ordered"
		}
		depth := 0
		if ctx.list != "" {
			depth = ctx.depth + 1
		}
		for item := x.FirstChild(); item != nil; item = item.NextSibling() {
			ic := listCtx{list: kind, depth: min(depth, maxDepth)}
			if first := item.FirstChild(); first != nil {
				if cb, ok := first.FirstChild().(*east.TaskCheckBox); ok {
					ic.list, ic.checked = "check", cb.IsChecked
				}
			}
			if item.FirstChild() == nil {
				rd.add(ic.attrs("p"), nil)
			}
			for c := item.FirstChild(); c != nil; c = c.NextSibling() {
				if _, nested := c.(*gast.List); nested {
					rd.block(c, ic)
					continue
				}
				rd.block(c, ic)
				ic.checked = false // later paragraphs of the item are items of their own
				if ic.list == "check" {
					ic.list = "bullet"
				}
			}
		}
	case *east.Table:
		for row := x.FirstChild(); row != nil; row = row.NextSibling() {
			var segs []LItem
			for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
				if cell != row.FirstChild() {
					segs = append(segs, LItem{T: " | "})
				}
				rd.inline(cell, nil, &segs)
			}
			rd.add(ctx.attrs("p"), segs)
		}
	default:
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			rd.block(c, ctx)
		}
	}
}

// parseLiveMD reads markdown into blocks. It always returns at least one.
func parseLiveMD(md string) []pblock {
	rd := &mdReader{src: []byte(md)}
	doc := liveMD.Parser().Parse(text.NewReader(rd.src))
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		rd.block(c, listCtx{})
	}
	if len(rd.out) == 0 {
		rd.out = []pblock{{attrs: map[string]any{"type": "p"}}}
	}
	return rd.out
}

// items turns blocks into the items of one insert.
func pblockItems(bs []pblock) []LItem {
	var out []LItem
	for _, b := range bs {
		out = append(out, LItem{B: b.attrs})
		out = append(out, b.segs...)
	}
	return out
}
