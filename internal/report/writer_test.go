package report

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/scan"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/trigger"
)

func res(dep, cur, latest, digest string) scan.Result {
	return scan.Result{Source: "homelab", Type: "image", Path: "app.yaml", Dependency: dep,
		CurrentVersion: cur, LatestVersion: latest, UpdateAvailable: latest != "", ImageDigest: digest}
}

func TestWriterRecordsAndUpdatesInPlace(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 2}

	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.1", "sha:1"), res("b", "2.0", "", "")}}); err != nil {
		t.Fatal(err)
	}
	first, _ := f.ListDependencies(ctx, "homelab")
	since := map[string]*metav1.Time{}
	for _, d := range first {
		since[d.Status.Dependency] = d.Status.OutdatedSince
	}
	stamp := modTime(t, f, "b", first)

	// Rescan: a's digest moved, b unchanged, c new; nothing for b should be rewritten.
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.1", "sha:2"), res("b", "2.0", "", ""), res("c", "3.0", "", "")}}); err != nil {
		t.Fatal(err)
	}
	deps, _ := f.ListDependencies(ctx, "homelab")
	byDep := map[string]Dependency{}
	for _, d := range deps {
		byDep[d.Status.Dependency] = d
	}
	if len(byDep) != 3 {
		t.Fatalf("dependencies = %d, want 3", len(byDep))
	}
	if a := byDep["a"]; !a.Status.DigestChanged || a.Status.OutdatedSince == nil || !a.Status.OutdatedSince.Equal(since["a"]) {
		t.Errorf("a = %+v, want drift flagged and outdated_since kept from the first scan", a.Status)
	}
	if modTime(t, f, "b", deps) != stamp {
		t.Error("an unchanged dependency was rewritten")
	}

	// A removed reference disappears; history is capped.
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.1", "sha:2")}}); err != nil {
		t.Fatal(err)
	}
	if deps, _ := f.ListDependencies(ctx, ""); len(deps) != 1 {
		t.Errorf("dependencies after removal = %d, want 1", len(deps))
	}
	repos, _ := f.ListRepositoryScans(ctx)
	if len(repos) != 1 || len(repos[0].Status.History) != 2 || repos[0].Status.Phase != PhaseSucceeded {
		t.Errorf("repository scan = %+v, want succeeded with 2 history entries", repos)
	}
}

func TestWriterFailedScanKeepsDependencies(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 10}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.1", "")}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Err: errkind.Wrap(errkind.Auth, errors.New("denied"))}); err != nil {
		t.Fatal(err)
	}
	if deps, _ := f.ListDependencies(ctx, ""); len(deps) != 1 {
		t.Errorf("dependencies = %d, want the previous one kept", len(deps))
	}
	repos, _ := f.ListRepositoryScans(ctx)
	st := repos[0].Status
	if st.Phase != PhaseFailed || st.Error == nil || st.Error.Kind != errkind.Auth || st.LastSuccessTime == nil {
		t.Errorf("status = %+v, want failed/auth with the last success kept", st)
	}
}

// TestFailedHistoryRunRecordsNoCounts: a failed run checked nothing, so its history entry must not repeat the previous success's counts.
func TestFailedHistoryRunRecordsNoCounts(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 10}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.1", ""), res("b", "1.0", "", "")}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Err: errors.New("boom")}); err != nil {
		t.Fatal(err)
	}
	repos, _ := f.ListRepositoryScans(ctx)
	history := repos[0].Status.History
	if len(history) != 2 {
		t.Fatalf("history = %+v, want the failed run on top of the successful one", history)
	}
	if history[0].Phase != PhaseFailed || history[0].Counts != (Counts{}) {
		t.Errorf("failed history entry = %+v, want zero counts", history[0])
	}
	if history[1].Counts.Checked != 2 || history[1].Counts.Outdated != 1 {
		t.Errorf("successful history entry = %+v, want its own counts", history[1])
	}
}

func modTime(t *testing.T, f Files, dep string, deps []Dependency) int64 {
	t.Helper()
	for _, d := range deps {
		if d.Status.Dependency == dep {
			info, err := os.Stat(filepath.Join(f.Dir, "dependencies", d.Name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			return info.ModTime().UnixNano()
		}
	}
	t.Fatalf("no dependency %s", dep)
	return 0
}

// TestPruneRemovesUnconfiguredRepositories: a repository dropped from the config leaves no reports behind.
func TestPruneRemovesUnconfiguredRepositories(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 1}
	for _, repo := range []string{"keep", "gone"} {
		r := res("a", "1.0", "1.1", "")
		r.Source = repo
		if err := w.Repo(ctx, scan.RepoScan{Repo: repo, Results: []scan.Result{r}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Prune(ctx, []string{"keep"}); err != nil {
		t.Fatal(err)
	}
	repos, _ := f.ListRepositoryScans(ctx)
	deps, _ := f.ListDependencies(ctx, "")
	if len(repos) != 1 || repos[0].Status.Repo != "keep" || len(deps) != 1 || deps[0].Status.Source != "keep" {
		t.Errorf("after prune: repos %+v, deps %d; want only keep's", repos, len(deps))
	}
}

// TestAnotherReleaseIsLeftAlone: reports written by a different Helm release in the same namespace are neither deleted nor replaced.
func TestAnotherReleaseIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	a := Writer{Backend: f, History: 3, Instance: "stack-a"}
	b := Writer{Backend: f, History: 1, Instance: "stack-b"}

	if err := a.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("nginx", "1.0", "1.2", "")}}); err != nil {
		t.Fatal(err)
	}
	// stack-b does not configure homelab, so Prune must not reach across releases.
	if err := b.Prune(ctx, []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if deps, _ := f.ListDependencies(ctx, ""); len(deps) != 1 {
		t.Errorf("dependencies after another release pruned = %d, want stack-a's kept", len(deps))
	}
	// Both releases configure homelab, so they would write the same object: the second refuses instead of clobbering.
	if err := b.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("redis", "7.0", "7.1", "")}}); errkind.Of(err) != errkind.Unsupported {
		t.Errorf("scanning a repository stack-a owns = %v, want an unsupported failure", err)
	}
	deps, _ := f.ListDependencies(ctx, "")
	if len(deps) != 1 || deps[0].Status.Dependency != "nginx" {
		t.Errorf("dependencies = %+v, want stack-a's nginx untouched", deps)
	}
}

// TestUnreadableReportIsSkipped: one corrupt object must not hide every other report.
func TestUnreadableReportIsSkipped(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	if err := (Writer{Backend: f, History: 1}).Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "", "")}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.Dir, "dependencies", "broken.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewPoller(f)
	p.load(ctx)
	if got := len(p.Snapshot().Deps); got != 1 {
		t.Errorf("snapshot has %d dependencies, want the readable one", got)
	}
}

// TestConcurrentWritesStayParseable: two writers of one object never publish a mixed file.
func TestConcurrentWritesStayParseable(t *testing.T) {
	f := Files{Dir: t.TempDir()}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := Dependency{ObjectMeta: metav1.ObjectMeta{Name: "same"}, Status: DepStatus{Result: scan.Result{Dependency: strings.Repeat("x", 1000*(i+1))}}}
			if err := f.PutDependency(context.Background(), &d); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if deps, err := f.ListDependencies(context.Background(), ""); err != nil || len(deps) != 1 {
		t.Errorf("after concurrent writes: %d dependencies, %v; want one parseable object", len(deps), err)
	}
}

// TestRepositoryOverTheCapFails: a repository past MaxDependencies stores nothing new and says why.
func TestRepositoryOverTheCapFails(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 1}
	results := make([]scan.Result, MaxDependencies+1)
	for i := range results {
		results[i] = res(strconv.Itoa(i), "1.0", "", "")
	}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: results}); errkind.Of(err) != errkind.TooLarge {
		t.Fatalf("expected cap error, got %v", err)
	}
	repos, _ := f.ListRepositoryScans(ctx)
	deps, _ := f.ListDependencies(ctx, "")
	if len(deps) != 0 || repos[0].Status.Error == nil || repos[0].Status.Error.Kind != errkind.TooLarge {
		t.Errorf("deps %d, status %+v; want none stored and a too_large failure", len(deps), repos[0].Status)
	}
}

// TestFilesLockAllowsOneScan: a second local scan on the same data directory is refused until the first releases it.
func TestFilesLockAllowsOneScan(t *testing.T) {
	f := Files{Dir: t.TempDir()}
	unlock, err := f.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Lock(); !errors.Is(err, trigger.ErrAlreadyRunning) {
		t.Fatalf("second Lock = %v, want trigger.ErrAlreadyRunning", err)
	}
	unlock()
	unlock2, err := f.Lock()
	if err != nil {
		t.Fatalf("Lock after release = %v", err)
	}
	unlock2()
}

func TestWriterLabelsTheRelease(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	if err := (Writer{Backend: f, History: 1, Instance: "prod"}).Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "", "")}}); err != nil {
		t.Fatal(err)
	}
	repos, _ := f.ListRepositoryScans(ctx)
	deps, _ := f.ListDependencies(ctx, "")
	if repos[0].Labels[LabelInstance] != "prod" || deps[0].Labels[LabelInstance] != "prod" {
		t.Errorf("labels %v / %v, want app.kubernetes.io/instance=prod on both kinds", repos[0].Labels, deps[0].Labels)
	}
}

// TestSkippedRefsStoredAndCleared: a successful scan records its skipped refs, and a later scan without them clears the list.
func TestSkippedRefsStoredAndCleared(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 1}
	skipped := []extractor.SkippedRef{{Name: "common", Reason: "local or aliased repository, not a registry", Count: 2}}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Skipped: skipped}); err != nil {
		t.Fatal(err)
	}
	repos, _ := f.ListRepositoryScans(ctx)
	if len(repos[0].Status.Skipped) != 1 || repos[0].Status.Skipped[0] != skipped[0] {
		t.Errorf("skipped = %+v, want %+v", repos[0].Status.Skipped, skipped)
	}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "", "")}}); err != nil {
		t.Fatal(err)
	}
	repos, _ = f.ListRepositoryScans(ctx)
	if len(repos[0].Status.Skipped) != 0 {
		t.Errorf("skipped = %+v, want cleared", repos[0].Status.Skipped)
	}
}

// TestFailedScanKeepsPreviousSkipped: a failed scan keeps the recorded skips of the last successful one, like its dependencies.
func TestFailedScanKeepsPreviousSkipped(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 1}
	skipped := []extractor.SkippedRef{{Name: "common", Reason: "local or aliased repository, not a registry", Count: 1}}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Skipped: skipped}); err != nil {
		t.Fatal(err)
	}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Err: errors.New("boom")}); err != nil {
		t.Fatal(err)
	}
	repos, _ := f.ListRepositoryScans(ctx)
	if len(repos[0].Status.Skipped) != 1 {
		t.Errorf("skipped = %+v, want the previous scan's kept", repos[0].Status.Skipped)
	}
}

// TestRepoStoresDuration: the latest run's duration is stored for the duration metric, on success and on failure alike.
func TestRepoStoresDuration(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 1}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "", "")}, Duration: 90 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Err: errors.New("boom"), Duration: 5 * time.Second}); err != nil {
		t.Fatal(err)
	}
	repos, _ := f.ListRepositoryScans(ctx)
	if got := repos[0].Status.DurationSeconds; got != 5 {
		t.Errorf("duration_seconds = %v, want the latest run's 5", got)
	}
}

// TestAckLabelSurvivesRescan: the operator's ack label is carried over when the reference changes, so a rescan cannot wipe the silence.
func TestAckLabelSurvivesRescan(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	w := Writer{Backend: f, History: 1}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.1", "")}}); err != nil {
		t.Fatal(err)
	}
	deps, _ := f.ListDependencies(ctx, "homelab")
	deps[0].Labels[LabelAcknowledged] = "true"
	if err := f.PutDependency(ctx, &deps[0]); err != nil {
		t.Fatal(err)
	}
	// The latest version moves: the reference is rewritten, and the ack must ride along.
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.2", "")}}); err != nil {
		t.Fatal(err)
	}
	deps, _ = f.ListDependencies(ctx, "homelab")
	if !Acked(deps[0]) {
		t.Errorf("ack label wiped by the rescan: labels = %+v", deps[0].Labels)
	}
}

func TestPollerRetainsSnapshotOnDirectoryFailure(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: t.TempDir()}
	if err := (Writer{Backend: f}).Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("nginx", "1", "2", "")}}); err != nil {
		t.Fatal(err)
	}
	p := NewPoller(f)
	p.load(ctx)
	dir := filepath.Join(f.Dir, "dependencies")
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	p.load(ctx)
	if got := p.Snapshot(); !got.Stale || len(got.Deps) != 1 {
		t.Fatal("failed refresh should preserve the last snapshot and mark it stale")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".old", dir); err != nil {
		t.Fatal(err)
	}
	p.load(ctx)
	if p.Snapshot().Stale {
		t.Fatal("successful read must restore freshness")
	}
}

func TestComparisonUsesWireTime(t *testing.T) {
	a, b := Dependency{}, Dependency{}
	at := metav1.NewTime(time.Unix(1600000000, 123).UTC())
	stored := metav1.NewTime(at.Local().Truncate(time.Second))
	a.Status.LatestPushedAt = &at
	b.Status.LatestPushedAt = &stored
	b.Status.Skipped = []scan.SkippedTag{}
	if !same(a, b) {
		t.Error("equivalent stored timestamp caused a rewrite")
	}
	b.Status.DigestChanged = true
	if same(a, b) {
		t.Error("digest drift ignored")
	}
}
