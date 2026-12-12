package model

import (
	"strings"
	"testing"
)

func row(id, choice string, children ...CompareRow) CompareRow {
	kind := KindExercise
	if choice == "" {
		kind = KindCreate
	}
	return CompareRow{EventID: id, Kind: kind, Template: "p:M:T", Choice: choice, Children: children}
}

// shape renders pairs as "=id", "<id" or ">id", children in parentheses.
func shape(pairs []RowPair) string {
	var parts []string
	for _, p := range pairs {
		s := ""
		switch {
		case p.Matched():
			s = "=" + p.Left.EventID
		case p.Mismatched():
			s = "!" + p.Left.EventID + "/" + p.Right.EventID
		case p.LeftOK:
			s = "<" + p.Left.EventID
		default:
			s = ">" + p.Right.EventID
		}
		if len(p.Children) > 0 {
			s += "(" + shape(p.Children) + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// The accept step as two parties see it: Alice is no informee of the root, so
// its children are her roots.
func TestAlignByEventIDPairsAcrossTreeDepths(t *testing.T) {
	alice := []CompareRow{row("1", "Archive"), row("3", "Archive")}
	bob := []CompareRow{row("0", "Accept", row("1", "Archive"), row("3", "Archive"), row("4", ""))}

	if got, want := shape(AlignByEventID(alice, bob)), ">0(=1 =3 >4)"; got != want {
		t.Errorf("alice vs bob = %s, want %s", got, want)
	}
	if got, want := shape(AlignByEventID(bob, alice)), "<0(=1 =3 <4)"; got != want {
		t.Errorf("bob vs alice = %s, want %s", got, want)
	}
}

// Of two visible parents the nearer ancestor wins. Depth on each side counts
// from that side's own roots, so it cannot decide: here the chain is
// 0->1->2->5, left sees 2->5 and right sees 0->1->5.
func TestAlignByEventIDTakesTheNearestParent(t *testing.T) {
	left := []CompareRow{row("2", "B", row("5", "C"))}
	right := []CompareRow{row("0", "A", row("1", "D", row("5", "C")))}
	if got, want := shape(AlignByEventID(left, right)), ">0(>1) <2(=5)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	left = []CompareRow{row("0", "A", row("2", "B", row("5", "C")))}
	right = []CompareRow{row("0", "A", row("5", "C"))}
	if got, want := shape(AlignByEventID(left, right)), "=0(<2(=5))"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Without numeric ids, ancestry one side can see decides.
func TestAlignByEventIDNearestParentWithoutNumericIDs(t *testing.T) {
	left := []CompareRow{row("a", "A", row("b", "B", row("e", "C")))}
	right := []CompareRow{row("a", "A", row("e", "C"))}
	if got, want := shape(AlignByEventID(left, right)), "=a(<b(=e))"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Node ids number each transaction from 0, so two different updates share ids
// for unrelated events; they pair by position, which reports a moved event.
func TestPairsKeepsDifferentUpdatesPositional(t *testing.T) {
	left := []CompareRow{row("0", "Accept", row("1", "Archive"), row("2", ""))}
	right := []CompareRow{row("0", "Accept", row("1", "Archive")), row("2", "")}
	c := &Comparison{
		Left: TraceSummary{UpdateID: "u1"}, Right: TraceSummary{UpdateID: "u2"},
		LeftRoots: left, RightRoots: right,
	}
	if got, want := shape(c.Pairs()), "=0(=1 <2) >2"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	c.Right.UpdateID = "u1"
	if got, want := shape(c.Pairs()), "=0(=1 =2)"; got != want {
		t.Errorf("same update: got %s, want %s", got, want)
	}
}

func TestAlignByEventIDKeepsDocumentOrder(t *testing.T) {
	left := []CompareRow{row("1", "A"), row("4", "D")}
	right := []CompareRow{row("2", "B"), row("4", "D"), row("5", "E")}

	if got, want := shape(AlignByEventID(left, right)), "<1 >2 =4 >5"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Without usable ids, or with none shared, the pairing stays positional.
func TestAlignByEventIDFallsBackToPosition(t *testing.T) {
	for name, tc := range map[string]struct{ left, right []CompareRow }{
		"missing id": {[]CompareRow{row("", "A")}, []CompareRow{row("9", "A")}},
		"repeated id": {
			[]CompareRow{row("1", "A"), row("1", "A")},
			[]CompareRow{row("1", "A"), row("2", "A")},
		},
		"no shared id": {[]CompareRow{row("#1:0", "A")}, []CompareRow{row("#2:0", "A")}},
	} {
		got := shape(AlignByEventID(tc.left, tc.right))
		if want := shape(PositionalPairs(tc.left, tc.right)); got != want {
			t.Errorf("%s: got %s, want positional %s", name, got, want)
		}
	}
}

// A positional mismatch keeps both subtrees, left first.
func TestPositionalPairsMismatchKeepsBothSubtrees(t *testing.T) {
	left := []CompareRow{row("a", "A", row("a1", ""))}
	right := []CompareRow{row("b", "B", row("b1", ""))}
	if got, want := shape(PositionalPairs(left, right)), "!a/b(<a1 >b1)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Witnesses list only read-as parties, so two parties' views of one update
// differ there on every event. With the same read-as, or across two updates,
// a witness change is real.
func TestPairsDropWitnessesOnlyAcrossProjections(t *testing.T) {
	left, right := row("1", "A"), row("1", "A")
	left.Witnesses, right.Witnesses = []string{"Alice::1"}, []string{"Bob::1"}

	witnessChanges := func(leftUpdate, rightUpdate string, leftReadAs, rightReadAs []string) int {
		c := &Comparison{
			Left:      TraceSummary{UpdateID: leftUpdate, ReadAs: leftReadAs},
			Right:     TraceSummary{UpdateID: rightUpdate, ReadAs: rightReadAs},
			LeftRoots: []CompareRow{left}, RightRoots: []CompareRow{right},
		}
		pair := c.Pairs()[0]
		n := 0
		for _, change := range RowMetaChanges(pair.Left, pair.Right) {
			if change.Path == "witnesses" {
				n++
			}
		}
		return n
	}
	alice, bob, both := []string{"Alice::1"}, []string{"Bob::1"}, []string{"Bob::1", "Alice::1"}

	if n := witnessChanges("u", "u", alice, bob); n != 0 {
		t.Errorf("one update, different read-as: %d witness changes, want 0", n)
	}
	if n := witnessChanges("u", "u", both, []string{"Alice::1", "Bob::1"}); n != 1 {
		t.Errorf("one update, same read-as: %d witness changes, want 1", n)
	}
	if n := witnessChanges("u1", "u2", alice, bob); n != 1 {
		t.Errorf("two updates: %d witness changes, want 1", n)
	}
}

func withContract(r CompareRow, cid string) CompareRow {
	r.ContractID = cid
	return r
}

// A node id numbers the transaction as one participant sees it. Alice reads a
// transfer on her participant, Bob the same update on his: the new asset is
// node 1 for Alice and node 0 for Bob, so the views pair by contract id.
func TestPairsAcrossParticipantsByContractID(t *testing.T) {
	alice := []CompareRow{withContract(row("0", "Transfer", withContract(row("1", ""), "c-new")), "c-old")}
	bob := []CompareRow{withContract(row("0", ""), "c-new")}
	c := &Comparison{
		Left: TraceSummary{UpdateID: "u1"}, Right: TraceSummary{UpdateID: "u1"},
		LeftRoots: alice, RightRoots: bob,
	}
	pairs := c.Pairs()
	if got, want := shape(pairs), "<0(=1)"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if got := pairs[0].Children[0].Right.EventID; got != "0" {
		t.Errorf("bob's create keeps its own id: got %q, want 0", got)
	}
}

func TestIDsAgree(t *testing.T) {
	same := identities([]CompareRow{withContract(row("1", "Archive"), "c1")})
	sameOther := identities([]CompareRow{withContract(row("0", "Accept", withContract(row("1", "Archive"), "c1")), "c0")})
	if !idsAgree(same, sameOther) {
		t.Error("one participant's views should agree")
	}
	moved := identities([]CompareRow{withContract(row("0", ""), "c1")})
	if idsAgree(identities([]CompareRow{withContract(row("1", ""), "c1")}), moved) {
		t.Error("the same contract at two ids should not agree")
	}
	reused := identities([]CompareRow{withContract(row("0", ""), "c9")})
	if idsAgree(identities([]CompareRow{withContract(row("0", "Transfer"), "c1")}), reused) {
		t.Error("one id holding two events should not agree")
	}
}
