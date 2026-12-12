package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/walnuthq/dpm-trace/internal/config"
	"github.com/walnuthq/dpm-trace/internal/ledger"

	"github.com/walnuthq/dpm-trace/internal/model"
	"github.com/walnuthq/dpm-trace/internal/render"
	"github.com/walnuthq/dpm-trace/internal/source"
)

// runCompare compares two committed updates. Ports the update-vs-update branch
// of run_compare.
func runCompare(args []string) int {
	if wantsHelp(args) {
		commandHelp(os.Stdout, "dpm trace compare <a.json> <b.json> [flags]\n  dpm trace compare <update-id-a> <update-id-b> --ledger-url <url> --read-as <party> [flags]\n  dpm trace compare --prepared <prepared.json> --update <trace.json> [flags]\n  dpm trace compare --prepared <prepared.json> --command-id <id> --ledger-url <url> --act-as <party> [flags]\n  dpm trace compare --prepared <prepared.json> --completion-file <completion.json> [flags]", "Compare prepared transactions, committed updates, or completions.", compareFlags, "")
		return 0
	}
	var (
		targets            []string
		prepared           string
		update             string
		completionFile     string
		commandID          string
		actAs              []string
		ledgerURL          string
		scanURL            string
		readAs             []string
		token              string
		tokenFile          string
		configPath         string
		dar                []string
		damlYAML           []string
		sourceRoots        []string
		debugInfo          []string
		damlc              string
		logFile            []string
		printJSON          bool
		exitCode           bool
		full               bool
		colorMode          = "auto"
		completionUserID   string
		beginExclusive     string
		completionLimit    = 100
		completionTimeout  = 1000
		maxSourceLocations = 5
	)
	// Same contract as prepare and submit: the parser accepts exactly what this
	// command's help lists, so a flag cannot be swallowed without being
	// documented, or documented without working.
	accepted := acceptedFlags(compareFlags)

	for i := 0; i < len(args); i++ {
		if arg := args[i]; strings.HasPrefix(arg, "-") && !accepted[arg] {
			fmt.Fprintf(os.Stderr, "error: unknown flag %q for dpm trace compare\n", arg)
			return 2
		}
		switch arg := args[i]; arg {
		case "--print-json":
			printJSON = true
		case "--exit-code":
			exitCode = true
		case "--full":
			full = true
		case "--color":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --color requires a value")
				return 2
			}
			i++
			colorMode = args[i]
		case "--prepared":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --prepared requires a path")
				return 2
			}
			i++
			prepared = args[i]
		case "--update":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --update requires a value")
				return 2
			}
			i++
			update = args[i]
		case "--completion-file":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --completion-file requires a path")
				return 2
			}
			i++
			completionFile = args[i]
		case "--ledger-url", "--submitter", "--participant-url":
			warnDeprecated(arg)
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "error: %s requires a URL\n", arg)
				return 2
			}
			i++
			ledgerURL = args[i]
		case "--scan-url":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --scan-url requires a URL")
				return 2
			}
			i++
			scanURL = args[i]
		case "--act-as":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --act-as requires a party id")
				return 2
			}
			i++
			party, ok := partyFlag(arg, args[i])
			if !ok {
				return 2
			}
			actAs = append(actAs, party)
		case "--read-as", "--party":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "error: %s requires a party id\n", arg)
				return 2
			}
			i++
			party, ok := partyFlag(arg, args[i])
			if !ok {
				return 2
			}
			readAs = append(readAs, party)
		case "--token":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --token requires a value")
				return 2
			}
			i++
			token = args[i]
		case "--token-file", "--access-token-file":
			warnDeprecated(arg)
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "error: %s requires a path\n", arg)
				return 2
			}
			i++
			tokenFile = args[i]
		case "--config":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --config requires a path")
				return 2
			}
			i++
			configPath = args[i]
		case "--dar":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --dar requires a path")
				return 2
			}
			i++
			dar = append(dar, args[i])
		case "--command-id":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --command-id requires a value")
				return 2
			}
			i++
			commandID = args[i]
		case "--daml-yaml":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --daml-yaml requires a path")
				return 2
			}
			i++
			damlYAML = append(damlYAML, args[i])
		case "--source-root":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --source-root requires a path")
				return 2
			}
			i++
			sourceRoots = append(sourceRoots, args[i])
		case "--debug-info":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --debug-info requires a path")
				return 2
			}
			i++
			debugInfo = append(debugInfo, args[i])
		case "--damlc":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --damlc requires a value")
				return 2
			}
			i++
			damlc = args[i]
		case "--log-file":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --log-file requires a path")
				return 2
			}
			i++
			logFile = append(logFile, args[i])
		case "--completion-user-id":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --completion-user-id requires a value")
				return 2
			}
			i++
			completionUserID = args[i]
		case "--begin-exclusive":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --begin-exclusive requires a value")
				return 2
			}
			i++
			// int("") raises; an explicitly empty value is a mistake, not zero.
			if strings.TrimSpace(args[i]) == "" {
				fmt.Fprintln(os.Stderr, "error: --begin-exclusive must be an integer offset")
				return 2
			}
			beginExclusive = args[i]
		case "--completion-limit":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --completion-limit requires a value")
				return 2
			}
			i++
			if n, err := strconv.Atoi(args[i]); err == nil {
				completionLimit = n
			}
		case "--completion-timeout-ms":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --completion-timeout-ms requires a value")
				return 2
			}
			i++
			if n, err := strconv.Atoi(args[i]); err == nil {
				completionTimeout = n
			}
		case "--max-source-locations":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --max-source-locations requires a value")
				return 2
			}
			i++
			if n, err := strconv.Atoi(args[i]); err == nil {
				maxSourceLocations = n
			}
		case "-v", "--verbose":
			full = true
		default:
			// Without this guard an unknown flag becomes a positional and is
			// fetched as an update id, so a typo reports "update not found".
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "error: unknown flag %q\n", arg)
				return 2
			}
			targets = append(targets, arg)
		}
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	ledgerURL = config.String(ledgerURL, cfg, "DPM_TRACE_LEDGER_URL", "ledgerUrl", "ledger_url")
	scanURL = config.String(scanURL, cfg, "DPM_TRACE_SCAN_URL", "scanUrl", "scan_url")
	token = config.String(token, cfg, "DPM_TRACE_TOKEN", "token")
	tokenFile = config.String(tokenFile, cfg, "DPM_TRACE_TOKEN_FILE", "tokenFile", "token_file")
	if len(readAs) == 0 {
		readAs = config.Strings(nil, cfg, "DPM_TRACE_READ_AS", "readAs", "read_as", "party")
	}
	// A source index so a prepared-vs-completion comparison can resolve the
	// rejection to source, the way `trace --completion-file` does.
	index := buildSourceIndex(sourceFlags{
		debugInfo: debugInfo, damlYAML: damlYAML, sourceRoots: sourceRoots, dar: dar,
		damlc: orDefaultString(damlc, "dpm"),
	}, os.Stderr)

	fetch := traceFetcher{
		ledgerURL: ledgerURL, scanURL: scanURL, readAs: readAs,
		token: token, tokenFile: tokenFile,
	}
	lookup := completionLookup{
		ledgerURL: ledgerURL, actAs: actAs, readAs: readAs,
		token: token, tokenFile: tokenFile, commandID: commandID,
		userID: completionUserID, beginExclusive: beginExclusive,
		limit: completionLimit, timeoutMs: completionTimeout,
		logFile: logFile,
	}

	if prepared != "" {
		return runComparePrepared(prepared, update, completionFile, printJSON, full, exitCode, colorMode, fetch, lookup, index, maxSourceLocations)
	}

	if len(targets) != 2 {
		fmt.Fprintln(os.Stderr, "error: usage: dpm trace compare <update-a> <update-b> or --prepared prepared.json --update <update-id>")
		return 2
	}

	left, err := fetch.trace(targets[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	right, err := fetch.trace(targets[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	comparison := model.CompareTraces(left, right)
	if printJSON {
		encoded, err := model.Encode(comparison.JSON())
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 2
		}
		fmt.Println(string(encoded))
	} else {
		render.UpdateComparison(os.Stdout, comparison, render.ColorFromMode(colorMode, isTTY()), !full)
	}
	return compareExit(exitCode, render.UpdateComparisonDiffers(comparison))
}

// compareExit follows diff: 1 for a difference only when --exit-code asks for
// it; errors return 2 before reaching here.
func compareExit(exitCode, differs bool) int {
	if exitCode && differs {
		return 1
	}
	return 0
}

// traceFetcher resolves a compare target: an artifact file if one exists at
// that path, otherwise an update id fetched from a participant.
// Ports fetch_trace_for_compare.
type traceFetcher struct {
	ledgerURL string
	scanURL   string
	readAs    []string
	token     string
	tokenFile string
}

func (f traceFetcher) trace(target string) (*model.Trace, error) {
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		artifact, err := model.LoadTraceArtifact(target)
		if err != nil {
			return nil, err
		}
		return model.TraceFromArtifact(artifact)
	}

	updateID := extractUpdateID(target)
	parties := ledger.ParseParties(f.readAs)
	resolvedToken, err := ledger.ResolveToken(f.token, f.tokenFile)
	if err != nil {
		return nil, err
	}

	var (
		raw       *model.Object
		sourceTag string
		url       string
	)
	switch {
	case f.scanURL != "":
		raw, sourceTag, url, err = ledger.New(f.scanURL, resolvedToken).LoadScanUpdate(updateID)
	case f.ledgerURL != "":
		raw, sourceTag, url, err = ledger.New(f.ledgerURL, resolvedToken).LoadUpdate(updateID, parties)
	default:
		return nil, ledger.ErrNoSource
	}
	if err != nil {
		return nil, err
	}
	return model.NormalizeTrace(raw, sourceTag, url, parties)
}

var updateURLPattern = regexp.MustCompile(`/update/([^/?#]+)`)

// extractUpdateID accepts a bare update id or a CantonScan update URL.
// Ports extract_update_id.
func extractUpdateID(target string) string {
	if match := updateURLPattern.FindStringSubmatch(target); match != nil {
		return match[1]
	}
	return target
}

// runComparePrepared compares a prepared command against a committed update.
func runComparePrepared(preparedPath, update, completionFile string, printJSON, full, exitCode bool, colorMode string, fetch traceFetcher, lookup completionLookup, index *source.Index, maxSourceLocations int) int {
	// --update wins when both are given, as run_compare checks args.update
	// first. Reversing it silently runs a different comparison.
	if update == "" && (completionFile != "" || lookup.commandID != "") {
		return runComparePreparedCompletion(preparedPath, completionFile, printJSON, full, exitCode, colorMode, lookup, index, maxSourceLocations)
	}
	if update == "" {
		fmt.Fprintln(os.Stderr, "error: --prepared needs --update, --command-id, or --completion-file")
		return 2
	}
	artifact, err := model.LoadPreparedArtifact(preparedPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	trace, err := fetch.trace(update)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	comparison := model.ComparePreparedToTrace(artifact, trace)
	if printJSON {
		encoded, err := model.Encode(comparison.JSON())
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 2
		}
		fmt.Println(string(encoded))
	} else {
		render.PreparedUpdateComparison(os.Stdout, comparison, render.ColorFromMode(colorMode, isTTY()), !full)
	}
	return compareExit(exitCode, render.PreparedUpdateComparisonDiffers(comparison))
}

// runComparePreparedCompletion compares a prepared command against a captured
// completion. Source diagnostics need internal/source and are not applied.
func runComparePreparedCompletion(preparedPath, completionPath string, printJSON, full, exitCode bool, colorMode string, lookup completionLookup, index *source.Index, maxSourceLocations int) int {
	prepared, err := model.LoadPreparedArtifact(preparedPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	var completion *model.Completion
	if completionPath != "" {
		completion, err = model.LoadCompletion(completionPath)
	} else {
		completion, err = lookup.fetch()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	completion.Raw = model.AttachLogMatches(completion.Raw, lookup.logFile)

	comparison := model.ComparePreparedToCompletion(prepared, completion)
	if printJSON {
		encoded, err := model.Encode(comparison.JSON())
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 2
		}
		fmt.Println(string(encoded))
	} else {
		render.PreparedCompletionComparison(os.Stdout, comparison, render.ColorFromMode(colorMode, isTTY()), !full, index, maxSourceLocations)
	}
	// A failed or pending completion is not the committed transaction the
	// prepared one promised.
	return compareExit(exitCode, !comparison.CommittedUpdateAvailable)
}

// completionLookup resolves --command-id against a participant, for the
// prepared-vs-completion comparison.
type completionLookup struct {
	ledgerURL      string
	actAs          []string
	readAs         []string
	token          string
	tokenFile      string
	commandID      string
	userID         string
	beginExclusive string
	limit          int
	timeoutMs      int
	logFile        []string
}

func (l completionLookup) fetch() (*model.Completion, error) {
	resolvedToken, err := ledger.ResolveToken(l.token, l.tokenFile)
	if err != nil {
		return nil, err
	}
	parties := make([]string, 0, len(l.actAs)+len(l.readAs))
	parties = append(parties, l.actAs...)
	parties = append(parties, l.readAs...)
	return ledger.New(l.ledgerURL, resolvedToken).FetchCompletion(ledger.CompletionLookup{
		CommandID:      l.commandID,
		Parties:        ledger.ParseParties(parties),
		UserID:         l.userID,
		BeginExclusive: l.beginExclusive,
		Limit:          l.limit,
		TimeoutMs:      l.timeoutMs,
	})
}
