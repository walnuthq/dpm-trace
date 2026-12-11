package model

import (
	"slices"
	"sort"
	"strconv"
)

// RowPair is one event of a comparison: the left row, the right row, or both
// when they are the same event. Children are paired the same way.
type RowPair struct {
	Left     CompareRow
	Right    CompareRow
	LeftOK   bool
	RightOK  bool
	Children []RowPair
}

// Matched reports whether both sides hold the same kind of event.
func (p RowPair) Matched() bool {
	return p.LeftOK && p.RightOK && rowKey(p.Left) == rowKey(p.Right)
}

// Mismatched reports a positional pair whose two events differ. Its children
// are one-sided: the left subtree, then the right one.
func (p RowPair) Mismatched() bool {
	return p.LeftOK && p.RightOK && !p.Matched()
}

func rowKey(r CompareRow) string { return eventKey(r.Kind, r.Template, r.Choice) }

// Pairs aligns the two sides of an update comparison. Two projections of one
// update pair by event id; node ids are positions in one transaction, so two
// different updates pair by position. Across projections, witnesses are
// dropped when the sides read as different parties: they list only read-as
// parties, so they differ on every event and say nothing about it.
func (c *Comparison) Pairs() []RowPair {
	if c.Left.UpdateID == "" || c.Left.UpdateID != c.Right.UpdateID {
		return PositionalPairs(c.LeftRoots, c.RightRoots)
	}
	pairs := alignProjections(c.LeftRoots, c.RightRoots)
	if sameParties(c.Left.ReadAs, c.Right.ReadAs) {
		return pairs
	}
	return withoutWitnesses(pairs)
}

// alignProjections pairs two views of one update. A node id numbers the
// transaction as one participant sees it, so ids pair only when both views
// agree on them, as views from one participant do. Views from two
// participants pair by contract id instead, the one id every participant
// shares.
func alignProjections(left, right []CompareRow) []RowPair {
	l, r := identities(left), identities(right)
	if idsAgree(l, r) {
		return AlignByEventID(left, right)
	}
	byID := map[string]string{} // right event id -> left event id of the same event
	for key, rid := range r {
		if lid, ok := l[key]; ok {
			byID[rid] = lid
		}
	}
	original := map[string]CompareRow{}
	pairs := AlignByEventID(left, renameRows(right, byID, original))
	return restoreRows(pairs, original)
}

// identities maps each event's identity to its id: kind, template, choice and
// contract id, numbered by occurrence in preorder for repeats.
func identities(roots []CompareRow) map[string]string {
	out := map[string]string{}
	seen := map[string]int{}
	var walk func(rows []CompareRow)
	walk = func(rows []CompareRow) {
		for _, row := range rows {
			key := rowKey(row) + "\x00" + row.ContractID
			seen[key]++
			out[key+"\x00"+strconv.Itoa(seen[key])] = row.EventID
			walk(row.Children)
		}
	}
	walk(roots)
	return out
}

// idsAgree reports whether every event both sides hold sits at the same id,
// and every id both sides use holds the same event.
func idsAgree(left, right map[string]string) bool {
	leftAt, rightAt := map[string]string{}, map[string]string{}
	for key, id := range left {
		leftAt[id] = key
	}
	for key, id := range right {
		rightAt[id] = key
		if lid, ok := left[key]; ok && lid != id {
			return false
		}
	}
	for id, key := range rightAt {
		if lkey, ok := leftAt[id]; ok && lkey != key {
			return false
		}
	}
	return true
}

// renameRows gives each right event the left id of the same event, and every
// other right event an id no left event can hold. original keeps the rows by
// their new id.
func renameRows(rows []CompareRow, byID map[string]string, original map[string]CompareRow) []CompareRow {
	out := make([]CompareRow, len(rows))
	for i, row := range rows {
		renamed := row
		if lid, ok := byID[row.EventID]; ok {
			renamed.EventID = lid
		} else {
			renamed.EventID = "right:" + row.EventID
		}
		original[renamed.EventID] = row
		renamed.Children = renameRows(row.Children, byID, original)
		out[i] = renamed
	}
	return out
}

// restoreRows puts the right rows back under their own ids.
func restoreRows(pairs []RowPair, original map[string]CompareRow) []RowPair {
	out := make([]RowPair, len(pairs))
	for i, p := range pairs {
		if p.RightOK {
			p.Right = original[p.Right.EventID]
		}
		p.Children = restoreRows(p.Children, original)
		out[i] = p
	}
	return out
}

func sameParties(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func withoutWitnesses(pairs []RowPair) []RowPair {
	out := make([]RowPair, len(pairs))
	for i, p := range pairs {
		p.Left.Witnesses, p.Right.Witnesses = nil, nil
		p.Children = withoutWitnesses(p.Children)
		out[i] = p
	}
	return out
}

// PositionalPairs pairs rows by position at each tree level.
func PositionalPairs(left, right []CompareRow) []RowPair {
	var out []RowPair
	for i := 0; i < max(len(left), len(right)); i++ {
		switch {
		case i < len(left) && i < len(right):
			l, r := left[i], right[i]
			if rowKey(l) == rowKey(r) {
				out = append(out, RowPair{Left: l, Right: r, LeftOK: true, RightOK: true, Children: PositionalPairs(l.Children, r.Children)})
				continue
			}
			children := append(oneSided(l.Children, true), oneSided(r.Children, false)...)
			out = append(out, RowPair{Left: l, Right: r, LeftOK: true, RightOK: true, Children: children})
		case i < len(left):
			out = append(out, RowPair{Left: left[i], LeftOK: true, Children: oneSided(left[i].Children, true)})
		default:
			out = append(out, RowPair{Right: right[i], RightOK: true, Children: oneSided(right[i].Children, false)})
		}
	}
	return out
}

func oneSided(rows []CompareRow, left bool) []RowPair {
	var out []RowPair
	for _, row := range rows {
		pair := RowPair{Children: oneSided(row.Children, left)}
		if left {
			pair.Left, pair.LeftOK = row, true
		} else {
			pair.Right, pair.RightOK = row, true
		}
		out = append(out, pair)
	}
	return out
}

// AlignByEventID pairs events by event id, so two projections of one update
// line up even where one side sees an event as a root and the other as a
// child. An event is placed under its nearest parent visible on either side.
// Falls back to positional pairing when ids are missing, repeated or shared by
// no event.
func AlignByEventID(left, right []CompareRow) []RowPair {
	l, okL := indexRows(left)
	r, okR := indexRows(right)
	if !okL || !okR {
		return PositionalPairs(left, right)
	}
	shared := false
	for id := range l.rows {
		if _, ok := r.rows[id]; ok {
			shared = true
			break
		}
	}
	if !shared {
		return PositionalPairs(left, right)
	}

	// A node is "=id" when both sides hold the same event, else "<id" or ">id".
	paired := func(id string) bool {
		lr, lok := l.rows[id]
		rr, rok := r.rows[id]
		return lok && rok && rowKey(lr) == rowKey(rr)
	}
	node := func(side byte, id string) string {
		if paired(id) {
			return "=" + id
		}
		return string(side) + id
	}

	parent := map[string]string{}
	var nodes []string
	add := func(n, p string) {
		nodes = append(nodes, n)
		if p != "" {
			parent[n] = p
		}
	}
	for _, id := range l.order {
		if paired(id) {
			lp, rp := l.parent[id], r.parent[id]
			switch {
			case lp == "" && rp == "":
				add(node('=', id), "")
			case rp == "":
				add(node('=', id), node('<', lp))
			case lp == "":
				add(node('=', id), node('>', rp))
			case nearer(rp, lp, r, l):
				add(node('=', id), node('>', rp))
			default:
				add(node('=', id), node('<', lp))
			}
			continue
		}
		add("<"+id, parentNode(l.parent[id], '<', node))
	}
	for _, id := range r.order {
		if !paired(id) {
			add(">"+id, parentNode(r.parent[id], '>', node))
		}
	}

	rank := mergeOrder(l.order, r.order)
	children := map[string][]string{}
	var roots []string
	for _, n := range nodes {
		if p, ok := parent[n]; ok {
			children[p] = append(children[p], n)
		} else {
			roots = append(roots, n)
		}
	}
	byRank := func(ns []string) {
		sort.SliceStable(ns, func(i, j int) bool {
			ri, rj := rank[ns[i][1:]], rank[ns[j][1:]]
			if ri != rj {
				return ri < rj
			}
			return ns[i][0] == '<' && ns[j][0] == '>'
		})
	}

	reached := 0
	// Nodes on a cycle are never reached from a root, so this terminates.
	var build func(ns []string) []RowPair
	build = func(ns []string) []RowPair {
		byRank(ns)
		var out []RowPair
		for _, n := range ns {
			reached++
			id := n[1:]
			pair := RowPair{Children: build(children[n])}
			if n[0] != '>' {
				pair.Left, pair.LeftOK = l.rows[id], true
			}
			if n[0] != '<' {
				pair.Right, pair.RightOK = r.rows[id], true
			}
			out = append(out, pair)
		}
		return out
	}
	pairs := build(roots)
	if reached != len(nodes) {
		// A cycle across the two trees: the ids do not describe one update.
		return PositionalPairs(left, right)
	}
	return pairs
}

// nearer reports whether a, a parent on side ia, is a nearer ancestor than b,
// a parent on side ib. Node ids number a transaction in preorder, so of two
// ancestors the nearer has the larger id; other ids fall back on ancestry
// either side can see.
func nearer(a, b string, ia, ib rowIndex) bool {
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	if errA == nil && errB == nil {
		return na > nb
	}
	return ia.ancestor(b, a) || ib.ancestor(b, a)
}

// ancestor reports whether anc is above id on this side.
func (ix rowIndex) ancestor(anc, id string) bool {
	for p := ix.parent[id]; p != ""; p = ix.parent[p] {
		if p == anc {
			return true
		}
	}
	return false
}

func parentNode(id string, side byte, node func(byte, string) string) string {
	if id == "" {
		return ""
	}
	return node(side, id)
}

type rowIndex struct {
	rows   map[string]CompareRow
	parent map[string]string
	order  []string // preorder
}

// indexRows flattens one side. It fails on a missing or repeated id.
func indexRows(roots []CompareRow) (rowIndex, bool) {
	ix := rowIndex{rows: map[string]CompareRow{}, parent: map[string]string{}}
	ok := true
	var walk func(rows []CompareRow, parent string)
	walk = func(rows []CompareRow, parent string) {
		for _, row := range rows {
			if _, seen := ix.rows[row.EventID]; seen || row.EventID == "" {
				ok = false
				return
			}
			ix.rows[row.EventID] = row
			ix.parent[row.EventID] = parent
			ix.order = append(ix.order, row.EventID)
			walk(row.Children, row.EventID)
		}
	}
	walk(roots, "")
	return ix, ok
}

// mergeOrder ranks the ids of two preorder lists. Numeric node ids are
// preorder positions in the transaction, so they rank by value; other ids rank
// in one order that keeps each list's own order where the two agree.
func mergeOrder(a, b []string) map[string]int {
	if rank, ok := numericOrder(a, b); ok {
		return rank
	}
	inA, inB := map[string]bool{}, map[string]bool{}
	for _, id := range a {
		inA[id] = true
	}
	for _, id := range b {
		inB[id] = true
	}
	rank := map[string]int{}
	put := func(id string) {
		if _, done := rank[id]; !done {
			rank[id] = len(rank)
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			put(a[i])
			i, j = i+1, j+1
		case !inB[a[i]]:
			put(a[i])
			i++
		case !inA[b[j]]:
			put(b[j])
			j++
		default:
			put(a[i])
			i++
		}
	}
	for ; i < len(a); i++ {
		put(a[i])
	}
	for ; j < len(b); j++ {
		put(b[j])
	}
	return rank
}

func numericOrder(a, b []string) (map[string]int, bool) {
	rank := map[string]int{}
	for _, id := range slices.Concat(a, b) {
		n, err := strconv.Atoi(id)
		if err != nil {
			return nil, false
		}
		rank[id] = n
	}
	return rank, true
}
