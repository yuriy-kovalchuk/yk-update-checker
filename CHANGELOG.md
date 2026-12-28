# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.5.0] - 2026-12-28

### Changed
- Updated the Kubernetes Go libraries to v0.38.0, YAML to v3.0.6, HCL to v2.26.0 and go-cty to v1.20.1.
- **Dashboard** groups updates, issues and all dependencies under Review, with a trend chart, file paths and side-by-side details. Repositories and History remain directly accessible.
- **Scan memory** drops as files are released during the walk and stored results are streamed per repository. Kubernetes report reads are paginated, and local reads filter filenames before decoding.
- **Terraform updates have a size**: major, minor or patch, measured from the oldest version the constraint names, in the reports, the metrics' `scope` label and the badge
- **Typography**: IBM Plex Sans replaces Roboto and Roboto Mono

### Added
- **Export CSV** on every list, with formula-like cells quoted as text
- **`repositories` on `/api/status`**: each repository's latest scan (phase, time, duration, counts) and its history

### Fixed
- BuildKit now sets the Go target architecture for each container image, including native ARM64 builds.
- Failed file reads, oversized files and extractor errors preserve previous dependency alerts. Exceeding the stored reference limit fails the command before registry lookups.
- Rescans and pruning protect dependencies owned by another release. Git deadlines stop transport helpers and timeout messages count completed repositories.
- Terraform ignores block comments and heredoc examples. The dashboard retries failed result loads, marks stale report reads and groups locations in one pass.
- Opening a row from the keyboard keeps the focus on it
- A scan already running when the page loads is followed to its end, as one started from the page is

## [0.4.7] - 2026-12-18

### Security
- **Toolchain**: Go 1.27.4 → 1.27.5 (`go.mod`, Dockerfile builder `golang:1.27.5-alpine`), which closes `GO-2026-7051`/`GO-2026-7052` and six HIGH `net/http` CVEs (`CVE-2026-97044`/`97047`/`97048`/`97049`/`97050`/`97053` — trailers, IDNA, Content-Disposition, HTTPS proxy) that had turned the `govulncheck` job red
- **`golang.org/x/net` v0.62.0 → v0.65.0**: closes `CVE-2026-97044` (DoS via unrestricted DNS label length) and `CVE-2026-97047` (trailer flood from a malicious backend)
- **Runtime image pin**: `alpine/git:v2.54.1` → `alpine/git:v2.56.1` (Alpine 3.24.4 → 3.25), digest `sha256:27279f41…` → `sha256:af4922c5…`, verified against the registry index: `apk upgrade` now resolves busybox `1.38.0-r13` and sqlite-libs `3.54.1-r1`, clearing the OS HIGHs the image gate flagged (`CVE-2026-124747`, `CVE-2026-38753`/`38754`/`38755`, the `CVE-2026-1193xx`/`119586`/`119591` series). Caveat: Alpine has published these fixes for `x86_64` only so far — until the `aarch64` repository catches up, the arm64 image still carries busybox `1.38.0-r9` and sqlite-libs `3.54.1-r0`

## [0.4.6] - 2026-12-06

### Added
- **Skipped references are recorded, not silent**: references the scan sees but no registry can answer for — `file://` subcharts, `@alias` repositories, templated image tags, build-arg `FROM` bases, and HelmReleases whose source kind is not `HelmRepository`/`OCIRepository`, whose source is not among the scanned files, or whose chart is not pinned — are stored per repository in `RepositoryScan.status.skipped` (deduped with a count, capped at 50). `/api/status` serves them as `repo_skipped`, and the "By repository" view names them on each repository card and rail link, so a reference the checker declined never reads as an absence
- **Acknowledged dependencies go quiet**: `kubectl label dependencies <name> updatechecker.yuriykovalchuk.dev/acknowledged=true` removes a reference from `update_checker_dependency_outdated_info` (and the new age metric), so its alerts resolve; the writer carries the label across rescans, a new pin starts a clean ack, and the dashboard dims acked rows and marks them "acked"
- **Three new metrics**: `update_checker_dependency_age_days` (whole days since a reference was first found outdated — powers the new `UpdateCheckerDependencyOutdatedLong` rule at `metrics.prometheusRule.outdatedAge.days`, 30 by default), `update_checker_references_skipped{source,reason}` (the skip list aggregated, so the checker's blind spots are alertable) and `update_checker_repository_scan_duration_seconds{source}` (the latest run's duration per repository, stored on `RepositoryScan.status.duration_seconds`)
- **`GET /badge.svg`**: the outdated count as a static shields-style badge — green when clean, orange when outdated, red when a major waits; numbers only, cached for a minute

### Fixed
- **Registry auth file resolves deterministically**: when a Docker config lists one registry under several keys (`docker.io` and `https://index.docker.io/v1/`), the key equal to the host now wins, and the remaining candidates are compared sorted — previously the first map-order match was sent, so which credential answered could change between scans

### Changed
- **The dashboard says each thing once**: the toolbar's Repository select is gone — the rail's repository links already carry the counts, the fail-dots and the skip tooltips — the Notes column no longer repeats the state column's scope badge, the stray-tag chip and row state are renamed "Rejected" so "skipped" now means only "no registry can answer", and a repository card carries the rail's error dot when that repo's latest scan failed
- **The whole view state lives in the URL**: view, repository, kind, scope, active chip, search and the open dependency are written to the hash (`replaceState`, so no keystroke enters the history) and restored on load, with the open dependency scrolled to the top of the view — "major updates in homelab" is now a link you can send
- **The dashboard gained the small things**: a copy-link action on every row (the copied address restores the whole view state), `j`/`k` and `Enter` keyboard walking, a Sort control (urgency or oldest-behind-first), and a sticky head on tables long enough to scroll
- **Runtime image pin**: `alpine/git:v2.54.0` → `alpine/git:v2.54.1`, digest `sha256:6a1fdb96…` → `sha256:27279f41…`, verified against the registry index and the images' own package databases on both architectures: the base now ships git `2.54.1-r0`, openssh `10.3_p1-r2`, perl `5.42.3-r0`, libexpat `2.11.0-r0` and libcurl `8.23.0-r0`, so the CVE-carrying git `2.54.0-r0` is gone from the base itself. `apk upgrade` stays: the base still freezes its packages at its own build date

## [0.4.5] - 2026-11-28

### Changed
- **The dashboard now uses a Material 3 house style** instead of the Google Cloud console look: dark is the default scheme with light a choice, density from the house tokens (52px app bar, 40px rows, 32px controls), the brand on a tonal mark, and the same outlined-card/tonal-chip component set the tables already used
- **The theme menu and the rail collapse moved into the app bar**: the old header toggle (system → light → dark) is now a native `<details>` menu with System/Light/Dark items, and the same menu toggles **a collapsible rail** — mini mode is icon-only with the labels as tooltips. Both choices are per browser in `localStorage` (`update-checker-theme`, `update-checker-rail`), set in `<head>` before the first paint; a value the old toggle stored is still honoured
- **Icons are files, not a table**: every glyph is a Material SVG under `/assets/icons/` (Apache 2.0, `icons/LICENSE`), drawn as a CSS mask over `currentColor` — one `.i-NAME` rule per glyph, no inline SVG path table in `app.js` and no icon font. The CNCF logos work the same way (`.logo-NAME` masks), which is what lets the white Helm mark sit on a white card
- **Narrow screens reflow the new chrome**: below 900px the rail becomes one horizontally scrollable row above the content (the reference-kind links join it instead of a kind `<select>`), the version chip drops out of the bar, and the Notes column hides until a row stacks; below 600px the page head stacks and each dependency becomes a stacked row. Checked at 1440, 900 and 390 CSS px, light and dark, full and mini rail, with no horizontal page scroll
- `docs/assets/Dashboard.png` was regenerated

### Fixed
- **Dashboard counts all mean "available updates"**: the rail's reference-kind links and the card pills (Needs attention, each By category card) counted every dependency, so "Container images 26" sat beside an Updates chip of 16. They now count references with an update available, as the Updates chip does, and hide at zero; the state chips also follow the selected reference kind, so a chip's number is what clicking it shows
- **Git failure messages no longer leak the temp workspace**: git names the temporary checkout it operated on, and the error rides the report — the workspace path is redacted (`<repo>`) instead
- **A repository whose report cannot be stored now fails**: a scan that failed discarded the write error entirely, so a repository could look clean while its report never reached the API — the write error is now joined to the repository error whatever the scan did
- **Registry lookups no longer use the local Docker login**: without `registry_auth_file` the scanner fell back to go-containerregistry's default keychain, which reads `~/.docker/config.json` and runs `credHelpers`/`credsStore` programs — a local `make run` sent your own registry credentials to every scanned registry. Lookups are now anonymous unless the auth file names the host

## [0.4.4] - 2026-11-12

### Changed
- **The dashboard now follows the Google Cloud console**, the style `talos-monitoring` uses: colour roles as tokens with light and dark palettes and a header toggle cycling system → light → dark per browser, an app bar over a nav drawer (views, repository picker, reference kinds with counts, Metrics), **a row of Material filter chips with counts** — Updates, Major, Errors, Drift, Skipped, Current; each chip is a filter (tonal fill and a check mark when selected), a chip with nothing to count hides, and the total lives in the "N checks · M dependencies" line instead of a seventh figure — and results as **one row per dependency in a table** instead of a stack of cards: status dot and label, the reference with the workloads that use it, `current → latest` in Roboto Mono with the changed digits highlighted, and tonal chips for scope, drift, skipped candidates and failed lookups. A card header carries one count where it used to list a legend per state. Opening a row expands the same details as before (candidates with their rejection reasons, notes, facts, users) and stays deep-linkable through `#dep=`; `/`, `r` and `Esc` keep working
- **The page reflows for narrow screens**: below 900px the nav drawer becomes one row of filters above the content — a two-button view toggle (icon-only on phones), the repository picker and a reference-kind picker with counts standing in for the kind links, with Metrics left to the desktop drawer; the state chips wrap; below 640px the app bar stays one line, the title and Scan now share a row, each dependency row stacks into status with its chips, reference and versions, and buttons grow to 40px with their keyboard hints hidden. Checked at 1440, 820, 390 and 320 CSS px with no horizontal page scroll
- **The footer is gone**: it repeated the last-scan time (in the page header) and the version (in the app bar), plus the 45s poll interval; the header's last-scan time now refreshes on every render instead
- **Typography and icons**: Roboto for UI text, Roboto Mono for versions, digests and timestamps, both vendored as variable fonts (73 KB, OFL 1.1); every glyph is an inline SVG Material icon held in one table in `app.js`, so the JetBrains Mono Nerd Font subset is gone (−214 KB) and no icon can render as a tofu box. CNCF logos are drawn monochrome by a CSS filter, which is also what lets the white Helm mark survive a light card. `docs/assets/Dashboard.png` was regenerated
- **Toolchain**: Go 1.27.3 → 1.27.4 (`go.mod`, Dockerfile builder `golang:1.27.4-alpine`), which closes `GO-2026-6859` (`net/http`: HTTP/1 server crash on a `MaxBytesReader` header race)
- **Runtime image pin**: `alpine/git:v2.54.0` was re-pushed upstream again, so the digest the Dockerfile pins moved from `sha256:e8ceedc7…` to `sha256:6a1fdb96…` (Alpine 3.24.3 → 3.24.4, verified against the registry index, not just the tag), which clears 18 of the 30 findings on its own, and the runtime stage upgrades **every** package at build time (`apk upgrade`) rather than `libcurl` alone — only that clears the git ones

### Fixed
- **A hung clone could outlive `scan_timeout` by minutes**: killing `git` at the deadline left its helper (`git-remote-https`) holding the output pipe, and the call waited for that pipe — up to git's own ~75s connection timeout per repository — so the deadline was only reported, not enforced. `internal/gitsync` now cuts the wait 2s after git is gone (`Cmd.WaitDelay`), which puts `scan_timeout` back as the wall-clock limit the CronJob's `activeDeadlineSeconds` assumes
- **A timeout blamed other repositories' failures on repositories it never reached**: each repository the scan had not started kept the scan error *and* the write errors of every repository recorded before it, so `status.error.message`, `/api/status` `repo_errors[].message` and the UI banner accumulated a chain of unrelated failures. The scan error alone is stored per repository now; the write errors stay joined for the exit status
- **The page itself could be served from a cache**: `GET /` and `GET /favicon.svg` now answer `Cache-Control: no-store` like the API, so an ingress cannot hold an old dashboard (and its version chip) in place of a new one
- **Scan now offered itself before the scanner was known**: the button was visible from page load and only hidden once `/api/status` answered, so clicking it in that moment produced a `503` toast instead of no button at all
- **The published image carried 30 fixable CRITICAL/HIGH findings across 15 CVEs**: the frozen base shipped `openssh 10.3_p1-r1` (`CVE-2026-123158`, CRITICAL, in 7 packages), `perl 5.42.2-r1` (7 CVEs, 2 of them CRITICAL), `libexpat 2.9.0-r0` (4 HIGH) and `git 2.54.0-r0` (`CVE-2026-105437`, `CVE-2026-111760`, `CVE-2026-114466`, in 4 packages) — that git being the binary which parses repository content and reads every credential, and no `alpine/git` tag fixes it: `latest` is built from `2.54.0-r0` too. Upgrading every package at build time takes them to `10.3_p1-r2`, `5.42.3-r0`, `2.10.0-r0` and `2.54.1-r0`, and `trivy image --severity CRITICAL,HIGH --ignore-unfixed` (the CI gate) now reports **0 findings on both published architectures, at every severity** — 30 fixable ones before

## [0.4.3] - 2026-10-31

### Fixed
- **An image published under several names could never be reported**: verification counted one "same digest as …" signal per alias, so a vendor that stamps each build with its own tags (`cloudflared:2026.10.7`, `2002-872b241`, `2002-872b241f9487` are one image) reached the two-signal threshold and every release of it was reported as `skipped`. One shared digest is now one signal, however many names carry it. A tag whose image is the pre-release **of that very version** (`9.2` serving the `9.2.0-rc1` build) is now rejected outright, with the honest reason, instead of relying on two name collisions
- **A scan could do nothing and still look healthy**: a scan pod exited while client-go's Lease release was still in flight, so the scan Lease kept naming a pod that no longer existed. The next scan then had to wait out the full `leaseDuration` recorded in that Lease (client-go measures an abandoned holder from when it first reads the record, not from `renewTime`) and `Env.Lock` gave up after exactly `leaseDuration + retryPeriod` = 17s, so the takeover race was won by luck: manual triggers skipped about half the time, and three nightly CronJob runs wrote no reports while their Jobs reported `Complete`. The release now completes before the process exits, the wait for a holder that died is `2 × leaseDuration`, and a scan that really is refused logs WARN naming the Lease. Side effect: a scan triggered while another is running now waits that budget and starts if the first one finishes inside it

## [0.4.2] - 2026-10-29

### Changed
- **Runtime image pin**: `alpine/git:v2.54.0` was re-pushed upstream, so the digest the Dockerfile pins moved from `sha256:4fac439e…` to `sha256:e8ceedc7…` (verified against the registry index, not just the tag)
- **Toolchain**: Go 1.26.10 → 1.27.3 (`go.mod`, Dockerfile builder `golang:1.27.3-alpine`), which closes `GO-2026-6809` (`crypto/x509`); `k8s.io/{api,apimachinery,client-go}` 0.37.1 → 0.37.2, `controller-gen` v0.20.1 → v0.23.0 (the generated CRDs gain only the version annotation), golangci-lint in CI v2.11.4 → v2.15.0; `k8s.io/kube-openapi` stays at the pseudo-version the 0.37 line requires

### Fixed
- **Another release's reports could be deleted or overwritten**: a second Helm release in the same namespace pruned and rewrote the first one's `RepositoryScan` and `Dependency` objects. Such reports are now left alone, and the scanner fails with the `unsupported` error kind instead — one release per namespace is enforced rather than assumed
- **One duplicate series could abort every scrape**: two repositories failing with the same `source` and `kind` produced two identical `update_checker_repository_scan_failed` series, and a rejected series makes `/metrics` answer 500; the collector now emits one per pair
- **The API could be served from a cache**: `GET /api/results` and `GET /api/status` now answer `Cache-Control: no-store`, so an ingress or sidecar cannot hold an old scan back
- **The footer said "checked" about the wrong thing**: it read the newest `checked_at` among the stored dependencies, which only moves when that reference changes; it now reads the scan's own timestamp
- **A gitconfig inside the image could steer the scan**: git subprocesses also ignore the global config now (`GIT_CONFIG_GLOBAL=/dev/null`), as they already ignored the system one
- **Two references could share one report**: a manifest that pins an image to a digest (`app:1.0.0@sha256:…`) alongside the same tag followed by name is now reported as the two references it is. The pinned digest is recorded as `pinned_digest` and joins the reference's identity, so the `Dependency` objects of digest-pinned references are **named differently once**: the scan after the upgrade recreates them and their `outdated_since`/`latest_seen_at` start over; references that only follow a tag are untouched
- **The published image carried a fixable HIGH**: every `alpine/git` tag freezes its packages at the base image's build date, so all of them (`latest`, `2.54.0`, `v2.54.0`) still shipped `libcurl 8.22.0-r0` (CVE-2026-92392) while Alpine 3.24 had the fix. The runtime stage now resolves that package at our build date (`apk add --no-cache --upgrade libcurl`), which took it to `8.23.0-r0`

## [0.4.1] - 2026-10-25

### Added
- **Filter by repository**: the dashboard UI gained a repository selector that scopes the tiles and the list, and the Grafana dashboard gained a multi-value `Repository` variable (`source` label) on every panel except *Last scan*, which stays global

### Fixed
- **Scan now is inert during a scan**: the button and the `r` shortcut stay disabled while `status.scanning` is true, instead of answering the second click with `trigger failed: HTTP 409`

## [0.4.0] - 2026-10-24

A redesign: the scanner writes reports as Kubernetes resources and the dashboard only reads them. Read **Breaking** and **Upgrading** before moving from 0.3.0.

### Added
- **Reports as custom resources** (`updatechecker.yuriykovalchuk.dev/v1alpha1`): one `RepositoryScan` per repository (phase, error kind, counts, last N runs) and one `Dependency` per checked reference (with `outdated_since` and `latest_seen_at`). Results survive restarts and are readable with `kubectl get updatechecker`. Locally the same objects are JSON files under `./data`
- **Container images**: image tags in workload manifests and `FROM` lines of Dockerfiles/Containerfiles are checked (`check_images`, `check_dockerfiles`). Tags are compared by shape (semver, calver, date, build, floating, opaque), suspicious candidates are skipped with a reason (`verify_image_tags`), and moved digests are reported as drift
- **Private registries**: `registry_auth_file` (a Docker config file; chart: `scanner.registryAuth.existingSecret`)
- **Error kinds** on every failure (`auth`, `not_found`, `unreachable`, `timeout`, …), shown in the UI with a hint and exported as a metric label
- **Multiple dashboard replicas**: leader election, so only one replica exports the result metrics
- **One scan at a time**: a Lease (locally a file lock); a scan that finds one running exits 0
- **Metrics**: `update_checker_dependencies_scanned`, `_dependency_digest_drift`, `_dependency_check_failed_info`, `_dependency_skipped_tags` and `_repository_scan_failed`; `kind`, `path` and `tag_kind` labels on `_dependency_outdated_info`
- **Alerts**: `UpdateCheckerRepositoryScanFailed`, `UpdateCheckerNoSuccessfulScan` and `UpdateCheckerDigestDrift`
- **Grafana dashboard** with everything the UI shows: counts by scope, failures by kind, outdated, failed and drifting references, skipped tags and failing repositories
- **Dashboard UI** redesign: needs-attention lane, grouped dependencies, filters, details drawer, phone layout
- **Config**: `scan_timeout` (default 30m), `auth.known_hosts_file`; unknown keys are logged with their path instead of being ignored silently
- **Helm**: `crds.install`, `imagePullSecrets`, `scanner.history.runs`, `scanner.ssh.knownHosts`, `auth.existingSecretKey`, `activeDeadlineSeconds`/`startingDeadlineSeconds` on the CronJob
- **Build**: `make kind` (local cluster with the local image and chart) and `make generate` (CRDs from the Go types)

### Changed
- **Only the CronJob scans.** The dashboard reads reports and starts scans as Jobs copied from the CronJob (locally: child processes); nothing talks over HTTP between the two
- **Least privilege**: the dashboard and the scanner have separate ServiceAccounts and Roles; only the scan pod gets repository credentials, and it can touch nothing but the reports and its Lease
- **Credentials**: `auth.existingSecret` is mounted per repo as a read-only file (mode `0440`, needs `fsGroup`) and git sends it as a header scoped to the repo URL
- **Hardened git**: only the configured transports, no system gitconfig, no credential in URLs, `--` before every URL
- **Limits**: two repositories scanned in parallel, at most 2,000 references per repository, files over 10 MiB and symlinks skipped
- **Image**: Go 1.26.10, runtime `alpine/git` pinned by digest, Go heap limit derived from the container memory limit
- **CI**: actions pinned by SHA, Dependabot, blocking lint/Trivy/govulncheck gates, pull requests no longer publish images

### Breaking
- `serve` is now `dashboard --mode=kubernetes|local`; `scan --server-url` is replaced by `scan --store=none|file|kubernetes`
- Config: `registry_cache_ttl` is removed; `update_type` and `auth.type` are validated; `token`/`basic` auth needs an `https://` URL; credentials inline in a URL or without `auth.type` are rejected
- Helm: `scanner.trigger` and `scanner.interval` are removed; inline `auth.token`/`auth.password` and ssh repos without `scanner.ssh.knownHosts` fail to render; one release per namespace
- Metrics: `update_checker_scan_duration_seconds` and `update_checker_scan_total` are removed; the new labels on `update_checker_dependency_outdated_info` change its series

### Upgrading from 0.3.0
1. Create the repository Secrets the `auth.existingSecret` fields name, and add `scanner.ssh.knownHosts` for ssh repos.
2. `helm upgrade` installs the CRDs from the chart. If they already exist from an earlier install, label them `app.kubernetes.io/managed-by=Helm` and annotate `meta.helm.sh/release-name` / `meta.helm.sh/release-namespace` first.
3. With several releases in one cluster, set `crds.install: true` on exactly one.

## [0.3.0] - 2026-08-17

### Added
- **Registry**: TTL cache for fetched registry data (`registry_cache_ttl`, default 15m) — `serve` reuses recently fetched Helm indexes and OCI tag lists between scans, so back-to-back scans skip index re-downloads; `0` restores per-scan fetching
- **Dashboard**: new app icon (update arrow + check, served at `/favicon.svg` and used in the app bar); replaces the inline layer-stack icon
- **Helm**: fixed the broken chart `icon:` URL (pointed at the old `yk-helm-update-checker` repo and removed path)
- **Metrics**: Prometheus `/metrics` endpoint exposed when running inside Kubernetes — auto-detected via `rest.InClusterConfig`
- **Metrics**: `update_checker_dependency_outdated_info` gauge — one time series per outdated dependency, labelled by source, chart, dependency, type, protocol, scope, current_version, latest_version
- **Metrics**: `update_checker_last_scan_time`, `update_checker_scan_duration_seconds`, `update_checker_scan_total` operational gauges
- **Helm**: `ServiceMonitor` CRD template (opt-in via `metrics.serviceMonitor.enabled`) for Prometheus Operator discovery
- **Helm**: `PrometheusRule` CRD template with configurable scope→severity rules (opt-in via `metrics.prometheusRule.enabled`), including a default rule for `unknown`-scope (non-semver-pinned) dependencies
- **Dashboard**: pre-built Grafana dashboard JSON (`charts/yk-update-checker/dashboards/update-checker.json`) — stat row with total outdated count plus per-scope breakdown (major/minor/patch/unknown) and time since last scan, and a table of outdated dependencies with a scope filter (major/minor/patch/unknown)
- **Dashboard**: WebUI now has a scope filter dropdown (major/minor/patch/unknown) alongside existing type and status filters
- **Helm**: `UpdateCheckerScanStale` alert rule (opt-in via `metrics.prometheusRule.staleScan.enabled`, threshold via `staleScan.thresholdSeconds`, default 30h to match the daily scan schedule) — fires when no scan has completed successfully within the threshold, so a broken scanner can't silently clear all update alerts
- **Dashboard**: error banner in the WebUI showing the last scan error (`status.last_error`) — a failed or partially failed scan no longer looks identical to "all up to date"

### Fixed
- **Security**: credential-file read errors are no longer logged in clear text (resolves CodeQL `go/clear-text-logging`); neither the error nor the file path is logged, and the auth failure surfaces in the scan result's `check_error`
- **Lint**: `internal/metrics` package now passes golangci-lint (errcheck, noctx, goimports)

## [0.2.2] - 2026-08-04

### Changed
- **Dependencies**: bumped `google/go-containerregistry` v0.21.7 → v0.21.8
- **Dependencies**: bumped `k8s.io/api`, `k8s.io/apimachinery`, `k8s.io/client-go` v0.36.2 → v0.36.3

## [0.1.1-alpha] - 2026-06-05

### Changed
- **Helm chart**: added Kyverno-compliant security contexts — `runAsNonRoot`, `seccompProfile: RuntimeDefault` at pod level; `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, `capabilities.drop: ALL` at container level
- **Helm chart**: split security contexts into independent Deployment and CronJob settings for per-workload overrides
- **Helm chart**: added emptyDir volume (`/tmp`) to scanner CronJob for git cache write access, defaulted `git_cache_dir: /tmp/git-cache`
- **Dockerfile**: switched runtime base from `distroless/static` to `alpine/git:v2.52.0` so the `scan` subcommand has `git` available in the container

## [0.1.0-alpha] - 2026-06-05

### Added
- Single binary with two subcommands: `serve` (HTTP server + embedded UI) and `scan` (one-shot dependency check)
- `serve` mode embeds the web UI — no separate dashboard process required
- Internal scheduler (`--interval`) — runs scans on a fixed interval inside the serve process without an external CronJob
- Inline trigger — manual scan button runs a scan in-process when no `--cronjob` flag is provided or when outside Kubernetes
- Kubernetes trigger — `POST /api/scan/trigger` creates a one-off Job from the CronJob template when `--cronjob` is set and in-cluster config is available; falls back to inline automatically
- `update-checker version` subcommand
- Helm `Chart.yaml` dependency scanning for HTTPS and OCI repositories
- FluxCD `HelmRelease` scanning with cross-file source reference resolution (two-pass: collect `HelmRepository`/`OCIRepository`, resolve `HelmRelease` refs)
- Configurable upgrade scope: `patch`, `minor`, `major`, `all`
- Private repository auth: `token`, `basic`, and `ssh` types; credentials loaded from files (Kubernetes Secrets)
- `scan` subcommand can POST results to a running `serve` instance (`--server-url`) or print JSON to stdout
- Single Helm chart with two workloads: one Deployment (`serve`) and one CronJob (`scan`)
- Multi-architecture Docker image (`linux/amd64`, `linux/arm64`) published to GHCR

[Unreleased]: https://github.com/yuriy-kovalchuk/yk-update-checker/compare/v0.4.1...HEAD
[0.4.1]: https://github.com/yuriy-kovalchuk/yk-update-checker/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/yuriy-kovalchuk/yk-update-checker/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/yuriy-kovalchuk/yk-update-checker/releases/tag/v0.3.0
[0.2.2]: https://github.com/yuriy-kovalchuk/yk-update-checker/releases/tag/v0.2.2
[0.1.0-alpha]: https://github.com/yuriy-kovalchuk/yk-update-checker/releases/tag/v0.1.0-alpha
