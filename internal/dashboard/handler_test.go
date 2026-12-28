package dashboard

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/report"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/scan"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/trigger"
)

type fakeTrigger struct {
	available, running bool
	err                error
}

func (f fakeTrigger) Trigger(context.Context) error { return f.err }
func (f fakeTrigger) Available() bool               { return f.available }
func (f fakeTrigger) Running(context.Context) bool  { return f.running }

func newTestMux(snap report.Snapshot, trig fakeTrigger) *http.ServeMux {
	mux := http.NewServeMux()
	(&Handler{Snapshot: func() report.Snapshot { return snap }, Trigger: trig}).RegisterRoutes(mux)
	return mux
}

func get(mux *http.ServeMux, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), method, path, nil))
	return w
}

func TestUIServesEmbeddedHTML(t *testing.T) {
	mux := newTestMux(report.Snapshot{}, fakeTrigger{})

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html prefix", ct)
	}
	if !strings.Contains(w.Body.String(), "<title>Update Checker</title>") {
		t.Error("served body is not the embedded UI (missing expected title)")
	}
}

func TestFaviconServesSVG(t *testing.T) {
	mux := newTestMux(report.Snapshot{}, fakeTrigger{})

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/favicon.svg", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("Content-Type = %q, want image/svg+xml", ct)
	}
	if !strings.Contains(w.Body.String(), "<svg") {
		t.Error("served body is not SVG")
	}
}

func TestStaticAssetsServed(t *testing.T) {
	// The page links these by path; if the embed or a route breaks, the UI is a blank page.
	cases := []struct {
		path        string
		contentType string
	}{
		{"/assets/tokens.css", "text/css"},
		{"/assets/icons.css", "text/css"},
		{"/assets/layout.css", "text/css"},
		{"/assets/controls.css", "text/css"},
		{"/assets/data.css", "text/css"},
		{"/assets/responsive.css", "text/css"},
		{"/badge.svg", "image/svg+xml"},
		{"/assets/app.js", "text/javascript"},
		{"/assets/theme.js", "text/javascript"},
		{"/assets/icons/search.svg", "image/svg+xml"},
		{"/assets/logos/helm.svg", "image/svg+xml"},
		{"/fonts/ibm-plex-sans-latin-var.woff2", "font/woff2"},
	}
	mux := newTestMux(report.Snapshot{}, fakeTrigger{})

	for _, tc := range cases {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, tc.path, nil))

		if w.Code != http.StatusOK {
			t.Errorf("%s status = %d, want %d", tc.path, w.Code, http.StatusOK)
			continue
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, tc.contentType) {
			t.Errorf("%s Content-Type = %q, want %q prefix", tc.path, ct, tc.contentType)
			continue
		}
		if w.Body.Len() == 0 {
			t.Errorf("%s body is empty", tc.path)
			continue
		}
		if cc := w.Header().Get("Cache-Control"); cc == "" {
			t.Errorf("%s has no Cache-Control", tc.path)
			continue
		}

		if strings.HasPrefix(tc.path, "/assets/") && strings.HasSuffix(tc.path, ".css") {
			ui := httptest.NewRecorder()
			mux.ServeHTTP(ui, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
			if !strings.Contains(ui.Body.String(), `href="`+tc.path+`"`) {
				t.Errorf("embedded UI does not link %s", tc.path)
			}
		}
	}
}

func TestResultsReturnsJSON(t *testing.T) {
	snap := report.Snapshot{Deps: []report.Dependency{{Status: report.DepStatus{Result: scan.Result{
		Source: "homelab", Dependency: "podinfo", CurrentVersion: "1.0.0", LatestVersion: "2.0.0", UpdateAvailable: true}}}}}
	w := get(newTestMux(snap, fakeTrigger{}), http.MethodGet, "/api/results")
	var got []scan.Result
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if w.Code != http.StatusOK || len(got) != 1 || got[0].Dependency != "podinfo" || !got[0].UpdateAvailable {
		t.Errorf("status %d, results %+v; want the stored dependency", w.Code, got)
	}
}

func TestResultsEmptyIsJSONArray(t *testing.T) {
	// The UI relies on [] (not null) for an empty result set.
	if body := strings.TrimSpace(get(newTestMux(report.Snapshot{}, fakeTrigger{}), http.MethodGet, "/api/results").Body.String()); body != "[]" {
		t.Errorf("body = %q, want []", body)
	}
}

func TestStatusSummarizesRepositories(t *testing.T) {
	older, newer := metav1.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), metav1.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	success := metav1.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	snap := report.Snapshot{
		Repos: []report.RepositoryScan{
			{Status: report.RepoStatus{Repo: "ok", LastScanTime: older, LastSuccessTime: &success, Phase: report.PhaseSucceeded}},
			{Status: report.RepoStatus{Repo: "bad", LastScanTime: newer, Phase: report.PhaseFailed,
				Error: &report.ErrorInfo{Kind: errkind.Auth, Message: "denied"}}},
		},
		Deps: make([]report.Dependency, 3),
	}
	var got Status
	if err := json.Unmarshal(get(newTestMux(snap, fakeTrigger{available: true, running: true}), http.MethodGet, "/api/status").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Scanning || !got.TriggerAvailable || got.ResultCount != 3 || got.LastScanAt == nil || !got.LastScanAt.Equal(newer.Time) {
		t.Errorf("status = %+v, want scanning, 3 results, last scan %v", got, newer)
	}
	// last_success_at is the latest successful run, not the latest attempt: the failing repo is newer but never succeeded.
	if got.LastSuccessAt == nil || !got.LastSuccessAt.Equal(success.Time) {
		t.Errorf("last_success_at = %v, want %v", got.LastSuccessAt, success)
	}
	if got.LastErrorKind != errkind.Auth || len(got.RepoErrors) != 1 || got.RepoErrors[0].Repo != "bad" {
		t.Errorf("errors = %q %+v, want bad/auth", got.LastErrorKind, got.RepoErrors)
	}
}

// TestAPIResponsesAreNotCacheable: the UI's polls must not be answered from an ingress or sidecar cache.
func TestAPIResponsesAreNotCacheable(t *testing.T) {
	for _, path := range []string{"/api/results", "/api/status"} {
		if cc := get(newTestMux(report.Snapshot{}, fakeTrigger{}), http.MethodGet, path).Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s Cache-Control = %q, want no-store", path, cc)
		}
	}
}

// TestUIResponsesAreNotCacheable: a proxy in front of the Service must not answer the page or its icon from cache either.
func TestUIResponsesAreNotCacheable(t *testing.T) {
	for _, path := range []string{"/", "/favicon.svg"} {
		if cc := get(newTestMux(report.Snapshot{}, fakeTrigger{}), http.MethodGet, path).Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s Cache-Control = %q, want no-store", path, cc)
		}
	}
}

// TestDashboardShowsTheScanTime: a stored dependency's checked_at only moves when that reference changes, so it cannot say when the scan ran.
func TestDashboardShowsTheScanTime(t *testing.T) {
	js, err := fs.ReadFile(uiFS, "ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(js, []byte("function renderLastScan()"))
	if start < 0 {
		t.Fatal("renderLastScan not found in app.js")
	}
	body := js[start:]
	end := bytes.Index(body, []byte("\n}"))
	if end < 0 {
		t.Fatal("renderLastScan is not a function")
	}
	body = body[:end]
	if !bytes.Contains(body, []byte("last_scan_at")) {
		t.Error("renderLastScan does not use status.last_scan_at")
	}
	if !bytes.Contains(body, []byte("last_success_at")) {
		t.Error("renderLastScan does not use status.last_success_at")
	}
	if bytes.Contains(body, []byte("checked_at")) {
		t.Error("renderLastScan infers the scan time from a dependency's checked_at")
	}
}

// TestStatusReportsSkippedRefs: the recorded skips reach the UI next to the errors, so a reference no registry can answer is visible.
func TestStatusReportsSkippedRefs(t *testing.T) {
	snap := report.Snapshot{
		Repos: []report.RepositoryScan{
			{Status: report.RepoStatus{Repo: "homelab", Phase: report.PhaseSucceeded,
				Skipped: []extractor.SkippedRef{{Name: "common", Reason: "local or aliased repository, not a registry", Count: 2}}}},
		},
	}
	var got Status
	if err := json.Unmarshal(get(newTestMux(snap, fakeTrigger{}), http.MethodGet, "/api/status").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.RepoSkipped) != 1 || got.RepoSkipped[0].Repo != "homelab" {
		t.Fatalf("repo_skipped = %+v, want homelab", got.RepoSkipped)
	}
	sk := got.RepoSkipped[0].Skipped
	if len(sk) != 1 || sk[0].Name != "common" || sk[0].Count != 2 {
		t.Errorf("skipped = %+v, want common ×2", sk)
	}
}

// TestReposPageShowsFailuresAndSkips: the repositories page names a failed scan and every recorded skip instead of leaving them silent.
func TestReposPageShowsFailuresAndSkips(t *testing.T) {
	body := funcBody(t, readUI(t, "ui/app.js"), "function reposPage()")
	for _, want := range []string{"repoError(r.repo)", "errLabel(err.kind)", "repoSkipped(r.repo)", "s.reason"} {
		if !strings.Contains(body, want) {
			t.Errorf("reposPage does not use %s", want)
		}
	}
}

// TestIncompleteScansAreMarked: a failed repository adds nothing to a scan's figures, so its lower column must not read as an improvement.
func TestIncompleteScansAreMarked(t *testing.T) {
	js := readUI(t, "ui/app.js")
	if !strings.Contains(funcBody(t, js, "function scans()"), "run.phase !== 'Succeeded'") {
		t.Error("scans does not record which repositories failed")
	}
	if !strings.Contains(funcBody(t, js, "function chartHTML(key)"), "is-partial") {
		t.Error("the chart draws an incomplete scan like a complete one")
	}
}

// TestStatusCarriesRepositories: the repositories and history pages are drawn from each repository's latest scan and runs.
func TestStatusCarriesRepositories(t *testing.T) {
	at := metav1.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	snap := report.Snapshot{Repos: []report.RepositoryScan{{Status: report.RepoStatus{Repo: "homelab", Phase: report.PhaseSucceeded, LastScanTime: at,
		DurationSeconds: 33, Counts: report.Counts{Checked: 87, Outdated: 12}, History: []report.Run{{Time: at, Phase: report.PhaseSucceeded, Counts: report.Counts{Checked: 87}}}}}}}
	var got Status
	if err := json.Unmarshal(get(newTestMux(snap, fakeTrigger{}), http.MethodGet, "/api/status").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Repositories) != 1 {
		t.Fatalf("repositories = %+v, want homelab", got.Repositories)
	}
	r := got.Repositories[0]
	if r.Repo != "homelab" || r.Phase != report.PhaseSucceeded || !r.LastScanAt.Equal(at.Time) || r.DurationSeconds != 33 || r.Counts.Outdated != 12 || len(r.History) != 1 || r.History[0].Counts.Checked != 87 {
		t.Errorf("repository = %+v, want the stored scan and its history", r)
	}
}

// TestFiltersSurviveTheUrl: the hash carries the whole view state, so a filtered page can be shared; render writes it and hashchange restores it.
func TestFiltersSurviveTheUrl(t *testing.T) {
	js := readUI(t, "ui/app.js")
	if !strings.Contains(funcBody(t, js, "function render()"), "syncHash()") {
		t.Error("render does not write the view state into the URL")
	}
	if !strings.Contains(js, "applyHash(); render();") {
		t.Error("hashchange does not restore the URL state")
	}
	parts := funcBody(t, js, "function hashParts()")
	if !strings.Contains(parts, "view=") || !strings.Contains(parts, "Object.keys(filters)") {
		t.Error("the URL state does not carry the page and every filter")
	}
	if !strings.Contains(funcBody(t, js, "function linkURL(key)"), "dep=") {
		t.Error("the URL state does not carry the open dependency")
	}
}

// funcBody returns one top-level function's text, up to its closing brace.
func funcBody(t *testing.T, js, signature string) string {
	t.Helper()
	start := strings.Index(js, signature)
	if start < 0 {
		t.Fatalf("%s not found in app.js", signature)
	}
	body := js[start:]
	end := strings.Index(body, "\n}")
	if end < 0 {
		t.Fatalf("%s is not a function", signature)
	}
	return body[:end]
}

func TestTriggerResponses(t *testing.T) {
	cases := []struct {
		trig fakeTrigger
		want int
	}{
		{fakeTrigger{available: true}, http.StatusAccepted},
		{fakeTrigger{available: true, err: trigger.ErrAlreadyRunning}, http.StatusConflict},
		{fakeTrigger{}, http.StatusServiceUnavailable},
		{fakeTrigger{available: true, err: errors.New("boom")}, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		if got := get(newTestMux(report.Snapshot{}, tc.trig), http.MethodPost, "/api/scan/trigger").Code; got != tc.want {
			t.Errorf("%+v: status %d, want %d", tc.trig, got, tc.want)
		}
	}
}

// TestThemeScriptRunsBeforeTheStylesheet: a dark preference must not paint white first — theme.js sets data-theme synchronously in <head>.
func TestThemeScriptRunsBeforeTheStylesheet(t *testing.T) {
	html := readUI(t, "ui/index.html")
	script := strings.Index(html, `src="/assets/theme.js"`)
	style := strings.Index(html, `<link rel="stylesheet"`)
	if script < 0 || style < 0 {
		t.Fatal("index.html links neither /assets/theme.js nor a stylesheet")
	}
	if script > style {
		t.Error("theme.js is linked after the stylesheet, so the first paint can use the wrong palette")
	}
	tag := html[strings.LastIndex(html[:script], "<script"):script]
	if strings.Contains(tag, "defer") || strings.Contains(tag, "async") {
		t.Error("theme.js must not be deferred or async: it sets data-theme before the first paint")
	}
}

// TestNoInlineScriptOrHandlers: under script-src 'self' an inline handler is dropped silently and the control stops working.
func TestNoInlineScriptOrHandlers(t *testing.T) {
	for _, name := range []string{"ui/index.html", "ui/app.js", "ui/tokens.css", "ui/icons.css", "ui/layout.css", "ui/controls.css", "ui/data.css", "ui/responsive.css"} {
		body := readUI(t, name)
		for _, tag := range regexp.MustCompile(`<script[^>]*>`).FindAllString(body, -1) {
			if !strings.Contains(tag, "src=") {
				t.Errorf("%s has a <script> without src: %s", name, tag)
			}
		}
		if regexp.MustCompile(`\son[a-z]+=`).MatchString(body) {
			t.Errorf("%s has an inline event handler", name)
		}
	}
}

// TestDashboardIconsResolve keeps every glyph resolvable: each name used in the page or app.js maps to an .i-NAME rule over an embedded SVG, with no undrawn rules.
func TestDashboardIconsResolve(t *testing.T) {
	js := readUI(t, "ui/app.js")
	html := readUI(t, "ui/index.html")
	css := readUI(t, "ui/icons.css")

	defined := map[string]string{} // name -> mask target
	for _, m := range regexp.MustCompile(`\.i-([a-z_]+)\s*{\s*--icon:\s*url\("(/assets/icons/[^"]+)"\)`).FindAllStringSubmatch(css, -1) {
		defined[m[1]] = m[2]
	}
	if len(defined) < 10 {
		t.Fatalf("icons.css defines %d icons; expected the UI's glyph set", len(defined))
	}

	// A glyph is used wherever its name appears in the markup or is quoted in app.js (ic() argument, KIND_ICON value, caret).
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`\bi-([a-z_]+)`).FindAllStringSubmatch(html, -1) {
		used[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`'([a-z_]{2,})'`).FindAllStringSubmatch(js, -1) {
		if _, ok := defined[m[1]]; ok {
			used[m[1]] = true
		}
	}

	for name := range used {
		target, ok := defined[name]
		if !ok {
			t.Errorf("the page draws icon %q, which icons.css does not define", name)
			continue
		}
		if _, err := fs.Stat(uiFS, "ui"+strings.TrimPrefix(target, "/assets")); err != nil {
			t.Errorf("the .i-%s rule points at %s, which is not embedded", name, target)
		}
	}
	for name := range defined {
		if !used[name] {
			t.Errorf("icons.css defines .i-%s, which nothing draws", name)
		}
	}

	// The kind logos join the icon system as .logo-NAME masks; each CATS entry must resolve to one.
	for _, m := range regexp.MustCompile(`logo:\s*'([a-z0-9]+)\.svg'`).FindAllStringSubmatch(js, -1) {
		if !strings.Contains(css, ".logo-"+m[1]+" {") {
			t.Errorf("CATS names the logo %s.svg, which icons.css does not mask", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`\.logo-([a-z0-9]+)\s*{\s*--icon:\s*url\("(/assets/logos/[^"]+)"\)`).FindAllStringSubmatch(css, -1) {
		if _, err := fs.Stat(uiFS, "ui"+strings.TrimPrefix(m[2], "/assets")); err != nil {
			t.Errorf("the .logo-%s rule points at %s, which is not embedded", m[1], m[2])
		}
	}
}

func readUI(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(uiFS, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestEveryStatusHasAColour: lists, filters and charts share the STATUS table, and a key without a colour would draw an invisible segment.
func TestEveryStatusHasAColour(t *testing.T) {
	js, css := readUI(t, "ui/app.js"), readUI(t, "ui/tokens.css")
	table := js[strings.Index(js, "const STATUS = ["):]
	table = table[:strings.Index(table, "];")]
	keys := regexp.MustCompile(`key: '([a-z]+)'`).FindAllStringSubmatch(table, -1)
	if len(keys) < 5 {
		t.Fatalf("STATUS holds %d entries; expected the dashboard's set", len(keys))
	}
	for _, m := range keys {
		if !strings.Contains(css, ".is-"+m[1]+" { --status:") {
			t.Errorf("tokens.css gives the status %q no colour", m[1])
		}
	}
}

// TestDashboardKnowsEveryErrorKind keeps app.js ERROR_KINDS in step with internal/errkind.
func TestDashboardKnowsEveryErrorKind(t *testing.T) {
	js, err := fs.ReadFile(uiFS, "ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(js), "const ERROR_KINDS = {")
	if start < 0 {
		t.Fatal("ERROR_KINDS table not found in app.js")
	}
	table := string(js)[start:]
	table = table[:strings.Index(table, "};")]
	for _, k := range errkind.All {
		if !strings.Contains(table, "\n  "+string(k)+": [") {
			t.Errorf("app.js ERROR_KINDS has no entry for %q", k)
		}
	}
}

// TestDashboardElementsMatchThePage: app.js drives the page by element id, and one id index.html does not define is a blank dashboard.
func TestDashboardElementsMatchThePage(t *testing.T) {
	js, html := readUI(t, "ui/app.js"), readUI(t, "ui/index.html")
	asked := 0
	for _, m := range regexp.MustCompile(`\$\('([a-z-]+)'\)`).FindAllStringSubmatch(js, -1) {
		asked++
		if !strings.Contains(html, `id="`+m[1]+`"`) {
			t.Errorf("app.js asks for id %q, which index.html does not define", m[1])
		}
	}
	if asked < 10 {
		t.Fatalf("app.js asks for %d ids; expected the dashboard's set", asked)
	}
}

// TestResultsCarryTheAckLabel: /api/results marks acknowledged references, so the UI can dim what the operator silenced.
func TestResultsCarryTheAckLabel(t *testing.T) {
	snap := report.Snapshot{Deps: []report.Dependency{
		{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{report.LabelAcknowledged: "true"}},
			Status: report.DepStatus{Result: scan.Result{Source: "homelab", Dependency: "podinfo", CurrentVersion: "1.0.0", LatestVersion: "2.0.0", UpdateAvailable: true}}},
	}}
	var got []struct {
		scan.Result
		Acked bool `json:"acked"`
	}
	if err := json.Unmarshal(get(newTestMux(snap, fakeTrigger{}), http.MethodGet, "/api/results").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Acked {
		t.Errorf("results = %+v, want the acked flag", got)
	}
}

// TestBadgeSVG: the badge is a numbers-only SVG whose tier colour says whether anything is outdated or a major waits.
func TestBadgeSVG(t *testing.T) {
	deps := func(scopes ...string) report.Snapshot {
		var snap report.Snapshot
		for _, s := range scopes {
			snap.Deps = append(snap.Deps, report.Dependency{Status: report.DepStatus{Result: scan.Result{UpdateAvailable: true, Scope: s}}})
		}
		return snap
	}
	for _, tc := range []struct {
		name  string
		snap  report.Snapshot
		count string
		color string
	}{
		{"clean", report.Snapshot{}, ">0<", "#4c1"},
		{"outdated", deps("patch", "minor"), ">2<", "#fe7d37"},
		{"major waits", deps("patch", "major"), ">2<", "#e05d44"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := get(newTestMux(tc.snap, fakeTrigger{}), http.MethodGet, "/badge.svg")
			if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "image/svg+xml") {
				t.Fatalf("status %d, content-type %q", w.Code, w.Header().Get("Content-Type"))
			}
			body := w.Body.String()
			if !strings.Contains(body, tc.count) || !strings.Contains(body, tc.color) {
				t.Errorf("body = %s, want count %s and colour %s", body, tc.count, tc.color)
			}
		})
	}
}

// TestBadgeIgnoresRepositoryText: only numbers reach the badge, so a hostile dependency name never lands in the document.
func TestBadgeIgnoresRepositoryText(t *testing.T) {
	snap := report.Snapshot{Deps: []report.Dependency{
		{Status: report.DepStatus{Result: scan.Result{UpdateAvailable: true, Dependency: "</text><script>alert(1)</script>", Source: "homelab"}}},
	}}
	body := get(newTestMux(snap, fakeTrigger{}), http.MethodGet, "/badge.svg").Body.String()
	if strings.Contains(body, "script") || strings.Contains(body, "homelab") {
		t.Errorf("repository text reached the badge: %s", body)
	}
}

// TestAckedRowsDim: an acknowledged reference dims its row, so silenced work is visible at a glance.
func TestAckedRowsDim(t *testing.T) {
	if !strings.Contains(readUI(t, "ui/app.js"), "is-acked") {
		t.Error("app.js does not mark acknowledged rows")
	}
}

// TestRowsCarryTheirActions: the details offer a copy-link button, and the keyboard walks the rows with j/k and Enter without stealing it from a focused summary.
func TestRowsCarryTheirActions(t *testing.T) {
	js := readUI(t, "ui/app.js")
	if !strings.Contains(funcBody(t, js, "function drawerHTML(it)"), "data-copy-link") {
		t.Error("drawerHTML has no copy-link action")
	}
	for _, want := range []string{"function moveCursor", "function enterCursor", "is-cursor"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js does not wire the keyboard cursor: %s missing", want)
		}
	}
	if !strings.Contains(js, "/^(BUTTON|A|SUMMARY)$/") {
		t.Error("Enter on a focused summary would toggle the details and the cursor row at once")
	}
}

// TestColumnsSort: every column offers its order, and the choice is remembered.
func TestColumnsSort(t *testing.T) {
	js := readUI(t, "ui/app.js")
	if !strings.Contains(funcBody(t, js, "function tableHTML(cols, list)"), "data-sort=") {
		t.Error("the table head has no sort control")
	}
	values := funcBody(t, js, "const SORT_VALUE = {")
	columns := funcBody(t, js, "const COLUMNS = {")
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z]+): \[`).FindAllStringSubmatch(columns, -1) {
		if !strings.Contains(values, "\n  "+m[1]+": ") {
			t.Errorf("the %s column cannot be sorted: SORT_VALUE has no entry", m[1])
		}
	}
	if !strings.Contains(funcBody(t, js, "function sortItems(list)"), "prefs.sort") {
		t.Error("sortItems does not honour the stored choice")
	}
}

// TestUpdatesComeFirst: the statuses open with the updates, and review opens with updates before any other list.
func TestUpdatesComeFirst(t *testing.T) {
	js := readUI(t, "ui/app.js")
	if !regexp.MustCompile(`const STATUS = \[\s+{ key: 'major'.*\s+{ key: 'minor'.*\s+{ key: 'patch'.*\s+{ key: 'update'`).MatchString(js) {
		t.Error("STATUS does not open with the updates")
	}
	body := funcBody(t, js, "function listPage()")
	if !strings.Contains(js, "let view = 'updates'") || !strings.Contains(js, "? 'all' : 'updates'") || !strings.Contains(body, "tableHTML(") || strings.Index(body, "tableHTML(") > strings.Index(body, "locationsHTML(") {
		t.Error("review must open with updates first")
	}
}

// TestExportNeutralisesFormulas: dependency names come from scanned repositories, and a spreadsheet runs a cell that starts like a formula.
func TestExportNeutralisesFormulas(t *testing.T) {
	if !strings.Contains(funcBody(t, readUI(t, "ui/app.js"), "function exportCSV()"), `replace(/^[=+\-@\t\r]/, "'$&")`) {
		t.Error("exportCSV writes a formula-like cell as it is")
	}
}

// TestNoStyleAttributes: style-src 'self' drops a style attribute in silence, so script sets a property instead.
func TestNoStyleAttributes(t *testing.T) {
	for _, name := range []string{"ui/index.html", "ui/app.js"} {
		if strings.Contains(readUI(t, name), `style="`) {
			t.Errorf("%s writes a style attribute, which style-src 'self' refuses", name)
		}
	}
}

// TestDeepLinkScrollsToTheRow: a deep-linked dependency comes into view after the first render and after a hash change, clear of the sticky bar.
func TestDeepLinkScrollsToTheRow(t *testing.T) {
	js, css := readUI(t, "ui/app.js"), readUI(t, "ui/data.css")
	if !strings.Contains(js, "function revealOpen") {
		t.Error("app.js has no revealOpen")
	}
	if !strings.Contains(js, "paintCursor('center')") {
		t.Error("the deep-linked row is not scrolled into view")
	}
	if !strings.Contains(js, "applyHash(); render(); revealOpen();") {
		t.Error("the hashchange listener does not reveal the deep-linked row")
	}
	if !strings.Contains(js, "await loadResults();\n  if (linked) revealOpen();") {
		t.Error("the first render does not reveal the deep-linked row")
	}
	if !strings.Contains(css, "scroll-margin-top") {
		t.Error("rows do not clear the sticky bar when scrolled to")
	}
}

func TestStatusWarnsOnStaleSnapshot(t *testing.T) {
	body := get(newTestMux(report.Snapshot{Stale: true}, fakeTrigger{}), http.MethodGet, "/api/status").Body.String()
	if !strings.Contains(body, `"reports_stale":true`) {
		t.Fatal(body)
	}
}

func TestPollWaitsForResultsAndRetries(t *testing.T) {
	js := readUI(t, "ui/app.js")
	if strings.Contains(js, "setInterval(") || !strings.Contains(js, "if (await loadResults()) awaitingReports = 0") || !strings.Contains(js, "status.reports_stale") {
		t.Fatal("polls must be serialized, report stale reads and retry failed result loads")
	}
}
