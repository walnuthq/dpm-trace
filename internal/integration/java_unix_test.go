//go:build unix

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeJava(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "java"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

func TestCheckJavaRuntimeRefusesOracleJDK(t *testing.T) {
	fakeJava(t, "echo '    java.runtime.name = Java(TM) SE Runtime Environment' >&2\n")
	if err := CheckJavaRuntime("java"); err == nil || !strings.Contains(err.Error(), "Oracle JDK") {
		t.Fatalf("err = %v, want Oracle JDK refusal", err)
	}
}

func TestCheckJavaRuntimeLetsThroughAJVMWithoutShowSettings(t *testing.T) {
	fakeJava(t, "echo 'Unrecognized option: -XshowSettings:properties' >&2\nexit 1\n")
	if err := CheckJavaRuntime("java"); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

func TestCheckJavaRuntimeReportsMissingJava(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := CheckJavaRuntime("java"); err == nil || !strings.Contains(err.Error(), "cannot find java") {
		t.Fatalf("err = %v, want missing java", err)
	}
}
