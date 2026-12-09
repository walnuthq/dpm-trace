package render

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/walnuthq/dpm-trace/internal/model"
	"github.com/walnuthq/dpm-trace/internal/source"
)

func loadCompletion(t *testing.T, rel string) *model.Completion {
	t.Helper()
	c, err := model.LoadCompletion(filepath.Join("..", "..", rel))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// SubmitFailure is the compact view a user sees when `dpm trace submit` is
// rejected: what was sent, why it failed, and where to look next.
func TestSubmitFailureRendersTheRejection(t *testing.T) {
	c := loadCompletion(t, "tests/fixtures/compare/completion-fail.json")

	var buf bytes.Buffer
	SubmitFailure(&buf, c, nil, "", plain(), source.NewIndex(), 5)
	out := buf.String()

	if !strings.Contains(out, "submission failed") {
		t.Errorf("no failure banner in:\n%s", out)
	}
	if !strings.Contains(out, "FAILED_PRECONDITION") {
		t.Errorf("status code missing from:\n%s", out)
	}
}

// The "what you sent" block reads the submitted request, so a user can see the
// command without re-reading their shell history.
func TestSubmitFailureShowsTheCommand(t *testing.T) {
	c := loadCompletion(t, "tests/fixtures/compare/completion-fail.json")

	args := model.NewObject()
	args.Set("newOwner", "Bob::1220abcd")
	request := map[string]any{
		"commands": []any{
			map[string]any{"ExerciseCommand": map[string]any{
				"templateId":     "pkg:Asset:Asset",
				"choice":         "Transfer",
				"contractId":     "00abcdef0123456789",
				"choiceArgument": args,
			}},
		},
	}

	var buf bytes.Buffer
	SubmitFailure(&buf, c, request, "", plain(), source.NewIndex(), 5)
	out := buf.String()

	for _, want := range []string{"exercise", "Asset:Asset", "Transfer", "newOwner="} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// An interpretation failure has no completion, so the next step must read the
// captured rejection rather than look the command id up.
func TestSubmitFailureNextStepReadsTheCapturedRejection(t *testing.T) {
	c := loadCompletion(t, "examples/failed-withdraw.completion.json")

	cases := []struct {
		name       string
		exportPath string
		want       []string
	}{
		{"exported", "failure.json", []string{
			"dpm trace --completion-file failure.json",
		}},
		{"not exported", "", []string{
			"rerun with --export <file>",
			"dpm trace --completion-file <file>",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			SubmitFailure(&buf, c, nil, tc.exportPath, plain(), source.NewIndex(), 5)
			out := buf.String()

			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in:\n%s", want, out)
				}
			}
			// Neither a lookup nor a prepared file exists for a rejection.
			for _, unwanted := range []string{"--command-id", "--prepared"} {
				if strings.Contains(out, unwanted) {
					t.Errorf("unexpected %q in:\n%s", unwanted, out)
				}
			}
		})
	}
}

// PrepareFailure differs from SubmitFailure only in naming the step that failed.
func TestPrepareFailureNamesThePreparation(t *testing.T) {
	c := loadCompletion(t, "examples/failed-withdraw.completion.json")
	var buf bytes.Buffer
	PrepareFailure(&buf, c, nil, "", plain(), source.NewIndex(), 5)
	out := buf.String()
	if !strings.Contains(out, "preparation failed") || strings.Contains(out, "submission failed") {
		t.Errorf("prepare rejection header wrong:\n%s", out)
	}
}

func TestFormatCommandSummary(t *testing.T) {
	createArgs := model.NewObject()
	createArgs.Set("issuer", "Alice")
	createArgs.Set("name", "GOLD")

	create := map[string]any{"CreateCommand": map[string]any{
		"templateId": "pkg:Asset:Asset", "createArguments": createArgs,
	}}
	got := formatCommandSummary(create)
	if !strings.HasPrefix(got, "create ") || !strings.Contains(got, "Asset:Asset") {
		t.Errorf("create summary = %q", got)
	}
	if !strings.Contains(got, "issuer=Alice") {
		t.Errorf("arguments missing from %q", got)
	}

	exercise := map[string]any{"ExerciseCommand": map[string]any{
		"templateId": "pkg:Asset:Asset", "choice": "Burn", "contractId": "00abcdef0123456789",
	}}
	if got := formatCommandSummary(exercise); !strings.Contains(got, "exercise") || !strings.Contains(got, "Burn") {
		t.Errorf("exercise summary = %q", got)
	}

	// A --command-file command decodes to *model.Object, not a map.
	decoded, err := model.DecodeValue([]byte(`{"ExerciseCommand":{"templateId":"pkg:Asset:Asset","choice":"Burn","contractId":"00abcdef0123456789","choiceArgument":{"amount":"1.0"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	got = formatCommandSummary(decoded)
	if !strings.HasPrefix(got, "exercise ") || !strings.Contains(got, "Burn") || !strings.Contains(got, "amount=") {
		t.Errorf("decoded exercise summary = %q", got)
	}

	// An unrecognised shape must still render something rather than panic.
	if got := formatCommandSummary(map[string]any{"Mystery": 1}); got == "" {
		t.Error("unknown command rendered nothing")
	}
}

// Every argument is shown, in --arg flag order, with party ids shortened.
func TestSummarizeArgsShowsEveryField(t *testing.T) {
	party := "Issuer::12202128e9370cce285a108a60bcd95e1ede37bc25e027a3757cb7638f05c615db55"
	args := model.NewObject()
	args.Set("issuer", party)
	args.Set("owner", party)
	args.Set("name", "GOLD")
	args.Set("quantity", json.Number("0"))
	got := summarizeArgs(args)
	want := "issuer=Issuer::12202128...15db55  owner=Issuer::12202128...15db55  name=GOLD  quantity=0"
	if got != want {
		t.Errorf("summarizeArgs = %q, want %q", got, want)
	}
	if got := summarizeArgs(model.NewObject()); got != "" {
		t.Errorf("empty arguments rendered %q", got)
	}
	if got := summarizeArgs("not an object"); got != "" {
		t.Errorf("non-object rendered %q", got)
	}
}

func TestOrQuestion(t *testing.T) {
	if got := orQuestion(""); got != "?" {
		t.Errorf("empty = %q, want ?", got)
	}
	if got := orQuestion("Transfer"); got != "Transfer" {
		t.Errorf("value = %q", got)
	}
}

func TestCommandBodyPrefersTheFirstMatchingKey(t *testing.T) {
	obj := map[string]any{"createCommand": map[string]any{"templateId": "t"}}
	if _, ok := commandBody(obj, "CreateCommand", "createCommand"); !ok {
		t.Error("lower-camel key not matched")
	}
	if _, ok := commandBody(obj, "ExerciseCommand"); ok {
		t.Error("matched a key that is not present")
	}
}

// One message in several choices: the compact view lists them and says the
// completion cannot tell which one failed.
func TestSubmitFailureSaysWhenTheMessageIsAmbiguous(t *testing.T) {
	c := loadCompletion(t, "tests/fixtures/ambiguous-message/b-two.completion.json")
	index := source.NewIndex()
	index.LoadDamlYAML(filepath.Join("..", "..", "tests", "fixtures", "ambiguous-message", "daml.yaml"))

	request := map[string]any{"commands": []any{map[string]any{"ExerciseCommand": map[string]any{
		"templateId": "#ambiguous-message:B:B", "choice": "B_Two",
	}}}}

	var buf bytes.Buffer
	SubmitFailure(&buf, c, request, "", plain(), index, 5)
	out := buf.String()

	if !strings.Contains(out, "3 places contain this error message") {
		t.Errorf("no ambiguity note in:\n%s", out)
	}
	// The first match is in A, so it must not be labelled with the submitted B_Two.
	if strings.Contains(out, "in choice") {
		t.Errorf("first of several matches labelled with the submitted choice:\n%s", out)
	}
}

// A single match is not ambiguous, so no note; the note names --debug-info
// only when none was loaded.
func TestAmbiguityNote(t *testing.T) {
	if note := ambiguityNote(1, false, false); note != "" {
		t.Errorf("ambiguityNote(1) = %q", note)
	}
	if note := ambiguityNote(5, true, false); !strings.Contains(note, "more than 5 places") || !strings.Contains(note, "no --debug-info") {
		t.Errorf("ambiguityNote(5, capped, no debug info) = %q", note)
	}
	if note := ambiguityNote(2, false, true); strings.Contains(note, "--debug-info") {
		t.Errorf("ambiguityNote(2, debug info) = %q", note)
	}
}

// Debug info places each match in a choice; only the one in the choice
// exercise_trace names is kept.
func TestCompletionSourceDiagnosticsKeepsTheFailingChoice(t *testing.T) {
	c := loadCompletion(t, "tests/fixtures/ambiguous-message/b-two.completion.json")
	dir := filepath.Join("..", "..", "tests", "fixtures", "ambiguous-message")
	index := source.NewIndex()
	index.LoadDamlYAML(filepath.Join(dir, "daml.yaml"))
	index.LoadDebugInfo(filepath.Join(dir, "debug-info.json"))

	locations, capped := CompletionSourceDiagnostics(c, index, 5)
	if len(locations) != 1 || capped || filepath.Base(locations[0].Path) != "B.daml" || locations[0].Line != 21 {
		t.Fatalf("locations = %+v, capped = %v; want only B.daml:21", locations, capped)
	}
}
