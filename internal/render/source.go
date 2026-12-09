package render

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/walnuthq/dpm-trace/internal/model"
	"github.com/walnuthq/dpm-trace/internal/source"
)

// CompletionSourceDiagnostics resolves a completion's failure message against
// the loaded sources, most specific needle first, deduplicated by position.
// With debug info, matches outside the choice named in exercise_trace are
// dropped when at least one falls inside it.
// Ports completion_source_diagnostics.
func CompletionSourceDiagnostics(c *model.Completion, index *source.Index, maxLocations int) ([]source.Location, bool) {
	if index == nil || !index.HasSources() {
		return nil, false
	}
	_, message := c.StatusFields()

	seen := map[string]bool{}
	var found []source.Location
	for _, needle := range source.Needles(scalarText(message)) {
		for _, loc := range index.FindFailureText(needle, 5) {
			key := fmt.Sprintf("%s\x00%d\x00%d", loc.Path, loc.Line, loc.Column)
			if !seen[key] {
				seen[key] = true
				found = append(found, loc)
			}
		}
	}
	found = inFailingChoice(found, index, failingChoice(c))

	if len(found) > maxLocations {
		return found[:maxLocations], true
	}
	return found, false
}

// failingChoice returns the innermost choice in exercise_trace as a debug-info
// qualified name, "Module:Template.Choice".
func failingChoice(c *model.Completion) string {
	match := exerciseTraceChoice.FindStringSubmatch(contextString(c, "exercise_trace"))
	if match == nil {
		return ""
	}
	return match[1] + ":" + match[2] + "." + match[3]
}

// "in choice <pkg>:<Module>:<Template>:<Choice> on contract ..."; the first
// line is the innermost choice.
var exerciseTraceChoice = regexp.MustCompile(`in choice [^:\s]+:([^:\s]+):([^:\s]+):([^:\s]+)`)

// inFailingChoice keeps the matches debug info places inside choice, or all of
// them when none is.
func inFailingChoice(locations []source.Location, index *source.Index, choice string) []source.Location {
	if choice == "" || !index.HasDebugInfo() {
		return locations
	}
	var kept []source.Location
	for _, loc := range locations {
		if kind, label, ok := index.EntityContaining(loc.Path, loc.Line); ok && kind == "choice" && label == choice {
			loc.Label += ", in choice " + choice + " by debug info"
			kept = append(kept, loc)
		}
	}
	if len(kept) == 0 {
		return locations
	}
	return kept
}

// SourceDiagnostic renders one location as a snippet with a caret.
// Ports render_source_diagnostic.
func SourceDiagnostic(loc source.Location, index *source.Index, color Color) string {
	if index == nil {
		return index.FormatLocation(loc)
	}
	rendered := index.Snippet(loc, 2)
	lines := strings.Split(rendered, "\n")
	if len(lines) == 0 {
		return index.FormatLocation(loc)
	}
	lines[0] = color.Apply(lines[0], "cyan")
	if loc.Label != "" {
		lines = append(lines[:1], append([]string{"basis: " + loc.Label}, lines[1:]...)...)
	}
	return strings.Join(lines, "\n")
}

// PrintSourceDiagnostics writes the "Source diagnostics" block.
func PrintSourceDiagnostics(w io.Writer, locations []source.Location, capped bool, index *source.Index, color Color) {
	if len(locations) == 0 {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, color.Apply("Source diagnostics", "cyan", "bold"))
	if note := ambiguityNote(len(locations), capped, index.HasDebugInfo()); note != "" {
		fmt.Fprintf(w, "  %s\n", color.Apply(note, "gray"))
	}
	for _, loc := range locations {
		fmt.Fprintln(w, IndentText(SourceDiagnostic(loc, index, color)))
	}
	if capped {
		fmt.Fprintf(w, "  %s\n", color.Apply(
			fmt.Sprintf("(capped at %d locations; pass --max-source-locations to raise)", len(locations)), "gray"))
	}
}

// ambiguityNote says when the message matches more than one place: a
// completion names the failing choice but no source line, and only debug info
// can tie a match to that choice.
func ambiguityNote(n int, capped, hasDebugInfo bool) string {
	if n < 2 {
		return ""
	}
	count := fmt.Sprint(n)
	if capped {
		count = "more than " + count
	}
	if !hasDebugInfo {
		return fmt.Sprintf("(%s places contain this error message. The rejection has no source line and no --debug-info was given, so the exact failing line is unknown.)", count)
	}
	return fmt.Sprintf("(%s places contain this error message. The rejection has no source line and debug info does not single one out, so the exact failing line is unknown.)", count)
}

// LabelTag classifies where a location came from, shown as [text match] or
// [debug-info]. The distinction matters: a debug-info match is confirmed
// against the compiled package, a text match is a local-source guess.
// Ports _label_tag.
func LabelTag(label string) string {
	if strings.Contains(label, "damlc inspect") || strings.Contains(strings.ToLower(label), "debug") {
		return "debug-info"
	}
	return "text match"
}

// labelDisplay drops the noise from a label for inline display.
// Ports _loc_label_display.
func labelDisplay(label string) string {
	if label == "" || label == "local source" {
		return ""
	}
	return strings.TrimPrefix(label, "damlc inspect: ")
}

// RenderLocationInline renders a location as a one-line header plus code, used
// by the compact submit-failure view. Ports _render_loc_inline.
//
// The entity hint ("in choice Asset.Withdraw") comes either from the caller --
// derived from the submitted command, needing no tooling -- or from the index,
// which knows where each template and choice is defined.
func RenderLocationInline(loc source.Location, index *source.Index, color Color, entityKind, entityName string) string {
	header := index.FormatLocation(loc)
	tag := LabelTag(loc.Label)
	if entityKind == "" && entityName == "" && index != nil {
		if kind, label, ok := index.EntityContaining(loc.Path, loc.Line); ok {
			entityKind, entityName = kind, label
		}
	}
	if entityKind != "" && entityName != "" {
		header += fmt.Sprintf("  in %s %s   [%s]", entityKind, entityName, tag)
	} else if desc := labelDisplay(loc.Label); desc != "" {
		header += fmt.Sprintf("  %s   [%s]", desc, tag)
	} else {
		header += fmt.Sprintf("   [%s]", tag)
	}

	headerLine := color.Apply(header, "cyan")
	if index == nil {
		return headerLine
	}
	snippet := index.Snippet(loc, 2)
	lines := strings.Split(snippet, "\n")
	if len(lines) <= 1 {
		return headerLine
	}
	return headerLine + "\n" + strings.Join(lines[1:], "\n")
}
