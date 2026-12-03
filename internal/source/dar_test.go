package source

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const darFailureDemo = "module FailureDemo where\n\nwithdraw = abort \"Insufficient balance\"\n"

// writeDAR builds a DAR with the given entries and a manifest naming the main
// package directory.
func writeDAR(t *testing.T, mainDir string, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app-1.0.0.dar")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(out)
	manifest := "Manifest-Version: 1.0\r\nMain-Dalf: " + mainDir + "/" + mainDir + ".dalf\r\n"
	if mainDir == "" {
		manifest = "Manifest-Version: 1.0\r\n"
	}
	entries["META-INF/MANIFEST.MF"] = manifest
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
	return path
}

func TestLoadDARSourcesLoadsMainPackage(t *testing.T) {
	dar := writeDAR(t, "app-1.0.0-abc", map[string]string{
		"app-1.0.0-abc/FailureDemo.daml":    darFailureDemo,
		"app-1.0.0-abc/Nested/Module.daml":  "module Nested.Module where\n",
		"daml-stdlib-xyz/DA/Internal.daml":  "module DA.Internal where\nx = abort \"Insufficient balance\"\n",
		"app-1.0.0-abc/app-1.0.0-abc.dalf":  "",
		"app-1.0.0-abc/FailureDemo.hi":      "",
		"app-1.0.0-abc/data/app-1.0.0.conf": "",
	})
	ix := NewIndex()
	ix.LoadDARSources(dar)

	want := DARSourcePath(dar, "FailureDemo.daml")
	if got := ix.ModuleFiles("FailureDemo"); len(got) != 1 || got[0] != want {
		t.Fatalf("FailureDemo files = %v, want [%s]", got, want)
	}
	if got := ix.ModuleFiles("Nested.Module"); len(got) != 1 || got[0] != DARSourcePath(dar, "Nested/Module.daml") {
		t.Errorf("Nested.Module files = %v", got)
	}
	if got := ix.ModuleFiles("DA.Internal"); len(got) != 0 {
		t.Errorf("loaded a dependency's source: %v", got)
	}
	if len(ix.Roots) != 1 || ix.Roots[0] != dar {
		t.Errorf("Roots = %v, want [%s]", ix.Roots, dar)
	}

	locs := ix.FindFailureText("Insufficient balance", 5)
	if len(locs) != 1 || locs[0].Path != want || locs[0].Line != 3 {
		t.Fatalf("FindFailureText = %+v", locs)
	}
	if snippet := ix.Snippet(locs[0], 1); !strings.Contains(snippet, `abort "Insufficient balance"`) {
		t.Errorf("snippet has no source line:\n%s", snippet)
	}
}

func TestLoadDARSourcesPrefersDisk(t *testing.T) {
	dar := writeDAR(t, "pkg", map[string]string{"pkg/FailureDemo.daml": darFailureDemo})
	ix := NewIndex()
	ix.LoadDamlYAML(filepath.Join("..", "..", "tests/fixtures/source-pkg/daml.yaml"))
	ix.LoadDARSources(dar)

	files := ix.ModuleFiles("FailureDemo")
	if len(files) != 1 || strings.Contains(files[0], "!/") {
		t.Errorf("FailureDemo files = %v, want only the file on disk", files)
	}
}

func TestLoadDARSourcesIgnoresBadInput(t *testing.T) {
	notZip := filepath.Join(t.TempDir(), "broken.dar")
	if err := os.WriteFile(notZip, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"missing":     filepath.Join(t.TempDir(), "missing.dar"),
		"not a zip":   notZip,
		"no manifest": writeDAR(t, "", map[string]string{"pkg/FailureDemo.daml": darFailureDemo}),
		"no sources":  writeDAR(t, "pkg", map[string]string{"pkg/pkg.dalf": ""}),
	} {
		ix := NewIndex()
		ix.LoadDARSources(path)
		if ix.HasSources() || len(ix.Roots) != 0 {
			t.Errorf("%s: loaded sources %v", name, ix.Roots)
		}
	}
}

// A manifest wraps lines at 72 bytes; the continuation must be joined.
func TestDARMainDirReadsWrappedManifest(t *testing.T) {
	long := "pkg-1.0.0-" + strings.Repeat("a", 64)
	path := filepath.Join(t.TempDir(), "wrapped.dar")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(out)
	value := long + "/" + long + ".dalf"
	w, _ := archive.Create("META-INF/MANIFEST.MF")
	_, _ = w.Write([]byte("Main-Dalf: " + value[:50] + "\r\n " + value[50:] + "\r\n"))
	w, _ = archive.Create(long + "/FailureDemo.daml")
	_, _ = w.Write([]byte(darFailureDemo))
	_ = archive.Close()
	_ = out.Close()

	ix := NewIndex()
	ix.LoadDARSources(path)
	if len(ix.ModuleFiles("FailureDemo")) != 1 {
		t.Errorf("wrapped manifest: no sources loaded")
	}
}
