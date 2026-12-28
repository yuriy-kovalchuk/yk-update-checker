package scan

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/registry"
)

type pendingCheck struct {
	source string
	path   string // file the reference was found in, relative to the repo checkout
	chart  string
	exType string
	ref    extractor.Ref
}

// checkAll resolves every pending check against its registry, concurrently.
func (r *Runner) checkAll(ctx context.Context, pending []pendingCheck) []Result {
	var (
		results []Result
		mu      sync.Mutex
	)
	dispatch := func(ctx context.Context, p pendingCheck) Result {
		switch p.ref.Protocol {
		case extractor.ProtocolImage:
			return r.checkImage(ctx, p, p.label())
		case extractor.ProtocolTerraform:
			return r.checkTerraform(ctx, p, p.label())
		default:
			return r.checkChart(ctx, p, p.label())
		}
	}
	runConcurrent(ctx, pending, r.opts.ParallelChecks, func(ctx context.Context, p pendingCheck) {
		res := dispatch(ctx, p)
		mu.Lock()
		results = append(results, res)
		mu.Unlock()
	})
	return results
}

// label is the chart column of a check: the reference's own owner, else the file's chart name.
func (p pendingCheck) label() string {
	chart := p.ref.Chart
	if chart == "" {
		return p.chart
	}
	if p.exType == "dockerfile" {
		// A Dockerfile ref is labelled "<file>/<stage>", unique only inside its own directory.
		if i := strings.LastIndex(p.path, "/"); i >= 0 {
			chart = p.path[:i] + "/" + chart
		}
	}
	return chart
}

// newResult fills the fields every check reports, whatever its outcome.
func newResult(p pendingCheck, chart string) Result {
	return Result{
		Source:         p.source,
		Path:           p.path,
		Chart:          chart,
		Dependency:     p.ref.Name,
		Type:           p.exType,
		Kind:           p.ref.Kind,
		Protocol:       p.ref.Protocol,
		CurrentVersion: p.ref.CurrentVersion,
		PinnedDigest:   p.ref.Digest,
		FinalStage:     p.ref.FinalStage,
		CheckedAt:      metav1.Now(),
	}
}

// checkChart resolves the newest chart version for a Helm/FluxCD reference.
func (r *Runner) checkChart(ctx context.Context, p pendingCheck, chart string) Result {
	res := newResult(p, chart)
	latest, err := registry.Latest(ctx, r.opts.Cache, p.ref.Protocol, p.ref.Repository, p.ref.Name, p.ref.CurrentVersion, r.opts.Scope)
	if err != nil {
		slog.Warn("version check failed", "dep", p.ref.Name, "repo", p.ref.Repository, "error", err)
		res.CheckError, res.CheckErrorKind = err.Error(), errkind.Of(err)
		return res
	}
	res.LatestVersion = latest
	res.Scope = registry.ChartScope(p.ref.CurrentVersion, latest)
	res.UpdateAvailable = registry.IsNewerChart(latest, p.ref.CurrentVersion)
	return res
}

// checkTerraform resolves the newest stable provider version for a required_providers reference. There is no
// concrete current version (the lock file is not part of the repo), so the constraint itself is the current value
// and an update is flagged only when the latest falls outside it.
func (r *Runner) checkTerraform(ctx context.Context, p pendingCheck, chart string) Result {
	res := newResult(p, chart)
	latest, err := registry.LatestTerraformProvider(ctx, r.opts.Cache, p.ref.Repository)
	if err != nil {
		slog.Warn("terraform provider check failed", "provider", p.ref.Name, "error", err)
		res.CheckError, res.CheckErrorKind = err.Error(), errkind.Of(err)
		return res
	}
	res.LatestVersion = latest
	if latest == "" {
		res.Note = "the Terraform registry has no stable release yet"
		return res
	}
	satisfies, err := registry.TerraformConstraintSatisfied(p.ref.CurrentVersion, latest)
	if err != nil {
		slog.Warn("terraform constraint check failed", "provider", p.ref.Name, "error", err)
		res.CheckError, res.CheckErrorKind = err.Error(), errkind.Of(err)
		return res
	}
	res.UpdateAvailable = !satisfies
	if res.UpdateAvailable {
		res.Scope = registry.TerraformScope(p.ref.CurrentVersion, latest)
	}
	res.Note = terraformNote(p.ref.CurrentVersion, latest, satisfies)
	return res
}

// terraformNote explains the constraint-vs-latest comparison in one line.
func terraformNote(constraint, latest string, satisfies bool) string {
	if satisfies {
		return "latest " + latest + " satisfies " + constraint
	}
	return "latest " + latest + " is outside " + constraint + "; adopting it requires a constraint change"
}

// checkImage resolves the newest comparable tag for a container image.
func (r *Runner) checkImage(ctx context.Context, p pendingCheck, chart string) Result {
	res := newResult(p, chart)
	res.TagKind = string(registry.TagKindOf(p.ref.CurrentVersion))
	info, err := r.opts.Cache.LatestImage(ctx, p.ref.Repository, p.ref.CurrentVersion, p.ref.Digest, r.opts.Scope)
	if err != nil {
		slog.Warn("image check failed", "image", p.ref.Repository, "tag", p.ref.CurrentVersion, "error", err)
		res.CheckError, res.CheckErrorKind = err.Error(), errkind.Of(err)
		return res
	}
	res.TagKind = string(info.Kind)
	res.LatestVersion = info.Latest
	res.CurrentResolved = info.Resolved
	res.ImageDigest = info.Digest
	res.Note = info.Note
	res.Skipped = info.Skipped
	res.CurrentPushedAt = timePtr(info.CurrentPushed)
	res.LatestPushedAt = timePtr(info.LatestPushed)
	res.UpdateAvailable = info.Latest != ""
	// The bump is measured from what the look-up compared against: the version a floating tag resolves to, when it resolved to one.
	base := p.ref.CurrentVersion
	if info.Resolved != "" {
		base = info.Resolved
	}
	res.Scope = registry.ImageScope(base, info.Latest)
	// A reference pinned to a digest that no longer matches what the tag serves is drift even on the very first scan.
	if p.ref.Digest != "" && info.Digest != "" && p.ref.Digest != info.Digest {
		res.DigestChanged = true
	}
	return res
}

// timePtr omits unknown (zero) times from the JSON.
func timePtr(t time.Time) *metav1.Time {
	if t.IsZero() {
		return nil
	}
	return &metav1.Time{Time: t}
}
