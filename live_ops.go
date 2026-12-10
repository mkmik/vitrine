package main

// Live documents: operations the server writes itself, from markdown and
// from an agent's update calls (live.go).

import (
	"bufio"
	"fmt"
	"hash/fnv"
	"strings"
	"unicode/utf8"
)

// opWriter hands out ids for operations the server writes, from one fresh
// session per call.
type opWriter struct {
	sess string
	next int
}

// Sessions the server writes are 16 characters long, browsers' 10: only
// browsers' are tracked (owner, last seq), as only browsers resend.
const serverSessLen = 16

func newOpWriter() *opWriter { return &opWriter{sess: randID(10)} } // 16 characters

// ins inserts items after after: one operation, or a chain of them when
// there are more than one operation may add.
func (w *opWriter) ins(after lid, items []LItem) []LOp {
	var ops []LOp
	var cur []LItem
	n := 0
	flush := func() {
		if len(cur) > 0 {
			ops = append(ops, LOp{Op: "ins", ID: lid{w.sess, w.next}.String(), After: after.String(), Items: cur})
			w.next += n
			after = lid{w.sess, w.next - 1}
			cur, n = nil, 0
		}
	}
	for _, it := range items {
		if it.B != nil {
			if n == maxOpItems {
				flush()
			}
			cur, n = append(cur, it), n+1
			continue
		}
		for rs := []rune(it.T); len(rs) > 0; {
			if n == maxOpItems {
				flush()
			}
			k := min(len(rs), maxOpItems-n)
			cur, n, rs = append(cur, LItem{T: string(rs[:k]), M: it.M}), n+k, rs[k:]
		}
	}
	flush()
	return ops
}

// splitSpans splits deletes and formats that name more spans than one
// operation may into several.
func splitSpans(ops []LOp) []LOp {
	var out []LOp
	for _, op := range ops {
		for len(op.Spans) > maxOpSpans {
			part := op
			part.Spans = op.Spans[:maxOpSpans]
			out = append(out, part)
			op.Spans = op.Spans[maxOpSpans:]
		}
		out = append(out, op)
	}
	return out
}

// spansOf compresses ids into spans of consecutive counters.
func spansOf(ids []lid) []lspan {
	var out []lspan
	for _, id := range ids {
		if n := len(out); n > 0 && out[n-1].s == id.s && out[n-1].to == id.c {
			out[n-1].to++
			continue
		}
		out = append(out, lspan{id.s, id.c, id.c + 1})
	}
	return out
}

// attrPatch is what turns attributes a into b: changed keys, and nulls for removed ones.
func attrPatch(a, b map[string]any) map[string]any {
	p := map[string]any{}
	for k, v := range b {
		if w, ok := a[k]; !ok || w != v {
			p[k] = v
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			p[k] = nil
		}
	}
	return p
}

// replaceAllOps turns the whole document into bs.
func replaceAllOps(m *LModel, bs []pblock, w *opWriter) []LOp {
	var ops []LOp
	var dead []lid
	for _, b := range m.blocks() {
		if b.id != rootID {
			dead = append(dead, b.id)
		}
		for _, c := range b.chars {
			dead = append(dead, c.id)
		}
	}
	if len(dead) > 0 {
		ops = append(ops, LOp{Op: "del", Spans: spansOf(dead)})
	}
	root := m.runs[0].b
	if p := attrPatch(root, bs[0].attrs); len(p) > 0 {
		ops = append(ops, LOp{Op: "set", ID: rootID.String(), Attrs: p})
	}
	items := append(append([]LItem(nil), bs[0].segs...), pblockItems(bs[1:])...)
	if len(items) > 0 {
		ops = append(ops, w.ins(rootID, items)...)
	}
	return ops
}

// liveFromMarkdown is a new document holding md.
func liveFromMarkdown(md string) *LModel {
	m := newLModel()
	for _, op := range replaceAllOps(m, parseLiveMD(md), newOpWriter()) {
		m.apply(&op)
	}
	return m
}

// ---- agents' update operations ----

// UpdateOp is one step of an agent's update call.
type UpdateOp struct {
	Op       string         `json:"op"`               // insert | replace | delete | set | format
	Find     string         `json:"find,omitempty"`   // words in one block, as people see them
	Nth      int            `json:"nth,omitempty"`    // which match of find, from 1
	With     *string        `json:"with,omitempty"`   // replace find: the new words
	Block    string         `json:"block,omitempty"`  // a block id
	Blocks   []string       `json:"blocks,omitempty"` // block ids, for replace and delete
	Markdown *string        `json:"markdown,omitempty"`
	After    string         `json:"after,omitempty"`  // insert after this block
	Before   string         `json:"before,omitempty"` // insert before this block
	At       string         `json:"at,omitempty"`     // insert at "start" or "end"
	IfHash   string         `json:"if_hash,omitempty"`
	IfRev    *int           `json:"if_rev,omitempty"`
	Force    bool           `json:"force,omitempty"`
	Attrs    map[string]any `json:"attrs,omitempty"`
	Mark     string         `json:"mark,omitempty"`
	Value    any            `json:"value,omitempty"`
}

// blockHash identifies a block's content as people see it: its attributes,
// characters and marks (not its list number, which depends on others).
func blockHash(b *lblock) string {
	h := fnv.New32a()
	w := bufio.NewWriter(h)
	canon(w, b.at)
	for i, c := range b.chars {
		w.WriteRune(c.ch)
		marksOnce(w, i > 0 && sameMarks(b.chars[i-1].m, c.m), c.m)
	}
	w.Flush()
	return fmt.Sprintf("%08x", h.Sum32())
}

// blockAt finds a visible block by id.
func blockAt(bs []lblock, id string) (int, bool) {
	for i := range bs {
		if bs[i].id.String() == id {
			return i, true
		}
	}
	return -1, false
}

// lastItem is the id after which text added at the end of block i goes.
func lastItem(bs []lblock, i int) lid {
	if n := len(bs[i].chars); n > 0 {
		return bs[i].chars[n-1].id
	}
	return bs[i].id
}

// findText finds words in one block's text: the block, and the ids of the
// characters, for the nth match (1 = first). n == 0 wants exactly one match.
func findText(bs []lblock, s string, nth int) (int, []lid, error) {
	if s == "" {
		return 0, nil, oerr("invalid_argument", "find is empty")
	}
	want := []rune(s)
	type hit struct{ b, at int }
	var hits []hit
	for bi := range bs {
		t := bs[bi].findable()
		for at, off := 0, 0; ; { // at: runes before byte off
			i := strings.Index(t[off:], s)
			if i < 0 {
				break
			}
			at += utf8.RuneCountInString(t[off : off+i])
			hits = append(hits, hit{bi, at})
			_, w := utf8.DecodeRuneInString(t[off+i:])
			off, at = off+i+w, at+1 // overlapping matches count too
		}
	}
	if len(hits) == 0 {
		return 0, nil, &opError{Code: "find_none", Msg: fmt.Sprintf("%q is not in the document. find matches the words of one block as people see them, without markdown syntax; read the block again and quote it exactly.", s)}
	}
	if nth == 0 && len(hits) > 1 {
		return 0, nil, &opError{Code: "find_ambiguous", Msg: fmt.Sprintf("%q occurs %d times: quote more words, or pass nth (1 to %d)", s, len(hits), len(hits)), Data: map[string]any{"matches": len(hits)}}
	}
	if nth > len(hits) || nth < 0 {
		return 0, nil, &opError{Code: "find_none", Msg: fmt.Sprintf("%q occurs %d times, there is no match %d", s, len(hits), nth)}
	}
	h := hits[max(nth, 1)-1]
	ids := make([]lid, len(want))
	for k := range want {
		ids[k] = bs[h.b].chars[h.at+k].id
	}
	return h.b, ids, nil
}

// insertBlocksOps puts blocks before visible block i (i == len(bs): at the end).
func insertBlocksOps(bs []lblock, i int, add []pblock, w *opWriter) []LOp {
	if i > 0 {
		return w.ins(lastItem(bs, i-1), pblockItems(add))
	}
	// Before the first block: the root marker stays first, so it takes the
	// first new block's attributes and text, and the old first block's
	// attributes move to a new marker in front of its text.
	var ops []LOp
	root := bs[0]
	if p := attrPatch(root.raw, add[0].attrs); len(p) > 0 {
		ops = append(ops, LOp{Op: "set", ID: rootID.String(), Attrs: p})
	}
	items := append(append([]LItem(nil), add[0].segs...), pblockItems(add[1:])...)
	items = append(items, LItem{B: copyMap(root.raw)})
	ops = append(ops, w.ins(rootID, items)...)
	return ops
}

// deleteBlocksOps removes visible blocks [i, j). Removing the first block
// keeps the root marker: it takes the attributes of the block that is first
// afterwards, whose marker goes.
func deleteBlocksOps(bs []lblock, i, j int) []LOp {
	var dead []lid
	for k := i; k < j; k++ {
		if bs[k].id != rootID {
			dead = append(dead, bs[k].id)
		}
		for _, c := range bs[k].chars {
			dead = append(dead, c.id)
		}
	}
	var ops []LOp
	if i == 0 {
		next := map[string]any{"type": "p"}
		if j < len(bs) {
			next = bs[j].raw
			dead = append(dead, bs[j].id)
		}
		if p := attrPatch(bs[0].raw, next); len(p) > 0 {
			ops = append(ops, LOp{Op: "set", ID: rootID.String(), Attrs: p})
		}
	}
	if len(dead) > 0 {
		ops = append([]LOp{{Op: "del", Spans: spansOf(dead)}}, ops...)
	}
	return ops
}

// guard refuses a whole-block change unless the caller shows it read the
// block as it is now, or says to overwrite it. Placeholders need none.
func guard(u *UpdateOp, bs []lblock, i int, hashAt func(rev int, id string) (string, bool)) error {
	if bs[i].at["type"] == "pending" || u.Force {
		return nil
	}
	if u.IfHash == "" && u.IfRev == nil {
		return &opError{Code: "missing_guard", Msg: fmt.Sprintf("changing a whole block needs if_hash (its h from your read) or if_rev (the rev of that read), or force: true to overwrite it. Block %s now has h=%s.", bs[i].id, blockHash(&bs[i])),
			Data: map[string]any{"block": bs[i].id.String(), "h": blockHash(&bs[i])}}
	}
	now := blockHash(&bs[i])
	ok := u.IfHash == "" || u.IfHash == now
	if ok && u.IfRev != nil {
		then, found := hashAt(*u.IfRev, bs[i].id.String())
		ok = found && then == now
	}
	if !ok {
		return &opError{Code: "guard_mismatch", Msg: fmt.Sprintf("block %s changed since you read it (now h=%s). Someone else's edit wins: read it again and work from what it says now.", bs[i].id, now),
			Data: map[string]any{"block": bs[i].id.String(), "h": now, "markdown": blockMD(bs)[i]}}
	}
	return nil
}

// blockRange resolves block / blocks to a run of consecutive visible blocks.
func blockRange(u *UpdateOp, bs []lblock) (int, int, error) {
	ids := u.Blocks
	if u.Block != "" {
		ids = append([]string{u.Block}, ids...)
	}
	if len(ids) == 0 {
		return 0, 0, oerr("invalid_argument", "%s needs find, block or blocks", u.Op)
	}
	first := -1
	for k, id := range ids {
		if k > 0 && first+k < len(bs) && bs[first+k].id.String() == id {
			continue // the next one, as it should be: no search
		}
		i, ok := blockAt(bs, id)
		if !ok {
			return 0, 0, &opError{Code: "block_gone", Msg: fmt.Sprintf("no block %s: it was deleted, or the id is wrong. Read the document again.", id)}
		}
		if k > 0 {
			return 0, 0, oerr("invalid_argument", "blocks must be consecutive and in order")
		}
		first = i
	}
	return first, first + len(ids), nil
}

// planUpdate turns one update step into operations on m. hashAt gives a
// block's hash as of an earlier rev, for if_rev guards.
func planUpdate(m *LModel, u *UpdateOp, w *opWriter, hashAt func(rev int, id string) (string, bool)) ([]LOp, error) {
	bs := m.blocks()
	md := func() ([]pblock, error) {
		if u.Markdown == nil || strings.TrimSpace(*u.Markdown) == "" {
			return nil, oerr("invalid_argument", "%s needs markdown", u.Op)
		}
		return parseLiveMD(*u.Markdown), nil
	}
	switch u.Op {
	case "insert":
		add, err := md()
		if err != nil {
			return nil, err
		}
		i := len(bs)
		switch {
		case u.After != "":
			k, ok := blockAt(bs, u.After)
			if !ok {
				return nil, &opError{Code: "block_gone", Msg: "no block " + u.After}
			}
			i = k + 1
		case u.Before != "":
			k, ok := blockAt(bs, u.Before)
			if !ok {
				return nil, &opError{Code: "block_gone", Msg: "no block " + u.Before}
			}
			i = k
		case u.At == "start":
			i = 0
		case u.At == "end" || u.At == "":
		default:
			return nil, oerr("invalid_argument", `at is "start" or "end"`)
		}
		return insertBlocksOps(bs, i, add, w), nil
	case "replace", "delete":
		if u.Find != "" {
			_, ids, err := findText(bs, u.Find, u.Nth)
			if err != nil {
				return nil, err
			}
			ops := []LOp{{Op: "del", Spans: spansOf(ids)}}
			if u.Op == "replace" {
				if u.With == nil {
					return nil, oerr("invalid_argument", "replace with find needs with (the new words)")
				}
				if *u.With != "" {
					if err := checkText(*u.With); err != nil {
						return nil, oerr("invalid_argument", "with: %v", err)
					}
					// the new words take the marks of the first word they replace
					bi, _, _ := findText(bs, u.Find, u.Nth)
					var mk map[string]any
					for _, c := range bs[bi].chars {
						if c.id == ids[0] {
							mk = copyMap(c.m)
						}
					}
					txt := *u.With
					if bs[bi].at["type"] == "h" {
						txt = strings.ReplaceAll(txt, "\n", " ") // a heading is one line
					}
					ops = append(ops, w.ins(ids[len(ids)-1], []LItem{{T: txt, M: mk}})...)
				}
			} else if u.With != nil {
				return nil, oerr("invalid_argument", "delete takes no with")
			}
			return ops, nil
		}
		i, j, err := blockRange(u, bs)
		if err != nil {
			return nil, err
		}
		for k := i; k < j; k++ {
			if err := guard(u, bs, k, hashAt); err != nil {
				return nil, err
			}
		}
		if u.Op == "delete" {
			return deleteBlocksOps(bs, i, j), nil
		}
		add, err := md()
		if err != nil {
			return nil, err
		}
		if i == 0 { // the root marker can't go: it takes the first new block's place
			return replaceFirst(bs, j, add, w), nil
		}
		// the new blocks go in after the old ones, then the old ones go
		return append(w.ins(lastItem(bs, j-1), pblockItems(add)), deleteBlocksOps(bs, i, j)...), nil
	case "set":
		i, j, err := blockRange(u, bs)
		if err != nil {
			return nil, err
		}
		if len(u.Attrs) == 0 {
			return nil, oerr("invalid_argument", "set needs attrs")
		}
		var ops []LOp
		for k := i; k < j; k++ {
			op := LOp{Op: "set", ID: bs[k].id.String(), Attrs: copyMap(u.Attrs)}
			if err := op.validate(); err != nil {
				return nil, oerr("invalid_argument", "%v", err)
			}
			ops = append(ops, op)
			if u.Attrs["type"] == "h" { // a heading is one line: its line breaks become spaces, as the editor does
				for _, c := range bs[k].chars {
					if c.ch == '\n' {
						ops = append(ops, w.ins(c.id, []LItem{{T: " ", M: c.m}})...)
						ops = append(ops, LOp{Op: "del", Spans: spansOf([]lid{c.id})})
					}
				}
			}
		}
		return ops, nil
	case "format":
		if u.Value == nil {
			return nil, oerr("invalid_argument", "format needs value: true, a link's URL, or false to remove the mark")
		}
		var ids []lid
		if u.Find != "" {
			var err error
			if _, ids, err = findText(bs, u.Find, u.Nth); err != nil {
				return nil, err
			}
		} else {
			i, j, err := blockRange(u, bs)
			if err != nil {
				return nil, err
			}
			for k := i; k < j; k++ {
				for _, c := range bs[k].chars {
					ids = append(ids, c.id)
				}
			}
		}
		if len(ids) == 0 {
			return nil, oerr("invalid_argument", "nothing to format")
		}
		// validated once split (liveUpdate): a fragmented block has more spans than one op takes
		return []LOp{{Op: "fmt", Spans: spansOf(ids), Mark: u.Mark, Val: u.Value}}, nil
	}
	return nil, oerr("invalid_argument", "op is insert, replace, delete, set or format, not %q", u.Op)
}

// replaceFirst replaces blocks [0, j) with add, keeping the root marker: its
// text goes, and the new text goes in after the old blocks' last item, where
// no visible marker comes between it and the root.
func replaceFirst(bs []lblock, j int, add []pblock, w *opWriter) []LOp {
	var dead []lid
	for k := 0; k < j; k++ {
		if bs[k].id != rootID {
			dead = append(dead, bs[k].id)
		}
		for _, c := range bs[k].chars {
			dead = append(dead, c.id)
		}
	}
	var ops []LOp
	if len(dead) > 0 {
		ops = append(ops, LOp{Op: "del", Spans: spansOf(dead)})
	}
	if p := attrPatch(bs[0].raw, add[0].attrs); len(p) > 0 {
		ops = append(ops, LOp{Op: "set", ID: rootID.String(), Attrs: p})
	}
	items := append(append([]LItem(nil), add[0].segs...), pblockItems(add[1:])...)
	if len(items) > 0 {
		ops = append(ops, w.ins(lastItem(bs, j-1), items)...)
	}
	return ops
}
