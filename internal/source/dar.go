package source

import (
	"archive/zip"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// maxDARSourceBytes caps one bundled source file, so a malformed DAR cannot
// exhaust memory.
const maxDARSourceBytes = 16 << 20

// DARSourcePath is the index key for a file bundled in a DAR: "<dar>!/<path>",
// with path relative to the package's source root.
func DARSourcePath(darPath, name string) string {
	return darPath + "!/" + name
}

// LoadDARSources loads the .daml files a DAR bundles for its main package.
// Dependency packages carry no sources in a DAR. A module already loaded from
// disk is skipped, so a local file wins. Failures are silent, as for the other
// loaders.
func (ix *Index) LoadDARSources(darPath string) {
	resolved, err := filepath.Abs(darPath)
	if err != nil {
		return
	}
	archive, err := zip.OpenReader(resolved)
	if err != nil {
		return
	}
	defer archive.Close()

	mainDir := darMainDir(&archive.Reader)
	if mainDir == "" {
		return
	}
	prefix := mainDir + "/"
	files := map[string]*zip.File{}
	var names []string
	for _, file := range archive.File {
		if strings.HasPrefix(file.Name, prefix) && strings.HasSuffix(file.Name, ".daml") {
			name := strings.TrimPrefix(file.Name, prefix)
			files[name] = file
			names = append(names, name)
		}
	}
	sort.Strings(names)

	loaded := false
	for _, name := range names {
		data, err := readZipFile(files[name])
		if err != nil {
			continue
		}
		lines := splitLines(string(data))
		if module := damlModuleName(lines); module != "" && len(ix.moduleFiles[module]) > 0 {
			continue
		}
		ix.addSourceLines(DARSourcePath(resolved, name), lines)
		loaded = true
	}
	if loaded && !containsString(ix.Roots, resolved) {
		ix.Roots = append(ix.Roots, resolved)
	}
}

var mainDalfPattern = regexp.MustCompile(`(?m)^Main-Dalf:\s*(\S+)`)

// darMainDir returns the archive directory of the DAR's main package, read
// from the Main-Dalf entry of its manifest.
func darMainDir(archive *zip.Reader) string {
	for _, file := range archive.File {
		if file.Name != "META-INF/MANIFEST.MF" {
			continue
		}
		data, err := readZipFile(file)
		if err != nil {
			return ""
		}
		// Manifest lines wrap at 72 bytes; a continuation starts with a space.
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		text = strings.ReplaceAll(text, "\n ", "")
		match := mainDalfPattern.FindStringSubmatch(text)
		if match == nil {
			return ""
		}
		if dir, _, ok := strings.Cut(match[1], "/"); ok {
			return dir
		}
		return ""
	}
	return ""
}

func readZipFile(file *zip.File) ([]byte, error) {
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, maxDARSourceBytes))
}
