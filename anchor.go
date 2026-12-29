package main

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf8"
)

// A comment is written on some words of one version of a document and read
// on later ones. This file carries a span of one version's markdown into the
// next version's. docs/src/internals/comments.md explains the model; in short:
//
// Agents write whole versions (edit, rewrite), so how one version became the
// next is worked out by a diff (diffSource). That is done once per version and
// kept (the deltas table), and from then on it is part of the history. A
// thread's span goes through those deltas one version at a time. Where it
// lands depends only on the history, not on when or from which version it is
// read. Nothing searches for text: a span goes where its text went, or is
// gone.

// change: old[O0:O1] became new[N0:N1]. A position inside it goes to C0..C1,
// the new text that took its place; C0 == C1 means none did and the text is
// gone. The texts are equal between two changes.
type change struct{ O0, O1, N0, N1, C0, C1 int }

// move: the block old[O0:O1] is new[N0:N1], in its old place or elsewhere,
// and In says how its words changed (positions relative to O0 and N0).
type move struct {
	O0, O1, N0, N1 int
	In             []change
}

// delta: how one version's source became the next one's. H covers the whole
// texts; a position in a block of M goes with the block instead.
type delta struct {
	H []change `json:"h,omitempty"`
	M []move   `json:"m,omitempty"`
}

// shift carries position p through changes h. A span's start sticks to the
// text after it, and its end (end) to the text before it, so text inserted at
// either edge stays outside the span.
func shift(h []change, p int, end bool) int {
	d := 0 // how much longer the new text is than the old, before p
	for _, c := range h {
		switch { // an insertion at p is before a start, after an end
		case p < c.O0 || p == c.O0 && end:
			return p + d
		case p > c.O1 || p == c.O1 && !end:
			d += (c.N1 - c.N0) - (c.O1 - c.O0)
		default: // in text that changed
			if end {
				return c.C1
			}
			return c.C0
		}
	}
	return p + d
}

// pos carries a position through the delta, and says which move took it (-1: none).
func (d *delta) pos(p int, end bool) (int, int) {
	for i, m := range d.M {
		if m.O0 < p && p < m.O1 || !end && p == m.O0 && m.O0 < m.O1 || end && p == m.O1 && m.O0 < m.O1 {
			return m.N0 + shift(m.In, p-m.O0, end), i
		}
	}
	return shift(d.H, p, end), -1
}

// span carries the span a..b through the delta. a == b afterwards: its text is gone.
func (d *delta) span(a, b int) (int, int) {
	if a == b {
		p, _ := d.pos(a, true)
		return p, p
	}
	s, ms := d.pos(a, false)
	e, me := d.pos(b, true)
	if ms != me { // one end went with a block that moved and the other did not: keep the part in the block
		if ms >= 0 {
			m := d.M[ms]
			e = m.N0 + shift(m.In, m.O1-m.O0, true)
		} else {
			m := d.M[me]
			s = m.N0 + shift(m.In, 0, false)
		}
	}
	return s, max(s, e)
}

// ---- working out a delta ----

// tok is a piece of text: what it says, t[s:w], and the space after it, t[w:e].
// Pieces tile their text, and two are the same when what they say is.
type tok struct{ s, w, e int }

// units splits text into blocks: runs of non-blank lines (a paragraph, a
// list, a table), each with the blank lines after it.
func units(t string) []tok {
	var out []tok
	cur, text, gap := tok{}, false, false // gap: a blank line after cur's text
	for i := 0; i < len(t); {
		e := len(t)
		if k := strings.IndexByte(t[i:], '\n'); k >= 0 {
			e = i + k + 1
		}
		if strings.TrimSpace(t[i:e]) == "" {
			gap = text
		} else {
			if gap {
				cur.e = i
				out = append(out, cur)
				cur, gap = tok{s: i}, false
			}
			cur.w, text = i+len(strings.TrimRight(t[i:e], "\r\n")), true
		}
		i = e
	}
	if len(t) > 0 {
		cur.e = len(t)
		out = append(out, cur)
	}
	return out
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// words splits text into words, each with the space after it.
func words(t string) []tok {
	var out []tok
	for i := 0; i < len(t); {
		s := i
		for i < len(t) && !isSpaceByte(t[i]) {
			i++
		}
		w := i
		for i < len(t) && isSpaceByte(t[i]) {
			i++
		}
		out = append(out, tok{s, w, i})
	}
	return out
}

// script is the shortest edit script between two lists of pieces, or false
// when it would take more than max steps.
func script(a string, ta []tok, b string, tb []tok, max int) ([]byte, bool) {
	ids := map[string]int{}
	id := func(t string, ts []tok) []int {
		out := make([]int, len(ts))
		for i, x := range ts {
			k := t[x.s:x.w]
			if _, ok := ids[k]; !ok {
				ids[k] = len(ids)
			}
			out[i] = ids[k]
		}
		return out
	}
	return myers(id(a, ta), id(b, tb), max)
}

// addChange appends the change of a[o0:o1] into b[n0:n1], less what both
// share at either end (cut at whole characters); its new text replaces it.
func addChange(h []change, a, b string, o0, o1, n0, n1 int) []change {
	for o0 < o1 && n0 < n1 && a[o0] == b[n0] {
		o0, n0 = o0+1, n0+1
	}
	for o0 < len(a) && !utf8.RuneStart(a[o0]) {
		o0, n0 = o0-1, n0-1
	}
	for o1 > o0 && n1 > n0 && a[o1-1] == b[n1-1] {
		o1, n1 = o1-1, n1-1
	}
	for o1 < len(a) && !utf8.RuneStart(a[o1]) {
		o1, n1 = o1+1, n1+1
	}
	if o0 == o1 && n0 == n1 {
		return h
	}
	return append(h, change{o0, o1, n0, n1, n0, n1})
}

// wordDiff: how a became b, word by word. A word kept keeps its place even
// if the space around it changed; words that changed are replaced by the
// words that took their place.
func wordDiff(a, b string) []change {
	ta, tb := words(a), words(b)
	sc, ok := script(a, ta, b, tb, 1000)
	if !ok {
		return addChange(nil, a, b, 0, len(a), 0, len(b))
	}
	var h []change
	i, j, o0, n0 := 0, 0, 0, 0 // pieces of a and b; where the change being gathered starts
	for _, op := range sc {
		switch op {
		case '=':
			h = addChange(h, a, b, o0, ta[i].s, n0, tb[j].s)
			h = addChange(h, a, b, ta[i].w, ta[i].e, tb[j].w, tb[j].e)
			o0, n0 = ta[i].e, tb[j].e
			i, j = i+1, j+1
		case '-':
			i++
		case '+':
			j++
		}
	}
	return addChange(h, a, b, o0, len(a), n0, len(b))
}

const (
	minMove   = 16  // bytes of text a block needs to be followed to another place
	minShared = 0.5 // of its words a block keeps to still be the same block
)

// diffSource works out how text a became text b, in two steps:
//
//  1. Block by block: blocks equal in both texts, in order, are kept (Myers'
//     diff over blocks).
//  2. Each block that went is paired with one that came if they share at
//     least half their words (Dice's coefficient). The pair is the same
//     block, changed in place or moved; best pairs first. A pair is diffed
//     word by word, so its words keep their places. Blocks shorter than
//     minMove pair only in place, never across the document.
//
// What is left unpaired was replaced as a whole: a position in it goes to the
// unpaired new text of the same change, if there is any.
func diffSource(a, b string) delta {
	ua, ub := units(a), units(b)
	sc, ok := script(a, ua, b, ub, 1000) // ponytail: Myers keeps d² ints (8 MB here); a linear-space diff if bigger rewrites must be followed
	if !ok {
		sc = append(bytes.Repeat([]byte{'-'}, len(ua)), bytes.Repeat([]byte{'+'}, len(ub))...)
	}
	// the blocks that went and came, and the change (h) each is part of
	type blk struct {
		t    tok
		h    int
		used bool
	}
	var gone, came []blk
	for k, h, i, j := 0, -1, 0, 0; k < len(sc); k++ {
		if sc[k] != '=' && (k == 0 || sc[k-1] == '=') {
			h++
		}
		switch sc[k] {
		case '=':
			i, j = i+1, j+1
		case '-':
			gone = append(gone, blk{t: ua[i], h: h})
			i++
		case '+':
			came = append(came, blk{t: ub[j], h: h})
			j++
		}
	}

	// pair them: candidates, best first, each block used once
	type cand struct {
		g, c  int
		score float64
		same  bool
	}
	var cs []cand
	bag := func(t string) map[string]int {
		m := map[string]int{}
		for _, w := range strings.Fields(t) {
			m[w]++
		}
		return m
	}
	var gb, cb []map[string]int
	for _, g := range gone {
		gb = append(gb, bag(a[g.t.s:g.t.w]))
	}
	for _, c := range came {
		cb = append(cb, bag(b[c.t.s:c.t.w]))
	}
	exactOnly := len(gone)*len(came) > 250000 // ponytail: quadratic pairing; past this, moved blocks must be unchanged to be followed
	for gi, g := range gone {
		for ci, c := range came {
			same := g.h == c.h
			went, cameText := a[g.t.s:g.t.w], b[c.t.s:c.t.w]
			if !same && (len(strings.TrimSpace(went)) < minMove || len(strings.TrimSpace(cameText)) < minMove) {
				continue
			}
			var score float64
			switch {
			case went == cameText:
				score = 1
			case exactOnly:
				continue
			default:
				score = dice(gb[gi], cb[ci])
			}
			if score >= minShared {
				cs = append(cs, cand{gi, ci, score, same})
			}
		}
	}
	sort.SliceStable(cs, func(x, y int) bool {
		p, q := cs[x], cs[y]
		if p.score != q.score {
			return p.score > q.score
		}
		if p.same != q.same {
			return p.same
		}
		if p.g != q.g {
			return p.g < q.g
		}
		return p.c < q.c
	})
	var d delta
	for _, x := range cs {
		g, c := &gone[x.g], &came[x.c]
		if g.used || c.used {
			continue
		}
		g.used, c.used = true, true
		d.M = append(d.M, move{g.t.s, g.t.e, c.t.s, c.t.e, wordDiff(a[g.t.s:g.t.e], b[c.t.s:c.t.e])})
	}
	sort.Slice(d.M, func(x, y int) bool { return d.M[x].O0 < d.M[y].O0 })

	// the changes, in order
	at := func(u []tok, i, n int) int {
		if i < len(u) {
			return u[i].s
		}
		return n
	}
	for k, i, j, ci := 0, 0, 0, 0; k < len(sc); {
		if sc[k] == '=' { // a block kept; the blank lines after it may differ
			d.H = addChange(d.H, a, b, ua[i].w, ua[i].e, ub[j].w, ub[j].e)
			i, j, k = i+1, j+1, k+1
			continue
		}
		o0, n0, c0, c1 := at(ua, i, len(a)), at(ub, j, len(b)), -1, -1
		for ; k < len(sc) && sc[k] != '='; k++ {
			if sc[k] == '-' {
				i++
				continue
			}
			if !came[ci].used { // new text not paired with anything replaced the rest: its first run
				if c0 < 0 {
					c0, c1 = ub[j].s, ub[j].e
				} else if c1 == ub[j].s {
					c1 = ub[j].e
				}
			}
			j, ci = j+1, ci+1
		}
		if c0 < 0 {
			c0, c1 = n0, n0
		}
		d.H = append(d.H, change{o0, at(ua, i, len(a)), n0, at(ub, j, len(b)), c0, c1})
	}
	return d
}

// dice is how much two bags of words share, from 0 to 1.
func dice(a, b map[string]int) float64 {
	na, nb, common := 0, 0, 0
	for w, n := range a {
		na += n
		common += min(n, b[w])
	}
	for _, n := range b {
		nb += n
	}
	if na+nb == 0 {
		return 0
	}
	return 2 * float64(common) / float64(na+nb)
}

// myers is the shortest edit script from a to b ('=', '-', '+' per step,
// Myers' O(ND) algorithm), or false when it takes more than max edits.
func myers(a, b []int, max int) ([]byte, bool) {
	n, m := len(a), len(b)
	off := n + m + 1
	v := make([]int, 2*off+1)
	var trace [][]int // v[k] for k in -d-1..d+1, before step d
	for d := 0; d <= n+m; d++ {
		if d > max {
			return nil, false
		}
		trace = append(trace, append([]int(nil), v[off-d-1:off+d+2]...))
		for k := -d; k <= d; k += 2 {
			x := v[off+k-1] + 1
			if k == -d || k != d && v[off+k-1] < v[off+k+1] {
				x = v[off+k+1]
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			v[off+k] = x
			if x >= n && y >= m {
				return backtrack(trace, n, m), true
			}
		}
	}
	return nil, false // not reached
}

func backtrack(trace [][]int, x, y int) []byte {
	var rev []byte
	for d := len(trace) - 1; d >= 0; d-- {
		v := func(k int) int { return trace[d][k+d+1] }
		k := x - y
		pk := k - 1
		if k == -d || k != d && v(k-1) < v(k+1) {
			pk = k + 1
		}
		px := v(pk)
		py := px - pk
		for x > px && y > py {
			rev = append(rev, '=')
			x, y = x-1, y-1
		}
		if d > 0 {
			if x == px {
				rev = append(rev, '+')
			} else {
				rev = append(rev, '-')
			}
		}
		x, y = px, py
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}
