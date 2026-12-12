package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/walnuthq/dpm-trace/internal/ledger"
)

// Everything a `trace`, `submit` or `prepare` against a real participant does
// after argument parsing goes through these paths, and nothing else in the
// suite reaches them: the goldens and lit tests all work from committed files.
// A stub participant covers the fetch, the retry policy and the error handling
// without needing Canton.

// stubLedger serves canned responses and records what it was asked for.
type stubLedger struct {
	server   *httptest.Server
	requests atomic.Int32
}

func newStubLedger(t *testing.T, routes map[string]func(w http.ResponseWriter, r *http.Request)) *stubLedger {
	t.Helper()
	stub := &stubLedger{}
	mux := http.NewServeMux()
	for path, handler := range routes {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			stub.requests.Add(1)
			handler(w, r)
		})
	}
	stub.server = httptest.NewServer(mux)
	t.Cleanup(stub.server.Close)
	return stub
}

func (s *stubLedger) url() string { return s.server.URL }

// rawUpdate is the shape the JSON Ledger API returns from update-by-id.
func rawUpdate() string {
	return `{"update":{"TransactionTree":{"updateId":"1220abcdef","offset":42,
	  "recordTime":"2026-01-01T00:00:00Z","synchronizerId":"local::1220ff",
	  "eventsById":{"0":{"CreatedEvent":{
	    "nodeId":0,"contractId":"00abc","templateId":"pkg:Asset:Asset",
	    "signatories":["Issuer"],"observers":["Alice"],"witnessParties":["Issuer"],
	    "createArgument":{"issuer":"Issuer","owner":"Alice","name":"GOLD","quantity":"100"}}}},
	  "rootNodeIds":[0]}}}`
}

func serveJSON(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func TestTraceAgainstAParticipant(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.UpdateByIDPath: serveJSON(rawUpdate()),
	})

	stdout, stderr, code := capture(t, func() int {
		return runTrace([]string{"1220abcdef", "--ledger-url", stub.url(), "--read-as", "Issuer", "--color", "never"})
	})
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	for _, want := range []string{"Canton trace", "1220abcdef", "CREATE Asset:Asset", "signatories: Issuer", "quantity: 100"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in:\n%s", want, stdout)
		}
	}
	// The projection caveat must survive a live fetch, not only a replayed file.
	if !strings.Contains(stdout, "participant projection") {
		t.Errorf("no projection label in:\n%s", stdout)
	}
}

// --export writes a portable artifact; --print-json returns before exporting,
// which is the ordering cli.py uses.
func TestTraceExportAndPrintJSON(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.UpdateByIDPath: serveJSON(rawUpdate()),
	})
	dir := t.TempDir()

	exported := filepath.Join(dir, "trace.json")
	_, stderr, code := capture(t, func() int {
		return runTrace([]string{"1220abcdef", "--ledger-url", stub.url(), "--read-as", "Issuer",
			"--export", exported, "--color", "never"})
	})
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	data, err := os.ReadFile(exported)
	if err != nil {
		t.Fatalf("artifact not written: %v", err)
	}
	var artifact map[string]any
	if err := json.Unmarshal(data, &artifact); err != nil {
		t.Fatalf("artifact is not JSON: %v", err)
	}
	if artifact["schema"] != "dpm-trace/trace-artifact/v0" {
		t.Errorf("schema = %v", artifact["schema"])
	}

	notWritten := filepath.Join(dir, "skipped.json")
	stdout, _, code := capture(t, func() int {
		return runTrace([]string{"1220abcdef", "--ledger-url", stub.url(), "--read-as", "Issuer",
			"--print-json", "--export", notWritten})
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(notWritten); err == nil {
		t.Error("--print-json must return before --export writes, as run_trace does")
	}
	if !strings.Contains(stdout, "eventsById") {
		t.Errorf("--print-json did not emit the trace:\n%s", stdout)
	}
}

// A participant that rejects the call must surface its status and body, not a
// bare failure.
func TestTraceReportsAnHTTPError(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.UpdateByIDPath: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"INVALID_ARGUMENT","cause":"bad update id"}`))
		},
	})

	_, stderr, code := capture(t, func() int {
		return runTrace([]string{"1220abcdef", "--ledger-url", stub.url(), "--read-as", "Issuer", "--color", "never"})
	})
	if code == 0 {
		t.Fatal("exit 0 for an HTTP 400")
	}
	for _, want := range []string{"400", "INVALID_ARGUMENT"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("missing %q in stderr: %s", want, stderr)
		}
	}
}

// 5xx is transient, so the client retries. A participant that fails once and
// then succeeds must produce a trace, not an error.
func TestTraceRetriesTransientFailures(t *testing.T) {
	var attempts atomic.Int32
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.UpdateByIDPath: func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(rawUpdate()))
		},
	})

	stdout, stderr, code := capture(t, func() int {
		return runTrace([]string{"1220abcdef", "--ledger-url", stub.url(), "--read-as", "Issuer", "--color", "never"})
	})
	if code != 0 {
		t.Fatalf("exit %d after a retryable failure, stderr: %s", code, stderr)
	}
	if got := attempts.Load(); got < 2 {
		t.Errorf("attempts = %d, want the 503 retried", got)
	}
	if !strings.Contains(stdout, "CREATE Asset:Asset") {
		t.Errorf("no trace after retry:\n%s", stdout)
	}
}

// submit-and-wait returns the update id, which is what the command prints so it
// can be piped into `dpm trace`.
func TestSubmitPrintsTheUpdateID(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.SubmitAndWaitPath: serveJSON(`{"updateId":"1220submitted","completionOffset":77}`),
	})

	stdout, stderr, code := capture(t, func() int {
		return runSubmit([]string{
			"--ledger-url", stub.url(), "--act-as", "Alice::1220aa",
			"--template", "#pkg:Asset:Asset",
			"--arg", "issuer=Alice::1220aa", "--arg", "quantity=100",
		})
	})
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "1220submitted" {
		t.Errorf("stdout = %q, want just the update id", stdout)
	}
}

// A rejected submission is not a crash: --allow-fail turns it into completion
// data the failure workflows consume.
func TestSubmitAllowFailEmitsCompletionJSON(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.SubmitAndWaitPath: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"DAML_FAILURE","cause":"Insufficient balance"}`))
		},
	})

	stdout, _, _ := capture(t, func() int {
		return runSubmit([]string{
			"--ledger-url", stub.url(), "--act-as", "Alice::1220aa",
			"--template", "#pkg:Asset:Asset", "--choice", "Withdraw",
			"--contract-id", "00abc", "--arg", "amount=500",
			"--allow-fail", "--print-json",
		})
	})
	var completion map[string]any
	if err := json.Unmarshal([]byte(stdout), &completion); err != nil {
		t.Fatalf("--allow-fail --print-json did not emit JSON: %v\n%s", err, stdout)
	}
	if completion["code"] != "DAML_FAILURE" {
		t.Errorf("completion = %v", completion)
	}
}

// prepare returns the transaction the participant would commit, exported as a
// prepared artifact for later comparison.
func TestPrepareExportsAnArtifact(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.InteractiveSubmissionPath: serveJSON(
			`{"preparedTransactionHash":"aabbcc","preparedTransaction":{"transaction":{}}}`),
	})
	exported := filepath.Join(t.TempDir(), "prepared.json")

	_, stderr, code := capture(t, func() int {
		return runPrepare([]string{
			"--ledger-url", stub.url(), "--act-as", "Alice::1220aa",
			"--template", "#pkg:Asset:Asset", "--arg", "quantity=1",
			"--export", exported,
		})
	})
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	data, err := os.ReadFile(exported)
	if err != nil {
		t.Fatalf("prepared artifact not written: %v", err)
	}
	if !strings.Contains(string(data), "aabbcc") {
		t.Errorf("preparation hash missing from the artifact:\n%s", data)
	}
}

// A rejected prepare renders like a rejected submit: the summary, the source
// line from --daml-yaml, and the body exported for --completion-file.
func TestPrepareRejectionRendersLikeSubmit(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.InteractiveSubmissionPath: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"DAML_FAILURE","cause":"Interpretation error: Error: User failure: UNHANDLED_EXCEPTION/DA.Exception.AssertionFailed:AssertionFailed (error category 9): Insufficient balance"}`))
		},
	})
	dir := t.TempDir()
	exported := filepath.Join(dir, "rejection.json")
	if err := os.WriteFile(filepath.Join(dir, "daml.yaml"), []byte("sdk-version: 3.7.1\nname: asset\nsource: daml\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "daml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "daml", "Asset.daml"), []byte("module Asset where\n\nf = assertMsg \"Insufficient balance\" True\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := capture(t, func() int {
		return runPrepare([]string{
			"--ledger-url", stub.url(), "--act-as", "Alice::1220aa",
			"--commands", writeCommandFile(t, dir),
			"--daml-yaml", filepath.Join(dir, "daml.yaml"),
			"--export", exported, "--color", "never",
		})
	})
	if code != 1 {
		t.Errorf("exit %d, want 1 for a rejection", code)
	}
	for _, want := range []string{
		"preparation failed", "DAML_FAILURE",
		"exercise", "Withdraw",
		"Asset.daml:3:16  in choice Asset:Asset.Withdraw",
		"dpm trace --completion-file " + exported,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in:\n%s\nstderr: %s", want, stdout, stderr)
		}
	}
	for _, unwanted := range []string{"&{", "--prepared"} {
		if strings.Contains(stdout, unwanted) {
			t.Errorf("unexpected %q in:\n%s", unwanted, stdout)
		}
	}
	data, err := os.ReadFile(exported)
	if err != nil {
		t.Fatalf("rejection not exported: %v", err)
	}
	if !strings.Contains(string(data), "DAML_FAILURE") {
		t.Errorf("exported %s, want the rejection body", data)
	}
}

// writeCommandFile writes a --commands file, which decodes to *model.Object
// rather than the map flag-built commands use.
func writeCommandFile(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "commands.json")
	body := `[{"ExerciseCommand":{"templateId":"#asset:Asset:Asset","contractId":"00abc","choice":"Withdraw","choiceArgument":{"amount":"500"}}}]`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// compare fetches both sides from the participant when given two update ids.
func TestCompareFetchesBothUpdates(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.UpdateByIDPath: serveJSON(rawUpdate()),
	})

	stdout, stderr, code := capture(t, func() int {
		return runCompare([]string{"1220aaa", "1220bbb",
			"--ledger-url", stub.url(), "--read-as", "Issuer", "--color", "never"})
	})
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.Contains(stdout, "update-vs-update") {
		t.Errorf("no comparison rendered:\n%s", stdout)
	}
	if got := stub.requests.Load(); got != 2 {
		t.Errorf("made %d requests, want one per side", got)
	}
}

// --command-id looks a failed submission up in the completion stream.
func TestTraceByCommandID(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.CompletionsPath: serveJSON(`[{"completionResponse":{"Completion":{"value":{
		  "commandId":"cmd-1","status":{"code":9,"message":"Insufficient balance"},
		  "offset":12,"updateId":""}}}}]`),
	})

	stdout, stderr, code := capture(t, func() int {
		return runTrace([]string{"--command-id", "cmd-1",
			"--ledger-url", stub.url(), "--act-as", "Alice::1220aa", "--color", "never"})
	})
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	for _, want := range []string{"completion", "cmd-1", "Insufficient balance"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in:\n%s", want, stdout)
		}
	}
}

// A 401 or 403 names its likely cause on every command that calls the
// participant. submit and prepare render it like a rejection, but without the
// Next steps, since there is no completion; it fails even with --allow-fail.
func TestAuthErrorsHintAtTheCause(t *testing.T) {
	refuse := func(status int) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"code":"NA","cause":"A security-sensitive error has been received"}`))
		}
	}
	// A JWT whose sub is "limited"; the participant user it acts as.
	token := "eyJhbGciOiJIUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"limited"}`)) + ".c2ln"
	create := []string{"--template", "#pkg:Asset:Asset", "--arg", "quantity=1"}

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
			ledger.UpdateByIDPath:            refuse(status),
			ledger.InteractiveSubmissionPath: refuse(status),
			ledger.SubmitAndWaitPath:         refuse(status),
			ledger.CompletionsPath:           refuse(status),
		})
		auth := []string{"--ledger-url", stub.url(), "--token", token, "--color", "never"}
		submission := append(append([]string{}, auth...), append([]string{"--act-as", "Alice::1220aa", "--read-as", "Bob::1220bb"}, create...)...)
		actAndRead := `check that user "limited" exists on this participant and has CanActAs for Alice::1220aa and CanReadAs (or CanActAs) for Bob::1220bb`
		readAlice := `check that user "limited" exists on this participant and has CanReadAs (or CanActAs) for Alice::1220aa`
		expired := "the participant rejected the token"
		code := fmt.Sprintf("HTTP %d", status)

		for _, tc := range []struct {
			name             string
			run              func() int
			title            string // the rendered block's first line; "" for a plain error on stderr
			want401, want403 string
		}{
			{"trace", func() int { return runTrace(append([]string{"1220abcdef", "--read-as", "Alice::1220aa"}, auth...)) }, "", expired, readAlice},
			{"trace --command-id", func() int {
				return runTrace(append([]string{"--command-id", "cmd-1", "--act-as", "Alice::1220aa"}, auth...))
			}, "", expired, readAlice},
			{"prepare", func() int { return runPrepare(submission) }, "✗ preparation failed  " + code, expired, actAndRead},
			{"prepare --print-json", func() int { return runPrepare(append(submission, "--print-json")) }, "", expired, actAndRead},
			{"submit", func() int { return runSubmit(submission) }, "✗ submission failed  " + code, expired, actAndRead},
			{"submit --allow-fail", func() int { return runSubmit(append(submission, "--allow-fail")) }, "✗ submission failed  " + code, expired, actAndRead},
			{"submit --allow-fail --print-json", func() int { return runSubmit(append(submission, "--allow-fail", "--print-json")) }, "", expired, actAndRead},
			{"submit without a token", func() int {
				return runSubmit(append([]string{"--ledger-url", stub.url(), "--act-as", "Alice::1220aa", "--color", "never"}, create...))
			}, "✗ submission failed  " + code, "the participant requires a token", `check that the token's user exists on this participant and has CanActAs for Alice::1220aa`},
		} {
			t.Run(fmt.Sprintf("%d/%s", status, tc.name), func(t *testing.T) {
				stdout, stderr, exit := capture(t, tc.run)
				if exit != 1 {
					t.Errorf("exit %d, want 1", exit)
				}
				hint := "hint: " + tc.want403
				if status == http.StatusUnauthorized {
					hint = "hint: " + tc.want401
				}
				if tc.title == "" {
					for _, w := range []string{code, hint} {
						if !strings.Contains(stderr, w) {
							t.Errorf("missing %q in stderr: %s", w, stderr)
						}
					}
					if strings.TrimSpace(stdout) != "" {
						t.Errorf("stdout should be empty, got:\n%s", stdout)
					}
					return
				}
				for _, w := range []string{tc.title + "\n", "'A security-sensitive error has been received'", hint, "(what you sent)"} {
					if !strings.Contains(stdout, w) {
						t.Errorf("missing %q in:\n%s", w, stdout)
					}
				}
				if strings.Contains(stdout, "Next") {
					t.Errorf("Next steps for a request that never reached the command:\n%s", stdout)
				}
			})
		}
	}
}

// A 401 or 403 writes no export, says so, and leaves an older file at that path
// alone, so it is not read as this result.
func TestAuthErrorNamesTheExportNotWritten(t *testing.T) {
	stub := newStubLedger(t, map[string]func(http.ResponseWriter, *http.Request){
		ledger.SubmitAndWaitPath: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"NA","cause":"A security-sensitive error has been received"}`))
		},
	})
	dir := t.TempDir()
	stale := filepath.Join(dir, "stale.json")
	if err := os.WriteFile(stale, []byte(`{"code":"DAML_FAILURE"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{stale, filepath.Join(dir, "new.json")} {
		stdout, stderr, code := capture(t, func() int {
			return runSubmit([]string{"--ledger-url", stub.url(), "--act-as", "Alice::1220aa",
				"--template", "#pkg:Asset:Asset", "--arg", "quantity=1", "--export", path, "--color", "never"})
		})
		if code != 1 {
			t.Fatalf("exit %d, stderr: %s", code, stderr)
		}
		if want := "not written: " + path; !strings.Contains(stdout, want) {
			t.Errorf("missing %q in:\n%s", want, stdout)
		}
	}
	if data, _ := os.ReadFile(stale); string(data) != `{"code":"DAML_FAILURE"}` {
		t.Errorf("older export changed: %s", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.json")); !os.IsNotExist(err) {
		t.Errorf("export written for a 403: %v", err)
	}
}
