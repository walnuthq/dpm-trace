package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// darFixture writes a DAR whose main package bundles source-pkg's
// FailureDemo.daml when withSource is set, and a damlc that reports the module.
func darFixture(t *testing.T, withSource bool) (dar, damlc string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	dir := t.TempDir()
	damlc = filepath.Join(dir, "damlc")
	script := "#!/bin/sh\nprintf 'module FailureDemo where\\n  \"Insufficient balance\"\\n'\n"
	if err := os.WriteFile(damlc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	dar = filepath.Join(dir, "app-1.0.0.dar")
	out, err := os.Create(dar)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(out)
	entries := map[string]string{"META-INF/MANIFEST.MF": "Main-Dalf: app-1.0.0-abc/app-1.0.0-abc.dalf\r\n"}
	if withSource {
		source, err := os.ReadFile(repoPath("tests", "fixtures", "source-pkg", "FailureDemo.daml"))
		if err != nil {
			t.Fatal(err)
		}
		entries["app-1.0.0-abc/FailureDemo.daml"] = string(source)
	}
	for name, content := range entries {
		w, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return dar, damlc
}

// --dar alone shows the failing line from the sources the DAR bundles.
func TestDARAloneShowsBundledSource(t *testing.T) {
	dar, damlc := darFixture(t, true)
	stdout, stderr, _ := capture(t, func() int {
		return runTrace([]string{"--completion-file", repoPath("tests", "fixtures", "failed-with-source.completion.json"),
			"--dar", dar, "--damlc", damlc, "--color", "never"})
	})
	for _, want := range []string{
		"app-1.0.0.dar!/FailureDemo.daml:20:18",
		"basis: damlc inspect: FailureDemo",
		`abort "Insufficient balance"`,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in:\n%s", want, stdout)
		}
	}
	if strings.Contains(stderr, darOnlyNote) {
		t.Errorf("unexpected note: %q", stderr)
	}
}

// A DAR with no bundled sources leaves nothing to show, so say what is missing.
func TestDARWithoutSourcesIsExplained(t *testing.T) {
	dar, damlc := darFixture(t, false)
	args := []string{"--completion-file", repoPath("tests", "fixtures", "failed-with-source.completion.json"),
		"--dar", dar, "--damlc", damlc, "--color", "never"}

	_, stderr, _ := capture(t, func() int { return runTrace(args) })
	if !strings.Contains(stderr, darOnlyNote) {
		t.Errorf("--dar without sources: missing note in stderr: %q", stderr)
	}

	withSources := append(append([]string{}, args...), "--daml-yaml", repoPath("tests", "fixtures", "source-pkg", "daml.yaml"))
	stdout, stderr, _ := capture(t, func() int { return runTrace(withSources) })
	if strings.Contains(stderr, darOnlyNote) {
		t.Errorf("with --daml-yaml: unexpected note: %q", stderr)
	}
	if !strings.Contains(stdout, "FailureDemo.daml:20:18") {
		t.Errorf("with --daml-yaml: no source line in:\n%s", stdout)
	}
}
