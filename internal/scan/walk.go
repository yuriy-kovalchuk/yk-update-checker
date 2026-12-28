package scan

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
)

type deferredExtractor interface {
	Defer(*extractor.File) func() ([]extractor.Ref, []extractor.SkippedRef)
}

type checks struct {
	late    []func() error
	pending []pendingCheck
	skipped []extractor.SkippedRef
	limit   int
}

func (c *checks) add(base pendingCheck, refs []extractor.Ref, skips []extractor.SkippedRef) error {
	if c.limit > 0 && len(c.pending)+len(refs) > c.limit {
		return errkind.Wrap(errkind.TooLarge, fmt.Errorf("more than %d references in repository", c.limit))
	}
	for _, ref := range refs {
		base.ref = ref
		c.pending = append(c.pending, base)
	}
	if len(skips) > 0 {
		c.skipped = capSkips(append(c.skipped, skips...))
	}
	return nil
}

// collect releases each file immediately and resolves cross-file references after the walk.
func (r *Runner) collect(ctx context.Context, source, repoDir, root string) (checks, error) {
	exs := r.opts.NewExtractors()
	c := checks{limit: r.opts.MaxReferences}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return errkind.Wrap(errkind.Other, fmt.Errorf("cannot walk repository path %q", filepath.Base(path)))
		}
		if !d.Type().IsRegular() || !extractor.IsScannable(path) {
			return nil
		}
		rel, err := filepath.Rel(repoDir, path)
		if err != nil {
			return errkind.Wrap(errkind.Other, fmt.Errorf("cannot resolve repository path"))
		}
		content, err := readCapped(path, r.opts.MaxFileBytes)
		if err != nil {
			return errkind.Wrap(errkind.Of(err), fmt.Errorf("cannot read %q (%s)", rel, errkind.Of(err)))
		}
		return c.extract(exs, source, rel, extractor.NewFile(path, content))
	})
	if err != nil {
		return checks{}, err
	}
	for _, resolve := range c.late {
		if err := ctx.Err(); err != nil {
			return checks{}, err
		}
		if err := resolve(); err != nil {
			return checks{}, err
		}
	}
	c.late = nil
	return c, nil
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
		return nil, errkind.Wrap(errkind.TooLarge, fmt.Errorf("larger than %d bytes", maxBytes))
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
			counts[k] = n + max(1, s.Count)
			continue
		}
		if len(order) < MaxSkippedRefs {
			counts[k] = max(1, s.Count)
			order = append(order, k)
		}
	}
	out := make([]extractor.SkippedRef, 0, len(order))
	for _, k := range order {
		out = append(out, extractor.SkippedRef{Name: k.name, Reason: k.reason, Count: counts[k]})
	}
	return out
}

func (c *checks) extract(exs []extractor.Extractor, source, rel string, f *extractor.File) error {
	for _, ex := range exs {
		if err := ex.PrepareFile(f); err != nil {
			return errkind.Wrap(errkind.Other, fmt.Errorf("cannot prepare %s file %q", ex.Type(), rel))
		}
		if !ex.Match(f) {
			continue
		}
		base := pendingCheck{source: source, path: filepath.ToSlash(rel), exType: ex.Type()}
		if deferred, ok := ex.(deferredExtractor); ok {
			resolve := deferred.Defer(f)
			c.late = append(c.late, func() error {
				refs, skips := resolve()
				return c.add(base, refs, skips)
			})
			continue
		}
		chart, refs, skips, err := ex.Extract(f)
		if err != nil {
			return errkind.Wrap(errkind.Other, fmt.Errorf("cannot parse %s file %q", ex.Type(), rel))
		}
		base.chart = chart
		if err := c.add(base, refs, skips); err != nil {
			return err
		}
	}
	return nil
}
