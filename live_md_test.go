package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// docOf builds a model holding blocks.
func docOf(bs []pblock) *LModel {
	m := newLModel()
	for _, op := range replaceAllOps(m, bs, newOpWriter()) {
		m.apply(&op)
	}
	return m
}

// shape writes what a reader sees of a document: each block's attributes and
// its text, with marks on everything but spaces. What markdown can't keep is
// left out: empty paragraphs and quotes before or after everything else,
// line breaks at the end of a block, and spaces on a line of their own in a
// code block in a list.
func shape(m *LModel) string {
	var w strings.Builder
	bs := m.blocks()
	empty := make([]bool, len(bs))
	for i, b := range bs {
		t := b.at["type"]
		chars := b.chars
		for t != "code" && len(chars) > 0 && chars[len(chars)-1].ch == '\n' {
			chars = chars[:len(chars)-1]
		}
		bs[i].chars = chars
		empty[i] = len(chars) == 0 && b.at["list"] == nil && (t == "p" || t == "quote")
	}
	first, last := -1, -1 // the first and last blocks that are not empty
	for i, e := range empty {
		if !e {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	for i, b := range bs {
		t := b.at["type"]
		chars := b.chars
		if empty[i] && (first < 0 || i < first || i > last) {
			continue
		}
		canon(&w, b.at)
		if t == "code" && b.at["list"] != nil {
			lines := strings.Split(b.text(), "\n")
			for i, l := range lines {
				if strings.TrimSpace(l) == "" {
					lines[i] = ""
				}
			}
			w.WriteString(strings.Join(lines, "\n") + "\n")
			continue
		}
		for _, c := range chars {
			w.WriteRune(c.ch)
			if !flankSpace(c.ch) && c.m != nil {
				canon(&w, c.m)
			}
		}
		w.WriteString("\n")
	}
	return w.String()
}

const tricky = "ab xy*_`[]<>~#-+=1.)\\&;|!:/@é😀\t\n  www.https://x.co a@b.co &amp; 2. --- ``` \u00a0<!---->\u2028\u2029\u0085"

func randText(r *rand.Rand, n int, heading bool) string {
	words := strings.Fields(strings.ReplaceAll(tricky, "\n", " \n "))
	var b strings.Builder
	for i := 0; i < n; i++ {
		switch r.IntN(4) {
		case 0:
			b.WriteString(words[r.IntN(len(words))])
		case 1:
			b.WriteByte(" \t\n"[r.IntN(3)])
		default:
			rs := []rune(tricky)
			b.WriteRune(rs[r.IntN(len(rs))])
		}
	}
	s := b.String()
	if heading {
		s = strings.ReplaceAll(s, "\n", " ")
	}
	return s
}

var hrefs = []string{"https://x.co/a", "https://x.co/a_b*c", "https://x.co/(p) q", "mailto:a@b.co", "http://x.co/?a=1&b=2", "https://x.co/?q=&amp;&#65;"}

func randSegs(r *rand.Rand, heading, code bool) []LItem {
	var out []LItem
	for i := r.IntN(4); i >= 0; i-- {
		t := randText(r, 1+r.IntN(6), heading)
		if t == "" {
			continue
		}
		var mk map[string]any
		if !code {
			for _, k := range []string{"strong", "em", "strike", "code", "link"} {
				if r.IntN(4) == 0 {
					if mk == nil {
						mk = map[string]any{}
					}
					mk[k] = true
					if k == "link" {
						mk[k] = hrefs[r.IntN(len(hrefs))]
					}
				}
			}
			if mk["code"] != nil {
				t = strings.ReplaceAll(t, "\n", " ")
			}
		}
		out = append(out, LItem{T: t, M: mk})
	}
	return out
}

func randBlocks(r *rand.Rand) []pblock {
	var bs []pblock
	depth := -1
	for i := 1 + r.IntN(8); i > 0; i-- {
		a := map[string]any{}
		var segs []LItem
		switch k := r.IntN(10); {
		case k < 3:
			a["type"] = "p"
			segs = randSegs(r, false, false)
		case k < 4:
			a["type"], a["level"] = "h", 1+r.IntN(6)
			segs = randSegs(r, true, false)
		case k < 5:
			a["type"] = "code"
			if r.IntN(2) == 0 {
				a["lang"] = "go"
			}
			segs = randSegs(r, false, true)
		case k < 6:
			a["type"] = "quote"
			segs = randSegs(r, false, false)
		case k < 7:
			a["type"] = []string{"hr", "pending"}[r.IntN(2)]
			if a["type"] == "pending" && r.IntN(2) == 0 {
				a["intent"] = "write the *risks* here"
			}
		default:
			a["type"] = []string{"p", "p", "h", "code"}[r.IntN(4)]
			if a["type"] == "h" {
				a["level"] = 2
			}
			a["list"] = []string{"bullet", "ordered", "check"}[r.IntN(3)]
			a["depth"] = r.IntN(depth + 2)
			if a["list"] == "check" && r.IntN(2) == 0 {
				a["checked"] = true
			}
			segs = randSegs(r, a["type"] == "h", a["type"] == "code")
		}
		if (a["type"] == "p" || a["type"] == "quote") && a["list"] == nil && r.IntN(4) == 0 {
			segs = nil // empty, as Enter twice makes
		}
		depth = -1
		if d, ok := a["depth"].(int); ok {
			depth = d
		}
		bs = append(bs, pblock{attrs: a, segs: segs})
	}
	return bs
}

func firstDiff(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return fmt.Sprintf("line %d:\n- %s\n+ %s", i, x[i], y[i])
		}
	}
	return fmt.Sprintf("lengths %d vs %d", len(x), len(y))
}

// A document written as markdown and read back is the same document.
func TestLiveMarkdownRoundtripRandom(t *testing.T) {
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 7))
		m := docOf(randBlocks(r))
		md := m.markdown()
		m2 := liveFromMarkdown(md)
		if a, b := shape(m), shape(m2); a != b {
			t.Fatalf("seed %d: markdown changed the document\nmarkdown:\n%s\n%s", seed, md, firstDiff(a, b))
		}
		// what markdown can't keep goes in the first pass; then it holds still
		md2 := m2.markdown()
		if md3 := liveFromMarkdown(md2).markdown(); md3 != md2 {
			t.Fatalf("seed %d: not stable\n%s\n---\n%s", seed, md2, md3)
		}
	}
}

func TestLiveMarkdownCases(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", "\n"},
		{"# Title *here*", "# Title *here*\n"},
		{"a **b** c", "a **b** c\n"},
		{"*a **b** c*", "*a **b** c*\n"},
		{"**a *b***", "**a *b***\n"},
		{"[x `y`](https://x.co)", "[x `y`](https://x.co)\n"},
		{"soft\nline", "soft line\n"},
		{"hard\\\nline", "hard\\\nline\n"},
		{"- a\n- b\n  - c\n1. x\n2. y", "- a\n- b\n  - c\n1. x\n2. y\n"},
		{"mail a@b.co", "mail [a\\@b.co](mailto:a@b.co)\n"},
		{"\\&amp; &amp; &copy;", "\\&amp; & ©\n"},
		{"<?pending a ?> b?>", "<?pending a ? > b?>\n"},
		{"- [ ] todo\n- [x] done", "- [ ] todo\n- [x] done\n"},
		{"> one\n>\n> two", "> one\n>\n> two\n"},
		{"```go\nfunc() {}\n```", "```go\nfunc() {}\n```\n"},
		{"---", "---\n"},
		{"<?pending the risks?>", "<?pending the risks?>\n"},
		{"| a | b |\n|---|---|\n| 1 | 2 |", "a | b\n\n1 | 2\n"},
		{"![alt](https://x.co/i.png)", "[alt](https://x.co/i.png)\n"},
		{"[r](https://x.co/?a=1&amp;b=2\\_)", "[r](https://x.co/?a=1&b=2_)\n"}, // as the renderer reads it (review round 7)
		{"&#38;copy; &amp;amp; &copy;", "\\&copy; \\&amp; ©\n"},                // each reference decoded once, as the renderer does (review round 10)
		{"[bad](javascript:alert(1))", "bad\n"},
		{"1\\. not a list", "1\\. not a list\n"},
		{"\\# not a heading", "\\# not a heading\n"},
	} {
		if got := liveFromMarkdown(tc.in).markdown(); got != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}

// Plain text that looks like a link stays plain text.
func TestLiveMarkdownNoAutolink(t *testing.T) {
	m := docOf([]pblock{{attrs: map[string]any{"type": "p"}, segs: []LItem{{T: "mail a@b.co, see www.x.co or https://x.co"}}}})
	if got, want := m.markdown(), "mail a\\@b.co, see www\\.x.co or https\\://x.co\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if shape(liveFromMarkdown(m.markdown())) != shape(m) {
		t.Fatal("does not read back")
	}
}

// Delimiters that would run together get a separator that readers drop.
func TestLiveMarkdownSeparator(t *testing.T) {
	m := docOf([]pblock{{attrs: map[string]any{"type": "p"}, segs: []LItem{
		{T: "1x", M: map[string]any{"em": true}}, {T: "`c`", M: map[string]any{"strong": true, "code": true}}, {T: "!", M: map[string]any{"strong": true}}, {T: "y"}}}})
	md := m.markdown()
	if !strings.Contains(md, sep) {
		t.Fatalf("no separator in %q", md)
	}
	if shape(liveFromMarkdown(md)) != shape(m) {
		t.Fatalf("%q does not read back", md)
	}
	if strings.Contains(renderMarkdownOrDie(t, md), "<!--") {
		t.Fatal("the document page shows the separator")
	}
}

func renderMarkdownOrDie(t *testing.T, md string) string {
	h, err := renderMarkdown(md)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func ExampleLModel_markdown() {
	m := liveFromMarkdown("# Plan\n\nShip **it**.\n\n- [x] write\n- [ ] test\n")
	fmt.Print(m.markdown())
	// Output:
	// # Plan
	//
	// Ship **it**.
	//
	// - [x] write
	// - [ ] test
}
