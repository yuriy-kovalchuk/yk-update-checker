package scan

import (
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
)

// collectFiles walks root once, reading each scannable file once.
func collectFiles(root string, extractors []extractor.Extractor, maxBytes int64) []*extractor.File {
	var matched []*extractor.File
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			slog.Warn("skipping unreadable path", "path", path, "error", err)
			return nil
		}
		if d.IsDir() || !extractor.IsScannable(path) {
			return nil
		}
		if !d.Type().IsRegular() {
			slog.Warn("skipping non-regular file", "path", path, "type", d.Type().String())
			return nil
		}
		content, err := readCapped(path, maxBytes)
		if err != nil {
			slog.Warn("skipping file", "path", path, "error", err)
			return nil
		}
		f := extractor.NewFile(path, content)
		for _, ex := range extractors {
			if err := ex.PrepareFile(f); err != nil {
				slog.Warn("extractor prepare failed", "type", ex.Type(), "file", path, "error", err)
			}
		}
		if slices.ContainsFunc(extractors, func(ex extractor.Extractor) bool { return ex.Match(f) }) {
			matched = append(matched, f)
		}
		return nil
	})
	if err != nil {
		slog.Warn("walk dir failed", "root", root, "error", err)
	}
	return matched
}

// readCapped reads a file of at most maxBytes, refusing a larger one rather than truncating it (a truncated manifest parses into the wrong references).
func readCapped(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	content, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > maxBytes {
		return nil, fmt.Errorf("larger than the %d byte limit for a repository file", maxBytes)
	}
	return content, nil
}

// MaxSkippedRefs bounds the distinct skips one repository may contribute: repository content is untrusted, and a Helm-rendered repo can carry hundreds of templated refs. The CRD schema's MaxItems must match.
const MaxSkippedRefs = 50

// capSkips dedupes skips by name and reason, counts occurrences and bounds the list to MaxSkippedRefs distinct entries.
func capSkips(skipped []extractor.SkippedRef) []extractor.SkippedRef {
	if len(skipped) == 0 {
		return nil
	}
	type skipKey struct{ name, reason string }
	var order []skipKey
	counts := map[skipKey]int{}
	for _, s := range skipped {
		k := skipKey{s.Name, s.Reason}
		if n, ok := counts[k]; ok {
			counts[k] = n + 1
			continue
		}
		if len(order) < MaxSkippedRefs {
			counts[k] = 1
			order = append(order, k)
		}
	}
	out := make([]extractor.SkippedRef, 0, len(order))
	for _, k := range order {
		out = append(out, extractor.SkippedRef{Name: k.name, Reason: k.reason, Count: counts[k]})
	}
	return out
}

// extractChecks runs the matching extractors over files and turns every reference into a pending version check.
func extractChecks(source, repoDir string, files []*extractor.File, extractors []extractor.Extractor) ([]pendingCheck, []extractor.SkippedRef) {
	var pending []pendingCheck
	var skipped []extractor.SkippedRef
	for i, f := range files {
		rel, err := filepath.Rel(repoDir, f.Path)
		if err != nil {
			rel = f.Path
		}
		for _, ex := range extractors {
			if !ex.Match(f) {
				continue
			}
			chartName, refs, s, err := ex.Extract(f)
			if err != nil {
				slog.Warn("extract failed", "file", f.Path, "type", ex.Type(), "error", err)
				continue
			}
			for _, ref := range refs {
				pending = append(pending, pendingCheck{source: source, path: filepath.ToSlash(rel), chart: chartName, exType: ex.Type(), ref: ref})
			}
			skipped = append(skipped, s...)
		}
		files[i] = nil
	}
	return pending, skipped
}
