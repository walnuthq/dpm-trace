package model

import (
	"strings"
	"testing"
)

// Captured from a real Canton: an interface choice carries interfaceId next to
// the template, a template choice carries interfaceId null.
func TestNormalizeKeepsTheInterfaceOfAnInterfaceChoice(t *testing.T) {
	trace := normalize(t, "tests/fixtures/interface-choice-update.json")

	var transfer, archive *Event
	for _, ev := range trace.EventsByID {
		switch ev.Choice {
		case "TransferFactory_Transfer":
			transfer = ev
		case "Archive":
			archive = ev
		}
	}
	if transfer == nil || archive == nil {
		t.Fatalf("missing events: transfer %v, archive %v", transfer, archive)
	}
	if !strings.HasSuffix(transfer.Interface, ":Splice.Api.Token.TransferInstructionV2:TransferFactory") {
		t.Errorf("interface = %q", transfer.Interface)
	}
	if !strings.HasSuffix(transfer.Template, ":MiniDemo.Asset:AssetTransferFactory") {
		t.Errorf("template = %q", transfer.Template)
	}
	if archive.Interface != "" {
		t.Errorf("archive interface = %q, want empty", archive.Interface)
	}
}

func TestArtifactKeepsTheInterface(t *testing.T) {
	ev := &Event{EventID: "0", Kind: KindExercise, Template: "p:M:T", Interface: "q:I:Iface", Choice: "C"}
	encoded, err := Encode(EventToJSON(ev))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if got := EventFromJSON(decoded).Interface; got != "q:I:Iface" {
		t.Errorf("interface = %q", got)
	}
	if got := EventToJSON(&Event{EventID: "1", Kind: KindCreate})["interface"]; got != nil {
		t.Errorf("interface of a create = %v, want null", got)
	}
}

// Field 8 of a prepared Exercise is interface_id.
func TestDecodePreparedExerciseInterface(t *testing.T) {
	identifier := func(pkg, module, entity string) []byte {
		return concat(pbString(1, pkg), pbString(2, module), pbString(3, entity))
	}
	node, err := decodeExercise(concat(
		pbString(2, "00cid"),
		pbBytes(4, identifier("p", "M", "T")),
		pbBytes(8, identifier("q", "I", "Iface")),
		pbString(9, "C"),
	))
	if err != nil {
		t.Fatal(err)
	}
	if node.Interface != "q:I:Iface" || node.Template != "p:M:T" {
		t.Errorf("interface %q, template %q", node.Interface, node.Template)
	}
	if got := node.event(nil, nil).Interface; got != "q:I:Iface" {
		t.Errorf("event interface = %q", got)
	}
}

func TestCompareRowCarriesTheInterface(t *testing.T) {
	ev := &Event{EventID: "0", Kind: KindExercise, Template: "p:M:T", Interface: "q:I:Iface", Choice: "C"}
	if got := EventCompareRow(ev, nil).json()["interface"]; got != "q:I:Iface" {
		t.Errorf("interface = %v", got)
	}
}
