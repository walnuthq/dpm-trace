package model

import (
	"fmt"
	"strings"
	"testing"
)

func decodeForTest(t *testing.T, text string) any {
	t.Helper()
	value, err := DecodeValue([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func changeSummary(changes []ValueChange) string {
	parts := make([]string, 0, len(changes))
	for _, c := range changes {
		left, right := "<missing>", "<missing>"
		if c.LeftOK {
			left = fmt.Sprint(c.Left)
		}
		if c.RightOK {
			right = fmt.Sprint(c.Right)
		}
		parts = append(parts, c.Path+": "+left+" → "+right)
	}
	return strings.Join(parts, "; ")
}

// A change deep in a record is reported at its own path, so the diff names the
// field that moved instead of printing the whole record on both sides.
func TestValueChangesPaths(t *testing.T) {
	cases := []struct {
		name, left, right, want string
	}{
		{"nested record", `{"terms": {"price": {"amount": "12.75", "currency": "USD"}}}`,
			`{"terms": {"price": {"amount": "13", "currency": "USD"}}}`,
			"terms.price.amount: 12.75 → 13"},
		{"list element", `{"cids": ["a", "b", "c"]}`, `{"cids": ["a", "x", "c"]}`,
			"cids[1]: b → x"},
		{"list grows", `{"cids": ["a"]}`, `{"cids": ["a", "b"]}`,
			"cids[1]: <missing> → b"},
		{"list shrinks", `{"cids": ["a", "b"]}`, `{"cids": ["a"]}`,
			"cids[1]: b → <missing>"},
		{"field added", `{"a": 1}`, `{"a": 1, "b": 2}`, "b: <missing> → 2"},
		{"variant same tag", `{"fee": {"tag": "Flat", "value": {"amount": "1"}}}`,
			`{"fee": {"tag": "Flat", "value": {"amount": "2"}}}`, "fee.amount: 1 → 2"},
		{"optional none to some", `{"limit": null}`, `{"limit": "5"}`, "limit: <nil> → 5"},
		{"root scalar", `"a"`, `"b"`, ": a → b"},
		{"number equals string", `{"n": 1}`, `{"n": "1"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := changeSummary(ValueChanges("", decodeForTest(t, tc.left), decodeForTest(t, tc.right)))
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// A different tag is a different constructor: its fields are not comparable,
// so the whole variant is reported.
func TestValueChangesVariantTagChange(t *testing.T) {
	changes := ValueChanges("", decodeForTest(t, `{"s": {"tag": "Cash", "value": {}}}`),
		decodeForTest(t, `{"s": {"tag": "Delivery", "value": {"days": 2}}}`))
	if len(changes) != 1 || changes[0].Path != "s" {
		t.Fatalf("changes = %s, want one change at s", changeSummary(changes))
	}
	if tag, _ := VariantTag(changes[0].Right.(*Object)); tag != "Delivery" {
		t.Errorf("right side = %v, want the Delivery variant", changes[0].Right)
	}
}

func TestValueChangesPrefix(t *testing.T) {
	got := changeSummary(ValueChanges("result", decodeForTest(t, `{"x": 1}`), decodeForTest(t, `{"x": 2}`)))
	if got != "result.x: 1 → 2" {
		t.Errorf("got %q", got)
	}
}

// The JSON lists changed paths ahead of the full records, so a script does not
// have to diff the two trees itself.
func TestComparisonJSONListsChanges(t *testing.T) {
	row := func(payload string) CompareRow {
		return CompareRow{EventID: "#1:0", Kind: KindCreate, Template: "pkg:M:T", Value: decodeForTest(t, payload)}
	}
	c := &Comparison{
		LeftRoots:  []CompareRow{row(`{"a": {"b": 1}}`)},
		RightRoots: []CompareRow{row(`{"a": {"b": 2}}`)},
	}
	diff := c.JSON()["diff"].(map[string]any)
	changes := diff["changes"].([]any)
	if len(changes) != 1 {
		t.Fatalf("changes = %v, want one", changes)
	}
	entry := changes[0].(map[string]any)
	if entry["path"] != "a.b" || entry["event"] != "create M:T" || entry["change"] != "changed" {
		t.Errorf("entry = %v", entry)
	}
}

// A stakeholder change is reported in the JSON as it is in the text views, and
// "field" keeps it apart from a payload field with the same name.
func TestComparisonJSONListsStakeholderChanges(t *testing.T) {
	row := func(observers ...string) CompareRow {
		return CompareRow{EventID: "#1:0", Kind: KindCreate, Template: "pkg:M:T",
			Value: decodeForTest(t, `{"observers": 1}`), Observers: observers}
	}
	c := &Comparison{LeftRoots: []CompareRow{row()}, RightRoots: []CompareRow{row("Bob::1220")}}
	changes := c.JSON()["diff"].(map[string]any)["changes"].([]any)
	if len(changes) != 1 {
		t.Fatalf("changes = %v, want the observers change", changes)
	}
	entry := changes[0].(map[string]any)
	if entry["field"] != "observers" || entry["path"] != "observers" {
		t.Errorf("entry = %v", entry)
	}
}
