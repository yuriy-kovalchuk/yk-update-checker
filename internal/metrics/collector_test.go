package metrics

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/report"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/scan"
)

// testRepo is a stored scan for tests: its results and when it ran.
type testRepo struct {
	results   []scan.Result
	scannedAt metav1.Time
	duration  float64
}

// Save replaces the stored scan, as a rescan would.
func (r *testRepo) Save(results []scan.Result, at metav1.Time) error {
	r.results, r.scannedAt = results, at
	return nil
}

// snap returns the reports a scan of these results would have written.
func (r *testRepo) snap() report.Snapshot {
	var s report.Snapshot
	for _, res := range r.results {
		s.Deps = append(s.Deps, report.Dependency{Status: report.DepStatus{Result: res}})
	}
	if !r.scannedAt.IsZero() {
		at := r.scannedAt
		s.Repos = []report.RepositoryScan{{Status: report.RepoStatus{Repo: "gitops", LastSuccessTime: &at, DurationSeconds: r.duration}}}
	}
	return s
}

func TestResultCollector_NoResults(t *testing.T) {
	repo := &testRepo{}
	collector := NewResultCollector(repo.snap, nil)

	reg := mustNewRegistry(t)
	reg.MustRegister(collector)

	count := testutil.CollectAndCount(reg, "update_checker_dependency_outdated_info")
	if count != 0 {
		t.Errorf("expected 0 metrics, got %d", count)
	}
}

func TestResultCollector_FiltersUpdateAvailableFalse(t *testing.T) {
	now := metav1.Now()
	repo := &testRepo{
		results: []scan.Result{
			{Source: "repo-1", Chart: "chart-a", Dependency: "dep-x", Type: "helm", Protocol: "https", Scope: "patch", CurrentVersion: "1.0.0", LatestVersion: "1.0.1", UpdateAvailable: false, CheckedAt: now},
			{Source: "repo-1", Chart: "chart-a", Dependency: "dep-y", Type: "helm", Protocol: "https", Scope: "minor", CurrentVersion: "1.0.0", LatestVersion: "1.1.0", UpdateAvailable: false, CheckedAt: now},
		},
		scannedAt: now,
	}

	reg := mustNewRegistry(t)
	reg.MustRegister(NewResultCollector(repo.snap, nil))

	count := testutil.CollectAndCount(reg, "update_checker_dependency_outdated_info")
	if count != 0 {
		t.Errorf("expected 0 metrics (all UpdateAvailable=false), got %d", count)
	}
}

func TestResultCollector_EmitsOutdatedOnly(t *testing.T) {
	now := metav1.Now()
	repo := &testRepo{
		results: []scan.Result{
			{Source: "gitops", Chart: "nginx-ingress", Dependency: "ingress-nginx", Type: "helm", Protocol: "https", Scope: "major", CurrentVersion: "4.0.0", LatestVersion: "5.0.0", UpdateAvailable: true, CheckedAt: now},
			{Source: "gitops", Chart: "cert-manager", Dependency: "cert-manager", Type: "helm", Protocol: "https", Scope: "patch", CurrentVersion: "1.11.0", LatestVersion: "1.11.2", UpdateAvailable: true, CheckedAt: now},
			{Source: "gitops", Chart: "prometheus", Dependency: "kube-prometheus", Type: "helm", Protocol: "oci", Scope: "minor", CurrentVersion: "0.10.0", LatestVersion: "0.10.3", UpdateAvailable: false, CheckedAt: now},
		},
		scannedAt: now,
	}

	reg := mustNewRegistry(t)
	reg.MustRegister(NewResultCollector(repo.snap, nil))

	count := testutil.CollectAndCount(reg, "update_checker_dependency_outdated_info")
	if count != 2 {
		t.Errorf("expected 2 metrics (only UpdateAvailable=true), got %d", count)
	}
}

func TestResultCollector_Labels(t *testing.T) {
	now := metav1.Now()
	repo := &testRepo{
		results: []scan.Result{
			{Source: "flux-repo", Chart: "release-1", Dependency: "common", Type: "fluxcd", Protocol: "oci", Scope: "major", CurrentVersion: "1.0.0", LatestVersion: "2.0.0", UpdateAvailable: true, CheckedAt: now},
		},
		scannedAt: now,
	}

	reg := mustNewRegistry(t)
	reg.MustRegister(NewResultCollector(repo.snap, nil))

	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather failed: %v", err)
	}

	for _, f := range families {
		if *f.Name != "update_checker_dependency_outdated_info" {
			continue
		}
		if len(f.Metric) != 1 {
			t.Fatalf("expected 1 metric, got %d", len(f.Metric))
		}
		m := f.Metric[0]

		labelMap := make(map[string]string)
		for _, l := range m.Label {
			labelMap[l.GetName()] = l.GetValue()
		}

		expectedLabels := map[string]string{
			"source":          "flux-repo",
			"chart":           "release-1",
			"dependency":      "common",
			"type":            "fluxcd",
			"protocol":        "oci",
			"scope":           "major",
			"current_version": "1.0.0",
			"latest_version":  "2.0.0",
		}

		for k, v := range expectedLabels {
			if labelMap[k] != v {
				t.Errorf("label %s: want %q, got %q", k, v, labelMap[k])
			}
		}

		if m.Gauge.GetValue() != 1 {
			t.Errorf("expected gauge value 1, got %f", m.Gauge.GetValue())
		}
	}
}

func TestResultCollector_DynamicState(t *testing.T) {
	now := metav1.Now()
	repo := &testRepo{}
	collector := NewResultCollector(repo.snap, nil)

	reg := mustNewRegistry(t)
	reg.MustRegister(collector)

	// Initially empty.
	count := testutil.CollectAndCount(reg, "update_checker_dependency_outdated_info")
	if count != 0 {
		t.Errorf("phase 1: expected 0 metrics, got %d", count)
	}

	// Add results — collector reads live state, no re-registration needed.
	if err := repo.Save([]scan.Result{
		{Source: "a", Chart: "b", Dependency: "c", Type: "helm", Protocol: "https", Scope: "minor", CurrentVersion: "1.0", LatestVersion: "1.1", UpdateAvailable: true, CheckedAt: now},
	}, now); err != nil {
		t.Fatalf("save results: %v", err)
	}

	count = testutil.CollectAndCount(reg, "update_checker_dependency_outdated_info")
	if count != 1 {
		t.Errorf("phase 2: expected 1 metric, got %d", count)
	}

	// Clear results.
	if err := repo.Save(nil, now); err != nil {
		t.Fatalf("clear results: %v", err)
	}

	count = testutil.CollectAndCount(reg, "update_checker_dependency_outdated_info")
	if count != 0 {
		t.Errorf("phase 3: expected 0 metrics after clear, got %d", count)
	}
}

// TestResultCollector_RepoFailuresAreOneSeriesPerRepository: a duplicate series would fail the whole scrape, not just this metric.
func TestResultCollector_RepoFailuresAreOneSeriesPerRepository(t *testing.T) {
	snap := report.Snapshot{Repos: []report.RepositoryScan{
		{ObjectMeta: metav1.ObjectMeta{Name: "homelab-1"}, Status: report.RepoStatus{Repo: "homelab", Phase: report.PhaseSucceeded}},
		{ObjectMeta: metav1.ObjectMeta{Name: "homelab-2"}, Status: report.RepoStatus{Repo: "homelab", Phase: report.PhaseSucceeded}},
	}}
	reg := mustNewRegistry(t)
	reg.MustRegister(NewResultCollector(func() report.Snapshot { return snap }, nil))

	if _, err := reg.Gather(); err != nil {
		t.Fatalf("gather failed: %v", err)
	}
	if count := testutil.CollectAndCount(reg, "update_checker_repository_scan_failed"); count != 1 {
		t.Errorf("update_checker_repository_scan_failed = %d series, want 1", count)
	}
}

func mustNewRegistry(t *testing.T) *prometheus.Registry {
	reg := prometheus.NewRegistry()
	t.Cleanup(func() { /* registry GC */ })
	return reg
}

// TestResultCollector_ScanDuration: the latest run's stored duration is exported per repository; a zero duration exports nothing.
func TestResultCollector_ScanDuration(t *testing.T) {
	repo := &testRepo{scannedAt: metav1.Now(), duration: 90}
	reg := mustNewRegistry(t)
	reg.MustRegister(NewResultCollector(repo.snap, nil))

	if count := testutil.CollectAndCount(reg, "update_checker_repository_scan_duration_seconds"); count != 1 {
		t.Fatalf("expected 1 duration series, got %d", count)
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range families {
		if mf.GetName() != "update_checker_repository_scan_duration_seconds" {
			continue
		}
		for _, m := range mf.GetMetric() {
			if value := m.GetGauge().GetValue(); value != 90 {
				t.Errorf("duration = %v, want 90", value)
			}
			if len(m.GetLabel()) != 1 || m.GetLabel()[0].GetName() != "source" || m.GetLabel()[0].GetValue() != "gitops" {
				t.Errorf("labels = %v, want source=gitops", m.GetLabel())
			}
		}
	}

	zero := &testRepo{scannedAt: metav1.Now()}
	zeroReg := mustNewRegistry(t)
	zeroReg.MustRegister(NewResultCollector(zero.snap, nil))
	if count := testutil.CollectAndCount(zeroReg, "update_checker_repository_scan_duration_seconds"); count != 0 {
		t.Errorf("zero duration exported %d series, want 0", count)
	}
}

// TestResultCollector_AckedDropsOutdated: an acknowledged reference has no outdated series, so its alert resolves; the others stay.
func TestResultCollector_AckedDropsOutdated(t *testing.T) {
	outdated := func(dep string) scan.Result {
		return scan.Result{Source: "s", Dependency: dep, Type: "image", CurrentVersion: "1.0", LatestVersion: "2.0", UpdateAvailable: true}
	}
	snap := func() report.Snapshot {
		return report.Snapshot{
			Repos: []report.RepositoryScan{{Status: report.RepoStatus{Repo: "s"}}},
			Deps: []report.Dependency{
				{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{report.LabelAcknowledged: "true"}}, Status: report.DepStatus{Result: outdated("nginx")}},
				{Status: report.DepStatus{Result: outdated("redis")}},
			},
		}
	}
	reg := mustNewRegistry(t)
	reg.MustRegister(NewResultCollector(snap, nil))
	if count := testutil.CollectAndCount(reg, "update_checker_dependency_outdated_info"); count != 1 {
		t.Errorf("expected 1 outdated series (the acked one dropped), got %d", count)
	}
}

// TestResultCollector_DependencyAge: the age gauge says how long a reference has been outdated; an acknowledged or age-unknown one exports nothing.
func TestResultCollector_DependencyAge(t *testing.T) {
	since := metav1.NewTime(time.Now().Add(-71 * time.Hour))
	outdated := scan.Result{Source: "s", Dependency: "nginx", Type: "image", CurrentVersion: "1.0", LatestVersion: "2.0", UpdateAvailable: true}
	snap := func() report.Snapshot {
		return report.Snapshot{
			Repos: []report.RepositoryScan{{Status: report.RepoStatus{Repo: "s"}}},
			Deps: []report.Dependency{
				{Status: report.DepStatus{Result: outdated, OutdatedSince: &since}},
				{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{report.LabelAcknowledged: "true"}}, Status: report.DepStatus{Result: outdated, OutdatedSince: &since}},
				{Status: report.DepStatus{Result: outdated}},
			},
		}
	}
	reg := mustNewRegistry(t)
	reg.MustRegister(NewResultCollector(snap, nil))
	if count := testutil.CollectAndCount(reg, "update_checker_dependency_age_days"); count != 1 {
		t.Fatalf("expected 1 age series, got %d", count)
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range families {
		if mf.GetName() == "update_checker_dependency_age_days" && mf.GetMetric()[0].GetGauge().GetValue() != 2 {
			t.Errorf("age = %v, want 2 days", mf.GetMetric()[0].GetGauge().GetValue())
		}
	}
}

// TestResultCollector_SkippedRefs: recorded skips aggregate per reason, so the checker's blind spots become visible and alertable.
func TestResultCollector_SkippedRefs(t *testing.T) {
	snap := func() report.Snapshot {
		return report.Snapshot{
			Repos: []report.RepositoryScan{{Status: report.RepoStatus{Repo: "s", Skipped: []extractor.SkippedRef{
				{Name: "common", Reason: "local or aliased repository, not a registry", Count: 2},
				{Name: "redis", Reason: "local or aliased repository, not a registry", Count: 1},
				{Name: "app", Reason: "templated reference", Count: 3},
			}}}},
		}
	}
	exp := Handler(snap, nil)
	w := httptest.NewRecorder()
	exp.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	mustContain(t, w.Body.String(), `update_checker_references_skipped{reason="local or aliased repository, not a registry",source="s"} 3`)
	mustContain(t, w.Body.String(), `update_checker_references_skipped{reason="templated reference",source="s"} 3`)
}
