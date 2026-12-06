// Package scan walks a repository, checks every reference it finds and reports the outcome per repository.
package scan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/config"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/gitsync"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/registry"
)

// RunnerOptions configures a Runner. Named fields instead of positional arguments: several of them share a type and are easy to swap.
type RunnerOptions struct {
	Repos []config.Repo
	// NewExtractors builds a fresh extractor set per repository: FluxCD keeps cross-file state that must not leak from one repository into the next.
	NewExtractors  func() []extractor.Extractor
	Scope          registry.Scope
	ParallelChecks int
	// GitCacheDir keeps clones between runs; empty uses a temporary workspace that is removed after each Run.
	GitCacheDir string
	// Cache holds fetched registry data for this Run; every scan process builds its own.
	Cache *registry.IndexCache
	// ScanTimeout bounds a whole Run; 0 means no deadline (config scan_timeout).
	ScanTimeout time.Duration
	// GitCommandTimeout bounds each git subprocess. 0 means gitsync.DefaultCommandTimeout; a negative value disables the limit.
	GitCommandTimeout time.Duration
	// MaxFileBytes skips repository files larger than this; 0 means DefaultMaxFileBytes.
	MaxFileBytes int64
	// OnRepo is called once per repository as it finishes; its error fails that repository.
	OnRepo func(RepoScan) error
}

// DefaultMaxFileBytes caps one repository file the scan reads.
const DefaultMaxFileBytes = 10 << 20

// maxConcurrentRepos bounds parallel clones: two git children fit the memory the 512Mi scan pod leaves outside the Go heap.
const maxConcurrentRepos = 2

// Runner clones repositories and scans them for outdated dependencies.
type Runner struct {
	opts   RunnerOptions
	syncer *gitsync.Syncer
}

// NewRunner creates a Runner from opts.
func NewRunner(opts RunnerOptions) *Runner {
	timeout := opts.GitCommandTimeout
	switch {
	case timeout == 0:
		timeout = gitsync.DefaultCommandTimeout
	case timeout < 0:
		timeout = 0
	}
	if opts.Cache == nil {
		opts.Cache = registry.NewIndexCache()
	}
	if opts.MaxFileBytes <= 0 {
		opts.MaxFileBytes = DefaultMaxFileBytes
	}
	if opts.ParallelChecks <= 0 {
		opts.ParallelChecks = config.DefaultParallelChecks
	}
	return &Runner{opts: opts, syncer: gitsync.New(timeout)}
}

// RepoScan is one repository's outcome as the runner reports it: what it found, what it skipped, how long it took and why it failed.
type RepoScan struct {
	Repo     string
	Results  []Result
	Skipped  []extractor.SkippedRef
	Duration time.Duration
	Err      error
}

// RepoError is a repository that could not be synced. Callers use Repo to keep that repository's previous results instead of dropping them.
type RepoError struct {
	Repo string
	Err  error
}

func (e *RepoError) Error() string { return "repo " + e.Repo + ": " + e.Err.Error() }

func (e *RepoError) Unwrap() error { return e.Err }

// Run syncs all repos and returns aggregated results.
func (r *Runner) Run(ctx context.Context) (results []Result, repoErrs []error, err error) {
	if r.opts.ScanTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.opts.ScanTimeout)
		defer cancel()
		// Turn "context deadline exceeded" into something an operator can act on, and make sure the caller sees a failure rather than a truncated scan.
		defer func() {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				slog.Warn("scan timed out",
					"scan_timeout", r.opts.ScanTimeout, "repos_scanned", len(results), "repo_errors", len(repoErrs))
				err = errkind.Wrap(errkind.Timeout, fmt.Errorf("scan exceeded scan_timeout of %s (%d of %d repos completed) "+
					"- raise scan_timeout or set it to 0 to disable", r.opts.ScanTimeout, len(results), len(r.opts.Repos)))
			}
		}()
	}

	workDir, cleanup, err := r.setupWorkspace()
	if err != nil {
		return nil, nil, err
	}
	if cleanup {
		defer func() {
			if err := os.RemoveAll(workDir); err != nil {
				slog.Warn("cleanup failed", "dir", workDir, "error", err)
			}
		}()
	}

	var mu sync.Mutex

	runConcurrent(ctx, r.opts.Repos, maxConcurrentRepos, func(ctx context.Context, repo config.Repo) {
		start := time.Now()
		repoResults, repoSkipped, err := r.scanRepo(ctx, workDir, repo)
		duration := time.Since(start)
		if ctx.Err() != nil {
			return // interrupted: not scanned, so its previous report stands
		}
		if r.opts.OnRepo != nil {
			// a report that was not stored is a failed repository, whatever the scan itself did
			if hookErr := r.opts.OnRepo(RepoScan{Repo: repo.Name, Results: repoResults, Skipped: repoSkipped, Duration: duration, Err: err}); hookErr != nil {
				err = errors.Join(err, hookErr)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			slog.Error("repo failed", "repo", repo.Name, "error", err)
			repoErrs = append(repoErrs, &RepoError{Repo: repo.Name, Err: err})
			return
		}
		results = append(results, repoResults...)
	})

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, fmt.Errorf("scan interrupted: %w", ctxErr)
	}
	// Zero repos is a scan that did nothing, not a total failure (errors.Join of nothing is nil).
	if len(r.opts.Repos) > 0 && len(repoErrs) == len(r.opts.Repos) {
		return nil, nil, fmt.Errorf("all repos failed: %w", errors.Join(repoErrs...))
	}
	return results, repoErrs, nil
}

// scanRepo syncs one repository and checks every reference in it.
func (r *Runner) scanRepo(ctx context.Context, workDir string, repo config.Repo) ([]Result, []extractor.SkippedRef, error) {
	dest := filepath.Join(workDir, config.SafeName(repo.Name))
	slog.Info("syncing repo", "name", repo.Name, "url", gitsync.RedactURL(repo.URL))
	if err := r.syncer.Sync(ctx, repo, dest); err != nil {
		return nil, nil, err
	}
	repoDir, scanPath, err := scanRoot(dest, repo.Path)
	if err != nil {
		return nil, nil, err
	}
	results, skipped := r.scanDir(ctx, repo.Name, repoDir, scanPath)
	slog.Info("scan done", "repo", repo.Name, "results", len(results), "skipped", len(skipped))
	return results, skipped, nil
}

// scanDir scans root, a directory inside the checkout at repoDir.
func (r *Runner) scanDir(ctx context.Context, source, repoDir, root string) ([]Result, []extractor.SkippedRef) {
	extractors := r.opts.NewExtractors()
	files := collectFiles(root, extractors, r.opts.MaxFileBytes)
	pending, skipped := extractChecks(source, repoDir, files, extractors)
	return r.checkAll(ctx, pending), capSkips(skipped)
}
