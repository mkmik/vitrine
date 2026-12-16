package main

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// seen is a document as readers see it, exactly: each block's attributes, each character and its marks.
func seen(m *LModel) string {
	var w strings.Builder
	for _, b := range m.blocks() {
		canon(&w, b.at)
		for _, c := range b.chars {
			w.WriteRune(c.ch)
			canon(&w, c.m)
		}
		w.WriteByte('\n')
	}
	return w.String()
}

// mutate changes a few things in bs: text, marks, attributes, whole blocks.
func mutate(r *rand.Rand, bs []pblock) []pblock {
	out := make([]pblock, len(bs))
	for i, b := range bs {
		out[i] = pblock{attrs: copyMap(b.attrs), segs: append([]LItem(nil), b.segs...)}
	}
	for k := r.IntN(5); k >= 0; k-- {
		i := r.IntN(len(out))
		switch r.IntN(5) {
		case 0:
			out[i].attrs = randBlocks(r)[0].attrs
		case 1:
			out[i].segs = append(out[i].segs, LItem{T: "x"})
		case 2:
			if j := len(out[i].segs); j > 0 {
				s := out[i].segs[r.IntN(j)]
				if rs := []rune(s.T); len(rs) > 1 {
					s.T = string(rs[1:])
				}
				s.M = map[string]any{"strong": true}
				out[i].segs[r.IntN(j)] = s
			}
		case 3:
			if len(out) > 1 {
				out = append(out[:i], out[i+1:]...)
			}
		case 4:
			out = append(out[:i], append(randBlocks(r)[:1], out[i:]...)...)
		}
	}
	return out
}

func TestLiveReplaceOps(t *testing.T) {
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 9))
		a := randBlocks(r)
		b := randBlocks(r)
		if seed%3 != 0 {
			b = mutate(r, a)
		}
		m := docOf(a)
		for _, op := range splitSpans(replaceOps(m, b, newOpWriter())) {
			if err := op.validate(); err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			if (op.Op == "del" || op.Op == "fmt") && !m.covers(op.Spans) || !m.apply(&op) && (op.Op == "ins" || op.Op == "set") {
				t.Fatalf("seed %d: %s does not apply", seed, op.Op)
			}
		}
		if got, want := seen(m), seen(docOf(b)); got != want {
			t.Fatalf("seed %d:\n got %q\nwant %q", seed, got, want)
		}
	}
}

// What stays keeps its ids: one letter added is one insert.
func TestLiveReplaceOpsKeeps(t *testing.T) {
	m := liveFromMarkdown("# Title\n\npara one\n\n- a\n- b\n\npara two\n")
	ops := replaceOps(m, parseLiveMD("# Title\n\npara one!\n\n- a\n- b\n\npara **two**\n"), newOpWriter())
	if len(ops) != 2 || ops[0].Op != "ins" || ops[0].Items[0].T != "!" || ops[1].Op != "fmt" {
		t.Fatalf("ops: %+v", ops)
	}
}

// Past the limits a stretch is replaced whole, and the result is still right.
func TestLiveReplaceOpsBig(t *testing.T) {
	doc := func(n int, f func(i int) string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(f(i) + "\n\n")
		}
		return b.String()
	}
	for _, c := range []struct {
		n    int
		f, g func(i int) string
		kept bool
	}{
		{400, func(i int) string { return fmt.Sprintf("para %d here", i) }, func(i int) string { return fmt.Sprintf("para %d here!", i) }, true},
		{3000, func(i int) string { return fmt.Sprintf("para %d here", i) }, func(i int) string { return fmt.Sprintf("para %d here!", i) }, false},
		{20000, func(i int) string { return fmt.Sprintf("para %d here", i) }, func(i int) string { return fmt.Sprintf("other %d", i*7) }, false},
	} {
		m := liveFromMarkdown(doc(c.n, c.f))
		want := doc(c.n, c.g)
		ops := replaceOps(m, parseLiveMD(want), newOpWriter())
		dels := 0
		for _, op := range splitSpans(ops) {
			if op.Op == "del" {
				dels++
			}
			m.apply(&op)
		}
		if got := seen(m); got != seen(liveFromMarkdown(want)) {
			t.Fatalf("%d: wrong document", c.n)
		}
		if c.kept != (dels == 0) {
			t.Fatalf("%d: %d deletes", c.n, dels)
		}
	}
}

// A rewrite's cost follows the document's size: no text copied once per
// character, no link written once per character it is on (review round 1).
func TestLiveReplaceOpsCost(t *testing.T) {
	alloc := func(m *LModel, md string) uint64 {
		bs := parseLiveMD(md)
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		replaceOps(m, bs, newOpWriter())
		runtime.ReadMemStats(&b)
		return b.TotalAlloc - a.TotalAlloc
	}
	if n := alloc(liveFromMarkdown("x\n"), strings.Repeat("abcdefgh", 4000)+"\n"); n > 20<<20 {
		t.Fatalf("32000 new characters: %d MB", n>>20)
	}
	link := "[" + strings.Repeat("w", 10000) + "](https://x.co/" + strings.Repeat("p", 1000) + ")\n"
	if n := alloc(liveFromMarkdown(link), link); n > 8<<20 {
		t.Fatalf("a long link: %d MB", n>>20)
	}
	// many stretches each as unlike as the diff looks for: its trace is bounded (review round 4)
	var ab, bb strings.Builder
	for i := range 200 {
		fmt.Fprintf(&ab, "kept %d\n\n%s\n\n", i, strings.Repeat("a", 250))
		fmt.Fprintf(&bb, "kept %d\n\n%s\n\n", i, strings.Repeat("b", 250))
	}
	if n := alloc(liveFromMarkdown(ab.String()), bb.String()); n > 32<<20 {
		t.Fatalf("200 unlike stretches: %d MB", n>>20)
	}
	// text made a link: the link's address costs nothing per character (review round 2)
	made := func(url string) uint64 {
		return alloc(liveFromMarkdown(strings.Repeat("w", 16000)+"\n"), "["+strings.Repeat("w", 16000)+"](https://x.co/"+url+")\n")
	}
	if long, short := made(strings.Repeat("p", 2000)), made("p"); long > short+1<<20 || short > 4<<20 {
		t.Fatalf("text made a link: %d MB, %d MB with a short address", long>>20, short>>20)
	}
}

// Text added to an untouched title, or to the end of a long paragraph, past
// the diff's limit of differences: what was there keeps its ids (review round 1).
func TestLiveReplaceOpsLongAdd(t *testing.T) {
	long := strings.Repeat("new words ", 60)
	for _, c := range [][2]string{
		{"# Title\n", "# Title\n\n" + long + "\n"},
		{"# Title\n\nsome text\n", "# Title\n\nsome text " + long + "\n"},
		{"# Title\n\nsome text\n", "# Title\n\n" + long + "some text\n"},
	} {
		m := liveFromMarkdown(c[0])
		for _, op := range replaceOps(m, parseLiveMD(c[1]), newOpWriter()) {
			if op.Op == "del" {
				t.Fatalf("%q -> %q: deletes %v", c[0], c[1], op.Spans)
			}
			m.apply(&op)
		}
		if got := seen(m); got != seen(liveFromMarkdown(c[1])) {
			t.Fatalf("%q -> %q: %q", c[0], c[1], got)
		}
	}
}

// chars lists the visible characters and their ids.
func chars(m *LModel) ([]lid, []rune) {
	var ids []lid
	var rs []rune
	for _, r := range m.runs {
		if r.d || r.b != nil {
			continue
		}
		for k, ch := range r.t {
			ids, rs = append(ids, lid{r.s, r.c + k}), append(rs, ch)
		}
	}
	return ids, rs
}

// A sentence rewritten into other words keeps none of it, not the letters
// the two happen to share: a thread on it is gone, not moved onto the new
// words. Words that stay keep their thread (review round 1).
func TestLiveReplaceOpsUnrelated(t *testing.T) {
	for _, c := range [][4]string{ // old, the thread's words, new, the thread's words then
		{"The walrus eats clams at dawn.\n", "walrus eats clams at", "Seals prefer fish in winter.\n", ""},
		{"We ship on Friday after the review.\n", "ship on Friday after the", "The launch moves to next month.\n", ""},
		{"# List\n\n- milk and eggs\n- tea\n", "milk and", "# List\n\n- Book flights to Rome\n- tea\n", ""},
		{"The walrus eats clams at dawn.\n", "walrus eats", "A walrus eats mussels at dawn.\n", "walrus eats"},
		{"- Hi\n- Yo\n- end\n", "Yo", "- Hi!\n- Yo!\n- end\n", "Yo"},
		// the first block, alike, after new ones or with blocks before it gone (review round 2)
		{"Release notes\n", "Release notes", "Release schedule\n\nRelease notes\n", "Release notes"},
		{"# Title\n\nbody text\n", "Title", "Intro\n\n# Title\n\nbody text\n", "Title"},
		{"Intro\n\nRelease notes\n\nmore\n", "Release notes", "Release notes\n\nmore\n", "Release notes"},
		// a stretch's first or last characters, or those by a block marker, by chance alike (review round 2)
		{"# Doc\n\nThe walrus eats clams at dawn.\n\nEnd here.\n", "The walrus", "# Doc\n\nThis section is new.\n\nEnd here.\n", ""},
		{"# Plan\n\nWe ship on Friday.\n", "We ship", "# Plan\n\nWhen it is done.\n", ""},
		{"# Plan\n\nWe ship after the review.\n", "the review.", "# Plan\n\nWe ship to next month.\n", ""},
		{"# A\n\nold words here\n\nTwo\n", "Two", "# A\n\nnew text\n\nTwo\n\nmore\n", "Two"},
		// words added before all of the old text: it stays whole; a heading's line breaks become spaces in place (review round 4)
		{"Go\n", "Go", "Get Go\n", "Go"},
		{"New York\n", "New York", "New Jersey and New York\n", "New York"},
		{"alpha\\\nGo\\\nomega\n", "Go", "# alpha Go omega\n", "Go"},
		// next to another changed paragraph; letters alike in place by chance (review round 5)
		{"Go\n\nFirst.\n", "Go", "Get Go\n\nSecond.\n", "Go"},
		{"New York\n\nFirst.\n", "New York", "New Jersey and New York\n\nSecond.\n", "New York"},
		{"# A\n\nShip.\n", "Ship.", "# A\n\nStop.\n", ""},
		{"# A\n\nWe Go now\n", "Go", "# A\n\nThey Go too\n", "Go"},
		// a changed paragraph that moved next to another: not compared with the one now in its place (review round 6)
		{"Intro.\n\nPayment is due Friday.\n", "Payment is due Friday", "Payment is due Friday!\n\nBye.\n", "Payment is due Friday"},
		// all of the old text once in the new, with words before and after it (review round 7)
		{"New York\n", "New York", "New Jersey and New York City\n", "New York"},
		{"Go\n", "Go", "Get ready and Go now\n", "Go"},
		// and in pieces too: the place that has it whole (review round 8)
		{"New York\n", "New York", "New Jersey, New York and Old York\n", "New York"},
		// and the other way: all of the new text once in the old (review round 9)
		{"New Jersey, New York and Old York\n", "New York", "New York\n", "New York"},
		{"Get ready and Go now\n", "Go", "Go\n", "Go"},
		{"Get ready and Go now\n", "ready", "an\n", ""},
		// the ends meet inside words that are once between them, in the longer (review round 10)
		{"Flights from New Jersey, New York and Old York are delayed.\n", "New York", "Flights from New York are delayed.\n", "New York"},
		{"Flights from New York are delayed.\n", "New York", "Flights from New Jersey, New York and Old York are delayed.\n", "New York"},
		{"The walrus, every day.\n", "every day", "The walrus, every week, every day and some day.\n", "every day"},
		{"The walrus, every week, every day and some day.\n", "every day", "The walrus, every day.\n", "every day"},
	} {
		m := liveFromMarkdown(c[0])
		ids, rs := chars(m)
		i := strings.Index(string(rs), c[1])
		i = len([]rune(string(rs)[:i]))
		a, b := ids[i], ids[i+len([]rune(c[1]))-1]
		for _, op := range splitSpans(replaceOps(m, parseLiveMD(c[2]), newOpWriter())) {
			m.apply(&op)
		}
		if got := seen(m); got != seen(liveFromMarkdown(c[2])) {
			t.Fatalf("%q: wrong document %q", c[2], got)
		}
		if q, _ := m.span(a, b); q != c[3] {
			t.Errorf("%q -> %q: the thread on %q is now on %q", c[0], c[2], c[1], q)
		}
	}
}

// A thread's words that the new text holds once, as they were, keep the
// thread, whatever else the text shares with them (review round 11).
func TestLiveReplaceOpsThreads(t *testing.T) {
	for _, c := range [][5]string{ // old, the thread's words (the last of them), new, the thread's words then, and what is before them
		{"Flights from New York are delayed.\n", "New York", "Flights from New Jersey, New York and Old York are canceled.\n", "New York"},
		{"Parisian artists met in Paris\n", "Paris", "Paris\n", "Paris"},
		{"# A\n\nThe walrus eats clams!\n", "eats clams", "# A\n\nThe walrus eats fish, eats clams and old clams?\n", "eats clams"},
		// twice in the new: as without threads
		{"We Go now\n", "Go", "Go Go\n", "Go"},
		// a short block moved across a paragraph: the paragraph stays (review round 16)
		{"# Launch\n\nWe ship on Friday after the review.\n\n---\n", "after the review", "# Launch\n\n---\n\nWe ship on Friday after the review.\n", "after the review"},
		{"# Doc\n\nWe ship on Friday after the review.\n\n## Details\n\nMore.\n", "after the review", "# Doc\n\n## Details\n\nWe ship on Friday after the review.\n\nMore.\n", "after the review"},
		{"# Launch\n\n---\n\nWe ship on Friday after the review.\n", "after the review", "# Launch\n\nWe ship on Monday after the review.\n\n---\n", "after the review"},
		// and the first block kept (review round 17)
		{"We ship on Friday after the review.\n\n---\n", "after the review", "---\n\nWe ship on Friday after the review.\n", "after the review"},
		// moved across two blocks side by side (review round 18)
		{"# Launch\n\nWe ship on Friday after the review.\n\n---\n\n## Details\n", "after the review", "# Launch\n\n---\n\n## Details\n\nWe ship on Friday after the review.\n", "after the review"},
		// and the paragraph after edited too (review round 19)
		{"# Launch\n\nWe ship on Friday after the review.\n\n---\n\nOld ending.\n", "after the review", "# Launch\n\n---\n\nWe ship on Monday after the review.\n\nNew ending.\n", "after the review"},
		// the shorter of two paragraphs swapped, or sections alike in size: its thread keeps it (review round 19)
		{"# T\n\nFirst point about pricing.\n\nSecond point about the roadmap and hiring.\n", "pricing", "# T\n\nSecond point about the roadmap and hiring.\n\nFirst point about pricing.\n", "pricing"},
		{"## A\n\nBody A goes here.\n\n## B\n\nBody B goes here.\n", "Body A", "## B\n\nBody B goes here.\n\n## A\n\nBody A goes here.\n", "Body A"},
		{"# Plan\n\n## Goals\n\nThe Goals section explains what we do about Goals.\n\n## Risks\n\nThe Risks section explains what we do about Risks.\n\n## Budget\n\nThe Budget section explains what we do about Budget.\n\n## Timeline\n\nThe Timeline section explains what we do about Timeline.\n\n## Staffing\n\nThe Staffing section explains what we do about Staffing.\n", "what we do about Risks", "# Plan\n\n## Goals\n\nThe Goals section explains what we do about Goals.\n\n## Budget\n\nThe Budget section explains what we do about Budget.\n\n## Timeline\n\nThe Timeline section explains what we do about Timeline.\n\n## Risks\n\nThe Risks section explains what we do about Risks.\n\n## Staffing\n\nThe Staffing section explains what we do about Staffing.\n", "what we do about Risks"},
		// and with a paragraph it crossed edited (review round 20)
		{"# Plan\n\nShip the prototype.\n\n## Costs\n\nIntroduction.\n\n## Staffing\n", "prototype", "# Plan\n\n## Costs\n\nRevised introduction.\n\n## Staffing\n\nShip the prototype.\n", "prototype"},
		// two paragraphs swapped, the thread's words twice in its own: the paragraph keeps them (review round 21)
		{"# T\n\nParis is warm. Paris is sunny.\n\nWe ship the release on Friday after a final engineering review and signoff.\n", "Paris",
			"# T\n\nWe ship the release on Friday after a final engineering review and signoff.\n\nParis is warm. Paris is sunny.\n", "Paris", "Paris is warm. "},
		// not a paragraph added before a block and another removed after it (review round 17)
		{"# Billing\n\nPayment terms: the invoice is due thirty days after delivery, and late payments accrue interest at the agreed rate.\n\nTODO: check the numbers with finance before this goes out, and ask legal whether the late payment clause needs a review this quarter or can wait.\n",
			"invoice", "# Billing\n\nThis document sets out how we bill customers: each invoice we send, the reminders, and what happens when a customer pays late or disputes a charge, with examples for the common cases and a contact for the rest of them.\n\nPayment terms: the invoice is due thirty days after delivery, and late payments accrue interest at the agreed rate.\n",
			"invoice", "Payment terms: the "},
	} {
		m := liveFromMarkdown(c[0])
		ids, rs := chars(m)
		i := len([]rune(string(rs)[:strings.LastIndex(string(rs), c[1])]))
		a, b := ids[i], ids[i+len([]rune(c[1]))-1]
		for _, op := range splitSpans(replaceOps(m, parseLiveMD(c[2]), newOpWriter(), [2]lid{a, b})) {
			m.apply(&op)
		}
		if got := seen(m); got != seen(liveFromMarkdown(c[2])) {
			t.Fatalf("%q: wrong document %q", c[2], got)
		}
		if q, _ := m.span(a, b); q != c[3] {
			t.Errorf("%q -> %q: the thread on %q is now on %q", c[0], c[2], c[1], q)
		}
		if ids, rs := chars(m); !strings.HasSuffix(string(rs[:max(slices.Index(ids, a), 0)]), c[4]) {
			t.Errorf("%q -> %q: the thread on %q is after %q", c[0], c[2], c[1], string(rs[:max(slices.Index(ids, a), 0)]))
		}
	}
}

// A thread kept first doesn't make a word it cut look whole to the next
// one (review round 19).
func TestLiveReplaceOpsTwoThreads(t *testing.T) {
	m := liveFromMarkdown("The playbook was uploaded. Please attach a book.\n")
	ids, _ := chars(m)
	play, book := [2]lid{ids[0], ids[7]}, [2]lid{ids[43], ids[46]}
	if q, _ := m.span(play[0], play[1]); q != "The play" {
		t.Fatalf("%q", q)
	}
	for _, op := range splitSpans(replaceOps(m, parseLiveMD("The player book is ready.\n"), newOpWriter(), play, book)) {
		m.apply(&op)
	}
	p, _ := m.span(play[0], play[1])
	b, _ := m.span(book[0], book[1])
	if p != "The play" || b != "book" {
		t.Errorf("threads on The play and book are on %q and %q", p, b)
	}
}

// Checking blocks for moves leaves the stretches their budget: threads on
// words that stay in sections edited around them all stay (review round 20).
func TestLiveReplaceOpsMoveCheckBudget(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	words := make([]string, 6*40) // unlike from section to section
	for i := range words {
		w := make([]byte, 3+r.IntN(6))
		for k := range w {
			w[k] = byte('a' + r.IntN(26))
		}
		words[i] = string(w)
	}
	doc := func(first, last string) string {
		var b strings.Builder
		b.WriteString("# Doc\n")
		for i := range 6 {
			fmt.Fprintf(&b, "\n## Part %d\n\n%s %s", i, first, strings.Join(words[i*40:i*40+20], " "))
			fmt.Fprintf(&b, " owns item %d and reports weekly %s %s\n", i, strings.Join(words[i*40+20:i*40+40], " "), last)
		}
		return b.String()
	}
	m := liveFromMarkdown(doc("First draft:", "Say so early."))
	ids, rs := chars(m)
	var threads [][2]lid
	for i := range 6 {
		w := fmt.Sprintf("owns item %d and reports weekly", i)
		k := len([]rune(string(rs)[:strings.Index(string(rs), w)]))
		threads = append(threads, [2]lid{ids[k], ids[k+len(w)-1]})
	}
	for _, op := range splitSpans(replaceOps(m, parseLiveMD(doc("Final text:", "Flag it at once.")), newOpWriter(), threads...)) {
		m.apply(&op)
	}
	for i, th := range threads {
		if q, _ := m.span(th[0], th[1]); q != fmt.Sprintf("owns item %d and reports weekly", i) {
			t.Errorf("thread %d is on %q", i, q)
		}
	}
	// a thread on a kept paragraph, on words it has twice, keeps it there
	// when a paragraph moves across it (review round 20)
	m = liveFromMarkdown("# Doc\n\nWe ship on Friday after the review.\n\nParis is lovely. We met in Paris last year and loved the food there.\n\nMore about the plan here, with many more words in it.\n")
	ids, rs = chars(m)
	k := len([]rune(string(rs)[:strings.LastIndex(string(rs), "Paris")]))
	paris := [2]lid{ids[k], ids[k+4]}
	k = len([]rune(string(rs)[:strings.Index(string(rs), "after the review")]))
	review := [2]lid{ids[k], ids[k+15]}
	for _, op := range splitSpans(replaceOps(m, parseLiveMD("# Doc\n\nParis is lovely. We met in Paris last year and loved the food there.\n\nMore about the plan here, with many more words in it.\n\nWe ship on Friday after the review.\n"), newOpWriter(), review, paris)) {
		m.apply(&op)
	}
	if q, _ := m.span(paris[0], paris[1]); q != "Paris" {
		t.Errorf("the thread on the kept paragraph's Paris is on %q", q)
	}
}

// slow scales time limits: more under the race detector (race_on_test.go).
var slow time.Duration = 1

// Looking for threads' words costs about the text, not the text for each
// thread (review round 12). Timed against the same call with one thread, so a
// slow or busy machine (or the race detector) slows both alike.
func TestLiveReplaceOpsThreadsCost(t *testing.T) {
	var lb strings.Builder
	for i := 0; lb.Len() < 400000; i++ {
		fmt.Fprintf(&lb, "%d ", i)
	}
	long := lb.String()
	run := func(n int) time.Duration {
		m := liveFromMarkdown("```\n" + long + "\n```\n")
		ids, _ := chars(m)
		var threads [][2]lid
		for i := range n { // on its start, each one longer
			threads = append(threads, [2]lid{ids[0], ids[i]})
		}
		t0 := time.Now()
		replaceOps(m, parseLiveMD("```\n"+long+"!\n```\n"), newOpWriter(), threads...)
		return time.Since(t0)
	}
	one, many := run(1), run(2000)
	t.Logf("1 thread: %v, 2000 threads: %v", one, many)
	if many > 10*one {
		t.Fatalf("2000 threads in 400000 characters: %v, 1 thread: %v", many, one)
	}
}

// Changes all over a document of many runs: applying each op scans the
// runs, here and in every open page, so a rewrite makes no more ops than
// an agent's update may (review round 1).
func TestLiveReplaceOpsBudget(t *testing.T) {
	// scanned: the runs each op scans, as they are when it applies
	scanned := func(m *LModel, ops []LOp) int {
		n := 0
		for _, op := range ops {
			n += len(m.runs)
			m.apply(&op)
		}
		return n
	}
	// a link each, to different addresses: each makes runs the next ones scan (review round 2)
	words := strings.Repeat("w ", 4000)
	var links strings.Builder
	for i := range 4000 {
		fmt.Fprintf(&links, "[w](https://x.co/%d) ", i)
	}
	m := liveFromMarkdown(words + "\n")
	if n := scanned(m, splitSpans(replaceOps(m, parseLiveMD(links.String()+"\n"), newOpWriter()))); n > liveUpdateWork {
		t.Fatalf("4000 links: %d runs scanned", n)
	}
	if seen(m) != seen(liveFromMarkdown(links.String()+"\n")) {
		t.Fatal("4000 links: wrong document")
	}

	var a, b strings.Builder
	for i := range 1000 {
		p := fmt.Sprintf("p%d %s\n\n", i, strings.Repeat("`a`b", 50))
		a.WriteString(p)
		if i%4 == 0 {
			p = strings.ReplaceAll(p, "b", "c")
		}
		b.WriteString(p)
	}
	// inserts inside one long run: each splits it, copying its rest, here and in every open page (review round 6)
	long := strings.Repeat("x", 250000)
	edited := []rune(long)
	for i := 200; i > 0; i-- {
		edited = slices.Insert(edited, i*10, '!')
	}
	m = liveFromMarkdown("```\n" + long + "\n```\n")
	copied := 0
	for _, op := range splitSpans(replaceOps(m, parseLiveMD("```\n"+string(edited)+"\n```\n"), newOpWriter())) {
		if a, ok := parseLID(op.After); ok && op.Op == "ins" {
			if i, off := m.find(a); i >= 0 {
				copied += m.runs[i].n() - off - 1
			}
		}
		m.apply(&op)
	}
	if copied > liveUpdateWork {
		t.Fatalf("200 inserts in a long run: %d characters copied", copied)
	}
	if seen(m) != seen(liveFromMarkdown("```\n"+string(edited)+"\n```\n")) {
		t.Fatal("200 inserts in a long run: wrong document")
	}

	// formats inside one long run: each cuts it, copying it, as inserts do (review round 8)
	var lw strings.Builder
	for i := range 100 {
		fmt.Fprintf(&lw, "[w](https://x.co/%d) ", i)
	}
	lx := strings.Repeat("x", 79800)
	m = liveFromMarkdown(strings.Repeat("w ", 100) + lx + "\n")
	copied = 0
	for _, op := range splitSpans(replaceOps(m, parseLiveMD(lw.String()+lx+"\n"), newOpWriter())) {
		for _, r := range m.runs { // the runs it cuts: after c, inside one
			in := func(s string, c int) bool { return r.b == nil && s == r.s && r.c <= c && c < r.c+r.n()-1 }
			cut := false
			if a, ok := parseLID(op.After); ok && op.Op == "ins" {
				cut = in(a.s, a.c)
			}
			for _, sp := range op.Spans {
				cut = cut || in(sp.s, sp.from-1) || in(sp.s, sp.to-1)
			}
			if cut {
				copied += r.n()
			}
		}
		m.apply(&op)
	}
	if copied > liveUpdateWork {
		t.Fatalf("100 links in a long run: %d characters copied", copied)
	}
	if seen(m) != seen(liveFromMarkdown(lw.String()+lx+"\n")) {
		t.Fatal("100 links in a long run: wrong document")
	}

	m = liveFromMarkdown(a.String())
	ops := splitSpans(replaceOps(m, parseLiveMD(b.String()), newOpWriter()))
	if len(ops)*len(m.runs) > liveUpdateWork {
		t.Fatalf("%d ops on %d runs", len(ops), len(m.runs))
	}
	for _, op := range ops {
		m.apply(&op)
	}
	if seen(m) != seen(liveFromMarkdown(b.String())) {
		t.Fatal("wrong document")
	}
}

// A long changed stretch compared block by block counts its ops against the
// budget as it goes: past it the stretch is replaced whole, not the whole
// document, and a thread outside it stays (review round 6).
func TestLiveReplaceOpsPerBlockBudget(t *testing.T) {
	var a, b strings.Builder
	for i := range 3000 {
		p := fmt.Sprintf("para %d has **bold** and *it* words here\n\n", i)
		a.WriteString(p)
		if i >= 1000 && i < 1800 {
			p = strings.Replace(p, "here", "there", 1)
		}
		b.WriteString(p)
	}
	m := liveFromMarkdown(a.String())
	ids, _ := chars(m)
	for _, op := range splitSpans(replaceOps(m, parseLiveMD(b.String()), newOpWriter())) {
		m.apply(&op)
	}
	if q, _ := m.span(ids[0], ids[5]); q != "para 0" {
		t.Fatalf("a thread on the first paragraph is on %q", q)
	}
	if seen(m) != seen(liveFromMarkdown(b.String())) {
		t.Fatal("wrong document")
	}
}
