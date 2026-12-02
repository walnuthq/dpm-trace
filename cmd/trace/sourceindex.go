package main

import (
	"fmt"
	"io"

	"github.com/walnuthq/dpm-trace/internal/source"
)

// sourceFlags are the source-mapping inputs every diagnosing command accepts.
type sourceFlags struct {
	debugInfo, damlYAML, sourceRoots, dar []string
	damlc                                 string // already defaulted by the caller
}

// darOnlyNote explains a --dar that left nothing to show.
const darOnlyNote = "note: --dar bundles no Daml sources; pass --daml-yaml or --source-root to show source lines"

// darHelp is shared by every command that takes --dar for source diagnostics.
const darHelp = "Local DAR. Shows source lines from the sources it bundles, verified with damlc inspect. Repeatable."

// buildSourceIndex loads debug info, then daml.yaml, then source roots, then
// DARs. The order is observable: ShortSourcePath strips the first matching
// root, the summary prints roots in load order, and a module loaded from disk
// wins over the same module bundled in a DAR. Notes go to warn.
func buildSourceIndex(f sourceFlags, warn io.Writer) *source.Index {
	index := source.NewIndex()
	for _, path := range f.debugInfo {
		index.LoadDebugInfo(path)
	}
	for _, path := range f.damlYAML {
		index.LoadDamlYAML(path)
	}
	for _, root := range f.sourceRoots {
		index.LoadSourceRoot(root)
	}
	// damlc inspect confirms a failure literal exists in the compiled package,
	// so matches are labelled "damlc inspect: <module>" rather than the weaker
	// "local source".
	for _, path := range f.dar {
		index.LoadDARSources(path)
		index.LoadDARInspect(path, f.damlc)
	}
	if index.DARWithoutSources() {
		fmt.Fprintln(warn, darOnlyNote)
	}
	return index
}
