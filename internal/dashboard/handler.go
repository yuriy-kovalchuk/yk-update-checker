// Package dashboard serves the web UI, the read-only API and the scan trigger.
package dashboard

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/middleware"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/report"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/trigger"
	"github.com/yuriy-kovalchuk/yk-update-checker/internal/version"
)

//go:embed ui
var uiFS embed.FS

var (
	uiSub    = mustSub(uiFS, "ui")
	fontsSub = mustSub(uiFS, "ui/fonts")
)

func mustSub(f embed.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic("dashboard: embedded " + dir + " is missing: " + err.Error())
	}
	return sub
}

// Handler serves what the latest report snapshot says and starts scans.
type Handler struct {
	Snapshot func() report.Snapshot
	Trigger  trigger.Trigger
	Metrics  http.Handler // mounted at /metrics when set
}

// RegisterRoutes wires the dashboard endpoints onto the mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("GET /{$}", cached("no-store", serveUI("index.html")))
	mux.Handle("GET /favicon.svg", cached("no-store", serveUI("favicon.svg")))
	mux.Handle("GET /api/results", cached("no-store", http.HandlerFunc(h.results)))
	mux.Handle("GET /api/status", cached("no-store", http.HandlerFunc(h.status)))
	mux.HandleFunc("POST /api/scan/trigger", h.trigger)
	mux.Handle("GET /badge.svg", cached("public, max-age=60", http.HandlerFunc(h.badge)))
	if h.Metrics != nil {
		mux.Handle("GET /metrics", h.Metrics)
	}
	mux.Handle("GET /assets/", cached("no-cache", http.StripPrefix("/assets/", http.FileServerFS(uiSub))))
	mux.Handle("GET /fonts/", cached("public, max-age=604800, immutable", http.StripPrefix("/fonts/", http.FileServerFS(fontsSub))))
}

func serveUI(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, uiSub, name) }
}

func cached(cacheControl string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", cacheControl)
		next.ServeHTTP(w, r)
	})
}

// resultView is one /api/results row: the stored status plus what only the CR's metadata knows.
type resultView struct {
	report.DepStatus
	Acked bool `json:"acked,omitempty"`
}

func (h *Handler) results(w http.ResponseWriter, _ *http.Request) {
	deps := h.Snapshot().Deps
	out := make([]resultView, len(deps))
	for i, d := range deps {
		out[i] = resultView{DepStatus: d.Status, Acked: report.Acked(d)}
	}
	middleware.WriteJSON(w, http.StatusOK, out)
}

// FailedRepo is a repository whose latest scan failed.
type FailedRepo struct {
	Repo    string       `json:"repo"`
	Kind    errkind.Kind `json:"kind"`
	Message string       `json:"message"`
}

// RepoSkipped is a repository's recorded skips: references the scan saw but no registry can answer for.
type RepoSkipped struct {
	Repo    string                 `json:"repo"`
	Skipped []extractor.SkippedRef `json:"skipped"`
}

// RepoView is a repository's latest scan and the runs before it, newest first.
type RepoView struct {
	Repo            string        `json:"repo"`
	Phase           string        `json:"phase"`
	LastScanAt      time.Time     `json:"last_scan_at"`
	DurationSeconds float64       `json:"duration_seconds"`
	Counts          report.Counts `json:"counts"`
	History         []report.Run  `json:"history,omitempty"`
}

// Status is what the UI polls.
type Status struct {
	ReportsStale     bool          `json:"reports_stale,omitempty"`
	Scanning         bool          `json:"scanning"`
	TriggerAvailable bool          `json:"trigger_available"`
	LastScanAt       *time.Time    `json:"last_scan_at,omitempty"`
	LastSuccessAt    *time.Time    `json:"last_success_at,omitempty"`
	ResultCount      int           `json:"result_count"`
	LastError        string        `json:"last_error,omitempty"`
	LastErrorKind    errkind.Kind  `json:"last_error_kind,omitempty"`
	RepoErrors       []FailedRepo  `json:"repo_errors,omitempty"`
	RepoSkipped      []RepoSkipped `json:"repo_skipped,omitempty"`
	Repositories     []RepoView    `json:"repositories,omitempty"`
	Version          string        `json:"version"`
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	snap := h.Snapshot()
	st := Status{
		ReportsStale:     snap.Stale,
		Scanning:         h.Trigger.Running(r.Context()),
		TriggerAvailable: h.Trigger.Available(),
		ResultCount:      len(snap.Deps),
		Version:          version.Version,
	}
	var msgs []string
	for _, rs := range snap.Repos {
		st.Repositories = append(st.Repositories, RepoView{Repo: rs.Status.Repo, Phase: rs.Status.Phase, LastScanAt: rs.Status.LastScanTime.Time,
			DurationSeconds: rs.Status.DurationSeconds, Counts: rs.Status.Counts, History: rs.Status.History})
		if t := rs.Status.LastScanTime.Time; st.LastScanAt == nil || t.After(*st.LastScanAt) {
			st.LastScanAt = &t
		}
		// last_success_at is the latest successful run, matching update_checker_last_scan_time.
		if t := rs.Status.LastSuccessTime; t != nil && (st.LastSuccessAt == nil || t.After(*st.LastSuccessAt)) {
			st.LastSuccessAt = &t.Time
		}
		if e := rs.Status.Error; e != nil {
			st.RepoErrors = append(st.RepoErrors, FailedRepo{Repo: rs.Status.Repo, Kind: e.Kind, Message: e.Message})
			msgs = append(msgs, "repo "+rs.Status.Repo+": "+e.Message)
			if st.LastErrorKind == "" {
				st.LastErrorKind = e.Kind
			}
		}
		if len(rs.Status.Skipped) > 0 {
			st.RepoSkipped = append(st.RepoSkipped, RepoSkipped{Repo: rs.Status.Repo, Skipped: rs.Status.Skipped})
		}
	}
	st.LastError = strings.Join(msgs, "\n")
	middleware.WriteJSON(w, http.StatusOK, st)
}

// badge tiers, shields-style: green when nothing is outdated, red when a major bump waits.
const (
	badgeGreen  = "#4c1"
	badgeOrange = "#fe7d37"
	badgeRed    = "#e05d44"
)

// badge answers GET /badge.svg with the outdated count as a static badge; only numbers reach it, never repository text.
func (h *Handler) badge(w http.ResponseWriter, _ *http.Request) {
	outdated, major := 0, false
	for _, d := range h.Snapshot().Deps {
		if d.Status.UpdateAvailable {
			outdated++
			major = major || d.Status.Scope == "major"
		}
	}
	color := badgeGreen
	switch {
	case major:
		color = badgeRed
	case outdated > 0:
		color = badgeOrange
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = fmt.Fprint(w, badgeSVG(outdated, color))
}

// badgeSVG is the whole document: a fixed-width static badge whose value segment carries the tier colour.
func badgeSVG(count int, color string) string {
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="20" role="img" aria-label="%d outdated">
<title>%d outdated</title>
<rect width="100" height="20" rx="3" fill="#4d4d4d"/>
<rect x="64" width="36" height="20" rx="3" fill="%s"/>
<rect x="64" width="4" height="20" fill="%s"/>
<g fill="#fff" text-anchor="middle" font-family="DejaVu Sans,Verdana,Geneva,sans-serif" font-size="11">
<text x="32" y="14">outdated</text>
<text x="82" y="14">%d</text>
</g>
</svg>`, count, count, color, color, count)
}

func (h *Handler) trigger(w http.ResponseWriter, r *http.Request) {
	if !h.Trigger.Available() {
		http.Error(w, "trigger not available", http.StatusServiceUnavailable)
		return
	}
	err := h.Trigger.Trigger(r.Context())
	switch {
	case errors.Is(err, trigger.ErrAlreadyRunning):
		middleware.WriteJSON(w, http.StatusConflict, map[string]string{"status": "already_running"})
	case err != nil:
		slog.Error("trigger scan failed", "error", err)
		http.Error(w, "failed to trigger scan", http.StatusInternalServerError)
	default:
		middleware.WriteJSON(w, http.StatusAccepted, map[string]string{"status": "triggered"})
	}
}
