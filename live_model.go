package main

// Live documents, the data: one sequence of items, and four operations on it.
// See docs/src/internals/live.md for the whole design.
//
// The sequence holds characters and block markers. A marker starts a block
// (a paragraph, a heading, a list item...) and carries its attributes; the
// characters up to the next marker are that block's text. Every item has an
// id, "<session>.<counter>", that never changes. Deleted items stay in the
// sequence, invisible ("tombstones"), so that an operation written before
// the delete still finds the item it names.
//
// The server applies operations in one order and numbers them (rev). Each
// browser holds the server's state plus its own operations the server has
// not confirmed yet, and replays those on top whenever the server's state
// moves. web/live_model.js implements the same rules; both must agree on
// every operation, which testdata/live_vectors.json checks.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	rootSess   = "0"       // the first block's marker is "0.0"; it is never deleted
	maxCounter = 1<<31 - 1 // counters fit in an int32 and in a JS number
	maxDepth   = 8         // list nesting
	maxOpItems = 20000     // characters and markers one insert may add
	maxOpSpans = 20000     // spans one delete or format may name
)

var sessRE = regexp.MustCompile(`^[a-z0-9]{6,16}$`)

// lid is an item id.
type lid struct {
	s string
	c int
}

var rootID = lid{rootSess, 0}

func (i lid) String() string { return i.s + "." + strconv.Itoa(i.c) }

func parseLID(x string) (lid, bool) {
	k := strings.LastIndexByte(x, '.')
	if k <= 0 || k == len(x)-1 || len(x)-k-1 > 10 {
		return lid{}, false
	}
	c := 0
	for _, ch := range x[k+1:] {
		if ch < '0' || ch > '9' {
			return lid{}, false
		}
		c = c*10 + int(ch-'0')
	}
	s := x[:k]
	if c > maxCounter || (s != rootSess && !sessRE.MatchString(s)) {
		return lid{}, false
	}
	return lid{s, c}, true
}

// lspan names the counters [from, to) of one session, as [s, from, to] in JSON.
type lspan struct {
	s        string
	from, to int
}

func (sp lspan) MarshalJSON() ([]byte, error) { return json.Marshal([]any{sp.s, sp.from, sp.to}) }

func (sp *lspan) UnmarshalJSON(b []byte) error {
	var a []json.RawMessage
	if err := json.Unmarshal(b, &a); err != nil || len(a) != 3 {
		return errors.New("a span is [session, from, to]")
	}
	if json.Unmarshal(a[0], &sp.s) != nil || json.Unmarshal(a[1], &sp.from) != nil || json.Unmarshal(a[2], &sp.to) != nil {
		return errors.New("a span is [session, from, to]")
	}
	return nil
}

// LItem is one piece of an insert: text with its marks, or a block marker.
type LItem struct {
	T string         `json:"t,omitempty"`
	M map[string]any `json:"m,omitempty"`
	B map[string]any `json:"b,omitempty"`
}

// LOp is one operation.
//
//	ins: insert Items right after item After; the first new item gets id ID
//	     and each further character or marker the next counter.
//	del: delete the items in Spans (the root marker stays).
//	fmt: set mark Mark to Val on the characters in Spans; no Val removes it.
//	set: change marker ID's attributes: each key of Attrs is set, a null removes it.
type LOp struct {
	Op    string         `json:"op"`
	ID    string         `json:"id,omitempty"`
	After string         `json:"after,omitempty"`
	Items []LItem        `json:"items,omitempty"`
	Spans []lspan        `json:"spans,omitempty"`
	Mark  string         `json:"mark,omitempty"`
	Val   any            `json:"val,omitempty"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

func (it *LItem) size() int {
	if it.B != nil {
		return 1
	}
	return utf8.RuneCountInString(it.T)
}

// ---- what attributes and marks may say ----

var (
	blockTypes = map[string]bool{"p": true, "h": true, "code": true, "quote": true, "hr": true, "pending": true}
	listKinds  = map[string]bool{"bullet": true, "ordered": true, "check": true}
	attrKeys   = map[string]bool{"type": true, "level": true, "depth": true, "list": true, "lang": true, "checked": true, "intent": true}
	markNames  = map[string]bool{"strong": true, "em": true, "code": true, "strike": true, "link": true}
	langRE     = regexp.MustCompile(`^[A-Za-z0-9+#._-]{0,32}$`)
)

// asInt reads a JSON number that must be a whole number.
func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		if n == float64(int(n)) {
			return int(n), true
		}
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

func plainString(s string, max int) bool {
	if utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// checkAttr validates one block attribute and returns it in its stored form.
func checkAttr(k string, v any) (any, error) {
	bad := fmt.Errorf("attribute %s: bad value %v", k, v)
	switch k {
	case "type":
		if s, ok := v.(string); ok && blockTypes[s] {
			return s, nil
		}
	case "level":
		if n, ok := asInt(v); ok && n >= 1 && n <= 6 {
			return n, nil
		}
	case "depth":
		if n, ok := asInt(v); ok && n >= 0 && n <= maxDepth {
			return n, nil
		}
	case "list":
		if s, ok := v.(string); ok && listKinds[s] {
			return s, nil
		}
	case "lang":
		if s, ok := v.(string); ok && langRE.MatchString(s) {
			return s, nil
		}
	case "checked":
		if b, ok := v.(bool); ok {
			return b, nil
		}
	case "intent": // as markdown writes it: <?pending intent?>
		if s, ok := v.(string); ok && plainString(s, 500) && s == strings.TrimSpace(s) && !strings.Contains(s, "?>") {
			return s, nil
		}
	default:
		return nil, fmt.Errorf("unknown block attribute %q", k)
	}
	return nil, bad
}

func validHref(h string) bool {
	if len(h) > 2048 || !plainString(h, 2048) || strings.Contains(h, `\`) || strings.HasPrefix(h, " ") || strings.HasSuffix(h, " ") { // browsers read \ as /, and drop edge spaces
		return false
	}
	for i := 0; i < len(h); i++ { // url.Parse leaves the query as it is
		if h[i] == '%' && (i+2 >= len(h) || !isHex(h[i+1]) || !isHex(h[i+2])) {
			return false
		}
	}
	if _, rest, ok := strings.Cut(h, "://"); ok { // as written: url.Parse decodes a host's escapes
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			rest = rest[:i]
		}
		if strings.ContainsAny(rest, "%@<>{}`^|\" ") { // browsers decode a host's escapes, Go and browsers differ on the rest; a user before the host only misleads
			return false
		}
	}
	u, err := url.Parse(h)
	if err != nil {
		return false
	}
	if p := u.Port(); p != "" { // as browsers take it
		if n, err := strconv.Atoi(p); err != nil || n > 65535 {
			return false
		}
	}
	switch u.Scheme {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return u.Opaque != ""
	}
	return false
}

func isHex(c byte) bool { return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F' }

// checkMark validates a mark's value: true, or a link's href.
func checkMark(k string, v any) error {
	if !markNames[k] {
		return fmt.Errorf("unknown mark %q", k)
	}
	if k == "link" {
		if s, ok := v.(string); ok && validHref(s) {
			return nil
		}
		return fmt.Errorf("a link needs an http, https or mailto address, not %v", v)
	}
	if v != true {
		return fmt.Errorf("mark %s takes true", k)
	}
	return nil
}

func checkText(s string) error {
	if s == "" {
		return errors.New("empty text")
	}
	if !utf8.ValidString(s) {
		return errors.New("text is not UTF-8")
	}
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0xfdd0 && r <= 0xfdef) || r == 0xfffe || r == 0xffff {
			return fmt.Errorf("text has a control character U+%04X", r)
		}
	}
	return nil
}

// validate checks an operation from outside (a browser or an agent) and
// puts its numbers in stored form. Apply never fails; this is what refuses.
func (op *LOp) validate() error {
	// only the fields of its kind: the rest would be stored and sent for nothing
	k := LOp{Op: op.Op}
	switch op.Op {
	case "ins":
		k.ID, k.After, k.Items = op.ID, op.After, op.Items
	case "del":
		k.Spans = op.Spans
	case "fmt":
		k.Spans, k.Mark, k.Val = op.Spans, op.Mark, op.Val
	case "set":
		k.ID, k.Attrs = op.ID, op.Attrs
	}
	*op = k
	switch op.Op {
	case "ins":
		id, ok := parseLID(op.ID)
		if !ok || id.s == rootSess {
			return fmt.Errorf("bad id %q", op.ID)
		}
		if _, ok := parseLID(op.After); !ok {
			return fmt.Errorf("bad after %q", op.After)
		}
		if len(op.Items) == 0 {
			return errors.New("nothing to insert")
		}
		n := 0
		for i := range op.Items {
			it := &op.Items[i]
			if (it.B != nil) == (it.T != "") || (it.B != nil && it.M != nil) {
				return errors.New("an item is text (with marks) or a block marker")
			}
			if it.B != nil {
				if it.B["type"] == nil { // an empty marker would vanish from the JSON (omitempty)
					return errors.New("a block marker needs a type")
				}
				for k, v := range it.B {
					sv, err := checkAttr(k, v)
					if err != nil {
						return err
					}
					it.B[k] = sv
				}
			} else {
				if err := checkText(it.T); err != nil {
					return err
				}
				for k, v := range it.M {
					if err := checkMark(k, v); err != nil {
						return err
					}
				}
				if len(it.M) == 0 {
					it.M = nil
				}
			}
			n += it.size()
		}
		if n > maxOpItems || id.c+n-1 > maxCounter {
			return fmt.Errorf("one insert adds at most %d characters", maxOpItems)
		}
	case "del", "fmt":
		if len(op.Spans) == 0 || len(op.Spans) > maxOpSpans {
			return fmt.Errorf("%s needs 1 to %d spans", op.Op, maxOpSpans)
		}
		for _, sp := range op.Spans {
			if (sp.s != rootSess && !sessRE.MatchString(sp.s)) || sp.from < 0 || sp.to <= sp.from || sp.to-1 > maxCounter {
				return fmt.Errorf("bad span %v", sp)
			}
		}
		if op.Op == "fmt" {
			if !markNames[op.Mark] {
				return fmt.Errorf("unknown mark %q", op.Mark)
			}
			if op.Val == false {
				op.Val = nil
			}
			if op.Val != nil {
				if err := checkMark(op.Mark, op.Val); err != nil {
					return err
				}
			}
		}
	case "set":
		if _, ok := parseLID(op.ID); !ok {
			return fmt.Errorf("bad id %q", op.ID)
		}
		if len(op.Attrs) == 0 {
			return errors.New("set needs attrs")
		}
		for k, v := range op.Attrs {
			if v == nil {
				if !attrKeys[k] || k == "type" {
					return fmt.Errorf("block attribute %q can't be removed", k)
				}
				continue
			}
			sv, err := checkAttr(k, v)
			if err != nil {
				return err
			}
			op.Attrs[k] = sv
		}
	default:
		return fmt.Errorf("unknown op %q", op.Op)
	}
	return nil
}

// ---- the sequence ----

// lrun is a run of consecutive items of one session: a marker (b != nil,
// one item), or text whose characters share their marks and deleted flag.
// b and m are never changed in place, so runs may share them.
type lrun struct {
	s string
	c int
	t []rune
	b map[string]any
	m map[string]any
	d bool
}

func (r *lrun) n() int {
	if r.b != nil {
		return 1
	}
	return len(r.t)
}

// LModel is a live document's sequence. ponytail: a flat slice scanned per
// operation, fine for documents of a few thousand runs; a tree with counts
// if long documents edited by many people make it show.
type LModel struct {
	runs []*lrun
}

func newLModel() *LModel {
	return &LModel{runs: []*lrun{{s: rootSess, c: 0, b: map[string]any{"type": "p"}}}}
}

func (m *LModel) clone() *LModel {
	c := &LModel{runs: make([]*lrun, len(m.runs))}
	for i, r := range m.runs {
		x := *r
		c.runs[i] = &x
	}
	return c
}

// find returns the run holding id and its offset in it, or -1.
func (m *LModel) find(id lid) (int, int) {
	for i, r := range m.runs {
		if r.s == id.s && id.c >= r.c && id.c < r.c+r.n() {
			return i, id.c - r.c
		}
	}
	return -1, 0
}

// span is the text from item a to item b, both included, as span in
// live_model.js reads it: the visible characters, and a line break where
// blocks part. ok is false if m has no a, or no b at or after it.
func (m *LModel) span(a, b lid) (string, bool) {
	var w strings.Builder
	on, brk := false, 0 // brk: blocks begun since the last character, a line break each
	for _, r := range m.runs {
		k0, k1 := 0, r.n()
		if !on {
			if r.s != a.s || a.c < r.c || a.c >= r.c+r.n() {
				continue
			}
			on, k0 = true, a.c-r.c
		}
		end := r.s == b.s && b.c >= r.c && b.c < r.c+r.n()
		if end {
			if b.c-r.c < k0 {
				return "", false
			}
			k1 = b.c - r.c + 1
		}
		switch {
		case r.d:
		case r.b != nil:
			if w.Len() > 0 {
				brk++
			}
		default:
			w.WriteString(strings.Repeat("\n", brk))
			brk = 0
			w.WriteString(string(r.t[k0:k1]))
		}
		if end {
			return w.String(), true
		}
	}
	return "", false
}

// visibleEnds is each thread's first and last characters (a, b), or, if
// those are deleted, the first and last still there between them; zero ids
// for a thread with none there, or whose ends aren't in m.
func (m *LModel) visibleEnds(threads [][2]lid) [][2]lid {
	type end struct {
		c, t int
		last bool
	}
	by := map[string][]end{}
	for t, th := range threads {
		by[th[0].s] = append(by[th[0].s], end{th[0].c, t, false})
		by[th[1].s] = append(by[th[1].s], end{th[1].c, t, true})
	}
	for _, l := range by {
		slices.SortStableFunc(l, func(x, y end) int { return x.c - y.c }) // stable: a thread's first end stays before its last on one character
	}
	out := make([][2]lid, len(threads))
	state := make([]int8, len(threads)) // 1: waiting for its first character, 2: has it, 3: done
	var waiting []int
	var prev lid // the last character there so far
	for _, r := range m.runs {
		text := !r.d && r.b == nil
		if text {
			for _, t := range waiting {
				if state[t] == 1 {
					out[t][0], state[t] = lid{r.s, r.c}, 2
				}
			}
			waiting = waiting[:0]
		}
		l := by[r.s]
		i, _ := slices.BinarySearchFunc(l, r.c, func(e end, c int) int { return e.c - c })
		for ; i < len(l) && l[i].c < r.c+r.n(); i++ {
			e := l[i]
			switch {
			case !e.last && state[e.t] == 0 && text:
				out[e.t][0], state[e.t] = lid{r.s, e.c}, 2
			case !e.last && state[e.t] == 0:
				state[e.t] = 1
				waiting = append(waiting, e.t)
			case e.last && state[e.t] == 2 && text:
				out[e.t][1], state[e.t] = lid{r.s, e.c}, 3
			case e.last && state[e.t] == 2:
				out[e.t][1], state[e.t] = prev, 3
			case e.last:
				state[e.t] = 3 // none there between
			}
		}
		if text {
			prev = lid{r.s, r.c + r.n() - 1}
		}
	}
	for t := range out {
		if out[t][1] == (lid{}) {
			out[t] = [2]lid{}
		}
	}
	return out
}

// threadWords is the first and last characters there of the threads that
// have some (visibleEnds).
func (m *LModel) threadWords(threads [][2]lid) [][2]lid {
	var out [][2]lid
	for _, e := range m.visibleEnds(threads) {
		if e != ([2]lid{}) {
			out = append(out, e)
		}
	}
	return out
}

// visibleChar: id is a character that is not deleted.
func (m *LModel) visibleChar(id lid) bool {
	i, _ := m.find(id)
	return i >= 0 && !m.runs[i].d && m.runs[i].b == nil
}

// used reports whether any of the counters [from, to) of session s exist.
func (m *LModel) used(s string, from, to int) bool {
	for _, r := range m.runs {
		if r.s == s && r.c < to && from < r.c+r.n() {
			return true
		}
	}
	return false
}

// split cuts run i before offset off (0 < off < n).
func (m *LModel) split(i, off int) {
	r := m.runs[i]
	r2 := &lrun{s: r.s, c: r.c + off, t: append([]rune(nil), r.t[off:]...), m: r.m, d: r.d}
	r.t = r.t[:off:off]
	m.runs = slices.Insert(m.runs, i+1, r2)
}

// eachIn calls f on every run inside the spans, cutting runs at their ends,
// in one pass over the runs however many spans there are.
func (m *LModel) eachIn(spans []lspan, f func(r *lrun)) {
	by := bySession(spans)
	out := make([]*lrun, 0, len(m.runs))
	for _, r := range m.runs {
		l, end := by[r.s], r.c+r.n()
		k := firstTo(l, r.c)
		cur := r.c
		for ; k < len(l) && l[k].from < end; k++ {
			lo, hi := max(l[k].from, cur), min(l[k].to, end)
			if lo > cur {
				out = append(out, r.part(cur, lo))
			}
			p := r.part(lo, hi)
			f(p)
			out, cur = append(out, p), hi
		}
		if cur < end {
			out = append(out, r.part(cur, end))
		}
	}
	m.runs = out
}

// bySession groups spans by session, sorted, overlaps merged.
func bySession(spans []lspan) map[string][]lspan {
	by := map[string][]lspan{}
	for _, sp := range spans {
		by[sp.s] = append(by[sp.s], sp)
	}
	for k, l := range by {
		sort.Slice(l, func(i, j int) bool { return l[i].from < l[j].from })
		u := l[:1]
		for _, sp := range l[1:] {
			if last := &u[len(u)-1]; sp.from <= last.to {
				last.to = max(last.to, sp.to)
			} else {
				u = append(u, sp)
			}
		}
		by[k] = u
	}
	return by
}

// firstTo is the first of sorted spans l that ends after counter c.
func firstTo(l []lspan, c int) int {
	return sort.Search(len(l), func(i int) bool { return l[i].to > c })
}

// covers reports whether every item the spans name exists (deleted or not).
func (m *LModel) covers(spans []lspan) bool {
	by := bySession(spans)
	left := 0
	for _, l := range by {
		for _, sp := range l {
			left += sp.to - sp.from
		}
	}
	for _, r := range m.runs {
		l, end := by[r.s], r.c+r.n()
		for k := firstTo(l, r.c); k < len(l) && l[k].from < end; k++ {
			left -= min(l[k].to, end) - max(l[k].from, r.c)
		}
	}
	return left == 0
}

// part is the run's items from counter a to b (the run itself if that is all of it).
func (r *lrun) part(a, b int) *lrun {
	if a == r.c && b == r.c+r.n() {
		return r
	}
	x := *r
	x.c, x.t = a, r.t[a-r.c:b-r.c:b-r.c]
	return &x
}

func sameMarks(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// normalize merges runs that could be one. It changes no item.
func (m *LModel) normalize() {
	out := m.runs[:1]
	for _, r := range m.runs[1:] {
		p := out[len(out)-1]
		if p.b == nil && r.b == nil && p.s == r.s && p.c+len(p.t) == r.c && p.d == r.d && sameMarks(p.m, r.m) {
			p.t = append(p.t, r.t...)
			continue
		}
		out = append(out, r)
	}
	clear(m.runs[len(out):])
	m.runs = out
}

func copyMap(a map[string]any) map[string]any {
	if a == nil {
		return nil
	}
	b := make(map[string]any, len(a))
	for k, v := range a {
		b[k] = v
	}
	return b
}

// apply changes the model by one operation and reports whether it changed
// anything. It never fails: an operation that names items the model doesn't
// have changes the items it can (del, fmt) or nothing (ins, set).
func (m *LModel) apply(op *LOp) bool {
	changed := false
	switch op.Op {
	case "ins":
		id, ok := parseLID(op.ID)
		after, ok2 := parseLID(op.After)
		if !ok || !ok2 || id.s == rootSess {
			return false
		}
		n := 0
		for i := range op.Items {
			n += op.Items[i].size()
		}
		if n == 0 || m.used(id.s, id.c, id.c+n) {
			return false
		}
		i, off := m.find(after)
		if i < 0 {
			return false
		}
		if off+1 < m.runs[i].n() {
			m.split(i, off+1)
		}
		add := make([]*lrun, 0, len(op.Items))
		c := id.c
		for _, it := range op.Items {
			switch {
			case it.B != nil:
				add = append(add, &lrun{s: id.s, c: c, b: copyMap(it.B)})
			case it.T != "":
				add = append(add, &lrun{s: id.s, c: c, t: []rune(it.T), m: copyMap(it.M)})
			}
			c += it.size()
		}
		m.runs = slices.Insert(m.runs, i+1, add...)
		changed = true
	case "del":
		m.eachIn(op.Spans, func(r *lrun) {
			if !(r.s == rootSess && r.c == 0) && !r.d {
				r.d, changed = true, true
			}
		})
	case "fmt":
		m.eachIn(op.Spans, func(r *lrun) {
			if r.b != nil {
				return
			}
			if op.Val == nil {
				if _, has := r.m[op.Mark]; has {
					nm := copyMap(r.m)
					delete(nm, op.Mark)
					if len(nm) == 0 {
						nm = nil
					}
					r.m, changed = nm, true
				}
			} else if r.m[op.Mark] != op.Val {
				nm := copyMap(r.m)
				if nm == nil {
					nm = map[string]any{}
				}
				nm[op.Mark] = op.Val
				r.m, changed = nm, true
			}
		})
	case "set":
		id, ok := parseLID(op.ID)
		if !ok {
			return false
		}
		i, _ := m.find(id)
		if i < 0 || m.runs[i].b == nil {
			return false
		}
		b := copyMap(m.runs[i].b)
		for k, v := range op.Attrs {
			if v == nil {
				delete(b, k)
			} else {
				b[k] = v
			}
		}
		m.runs[i].b, changed = b, true
	}
	if changed || op.Op == "del" || op.Op == "fmt" { // eachIn cut runs even if nothing changed
		m.normalize()
	}
	return changed
}

// ---- reading it: blocks ----

type lchar struct {
	id  lid
	ch  rune
	m   map[string]any // effective marks
	raw map[string]any // its marks, even those its block hides (code)
}

type lblock struct {
	id    lid
	raw   map[string]any // the marker's attributes as stored
	at    map[string]any // as shown: see effAttrs
	chars []lchar
}

// effAttrs is how a block is shown, from its stored attributes, whether it
// has text, and the list depth of the block before it (-1: not in a list).
// Every reader (this, live_model.js, the editor) shows a block the same way:
//   - a divider or a placeholder that has text is a paragraph;
//   - a list item is a paragraph, heading or code block (a quote, divider or
//     placeholder in a list is a paragraph; a heading or code block in a
//     task list is in a bullet list);
//   - a list item is at most one level deeper than the block before it.
func effAttrs(raw map[string]any, hasText bool, prevDepth int) map[string]any {
	t, _ := raw["type"].(string)
	if !blockTypes[t] {
		t = "p"
	}
	list, _ := raw["list"].(string)
	if !listKinds[list] {
		list = ""
	}
	if (t == "hr" || t == "pending") && (hasText || list != "") || t == "quote" && list != "" {
		t = "p"
	}
	if list == "check" && t != "p" { // only a paragraph has a checkbox
		list = "bullet"
	}
	at := map[string]any{"type": t}
	switch t {
	case "h":
		lv, ok := asInt(raw["level"])
		if !ok || lv < 1 || lv > 6 {
			lv = 1
		}
		at["level"] = lv
	case "code":
		if l, ok := raw["lang"].(string); ok && l != "" && langRE.MatchString(l) {
			at["lang"] = l
		}
	case "pending":
		if s, ok := raw["intent"].(string); ok && s != "" {
			at["intent"] = s
		}
	}
	if list != "" {
		d, ok := asInt(raw["depth"])
		if !ok || d < 0 {
			d = 0
		}
		d = min(d, maxDepth, prevDepth+1)
		at["list"], at["depth"] = list, d
		if list == "check" && raw["checked"] == true {
			at["checked"] = true
		}
	}
	return at
}

// effMarks drops marks a character can't show: none in code blocks or on line breaks.
func effMarks(m map[string]any, ch rune, blockType string) map[string]any {
	if m == nil || blockType == "code" || ch == '\n' {
		return nil
	}
	return m
}

// blocks lists the visible blocks in order.
func (m *LModel) blocks() []lblock {
	var out []lblock
	for _, r := range m.runs {
		if r.d {
			continue
		}
		if r.b != nil {
			out = append(out, lblock{id: lid{r.s, r.c}, raw: r.b})
			continue
		}
		if len(out) == 0 { // never: the root marker is first and stays
			out = append(out, lblock{id: rootID, raw: map[string]any{"type": "p"}})
		}
		b := &out[len(out)-1]
		for k, ch := range r.t {
			b.chars = append(b.chars, lchar{id: lid{r.s, r.c + k}, ch: ch, m: r.m, raw: r.m})
		}
	}
	prev := -1
	for i := range out {
		b := &out[i]
		b.at = effAttrs(b.raw, len(b.chars) > 0, prev)
		prev = -1
		if d, ok := b.at["depth"].(int); ok {
			prev = d
		}
		t := b.at["type"].(string)
		for k := range b.chars {
			b.chars[k].m = effMarks(b.chars[k].m, b.chars[k].ch, t)
		}
	}
	return out
}

// findable is the block's text as find matches it: a heading is one line, as markdown shows it.
func (b *lblock) findable() string {
	if b.at["type"] == "h" {
		return strings.ReplaceAll(b.text(), "\n", " ")
	}
	return b.text()
}

func (b *lblock) text() string {
	r := make([]rune, len(b.chars))
	for i, c := range b.chars {
		r[i] = c.ch
	}
	return string(r)
}

// canonWriter is what canon writes to: a strings.Builder, or a bufio.Writer into a hash.
type canonWriter interface {
	io.Writer
	io.ByteWriter
	io.StringWriter
	WriteRune(rune) (int, error)
}

// canonEsc keeps a value from reading as more fields: an escaped ";" in a
// link is not the end of it.
var canonEsc = strings.NewReplacer(`\`, `\\`, `;`, `\;`)

// canon writes a map with sorted keys, for hashes.
func canon(w canonWriter, a map[string]any) {
	ks := make([]string, 0, len(a))
	for k := range a {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	w.WriteByte('{')
	for _, k := range ks {
		w.WriteString(k)
		w.WriteByte('=')
		switch v := a[k].(type) {
		case bool:
			if v {
				w.WriteByte('1')
			} else {
				w.WriteByte('0')
			}
		case string:
			canonEsc.WriteString(w, v)
		default:
			if n, ok := asInt(v); ok {
				w.WriteString(strconv.Itoa(n))
			} else {
				fmt.Fprint(w, v)
			}
		}
		w.WriteByte(';')
	}
	w.WriteByte('}')
}

// hash identifies the visible document, ids included. Browsers compute the
// same (live_model.js) to check that their copy matches the server's.
func (m *LModel) hash() string {
	h := fnv.New32a()
	w := bufio.NewWriter(h) // straight into the hash: the whole text would be ~20 bytes a character
	var prev *lrun          // the run of the character before, if no marker came since
	for _, r := range m.runs {
		if r.d {
			continue
		}
		if r.b != nil {
			w.WriteString("M" + lid{r.s, r.c}.String())
			canon(w, r.b)
			prev = nil
			continue
		}
		for k, ch := range r.t {
			w.WriteString("C" + lid{r.s, r.c + k}.String())
			w.WriteRune(ch)
			marksOnce(w, k > 0 || prev != nil && sameMarks(prev.m, r.m), r.m)
		}
		prev = r
	}
	w.Flush()
	return fmt.Sprintf("%08x", h.Sum32())
}

// marksOnce writes a character's marks for a hash, or "=" when they are
// the same as the character's before: a long link costs once, not once
// per character. It depends only on what the characters are, not on runs.
func marksOnce(w canonWriter, same bool, m map[string]any) {
	if same {
		w.WriteByte('=')
	} else {
		canon(w, m)
	}
}

// ---- state, as stored and as browsers load it ----

// state is the whole sequence: [session, counter, text, attrs, marks, deleted] per run.
func (m *LModel) state() [][]any {
	out := make([][]any, len(m.runs))
	for i, r := range m.runs {
		var b, mk any
		if r.b != nil {
			b = r.b
		}
		if r.m != nil {
			mk = r.m
		}
		d := 0
		if r.d {
			d = 1
		}
		out[i] = []any{r.s, r.c, string(r.t), b, mk, d}
	}
	return out
}

// redacted is state with deleted text and attributes blanked, for readers
// who may not see the document's history. Ids and lengths stay, so later
// operations still apply, and hash covers visible items only, so it agrees.
func (m *LModel) redacted() [][]any {
	st := m.state()
	for i, r := range m.runs {
		switch {
		case !r.d:
		case r.b != nil:
			st[i][3] = map[string]any{"type": "p"}
		default:
			st[i][2], st[i][4] = strings.Repeat("x", len(r.t)), nil
		}
	}
	return st
}

func loadLModel(state []json.RawMessage) (*LModel, error) {
	m := &LModel{}
	for _, raw := range state {
		var row []json.RawMessage
		if err := json.Unmarshal(raw, &row); err != nil || len(row) != 6 {
			return nil, errors.New("bad run")
		}
		r := &lrun{}
		var t string
		var d int
		if json.Unmarshal(row[0], &r.s) != nil || json.Unmarshal(row[1], &r.c) != nil || json.Unmarshal(row[2], &t) != nil ||
			json.Unmarshal(row[3], &r.b) != nil || json.Unmarshal(row[4], &r.m) != nil || json.Unmarshal(row[5], &d) != nil {
			return nil, errors.New("bad run")
		}
		for k, v := range r.b {
			if n, ok := asInt(v); ok {
				r.b[k] = n
			}
		}
		r.t, r.d = []rune(t), d == 1
		if r.b == nil && len(r.t) == 0 {
			continue
		}
		m.runs = append(m.runs, r)
	}
	if len(m.runs) == 0 || m.runs[0].s != rootSess || m.runs[0].c != 0 || m.runs[0].b == nil {
		return nil, errors.New("state does not start with the root block")
	}
	return m, nil
}

// items counts every item, deleted ones too.
func (m *LModel) items() int {
	n := 0
	for _, r := range m.runs {
		n += r.n()
	}
	return n
}

// mdSize is about how many bytes the document takes as markdown, as
// versions hold it: its text, each block's attributes, and a character's
// marks (a link's address) where they change from the character before, or
// start again after a line break (which takes none), as markdown writes
// them; plus a little for syntax. Not escapes: those can make the markdown
// up to about 3.5 times this (a line of one space).
func (m *LModel) mdSize() int {
	n := 0
	var prev map[string]any
	for _, r := range m.runs {
		switch {
		case r.d:
		case r.b != nil:
			n += 8 + mapSize(r.b)
			prev = nil // a block starts with no marks open
		default:
			if !sameMarks(prev, r.m) {
				n += 8 + mapSize(r.m)
			}
			prev = r.m
			for _, ch := range r.t {
				n += utf8.RuneLen(ch)
				if ch == '\n' {
					n += nlMD
					if len(r.m) > 0 {
						n += 16 + mapSize(r.m)
					}
				}
			}
		}
	}
	return n
}

func mapSize(a map[string]any) int {
	n := 0
	for k, v := range a {
		n += len(k) + 4
		if s, ok := v.(string); ok {
			n += len(s)
		}
	}
	return n
}

// nlMD is the most a line break in a block's text adds to its markdown: a
// backslash, and the next line's indentation in the deepest list (a
// counted one's marks up to "1000000. " wide) or a quote's "> ". Charged
// whatever block it is in, so moving text between blocks can't grow mdSize.
const nlMD = 3 + 9*(maxDepth+1)

// liveMaxMarks is the most mapSize of one character's marks: every mark,
// with a link as long as validHref takes.
const liveMaxMarks = 2100

// grows is at most how much an operation adds to mdSize: 0 for a delete
// (what is left has no more mark changes than before), and for a format,
// which is measured instead (a span of ids can be many stretches of text).
// An insert may change the marks back after it.
func (op *LOp) grows() int {
	switch op.Op {
	case "ins":
		n := 8 + liveMaxMarks
		for i := range op.Items {
			it := &op.Items[i]
			n += 8 + len(it.T) + mapSize(it.M) + mapSize(it.B) + strings.Count(it.T, "\n")*nlMD
			if len(it.M) > 0 {
				n += strings.Count(it.T, "\n") * (16 + mapSize(it.M))
			}
		}
		return n
	case "set":
		return mapSize(op.Attrs)
	}
	return 0
}

// visibleChars counts the characters people see, for the size limit.
func (m *LModel) visibleChars() int {
	n := 0
	for _, r := range m.runs {
		if !r.d {
			n += r.n()
		}
	}
	return n
}
