package main

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Turning a live document into new markdown (rewrite, restore) by changing
// only what differs: words that stay keep their ids, so comments on them
// stay on them, and people typing elsewhere are not disturbed. Blocks are
// compared first, as whole blocks; then the items of each changed stretch,
// one by one. Past the limits below a stretch is replaced whole.

const (
	diffBlockD    = 500     // most block differences the block diff looks for
	diffBlockSize = 20000   // most blocks it compares
	diffItemD     = 500     // most item differences in one changed stretch
	diffItemSize  = 20000   // most items of one changed stretch it compares
	diffWork      = 4000000 // item comparisons in all, roughly, and 4 per int of the diffs' traces: then the rest is replaced whole
	diffMinRun    = 4       // fewer characters in a row that old and new text share are chance, not the same words
)

// ditem is a visible item: a block marker (b, attrs as stored) or a character (ch, marks as stored).
type ditem struct {
	id    lid
	b     map[string]any
	ch    rune
	m     map[string]any
	block int // the block it is in
}

// blockKey writes a block for comparing it whole: its attributes, then its
// characters, with their marks where they change (after a NUL, which text
// never holds), so a key is no longer than the block's markdown, about.
type blockKey struct {
	strings.Builder
	m    map[string]any
	text bool
}

func (k *blockKey) start(attrs map[string]any) {
	k.Reset()
	canon(k, attrs)
	k.text = false
}

func (k *blockKey) char(ch rune, m map[string]any) {
	if !k.text || !sameMarks(k.m, m) {
		k.WriteByte(0)
		canon(k, m)
		k.m, k.text = m, true
	}
	k.WriteRune(ch)
}

// replaceOps turns m's visible document into bs, keeping what stays: first
// the words of threads (their first and last characters) that bs holds once.
func replaceOps(m *LModel, bs []pblock, w *opWriter, threads ...[2]lid) []LOp {
	no, nn := 0, len(bs) // items, counted first: a slice grown by appends allocates about 5 times its size
	for _, r := range m.runs {
		if !r.d {
			no += r.n()
		}
	}
	for _, b := range bs {
		for _, s := range b.segs {
			nn += utf8.RuneCountInString(s.T)
		}
	}
	old := make([]ditem, 0, no)
	var okeys []string
	var key blockKey
	for _, r := range m.runs {
		if r.d {
			continue
		}
		if r.b != nil {
			if len(old) > 0 {
				okeys = append(okeys, key.String())
			}
			key.start(r.b)
			old = append(old, ditem{id: lid{r.s, r.c}, b: r.b, block: len(okeys)})
			continue
		}
		for k, ch := range r.t {
			key.char(ch, r.m)
			old = append(old, ditem{id: lid{r.s, r.c + k}, ch: ch, m: r.m, block: len(okeys)})
		}
	}
	okeys = append(okeys, key.String())
	nw := make([]ditem, 0, nn)
	nkeys := make([]string, len(bs))
	for i, b := range bs {
		key.start(b.attrs)
		nw = append(nw, ditem{b: b.attrs, block: i})
		for _, s := range b.segs {
			for _, ch := range s.T {
				key.char(ch, s.M)
				nw = append(nw, ditem{ch: ch, m: s.M, block: i})
			}
		}
		nkeys[i] = key.String()
	}
	// where each block starts in old and nw
	ostart, nstart := starts(old, len(okeys)), starts(nw, len(bs))

	// blocks alike in both, in order
	np, nq := len(okeys), len(bs)
	p := 0
	for p < np && p < nq && okeys[p] == nkeys[p] {
		p++
	}
	s := 0
	for s < np-p && s < nq-p && okeys[np-1-s] == nkeys[nq-1-s] {
		s++
	}
	var kept, mid [][2]int
	if np-p-s+nq-p-s <= diffBlockSize {
		mid, _, _ = lcs(np-p-s, nq-p-s, func(i, j int) bool { return okeys[p+i] == nkeys[p+j] }, diffBlockD)
	}
	for i := range p {
		kept = append(kept, [2]int{i, i})
	}
	for _, q := range mid {
		kept = append(kept, [2]int{p + q[0], p + q[1]})
	}
	for i := s; i > 0; i-- {
		kept = append(kept, [2]int{np - i, nq - i})
	}
	kept = append(kept, [2]int{np, nq}) // the end
	// applying each op scans the runs, here and in every open page: as many
	// as an agent's update may make, checked below; inserts get half (the
	// runs grow, and deletes and formats come after)
	d := differ{w: w, fmts: map[fkey]*fgroup{}, last: map[string]*fgroup{}, work: diffWork, budget: liveUpdateWork / (len(m.runs) + 1) / 2, threads: threads}
	if len(threads) > 0 {
		d.at = make(map[lid]int, len(old))
		for i := range old {
			d.at[old[i].id] = i
		}
	}
	// blocks kept side by side, where the old blocks on one side of them and
	// the new ones on the other keep more of each other than the blocks
	// have, and than each side keeps of itself, were moved across them, or
	// they across them: they are compared with them, so a short block (a
	// "---", or two) moved across a paragraph doesn't cost the paragraph its
	// ids, and its threads (review rounds 16, 18, 19); a paragraph added
	// before a block and another removed after it leave it kept (round 17)
	// It has a budget of its own, the stretches keep theirs (review round 20)
	alike := func(o, n []ditem) (k int) {
		if len(o) > 0 && len(n) > 0 {
			for _, q := range d.align(o, n) {
				if o[q[0]].b == nil {
					k++
				}
			}
		}
		return k
	}
	text := func(items []ditem) (k int) {
		for _, it := range items {
			if it.b == nil {
				k++
			}
		}
		return k
	}
	work := d.work
	for k := 0; k+1 < len(kept); {
		e := k // kept[k:e+1] are side by side in both
		for e+2 < len(kept) && kept[e+1] == [2]int{kept[e][0] + 1, kept[e][1] + 1} {
			e++
		}
		a, c, z, b := [2]int{-1, -1}, kept[k], kept[e], kept[e+1] // the first is after a block before all
		if k > 0 {
			a = kept[k-1]
		}
		ob, nb := old[ostart[a[0]+1]:ostart[c[0]]], nw[nstart[a[1]+1]:nstart[c[1]]] // before them
		oa, na := old[ostart[z[0]+1]:ostart[b[0]]], nw[nstart[z[1]+1]:nstart[b[1]]] // after them
		// what crossing could keep at most, and what staying keeps
		if most, stay := min(text(ob), text(na))+min(text(oa), text(nb)), ostart[z[0]+1]-ostart[c[0]]-(e-k+1); most > stay &&
			alike(ob, na)+alike(oa, nb) > stay+alike(ob, nb)+alike(oa, na) {
			kept = slices.Delete(kept, k, e+1)
			continue
		}
		k = e + 1
	}
	d.work = work
	// an open thread's words once in all the old text and once in all the
	// new, in blocks not kept: the blocks kept across them go, so they are
	// compared with them, and a moved paragraph keeps its threads whatever
	// else changed (two paragraphs swapped, review rounds 19, 20). Threads on
	// kept blocks stay first, then the longest; one across those is left
	if len(threads) > 0 {
		type place struct{ o1, o2, n1, n2, l int } // a thread's first and last blocks, old and new
		on := map[int]int{}
		for _, q := range kept {
			on[q[0]] = q[1]
		}
		var took, more []place
		var os, ns string
		work := diffWork // its own: the stretches' search for threads has d.work
		for _, t := range threads {
			a, ok := d.at[t[0]]
			b, ok2 := d.at[t[1]]
			if !ok || !ok2 || b < a {
				continue
			}
			ja, ka := on[old[a].block]
			jb, kb := on[old[b].block]
			if ka && kb {
				took = append(took, place{old[a].block, old[b].block, ja, jb, b - a + 1})
				continue
			}
			if os == "" {
				os, ns = itemStr(old), itemStr(nw)
			}
			if work -= len(os) + len(ns) + b - a + 1; work <= 0 {
				break
			}
			if pa, pb, j, ok := d.placeIn(old, os, ns, a, b, &work); ok {
				more = append(more, place{old[pa].block, old[pb].block, nw[j].block, nw[j+pb-pa].block, pb - pa + 1})
			}
		}
		apart := func(p [2]int, f place) bool { // p is before f, or after it, in both; or its one block in both
			return p[0] < f.o1 && p[1] < f.n1 || p[0] > f.o2 && p[1] > f.n2 || f.o1 == f.o2 && f.n1 == f.n2 && p == [2]int{f.o1, f.n1}
		}
		slices.SortStableFunc(more, func(x, y place) int { return y.l - x.l })
		for _, f := range more {
			if slices.ContainsFunc(took, func(g place) bool { return !apart([2]int{g.o1, g.n1}, f) || !apart([2]int{g.o2, g.n2}, f) }) {
				continue
			}
			took = append(took, f)
			kept = slices.DeleteFunc(kept, func(p [2]int) bool { return p != [2]int{np, nq} && !apart(p, f) })
		}
	}
	// the root's marker stays, as the first new block's; the stretches
	// between blocks alike in both are diffed. A root's marker is not part
	// of its block there: the other block's marker is in the stretch before
	d.pair(&old[0], &nw[0])
	after, oe, ne := old[0].id, 1, 1
	for _, q := range kept {
		i, j, root := q[0], q[1], 0
		if i == 0 || j == 0 {
			root = 1
		}
		after = d.stretch(old[oe:ostart[i]+root], nw[ne:nstart[j]+root], after)
		if i < np {
			if k := ostart[i+1] - 1; k >= ostart[i]+root { // its last item, unless it has none here (an empty root)
				after = old[k].id
			}
			oe, ne = ostart[i+1], nstart[j+1]
		}
	}
	if ops, ok := d.ops(m); ok {
		return ops
	}
	return replaceAllOps(m, bs, w) // ponytail: then nothing is kept; diff fewer stretches if big rewrites of big documents should keep threads
}

// diffBlocks turns m's blocks bs[i:j] into add as a rewrite does, keeping
// what stays, ts' threads' words first; its work comes from ts, shared by an
// update's steps. Not ok if the ops cost more than an update may.
func diffBlocks(m *LModel, bs []lblock, i, j int, add []pblock, w *opWriter, ts *threadSet) ([]LOp, bool) {
	if len(add) == 0 {
		return nil, false
	}
	var o, n []ditem
	for _, b := range bs[i:j] {
		o = append(o, ditem{id: b.id, b: b.raw})
		for _, c := range b.chars {
			o = append(o, ditem{id: c.id, ch: c.ch, m: c.raw})
		}
	}
	for _, b := range add {
		n = append(n, ditem{b: b.attrs})
		for _, s := range b.segs {
			for _, ch := range s.T {
				n = append(n, ditem{ch: ch, m: s.M})
			}
		}
	}
	d := differ{w: w, fmts: map[fkey]*fgroup{}, last: map[string]*fgroup{}, work: diffWork, budget: liveUpdateWork / (len(m.runs) + 1) / 2}
	if ts != nil {
		d.threads, d.work = ts.ends, ts.work
	}
	if len(d.threads) > 0 {
		d.at = make(map[lid]int, len(o))
		for k := range o {
			d.at[o[k].id] = k
		}
	}
	if i == 0 { // the root's marker stays, as the first new block's
		d.pair(&o[0], &n[0])
		d.stretch(o[1:], n[1:], o[0].id)
	} else {
		d.stretch(o, n, lastItem(bs, i-1))
	}
	if ts != nil {
		ts.work = d.work
	}
	return d.ops(m)
}

// ops is what d made (none if nothing changed): not ok if applying it costs
// more than an update may.
func (d *differ) ops(m *LModel) ([]LOp, bool) {
	ops := d.ins
	if len(d.dead) > 0 {
		ops = append(ops, LOp{Op: "del", Spans: spansOf(d.dead)})
	}
	for _, g := range d.order {
		op := g.op
		op.Spans = spansOf(g.ids)
		ops = append(ops, op)
	}
	ops = splitSpans(append(ops, d.sets...))
	// each op scans the runs as they are then: the ones before, and what the ops before it split or added
	// and one that cuts a run, inserting in it or at its spans' ends, copies
	// it (in every open page too): its text then, at most, once per op
	type seg struct{ c, n, op int }
	by := map[string][]*seg{} // a session's runs, in order
	for _, r := range m.runs {
		if r.b == nil {
			by[r.s] = append(by[r.s], &seg{r.c, r.n(), -1})
		}
	}
	for _, l := range by {
		slices.SortFunc(l, func(a, b *seg) int { return a.c - b.c })
	}
	runs, cost := len(m.runs), 0
	cut := func(k int, s string, c int) { // op k cuts after s.c
		l := by[s]
		i, _ := slices.BinarySearchFunc(l, c, func(p *seg, c int) int { return p.c + p.n - 1 - c })
		if i < len(l) && l[i].c <= c && c < l[i].c+l[i].n-1 && l[i].op != k {
			l[i].op = k
			cost += l[i].n
		}
	}
	for k, op := range ops {
		cost += runs
		runs += len(op.Items) + 1 + 2*len(op.Spans)
		if a, ok := parseLID(op.After); ok && op.Op == "ins" {
			cut(k, a.s, a.c)
		}
		for _, sp := range op.Spans {
			cut(k, sp.s, sp.from-1)
			cut(k, sp.s, sp.to-1)
		}
	}
	return ops, cost <= liveUpdateWork
}

// starts returns where each of n blocks starts in items, and len(items) at [n].
func starts(items []ditem, n int) []int {
	out := make([]int, n+1)
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].b != nil {
			out[items[i].block] = i
		}
	}
	out[n] = len(items)
	return out
}

type differ struct {
	w       *opWriter
	ins     []LOp
	dead    []lid
	sets    []LOp
	fmts    map[fkey]*fgroup
	last    map[string]*fgroup // by mark: the last group, likely the next character's too
	order   []*fgroup
	work    int
	budget  int // ops
	pending int // runs kept in the blocks of a stretch before this one, not inserted yet
	threads [][2]lid
	at      map[lid]int // the old items' places, with threads
	out     [2]rune     // the characters around the stretch being compared, in old and new alike (0: none, or a block)
}

// fkey is a format op: a mark and its value (true, or a link's address).
type fkey struct {
	mark string
	val  any
}

// fgroup is a format op and the characters it is on.
type fgroup struct {
	op  LOp
	ids []lid
}

// pair keeps old item o as new item n: a marker takes n's attributes, a character n's marks.
func (d *differ) pair(o, n *ditem) {
	if o.b != nil {
		if canonStr(o.b) != canonStr(n.b) {
			d.sets = append(d.sets, LOp{Op: "set", ID: o.id.String(), Attrs: attrPatch(o.b, n.b)})
		}
		return
	}
	if sameMarks(o.m, n.m) {
		return
	}
	for k, v := range n.m {
		if w, ok := o.m[k]; !ok || w != v {
			d.format(k, v, o.id)
		}
	}
	for k := range o.m {
		if _, ok := n.m[k]; !ok {
			d.format(k, nil, o.id)
		}
	}
}

func (d *differ) format(mark string, val any, id lid) {
	g := d.last[mark]
	if g == nil || g.op.Val != val { // the same link is the same string: compared at once
		k := fkey{mark, val}
		if g = d.fmts[k]; g == nil {
			g = &fgroup{op: LOp{Op: "fmt", Mark: mark, Val: val}}
			d.fmts[k] = g
			d.order = append(d.order, g)
		}
		d.last[mark] = g
	}
	g.ids = append(g.ids, id)
}

// stretch turns the old items o into the new items n, inserting after after;
// it returns the last item there now.
func (d *differ) stretch(o, n []ditem, after lid) lid {
	// a thread's words that n holds once, as they are: kept there, and what
	// is on either side of them compared on its own
	if i, j, l := d.anchor(o, n); l > 0 {
		out := d.out // the thread's words are around each side's stretch, in both
		d.out[1] = o[i].ch
		after = d.stretch(o[:i], n[:j], after)
		for k := range l {
			d.pair(&o[i+k], &n[j+k])
		}
		d.out = [2]rune{o[i+l-1].ch, out[1]}
		after = d.stretch(o[i+l:], n[j+l:], o[i+l-1].id)
		d.out = out
		return after
	}
	var pairs [][2]int
	// as many blocks in both: each is compared with its own (paragraphs edited
	// in place), unless the stretch compared whole keeps more (a changed
	// paragraph moved next to another)
	if co, cn := cuts(o), cuts(n); len(co) > 2 && len(co) == len(cn) && (o[0].b == nil) == (n[0].b == nil) {
		for k := 1; k < len(co); k++ {
			ps := d.align(o[co[k-1]:co[k]], n[cn[k-1]:cn[k]])
			d.pending += runsOf(ps) // the budget counts the blocks before
			for _, q := range ps {
				pairs = append(pairs, [2]int{co[k-1] + q[0], cn[k-1] + q[1]})
			}
		}
		d.pending = 0
		if ps := d.align(o, n); len(ps) > len(pairs) {
			pairs = ps
		}
	} else {
		pairs = d.align(o, n)
	}
	pairs = append(pairs, [2]int{len(o), len(n)})
	i, j := 0, 0
	for _, q := range pairs {
		if j < q[1] {
			after = d.insert(after, n[j:q[1]])
		}
		for ; i < q[0]; i++ {
			d.dead = append(d.dead, o[i].id)
		}
		if q[0] < len(o) {
			d.pair(&o[q[0]], &n[q[1]])
			after = o[q[0]].id
		}
		i, j = q[0]+1, q[1]+1
	}
	return after
}

// anchor finds the longest of the threads' words all in o that n holds once,
// as they are: o[i:i+l] is n[j:j+l]. A thread that goes on past either end
// of o keeps its words in o if n has them at that end. l is 0 if none is.
func (d *differ) anchor(o, n []ditem) (i, j, l int) {
	if len(d.threads) == 0 || len(o) == 0 || len(n) == 0 || d.work <= 0 {
		return 0, 0, 0
	}
	d.work -= len(d.threads) + len(o) + len(n)
	base, ns, os := d.at[o[0].id], "", ""
	for _, t := range d.threads {
		a, ok := d.at[t[0]]
		b, ok2 := d.at[t[1]]
		a, b = a-base, b-base
		inA, inB := ok && a >= 0 && a < len(o), ok2 && b >= 0 && b < len(o)
		if !inA && !inB {
			continue
		}
		if !inA { // it began before o
			a = 0
		}
		if !inB { // it goes on after o
			b = len(o) - 1
		}
		if b < a || b-a+1 <= l {
			continue
		}
		if ns == "" {
			ns, os = itemStr(n), itemStr(o)
		}
		if d.work -= len(ns) + len(os) + b - a + 1; d.work <= 0 { // the searches
			break
		}
		q := itemStr(o[a : b+1])
		switch {
		case !inA:
			if strings.HasPrefix(ns, q) {
				i, j, l = a, 0, b-a+1
			}
		case !inB:
			if strings.HasSuffix(ns, q) {
				i, j, l = a, len(n)-(b-a+1), b-a+1
			}
		default:
			if pa, pb, k, ok := d.placeIn(o, os, ns, a, b, &d.work); ok && pb-pa+1 > l {
				i, j, l = pa, k, pb-pa+1
			}
		}
	}
	return i, j, l
}

// placeIn finds the thread's words o[a:b+1] in the new text ns (n's), as
// they are, once there and in o's text os, as whole words if they are
// (with d.out around o, review round 19): o[pa:pb+1] is at n[j:]. If the
// words are not once, the text of the paragraph they are in may be: then
// that is kept, and they with it (review round 21).
func (d *differ) placeIn(o []ditem, os, ns string, a, b int, work *int) (pa, pb, j int, ok bool) {
	if j, ok = onceBoth(os, ns, itemStr(o[a:b+1]), a, edgeIn(o, a, d.out) && edgeIn(o, b+1, d.out), d.out, work); ok {
		return a, b, j, true
	}
	pa, pb = a, b
	for pa > 0 && o[pa-1].b == nil {
		pa--
	}
	for pb+1 < len(o) && o[pb+1].b == nil {
		pb++
	}
	if *work -= pb - pa + 1; *work < 0 || pa == a && pb == b {
		return 0, 0, 0, false
	}
	j, ok = onceBoth(os, ns, itemStr(o[pa:pb+1]), pa, edgeIn(o, pa, d.out) && edgeIn(o, pb+1, d.out), d.out, work)
	return pa, pb, j, ok
}

// itemStr is items' text, with a marker as a NUL, which text never holds.
func itemStr(items []ditem) string {
	var b strings.Builder
	for _, it := range items {
		if it.b != nil {
			b.WriteByte(0)
		} else {
			b.WriteRune(it.ch)
		}
	}
	return b.String()
}

// cuts is where items' blocks start: 0, each marker after it, and len(items).
func cuts(items []ditem) []int {
	c := []int{0}
	for i := 1; i < len(items); i++ {
		if items[i].b != nil {
			c = append(c, i)
		}
	}
	return append(c, len(items))
}

// align pairs the old items o with the new items n that stay, in order.
func (d *differ) align(o, n []ditem) [][2]int {
	eq := func(i, j int) bool {
		return (o[i].b != nil) == (n[j].b != nil) && (o[i].b != nil || o[i].ch == n[j].ch)
	}
	// alike at either end: kept without a diff (text added to the end of a long paragraph)
	p, s := 0, 0
	for p < len(o) && p < len(n) && eq(p, p) {
		p++
	}
	for s < len(o)-p && s < len(n)-p && eq(len(o)-1-s, len(n)-1-s) {
		s++
	}
	with := func(p, s int, mid [][2]int) [][2]int { // the pairs at both ends, and mid's between
		ps := make([][2]int, 0, p+len(mid)+s+1)
		for i := range p {
			ps = append(ps, [2]int{i, i})
		}
		for _, q := range mid {
			ps = append(ps, [2]int{p + q[0], p + q[1]})
		}
		for i := s; i > 0; i-- {
			ps = append(ps, [2]int{len(o) - i, len(n) - i})
		}
		return notChance(o, n, ps)
	}
	pairs := with(p, s, nil)
	// or the end first, if that keeps more, or the old text in fewer pieces
	// (words added before all of it: "Go" in "Get Go", "New York" in "New Jersey and New York")
	s2, p2 := 0, 0
	for s2 < len(o) && s2 < len(n) && eq(len(o)-1-s2, len(n)-1-s2) {
		s2++
	}
	for p2 < len(o)-s2 && p2 < len(n)-s2 && eq(p2, p2) {
		p2++
	}
	if ps := with(p2, s2, nil); s2 > s && (len(ps) > len(pairs) || len(ps) == len(pairs) && splits(o, ps) < splits(o, pairs)) {
		p, s, pairs = p2, s2, ps
	}
	// or all of the shorter text, where the longer holds it once ("Get ready and Go now" for
	// "Go", or the other way), if the ends keep less, or in pieces ("New Jersey, New York and
	// Old York" for "New York", or the other way)
	if len(pairs) < min(len(o), len(n)) || splits(o, pairs) > 0 {
		if ps := within(o, n); ps != nil && d.fits(ps) {
			return ps
		}
	}
	// or, where the ends meet in the shorter, the whole words around where they
	// do, if the longer holds them once between the ends ("from New York are"
	// for "from New Jersey, New York and Old York are", or the other way)
	if l := min(len(o), len(n)); p > 0 && s > 0 && p+s == l {
		short := o
		if len(n) < len(o) {
			short = n
		}
		a, b := p, p
		for a > 0 && short[a-1].b == nil && !isWord(short[a-1]) {
			a--
		}
		for a > 0 && isWord(short[a-1]) {
			a--
		}
		for b < l && short[b].b == nil && !isWord(short[b]) {
			b++
		}
		for b < l && isWord(short[b]) {
			b++
		}
		// those words stay, and the ends around them that aren't chance (a "." alone)
		if mid := within(o[a:len(o)-(l-b)], n[a:len(n)-(l-b)]); mid != nil {
			w := [2]int{a + mid[0][0], a + mid[0][1]}
			if ps := with(a, l-b, mid); slices.Contains(ps, w) && d.fits(ps) {
				return ps
			}
		}
	}
	if mo, mn := len(o)-p-s, len(n)-p-s; mo > 0 && mn > 0 && mo+mn <= diffItemSize && d.work > 0 {
		d.work -= (mo + mn) * diffItemD / 4
		mid, _, kept := lcs(mo, mn, func(i, j int) bool { return eq(p+i, p+j) }, diffItemD)
		d.work -= 4 * kept // its trace: at most diffWork/4 ints in all
		if ps := with(p, s, mid); d.fits(ps) {
			pairs = ps
		}
	}
	if !d.fits(pairs) {
		return nil // replaced whole
	}
	return pairs
}

// within pairs all of the shorter of o and n with where the longer holds it,
// after a first marker each starts with, if it does once: nil if not, or if
// that is chance (notChance).
func within(o, n []ditem) [][2]int {
	st := 0
	if len(o) > 0 && len(n) > 0 && o[0].b != nil && n[0].b != nil {
		st = 1
	}
	short, long, swap := o, n, false
	if len(n) < len(o) {
		short, long, swap = n, o, true
	}
	if len(short) <= st {
		return nil
	}
	ss, ls := itemStr(short[st:]), itemStr(long[st:])
	k := strings.Index(ls, ss)
	if k < 0 || k != strings.LastIndex(ls, ss) {
		return nil
	}
	k = st + utf8.RuneCountInString(ls[:k])
	ps := make([][2]int, 0, len(short))
	if st == 1 {
		ps = append(ps, [2]int{0, 0})
	}
	for i := st; i < len(short); i++ {
		if swap {
			ps = append(ps, [2]int{k + i - st, i})
		} else {
			ps = append(ps, [2]int{i, k + i - st})
		}
	}
	if ps = notChance(o, n, ps); len(ps) < len(short) {
		return nil
	}
	return ps
}

// fits: inserting around the runs of ps keeps to the budget (an insert each, about).
func (d *differ) fits(ps [][2]int) bool {
	return len(d.ins)+len(d.sets)+d.pending+runsOf(ps) < d.budget
}

// runsOf counts the runs of pairs in a row in the new text.
func runsOf(ps [][2]int) int {
	n := 0
	for k, q := range ps {
		if k == 0 || q[1] != ps[k-1][1]+1 {
			n++
		}
	}
	return n
}

// splits counts where characters kept one after the other are apart, in the old text or the new.
func splits(o []ditem, ps [][2]int) int {
	n := 0
	for k := 1; k < len(ps); k++ {
		if (ps[k][0] != ps[k-1][0]+1 || ps[k][1] != ps[k-1][1]+1) && o[ps[k][0]].b == nil && o[ps[k-1][0]].b == nil {
			n++
		}
	}
	return n
}

// isWord: a letter or a number (\p{L} or \p{N}, as the editor has it).
func isWord(it ditem) bool {
	return it.b == nil && wordRune(it.ch)
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// wordEdge: no word goes on across s[:k] and s[k:]; out is what is
// around s, its runes before and after it (0: none).
func wordEdge(s string, k int, out [2]rune) bool {
	a, b := out[0], out[1]
	if k > 0 {
		a, _ = utf8.DecodeLastRuneInString(s[:k])
	}
	if k < len(s) {
		b, _ = utf8.DecodeRuneInString(s[k:])
	}
	return !wordRune(a) || !wordRune(b)
}

// onceBoth says whether words q, at rune a of the old text os, are there
// only, and once in the new text ns, at rune j: as onceAt finds them. Words
// the old text has twice ("file" of "One file, two file") may be either one
// that the new text has (review round 16).
func onceBoth(os, ns, q string, a int, whole bool, out [2]rune, work *int) (j int, ok bool) {
	if k := onceAt(os, q, whole, out, work); k < 0 || utf8.RuneCountInString(os[:k]) != a {
		return 0, false
	}
	k := onceAt(ns, q, whole, out, work)
	return utf8.RuneCountInString(ns[:max(k, 0)]), k >= 0
}

// onceAt is where q is in s once, a byte offset, or -1: once as whole words
// if q was whole words where it was (whole), else once at all: a thread on
// "Paris" goes to "Visit Paris", not into "Parisian" (review round 15).
// out is what is around s (see wordEdge). Each match found is charged to work.
func onceAt(s, q string, whole bool, out [2]rune, work *int) int {
	at, n, wat, wn := -1, 0, -1, 0
	for i := 0; ; {
		k := strings.Index(s[i:], q)
		if k < 0 {
			break
		}
		k += i
		if *work -= len(q); *work < 0 || !whole && n > 0 {
			return -1
		}
		n, at = n+1, k
		if whole && wordEdge(s, k, out) && wordEdge(s, k+len(q), out) {
			wn, wat = wn+1, k
		}
		_, sz := utf8.DecodeRuneInString(s[k:])
		i = k + sz
	}
	if wn == 1 {
		return wat
	}
	if n == 1 {
		return at
	}
	return -1
}

// edgeIn: no word goes on across items[i-1] and items[i], with out the
// characters around items.
func edgeIn(items []ditem, i int, out [2]rune) bool {
	x, y := out[0], out[1]
	if i > 0 && items[i-1].b == nil {
		x = items[i-1].ch
	} else if i > 0 {
		x = 0
	}
	if i < len(items) && items[i].b == nil {
		y = items[i].ch
	} else if i < len(items) {
		y = 0
	}
	return !wordRune(x) || !wordRune(y)
}

// edge: no word goes on across items[i-1] and items[i].
func edge(items []ditem, i int) bool {
	return i == 0 || i == len(items) || !isWord(items[i-1]) || !isWord(items[i])
}

// notChance keeps of the pairs ps (of old items o, new ones n) more than
// chance: block markers, and characters alike in a row that are at least
// diffMinRun long, or all of an old block's text (a short list item, a word
// added to it), or whole words in both ("Go" between line breaks made
// spaces), not a letter or a "." that "Ship." and "Stop." share.
func notChance(o, n []ditem, ps [][2]int) [][2]int {
	out := ps[:0]
	for i := 0; i < len(ps); {
		if o[ps[i][0]].b != nil {
			out = append(out, ps[i])
			i++
			continue
		}
		j := i + 1
		for j < len(ps) && ps[j][0] == ps[j-1][0]+1 && ps[j][1] == ps[j-1][1]+1 && o[ps[j][0]].b == nil {
			j++
		}
		// o and n start after a block's marker or its last item, and end before a block's marker or at the end
		x, y, x2, y2 := ps[i][0], ps[j-1][0], ps[i][1], ps[j-1][1]
		words := edge(o, x) && edge(o, y+1) && edge(n, x2) && edge(n, y2+1) && slices.ContainsFunc(o[x:y+1], isWord)
		if j-i >= diffMinRun || (x == 0 || o[x-1].b != nil) && (y == len(o)-1 || o[y+1].b != nil) || words {
			out = append(out, ps[i:j]...)
		}
		i = j
	}
	return out
}

// insert writes items after after, and returns the last of them.
func (d *differ) insert(after lid, items []ditem) lid {
	var li []LItem
	var t strings.Builder
	var tm map[string]any
	flush := func() {
		if t.Len() > 0 {
			li = append(li, LItem{T: t.String(), M: tm})
			t.Reset()
		}
	}
	for _, it := range items {
		if it.b != nil {
			flush()
			li = append(li, LItem{B: it.b})
			continue
		}
		if t.Len() > 0 && !sameMarks(tm, it.m) {
			flush()
		}
		tm = it.m
		t.WriteRune(it.ch)
	}
	flush()
	d.ins = append(d.ins, d.w.ins(after, li)...)
	return lid{d.w.sess, d.w.next - 1}
}

func canonStr(a map[string]any) string {
	var b strings.Builder
	canon(&b, a)
	return b.String()
}

// lcs pairs items i of a list of n and j of a list of m that eq says are
// alike, in order, leaving out as few as can be (Myers' diff). ok is false
// past maxD differences, and pairs nil. kept: the ints its trace kept, about
// d² for d differences.
func lcs(n, m int, eq func(i, j int) bool, maxD int) (pairs [][2]int, ok bool, kept int) {
	maxD = min(maxD, n+m)
	off := maxD + 1
	v := make([]int, 2*maxD+3)
	var trace [][]int
	for d := 0; d <= maxD; d++ {
		// step d reads diagonals -d-1 to d+1 of the step before: only those are kept
		trace = append(trace, append([]int(nil), v[off-d-1:off+d+2]...))
		kept += 2*d + 3
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || k != d && v[off+k-1] < v[off+k+1] {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && eq(x, y) {
				x, y = x+1, y+1
			}
			v[off+k] = x
			if x >= n && y >= m {
				return lcsBack(trace, n, m), true, kept
			}
		}
	}
	return nil, false, kept
}

func lcsBack(trace [][]int, x, y int) [][2]int {
	var out [][2]int
	for d := len(trace) - 1; d > 0; d-- {
		v, off := trace[d], d+1 // diagonal k at v[off+k]
		k := x - y
		pk := k - 1
		if k == -d || k != d && v[off+k-1] < v[off+k+1] {
			pk = k + 1
		}
		px := v[off+pk]
		py := px - pk
		for x > px && y > py {
			x, y = x-1, y-1
			out = append(out, [2]int{x, y})
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		x, y = x-1, y-1
		out = append(out, [2]int{x, y})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
