'use strict';

// Dashboard for update-checker: no build step, no dependencies; reads /api/results and /api/status.

// Each category carries its project's official logo (logos/README.md).
const CATS = [
  { id: 'image', label: 'Container images', logo: 'kubernetes.svg', kind: 'Kubernetes manifest', blurb: 'tags referenced by workload pod specs' },
  { id: 'dockerfile', label: 'Dockerfiles', logo: 'docker.svg', kind: 'Dockerfile', blurb: 'base images pinned in FROM lines' },
  { id: 'helm', label: 'Helm charts', logo: 'helm.svg', kind: 'Helm chart', blurb: 'pinned in Chart.yaml' },
  { id: 'fluxcd', label: 'FluxCD releases', logo: 'flux.svg', kind: 'Flux HelmRelease', blurb: 'HelmRelease chart versions' },
];

// Material Icons (Apache 2.0, icons/LICENSE): every glyph is a mask over currentColor; app.css holds
// one .i-NAME line per glyph, and TestDashboardIconsResolve checks that every name the UI draws
// resolves to a file.

// A version's shape decides the glyph beside it in the details row.
const KIND_ICON = {
  semver: 'label', calver: 'calendar_today', date: 'calendar_today', build: 'build',
  floating: 'speed', opaque: 'block', unknown: 'help_outline',
};
const KIND_HELP = {
  semver: 'version-shaped tag, compared by version',
  calver: 'date-shaped version (year.month), compared as a version',
  date: 'build date used as the tag, compared by date',
  build: 'build counter, compared by its number within the same variant',
  floating: 'mutable tag; the real version was read from image metadata',
  opaque: 'no version in the tag; candidates ranked by build/push date',
  unknown: 'tag could not be classified',
};

// A result's state, most urgent first: it drives the row order and the colours.
const STATES = ['error', 'major', 'drift', 'skipped', 'minor', 'patch', 'update', 'ok'];
const STATE_LABEL = {
  error: 'failed', major: 'major', drift: 'drift', skipped: 'rejected',
  minor: 'minor', patch: 'patch', update: 'update', ok: 'current',
};
const TILES = {
  updates: (r) => r.update_available,
  major: (r) => r.update_available && r.scope === 'major',
  skipped: (r) => (r.skipped || []).length > 0,
  errors: (r) => !!r.check_error,
  drift: (r) => r.digest_changed,
  current: (r) => stateOf(r) === 'ok',
};
// One chip per TILES filter: the predicate lives in TILES, the label and glyph here.
const CHIPS = [
  { key: 'updates', cls: 'is-update', label: 'Updates', icon: 'update', title: 'checks with a newer version' },
  { key: 'major', cls: 'is-major', label: 'Major', icon: 'arrow_upward', title: 'major version updates' },
  { key: 'errors', cls: 'is-error', label: 'Errors', icon: 'error', title: 'lookups that failed' },
  { key: 'drift', cls: 'is-drift', label: 'Drift', icon: 'compare_arrows', title: 'digest moved since the previous scan' },
  { key: 'skipped', cls: 'is-skipped', label: 'Rejected', icon: 'block', title: 'stray tags rejected by verification' },
  { key: 'current', cls: 'is-ok', label: 'Current', icon: 'done_all', title: 'nothing to do' },
];
// Failure kinds (internal/errkind): a short label and what to check; unknown kinds read as "other".
const ERROR_KINDS = {
  auth: ['auth failed', 'the registry or git host refused the request — check the credential (token / Secret), or whether the repo or image is private'],
  not_found: ['not found', 'the repository, chart, tag or image does not exist where the manifest says — renamed, deleted or a typo'],
  unreachable: ['unreachable', 'no answer from the host — DNS, egress / NetworkPolicy, proxy, TLS, or the host is down'],
  timeout: ['timed out', 'the host did not answer in time — usually transient; very large repositories may need a higher scan_timeout'],
  rate_limited: ['rate limited', 'the registry throttled anonymous requests — it clears on its own; try again later'],
  server_error: ['registry error', 'the registry answered with a server error (5xx) — usually transient'],
  host_key: ['host key', 'the ssh host key could not be verified — check scanner.ssh.knownHosts / auth.known_hosts_file'],
  invalid_version: ['bad version', 'the pinned version does not parse, or no published version matches the range'],
  too_large: ['too large', 'the registry response exceeded the size cap'],
  unsupported: ['unsupported', 'a protocol or reference form the checker cannot handle'],
  other: ['lookup failed', ''],
};
const errLabel = (kind) => (ERROR_KINDS[kind] || ERROR_KINDS.other)[0];
const errHint = (kind) => (ERROR_KINDS[kind] || ERROR_KINDS.other)[1];
const POLL_SCANNING = 3000;
const POLL_IDLE = 45000;
const STORE_KEY = 'update-checker:ui';

let results = [];
let status = {};
let scanningTimer = null;
// What the "Up to date" card holds, so opening it fills the table without a re-render.
let currentGroups = [];
const filters = { q: '', repo: '', cat: '', scope: '', tile: '' };
const prefs = { view: 'attention', showCurrent: false, sort: 'urgency', ...loadPrefs() };
// The j/k cursor: which visible row the keyboard is on, -1 for none.
let cursor = -1;

const $ = (id) => document.getElementById(id);
const esc = (v) => String(v == null ? '' : v).replace(/[&<>"']/g, (c) => (
  { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const ic = (name, cls) => `<span class="icon i-${name}${cls ? ' ' + cls : ''}" aria-hidden="true"></span>`;
const plural = (n, word, many) => `${n} ${n === 1 ? word : many || `${word}s`}`;

async function init() {
  renderKinds();
  renderChips();
  applyHash();
  // The collapsed rail shows icons only, so each link carries its label as a tooltip.
  for (const link of document.querySelectorAll('.rail .rail-item')) {
    const label = link.querySelector('span:not(.icon):not(.count)');
    if (label) link.title = label.textContent.trim();
  }
  $('scan-btn').addEventListener('click', () => triggerScan());
  $('q').addEventListener('input', (e) => { filters.q = e.target.value.trim().toLowerCase(); render(); });
  $('f-scope').addEventListener('change', (e) => { filters.scope = e.target.value; e.target.toggleAttribute('data-default', e.target.value === ''); render(); });
  $('f-sort').value = prefs.sort;
  $('f-sort').toggleAttribute('data-default', prefs.sort === 'urgency');
  $('f-sort').addEventListener('change', (e) => { prefs.sort = e.target.value; savePrefs(); render(); });
  for (const link of document.querySelectorAll('.rail-item[data-view]')) {
    link.addEventListener('click', () => { prefs.view = link.dataset.view; savePrefs(); render(); });
  }
  for (const link of document.querySelectorAll('.rail-item[data-cat]')) {
    link.addEventListener('click', () => { filters.cat = link.dataset.cat; render(); });
  }
  $('stats').addEventListener('click', (e) => {
    const tile = e.target.closest('[data-tile]');
    if (!tile) return;
    filters.tile = filters.tile === tile.dataset.tile ? '' : tile.dataset.tile;
    render();
  });
  const tables = $('tables');
  tables.addEventListener('click', onTablesClick);
  // <details> fires toggle on the element itself, so catch it in the capture phase.
  tables.addEventListener('toggle', (e) => onCurrentToggled(e.target), true);
  // The repository links are redrawn with every render, so they are caught by delegation.
  $('repo-links').addEventListener('click', (e) => {
    const link = e.target.closest('[data-repo]');
    if (!link) return;
    filters.repo = filters.repo === link.dataset.repo ? '' : link.dataset.repo;
    render();
  });
  window.addEventListener('hashchange', () => { applyHash(); render(); revealOpen(); });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && openKey()) { setOpen(''); return; }
    if (e.metaKey || e.ctrlKey || /^(INPUT|SELECT|TEXTAREA)$/.test(e.target.tagName)) return;
    if (e.key === '/') { e.preventDefault(); $('q').focus(); }
    if (e.key === 'r' && canScan()) { e.preventDefault(); triggerScan(); }
    if (e.key === 'j' || e.key === 'k') { e.preventDefault(); moveCursor(e.key === 'j' ? 1 : -1); return; }
    if (e.key === 'Enter' && !/^(BUTTON|A|SUMMARY)$/.test(e.target.tagName)) enterCursor();
  });

  // Appearance: the colour scheme and the drawer's width are the person's own; theme.js applied
  // the stored choice before the page painted, this keeps the menu and the rail in step.
  document.addEventListener('click', (e) => {
    const theme = e.target.closest('[data-theme-set]');
    if (theme) {
      const value = theme.dataset.themeSet;
      const root = document.documentElement;
      if (value === 'system') root.removeAttribute('data-theme');
      else root.setAttribute('data-theme', value);
      try { localStorage.setItem('update-checker-theme', value === 'system' ? '' : value); } catch { /* storage refused */ }
      syncAppearance();
      $('theme-menu').open = false;
      return;
    }
    if (e.target.closest('[data-rail-set], [data-rail-toggle]')) {
      setRail(document.documentElement.getAttribute('data-rail') !== 'mini');
      $('theme-menu').open = false;
    }
  });
  syncAppearance();

  await refreshStatus();
  await loadResults();
  revealOpen();
  setInterval(pollIdle, POLL_IDLE);
}

// One link per CATS entry, so the kinds are spelled in one place.
function renderKinds() {
  $('kind-links').innerHTML = CATS.map((c) => `<button class="rail-item" type="button" data-cat="${c.id}">`
    + `${logo(c.id, true)}<span>${esc(c.label)}</span><span class="count" id="c-${c.id}"></span></button>`).join('');
}

// One chip per CHIPS entry, so the filters are spelled in one place.
function renderChips() {
  $('stats').innerHTML = CHIPS.map((c) => `<button class="chip ${c.cls}" type="button" data-tile="${c.key}" aria-pressed="false" title="${esc(c.title)}">`
    + `<span class="icon i-${c.icon} chip-icon"></span><span class="icon i-check chip-check"></span>${esc(c.label)}<span class="count" id="s-${c.key}">0</span></button>`).join('');
}

// A repository's recorded skips: references the scan saw but no registry can answer for.
const repoSkipped = (repo) => (status.repo_skipped || []).find((s) => s.repo === repo);
// The repository's latest scan failure, when there is one.
const repoError = (repo) => (status.repo_errors || []).find((e) => e.repo === repo);
const skippedTotal = (entry) => (entry?.skipped || []).reduce((n, s) => n + (s.count || 1), 0);
// The skip list as tooltip text: one "name — reason (×count)" line per entry.
const skippedTip = (entry) => (entry?.skipped || []).map((s) => `${s.name} — ${s.reason}${s.count > 1 ? ` (×${s.count})` : ''}`).join('\n');

// One link per repository, counting its available updates; a repo whose latest scan failed carries an error dot, one with recorded skips says so in its tooltip.
function renderRepoLinks() {
  const failed = new Set((status.repo_errors || []).map((f) => f.repo));
  const repos = [...new Set(results.map((r) => r.source).filter(Boolean))].sort();
  $('repo-group').hidden = repos.length === 0;
  $('repo-links').innerHTML = repos.map((repo) => {
    const n = results.filter((r) => r.source === repo && TILES.updates(r)).length;
    const sk = repoSkipped(repo);
    return `<button class="rail-item" type="button" data-repo="${esc(repo)}" aria-pressed="${filters.repo === repo}" title="${esc(repo)}${sk ? ` · ${skippedTotal(sk)} skipped` : ''}">`
      + `<span class="icon i-inventory"></span><span>${esc(repo)}</span>`
      + (failed.has(repo) ? '<span class="fail-dot" aria-hidden="true"></span>' : '')
      + (n ? `<span class="count">${n}</span>` : '') + '</button>';
  }).join('');
}

// Per-viewer conveniences only; the page works the same without storage.
function loadPrefs() {
  try { return JSON.parse(localStorage.getItem(STORE_KEY)) || {}; } catch { return {}; }
}
function savePrefs() {
  try { localStorage.setItem(STORE_KEY, JSON.stringify(prefs)); } catch { /* storage unavailable */ }
}

// The menu's checks and the rail toggle's label say what the page currently does.
function syncAppearance() {
  const theme = document.documentElement.getAttribute('data-theme') || 'system';
  for (const b of document.querySelectorAll('[data-theme-set]')) {
    b.setAttribute('aria-checked', String(b.dataset.themeSet === theme));
  }
  const mini = document.documentElement.getAttribute('data-rail') === 'mini';
  for (const b of document.querySelectorAll('[data-rail-set]')) b.setAttribute('aria-checked', String(mini));
  for (const b of document.querySelectorAll('[data-rail-toggle]')) {
    const label = mini ? 'Expand navigation' : 'Collapse navigation';
    b.setAttribute('aria-label', label);
    b.title = label;
  }
}

function setRail(mini) {
  const root = document.documentElement;
  if (mini) root.setAttribute('data-rail', 'mini'); else root.removeAttribute('data-rail');
  try { localStorage.setItem('update-checker-rail', mini ? 'mini' : ''); } catch { /* storage refused: the choice lasts this page view */ }
  syncAppearance();
}

// ---------- data ----------

async function api(url, method) {
  const res = await fetch(url, method ? { method } : undefined);
  if (!res.ok) throw new Error(`${url}: HTTP ${res.status}`);
  return res.json();
}

async function loadResults() {
  try {
    results = (await api('/api/results')) || [];
    render();
  } catch (err) {
    toast('err', `could not load results: ${err.message}`);
  }
}

async function refreshStatus() {
  try {
    status = (await api('/api/status')) || {};
  } catch {
    setChip('pill-down', 'server unreachable', 'error');
    return status;
  }
  applyStatus(status);
  return status;
}

const canScan = (st = status) => st.trigger_available && !st.scanning;

// The scanner takes a one-scan-at-a-time Lease, so a second trigger would be refused anyway.
function applyScanBtn(st) {
  const btn = $('scan-btn');
  btn.hidden = !st.trigger_available;
  btn.disabled = !canScan(st);
  btn.title = st.scanning ? 'a scan is already running' : 'trigger a scan now (keyboard: r)';
}

function applyStatus(st) {
  $('version-text').textContent = st.version || 'dev';
  applyScanBtn(st);

  if (st.scanning) setChip('', 'scanning', 'refresh');
  else if (st.last_error) setChip('pill-down', 'last scan failed', 'error');
  else setChip('pill-ok', 'idle');

  renderLastScan();

  const banner = $('scan-error');
  banner.hidden = !st.last_error;
  if (st.last_error) {
    const text = $('scan-error-text');
    // Per repository when the scanner names them; the raw message stays on hover.
    const repos = st.repo_errors || [];
    text.textContent = repos.length
      ? `last scan could not sync ${plural(repos.length, 'repo')}: ${repos.map((f) => {
        const hint = errHint(f.kind);
        return `${f.repo} — ${errLabel(f.kind)}${hint ? ` (${hint})` : ''}`;
      }).join(' · ')}`
      : `last scan ${st.last_error_kind && st.last_error_kind !== 'other' ? `failed (${errLabel(st.last_error_kind)})` : 'reported'}: ${st.last_error}`;
    text.title = st.last_error;
  }
}

async function triggerScan() {
  const btn = $('scan-btn');
  btn.disabled = true;
  try {
    await api('/api/scan/trigger', 'POST');
    status.scanning = true; // a scan is running before the next /api/status says so
    toast('ok', 'scan triggered');
    setChip('', 'scanning', 'refresh');
    startScanPoll();
  } catch (err) {
    toast('err', `trigger failed: ${err.message}`);
  } finally {
    applyScanBtn(status);
  }
}

function setChip(cls, text, iconName) {
  const chip = $('status-chip');
  chip.className = `pill${cls ? ' ' + cls : ''}`;
  // A spinning refresh replaces the dot while a scan runs, so the pill still reads at a glance.
  if (iconName) chip.classList.add('is-scanning');
  chip.innerHTML = `${iconName ? ic(iconName) : '<span class="pill-dot"></span>'}<span>${esc(text)}</span>`;
}

function startScanPoll() {
  if (scanningTimer) return;
  scanningTimer = setInterval(async () => {
    const st = await refreshStatus();
    if (st && !st.scanning) {
      clearInterval(scanningTimer);
      scanningTimer = null;
      await loadResults();
      const upd = results.filter((r) => r.update_available).length;
      const bad = results.filter((r) => r.check_error).length;
      toast(bad ? 'err' : 'ok', `scan done · ${results.length} checks · ${upd} updates${bad ? ` · ${bad} failed` : ''}`);
    }
  }, POLL_SCANNING);
}

async function pollIdle() {
  const before = status.last_scan_at || '';
  const st = await refreshStatus();
  if (st && !st.scanning && (st.last_scan_at || '') !== before) await loadResults();
}

// ---------- model ----------

function stateOf(r) {
  if (r.check_error) return 'error';
  if (r.update_available && r.scope === 'major') return 'major';
  if (r.digest_changed) return 'drift';
  if (r.update_available) return ['minor', 'patch'].includes(r.scope) ? r.scope : 'update';
  if ((r.skipped || []).length) return 'skipped';
  return 'ok';
}
const rankOf = (state) => STATES.indexOf(state);
const worst = (states) => states.reduce((a, b) => (rankOf(b) < rankOf(a) ? b : a), 'ok');

// groupAge is the earliest outdated_since among a group's lines, or "" when none is known.
function groupAge(g) {
  return g.lines.map((l) => l.lead.outdated_since).filter(Boolean).sort()[0] || '';
}

// sortGroups orders by urgency, or by how long a reference has been outdated when the person chose that.
function sortGroups(a, b) {
  if (prefs.sort === 'age') {
    const ga = groupAge(a), gb = groupAge(b);
    if (ga && gb) return ga < gb ? -1 : ga > gb ? 1 : 0;
    if (ga) return -1;
    if (gb) return 1;
  }
  return rankOf(a.state) - rankOf(b.state) || String(a.dependency).localeCompare(String(b.dependency));
}

// The repo filter scopes the whole view, counts included; the kind also scopes the chips, the others narrow only the tables.
const scoped = () => (filters.repo ? results.filter((r) => r.source === filters.repo) : results);

function matches(r) {
  if (filters.repo && r.source !== filters.repo) return false;
  if (filters.cat && r.type !== filters.cat) return false;
  if (filters.scope && (r.scope || 'unknown') !== filters.scope) return false;
  if (filters.tile && !TILES[filters.tile](r)) return false;
  if (!filters.q) return true;
  return [r.dependency, r.source, r.chart, r.path, r.current_version, r.latest_version, r.current_resolved,
    r.tag_kind, ...(r.skipped || []).map((s) => s.tag)]
    .join(' ').toLowerCase()
    .includes(filters.q);
}

// One group per dependency, holding one line per distinct current tag with every workload using it.
function buildGroups(rows) {
  const groups = new Map();
  for (const r of rows) {
    const key = `${r.type}|${r.dependency}`;
    if (!groups.has(key)) groups.set(key, { key, type: r.type, dependency: r.dependency, lines: new Map() });
    const lines = groups.get(key).lines;
    const tag = r.current_version || '';
    if (!lines.has(tag)) lines.set(tag, []);
    lines.get(tag).push(r);
  }
  return [...groups.values()].map((g) => {
    const lines = [...g.lines.values()].map((rs) => {
      rs.sort((a, b) => rankOf(stateOf(a)) - rankOf(stateOf(b)));
      return { lead: rs[0], users: rs, state: stateOf(rs[0]), acked: rs.every((r) => r.acked) };
    }).sort((a, b) => rankOf(a.state) - rankOf(b.state) || String(a.lead.current_version).localeCompare(String(b.lead.current_version)));
    return { ...g, lines, state: worst(lines.map((l) => l.state)), acked: lines.every((l) => l.acked) };
  }).sort(sortGroups);
}

// ---------- summary and filters ----------

// The chips count what they would show: within the chosen repository and reference kind.
function updateStats() {
  const rows = scoped().filter((r) => !filters.cat || r.type === filters.cat);
  for (const chip of document.querySelectorAll('#stats [data-tile]')) {
    const tile = chip.dataset.tile;
    const n = rows.filter(TILES[tile]).length;
    $(`s-${tile}`).textContent = n;
    chip.hidden = n === 0 && filters.tile !== tile;
    chip.setAttribute('aria-pressed', String(filters.tile === tile));
  }
}

// Each kind link counts its available updates within the chosen repository, as the Updates chip does.
function updateSidebar() {
  const counted = scoped().filter(TILES.updates);
  const byCat = (id) => counted.filter((r) => !id || r.type === id).length;
  $('c-all').textContent = byCat('') || '';
  for (const c of CATS) $(`c-${c.id}`).textContent = byCat(c.id) || '';
  for (const link of document.querySelectorAll('.rail-item[data-cat]')) {
    link.setAttribute('aria-pressed', String(link.dataset.cat === filters.cat));
  }
  for (const link of document.querySelectorAll('.rail-item[data-view]')) {
    link.setAttribute('aria-pressed', String(link.dataset.view === prefs.view));
  }
  const repos = new Set(results.map((r) => r.source).filter(Boolean));
  $('meta-scope').textContent = filters.repo || `all repositories (${repos.size})`;
}

function renderCount(rows, groups) {
  $('shown-count').textContent = (rows.length === results.length
    ? `${results.length} checks` : `${rows.length} of ${results.length} checks`)
    + ` · ${plural(groups.length, 'dependency', 'dependencies')}`;
}

// The scanner's clock: last_scan_at is the latest attempt, last_success_at the latest successful run.
function renderLastScan() {
  $('last-scan-text').textContent = status.last_scan_at ? relTime(status.last_scan_at) : 'never';
  $('last-success-text').textContent = status.last_success_at ? relTime(status.last_success_at) : 'never';
}

// ---------- rendering ----------

function render() {
  // A repository that no longer has results drops out of the filter, and the URL always says what is on screen.
  if (filters.repo && !results.some((r) => r.source === filters.repo)) filters.repo = '';
  syncHash();
  updateStats();
  renderLastScan();
  const rows = results.filter(matches);
  const groups = buildGroups(rows);
  currentGroups = groups.filter((g) => g.state === 'ok');
  updateSidebar();
  renderRepoLinks();
  renderCount(rows, groups);

  if (!groups.length) {
    setTables(`<section class="card"><div class="empty-state">${ic('search')}
      <p>${results.length ? 'Nothing matches the current filters.' : 'No scan results yet — start a scan.'}</p></div></section>`);
    return;
  }
  if (prefs.view === 'category') {
    setTables(renderByCategory(groups));
    return;
  }
  if (prefs.view === 'repo') {
    setTables(renderByRepository(rows));
    return;
  }
  setTables(renderByAttention(groups));
}

// setTables swaps the tables and redraws the j/k cursor over the new rows.
function setTables(html) {
  $('tables').innerHTML = html;
  const rows = document.querySelectorAll('#tables tr.grp-row');
  if (cursor >= 0 && cursor < rows.length) rows[cursor].classList.add('is-cursor');
}

function renderByAttention(groups) {
  const attention = groups.filter((g) => g.state !== 'ok');

  const head = attention.length
    ? card('ic:bolt', 'Needs attention', plural(checksOf(attention), 'check'), tableHTML(attention), updatesOf(attention))
    : card('ic:done_all', 'Nothing needs attention', '',
      `<div class="empty-state">${ic('check_circle')}<p>All ${plural(checksOf(groups), 'check')} up to date.</p></div>`);
  return currentGroups.length ? head + currentCard(currentGroups) : head;
}

// Up to date stays reachable but out of the way: a collapsed card that fills itself on open.
function currentCard(current) {
  const open = prefs.showCurrent;
  return `<details class="card flush" id="card-current"${open ? ' open' : ''}>
  <summary class="cardhead"><span class="title">${ic('expand_more', 'caret')}Up to date</span>
    <div class="spacer"></div>
    <span class="card-sub">${plural(current.length, 'dependency', 'dependencies')} · ${plural(checksOf(current), 'check')}</span></summary>
  <div data-body>${open ? tableHTML(current) : ''}</div>
</details>`;
}

const checksOf = (groups) => groups.reduce((n, g) => n + g.lines.reduce((m, l) => m + l.users.length, 0), 0);
// The references with an update available, counted as the Updates chip and the rail count them.
const updatesOf = (groups) => groups.flatMap((g) => g.lines.flatMap((l) => l.users)).filter(TILES.updates).length;

function renderByCategory(groups) {
  const order = (id) => { const i = CATS.findIndex((c) => c.id === id); return i < 0 ? 99 : i; };
  const types = [...new Set(groups.map((g) => g.type))].sort((a, b) => order(a) - order(b));
  return types.map((type) => {
    const meta = CATS.find((c) => c.id === type) || { label: type || 'Uncategorised', blurb: '' };
    const gs = groups.filter((g) => g.type === type);
    const sub = [meta.blurb, plural(checksOf(gs), 'check')].filter(Boolean).join(' · ');
    return card(logo(type, true) || 'ic:help_outline', meta.label, sub, tableHTML(gs), updatesOf(gs));
  }).join('');
}

// One card per repository; a dependency can live in several, so each card regroups its own rows. Recorded skips get a line under the head.
function renderByRepository(rows) {
  const repos = [...new Set(rows.map((r) => r.source).filter(Boolean))].sort();
  return repos.map((repo) => {
    const gs = buildGroups(rows.filter((r) => r.source === repo));
    const sk = repoSkipped(repo);
    const note = sk
      ? `<div class="repo-skipped" title="${esc(skippedTip(sk))}">${plural(skippedTotal(sk), 'reference')} skipped — no registry can answer</div>`
      : '';
    const err = repoError(repo);
    const dot = err
      ? `<span class="fail-dot" aria-hidden="true" title="${esc(`${errLabel(err.kind)}${err.message ? ` — ${err.message}` : ''}`)}"></span>`
      : '';
    return card('ic:inventory', repo, plural(checksOf(gs), 'check'), note + tableHTML(gs), updatesOf(gs), dot);
  }).join('');
}

// mark is an icon name with an "ic:" prefix, or the logo markup itself; updates is the pill beside the title, hidden at 0; headHTML adds markup after the title.
function card(mark, title, subHTML, body, updates, headHTML) {
  const glyph = mark.startsWith('ic:') ? ic(mark.slice(3)) : mark;
  return `<section class="card flush">
  <div class="cardhead">${glyph}<h2>${esc(title)}</h2>${headHTML || ''}${updates ? `<span class="count" title="${plural(updates, 'available update')}">${updates}</span>` : ''}<div class="spacer"></div>${subHTML ? `<span class="card-sub">${subHTML}</span>` : ''}</div>
  ${body}
</section>`;
}

// Beyond this many rows a table scrolls inside itself, so its head stays visible.
const STICKY_ROWS = 15;

function tableHTML(groups) {
  return `<div class="table-wrap${groups.length > STICKY_ROWS ? ' is-long' : ''}"><table class="table">
  <thead><tr><th class="col-status">Status</th><th>Reference</th><th>Version</th><th class="col-notes">Notes</th><th class="col-caret"></th></tr></thead>
  <tbody>${groups.map(rowHTML).join('')}</tbody>
</table></div>`;
}

function rowHTML(g) {
  const open = openKey() === g.key;
  const users = g.lines.flatMap((l) => l.users);
  const behind = g.lines.filter((l) => l.lead.update_available).length;
  const caret = open ? 'expand_more' : 'chevron_right';
  const summary = g.lines.length === 1
    ? versionsHTML(g.lines[0])
    : `<span class="vers">${plural(g.lines.length, 'pinned tag')}${behind ? ` · ${behind} behind` : ' · all current'}</span>`;

  return `<tr class="grp-row is-${g.state}${g.acked ? ' is-acked' : ''}${open ? ' is-open' : ''}" data-key="${esc(g.key)}">
  <td class="col-status"><span class="status-cell"><span class="dot"></span>${esc(STATE_LABEL[g.state])}</span></td>
  <td>
    <button class="row-link" type="button" aria-expanded="${open}">${logo(g.type)}${refHTML(g)}</button>
    <div class="cell-sub">${usedBy(users)}</div>
  </td>
  <td>${summary}</td>
  <td class="col-notes">${badgesHTML(g, users)}</td>
  <td class="col-caret"><button class="copy-link" type="button" data-copy-link="${esc(g.key)}" aria-label="Copy link to this dependency" title="Copy link to this dependency">${ic('link')}</button><span class="caret">${ic(caret)}</span></td>
</tr>${open ? `<tr class="detail-row is-${g.state}"><td colspan="5">${drawerHTML(g)}</td></tr>` : ''}`;
}

// What the age, the drift and a failed lookup add to a row; the state column already names the scope.
function badgesHTML(g, users) {
  const badges = [];
  const since = g.lines.map((l) => l.lead.outdated_since).filter(Boolean).sort()[0];
  if (since) {
    const d = daysSince(since);
    if (d > 0) badges.push(badge(`behind ${d}d`, 'is-update', `outdated since ${day(since)}`, 'schedule'));
  }
  const skipped = users.reduce((n, r) => Math.max(n, (r.skipped || []).length), 0);
  if (skipped) badges.push(badge(`${skipped} skipped`, 'is-skipped', 'tags that looked newer but were rejected as strays — open for the reasons', 'block'));
  if (users.some((r) => r.digest_changed)) badges.push(badge('digest moved', 'is-drift', 'the tag points at a different image than in the previous scan', 'compare_arrows'));
  const kinds = [...new Set(users.filter((r) => r.check_error).map((r) => r.check_error_kind || 'other'))];
  if (kinds.length) badges.push(badge(kinds.length === 1 ? errLabel(kinds[0]) : 'lookup failed', 'is-error', kinds.map(errLabel).join(', '), 'error'));
  if (g.acked) badges.push(badge('acked', '', 'acknowledged — its outdated alerts are silenced', 'done_all'));
  return badges.join('') || '<span class="muted">—</span>';
}

const badge = (text, cls, title, iconName) =>
  `<span class="badge${cls ? ' ' + cls : ''}"${title ? ` title="${esc(title)}"` : ''}>${iconName ? ic(iconName) : ''}${esc(text)}</span>`;

function versionsHTML(l) {
  const r = l.lead;
  if (r.check_error) {
    return `<span class="vers"><span class="ver err">${esc(r.current_version || 'unknown')}</span>${ic('error')}</span>`;
  }
  if (!r.update_available) {
    return `<span class="vers"><span class="ver">${esc(r.current_version)}</span>${ic('check')}<span class="ver ok">current</span></span>`;
  }
  const dist = [distance(r), r.latest_pushed_at ? `pushed ${relTime(r.latest_pushed_at)}` : ''].filter(Boolean).join(' · ');
  return `<span class="vers"><span class="ver">${esc(r.current_version)}</span>${ic('arrow_forward')}`
    + `<span class="ver">${diffHTML(r.current_version, r.latest_version, r.scope)}</span>`
    + (dist ? `<span class="dist">${esc(dist)}</span>` : '') + '</span>';
}

function usedBy(users) {
  const names = [...new Set(users.map((r) => r.chart).filter(Boolean))];
  const shown = names.slice(0, 3).map(esc).join(', ');
  const more = names.length > 3 ? ` +${names.length - 3} more` : '';
  const sources = [...new Set(users.map((r) => r.source))];
  return `${shown}${more}${sources.length ? ` · <span class="muted">${esc(sources.join(', '))}</span>` : ''}`;
}

// Highlight from the first token that differs: v1.9.1 -> v1.[10.0].
function diffHTML(cur, latest, scope) {
  const a = String(cur).split(/(\d+)/);
  const b = String(latest).split(/(\d+)/);
  let i = 0;
  while (i < b.length && a[i] === b[i]) i++;
  if (i >= b.length) return esc(latest);
  return esc(b.slice(0, i).join('')) + `<mark class="is-${esc(scope || 'update')}">${esc(b.slice(i).join(''))}</mark>`;
}

// How far behind: "+436 builds" for build counters, "+1 minor" for versions.
function distance(r) {
  if (r.tag_kind === 'build') {
    const last = (v) => Number((String(v).match(/(\d+)\D*$/) || [])[1]);
    const d = last(r.latest_version) - last(r.current_version);
    return d > 0 ? `+${plural(d, 'build')}` : '';
  }
  if (r.tag_kind !== 'semver') return '';
  const core = (v) => ((String(v).match(/\d+(?:\.\d+)*/) || [''])[0]).split('.').map(Number);
  const a = core(r.current_version);
  const b = core(r.latest_version);
  for (let i = 0; i < Math.max(a.length, b.length); i++) {
    const d = (b[i] || 0) - (a[i] || 0);
    if (d) return d > 0 ? `+${d} ${['major', 'minor', 'patch'][i] || 'patch'}` : '';
  }
  return '';
}

// ---------- details row ----------

function drawerHTML(g) {
  return `<div class="detail">${g.lines.map(detailFor).join('')}</div>`;
}

function detailFor(l) {
  const r = l.lead;
  const cands = (r.skipped || []).map((s) => `<div class="cand is-rejected">
    ${ic('block')}<span class="ver">${esc(s.tag)}</span><span class="cand-verdict">rejected</span>
    <ul class="reasons">${(s.reasons || []).map((why) => `<li>${ic('close')}<span>${esc(why)}</span></li>`).join('')}</ul>
  </div>`);
  if (r.update_available) {
    cands.push(`<div class="cand is-accepted">${ic('check')}<span class="ver">${esc(r.latest_version)}</span>`
      + `<span class="cand-verdict">offered${r.latest_pushed_at ? ` · pushed ${esc(day(r.latest_pushed_at))}` : ''}</span></div>`);
  }
  cands.push(`<div class="cand is-current">${ic('schedule')}<span class="ver">${esc(r.current_version || '(no tag)')}</span>`
    + `<span class="cand-verdict">in use${r.current_pushed_at ? ` · pushed ${esc(day(r.current_pushed_at))}` : ''}</span></div>`);

  const facts = [
    r.image_digest ? fact('Digest', `<code>${esc(shortDigest(r.image_digest))}…</code> <button class="copy" type="button" data-copy="${esc(r.image_digest)}" title="copy the full digest">${ic('content_copy')}copy</button>`) : '',
    r.pinned_digest ? fact('Pinned', `<code>${esc(shortDigest(r.pinned_digest))}…</code> <span class="muted">— the manifest pins this image</span>`) : '',
    r.tag_kind ? fact('Kind', `${ic(KIND_ICON[r.tag_kind] || KIND_ICON.unknown)} ${esc(r.tag_kind)} <span class="muted">— ${esc(KIND_HELP[r.tag_kind] || '')}</span>`) : '',
    r.current_resolved && r.current_resolved !== r.current_version ? fact('Serves', esc(r.current_resolved)) : '',
    r.scope ? fact('Scope', esc(r.scope)) : '',
    r.final_stage ? fact('Stage', `final <span class="muted">— the image this build publishes</span>`) : '',
    !r.tag_kind && r.protocol ? fact('Source', esc(r.protocol)) : '',
  ].join('');

  const notes = [
    r.check_error ? `<p class="note is-error">${ic('error')}<span><b>${esc(errLabel(r.check_error_kind))}</b> · ${esc(r.check_error)}</span></p>` : '',
    r.check_error && errHint(r.check_error_kind) ? `<p class="note">${ic('info')}<span>${esc(errHint(r.check_error_kind))}</span></p>` : '',
    otherNote(r) ? `<p class="note">${ic('info')}<span>${esc(otherNote(r))}</span></p>` : '',
    l.users.some((u) => u.digest_changed) ? `<p class="note is-drift">${ic('compare_arrows')}<span>the tag points at a different image than in the previous scan</span></p>` : '',
  ].join('');

  const title = `${esc(r.current_version || '(no tag)')}${r.update_available ? ` → ${esc(r.latest_version)}` : ''}`;
  return `<section class="is-${l.state}">
  <h4>${title}</h4>
  ${(r.skipped || []).length || r.update_available ? `<div class="detail-label">Candidates, newest first</div>${cands.join('')}` : ''}
  ${notes}
  ${facts ? `<div class="detail-label">Facts</div><dl class="facts">${facts}</dl>` : ''}
  <div class="detail-label">Used by</div>
  <ul class="users">${l.users.map((u) => `<li><span class="user-name">${esc(u.chart || '—')}</span>`
    + `<span class="muted">${esc(u.source)}${u.path ? ` · ${esc(u.path)}` : ''}</span></li>`).join('')}</ul>
</section>`;
}

const fact = (k, v) => `<dt>${k}</dt><dd>${v}</dd>`;

// The kind's project logo: a mask beside its label, otherwise named after the kind.
function logo(type, decorative) {
  const cat = CATS.find((c) => c.id === type);
  if (!cat) return '';
  const cls = `icon logo-${cat.logo.replace('.svg', '')}`;
  return decorative
    ? `<span class="${cls}" aria-hidden="true"></span>`
    : `<span class="${cls}" title="${esc(cat.kind)}"></span>`;
}

// The note minus the skipped-tag reasons, which the details row already lists.
function otherNote(r) {
  let note = r.note || '';
  for (const s of r.skipped || []) {
    note = note.replace(`skipped ${s.tag}: ${(s.reasons || []).join('; ')}`, '');
  }
  return note.split('; ').map((p) => p.trim()).filter(Boolean).join('; ');
}

// ---------- interaction ----------

// The URL hash carries the whole view state, so a filtered page can be shared or reloaded.
const VIEWS = ['attention', 'category', 'repo'];
let openDep = '';

function parseHash() {
  const out = {};
  for (const part of location.hash.replace(/^#/, '').split('&')) {
    const eq = part.indexOf('=');
    if (eq < 1) continue;
    try { out[part.slice(0, eq)] = decodeURIComponent(part.slice(eq + 1)); } catch { /* a malformed escape carries no state */ }
  }
  return out;
}

// hashParts is the view state as URL parts, without the open dependency.
function hashParts() {
  const parts = [];
  if (prefs.view !== 'attention') parts.push(`view=${encodeURIComponent(prefs.view)}`);
  if (filters.cat) parts.push(`cat=${encodeURIComponent(filters.cat)}`);
  if (filters.repo) parts.push(`repo=${encodeURIComponent(filters.repo)}`);
  if (filters.scope) parts.push(`scope=${encodeURIComponent(filters.scope)}`);
  if (filters.tile) parts.push(`tile=${encodeURIComponent(filters.tile)}`);
  if (filters.q) parts.push(`q=${encodeURIComponent(filters.q)}`);
  return parts;
}

// syncHash writes what is on screen into the URL; replaceState keeps every keystroke out of the history.
function syncHash() {
  const parts = hashParts();
  if (openDep) parts.push(`dep=${encodeURIComponent(openDep)}`);
  history.replaceState(null, '', parts.length ? `#${parts.join('&')}` : location.pathname + location.search);
}

// linkURL is the shareable address of the current view with one dependency open.
function linkURL(key) {
  const parts = hashParts();
  if (key) parts.push(`dep=${encodeURIComponent(key)}`);
  return location.origin + location.pathname + location.search + (parts.length ? `#${parts.join('&')}` : '');
}

// applyHash restores the URL state into the page, including the controls render does not draw.
function applyHash() {
  const h = parseHash();
  if (VIEWS.includes(h.view)) prefs.view = h.view;
  filters.cat = h.cat || '';
  filters.repo = h.repo || '';
  filters.scope = h.scope || '';
  filters.tile = h.tile && TILES[h.tile] ? h.tile : '';
  filters.q = (h.q || '').toLowerCase();
  openDep = h.dep || '';
  $('q').value = filters.q;
  const scope = $('f-scope');
  scope.value = filters.scope;
  scope.toggleAttribute('data-default', !filters.scope);
}

function openKey() {
  return openDep;
}

function setOpen(key) {
  openDep = key;
  syncHash();
  render();
}

async function onTablesClick(e) {
  const copy = e.target.closest('.copy');
  if (copy) {
    try {
      await navigator.clipboard.writeText(copy.dataset.copy);
      toast('ok', 'digest copied');
    } catch {
      toast('err', 'clipboard unavailable');
    }
    return;
  }
  const copyLink = e.target.closest('[data-copy-link]');
  if (copyLink) {
    try {
      await navigator.clipboard.writeText(linkURL(copyLink.dataset.copyLink));
      toast('ok', 'link copied');
    } catch {
      toast('err', 'clipboard unavailable');
    }
    return;
  }
  const row = e.target.closest('tr.grp-row');
  if (row) setOpen(openKey() === row.dataset.key ? '' : row.dataset.key);
}

// paintCursor marks the cursor row and scrolls it into view; block is how far the scroll may move.
function paintCursor(block) {
  const rows = document.querySelectorAll('#tables tr.grp-row');
  for (const r of rows) r.classList.remove('is-cursor');
  if (cursor >= 0 && cursor < rows.length) {
    rows[cursor].classList.add('is-cursor');
    rows[cursor].scrollIntoView({ block });
  }
}

// moveCursor walks the j/k cursor over the visible rows.
function moveCursor(step) {
  const rows = [...document.querySelectorAll('#tables tr.grp-row')];
  if (!rows.length) return;
  cursor = Math.min(rows.length - 1, Math.max(-1, cursor + step));
  paintCursor('nearest');
}

// revealOpen brings the deep-linked dependency to the top of the view, cursor on it.
function revealOpen() {
  if (!openDep) return;
  const rows = [...document.querySelectorAll('#tables tr.grp-row')];
  const i = rows.findIndex((r) => r.dataset.key === openDep);
  if (i < 0) return;
  cursor = i;
  paintCursor('start');
}

// enterCursor opens or closes the row the j/k cursor is on.
function enterCursor() {
  const rows = [...document.querySelectorAll('#tables tr.grp-row')];
  if (cursor < 0 || cursor >= rows.length) return;
  const key = rows[cursor].dataset.key;
  setOpen(openKey() === key ? '' : key);
}

function onCurrentToggled(details) {
  if (details.id !== 'card-current') return;
  prefs.showCurrent = details.open;
  savePrefs();
  details.querySelector('[data-body]').innerHTML = details.open ? tableHTML(currentGroups) : '';
}

// ---------- helpers ----------

// Images keep the registry host muted so the image name reads first.
function refHTML(g) {
  const dep = String(g.dependency);
  const at = dep.indexOf('/');
  if (g.type !== 'image' || at <= 0 || !dep.slice(0, at).includes('.')) return esc(dep);
  return `<span class="muted">${esc(dep.slice(0, at))}/</span>${esc(dep.slice(at + 1))}`;
}

function shortDigest(d) {
  return String(d).replace(/^(sha256|sha512):/, '').slice(0, 12);
}

function day(iso) {
  const t = new Date(iso);
  return Number.isFinite(t.getTime()) ? t.toISOString().slice(0, 10) : iso;
}

function relTime(iso) {
  const t = new Date(iso).getTime();
  if (!Number.isFinite(t)) return iso;
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 45) return 'just now';
  if (s < 3600) return `${Math.round(s / 60)}m ago`;
  if (s < 172800) return `${Math.round(s / 3600)}h ago`;
  return `${Math.round(s / 86400)}d ago`;
}

// daysSince counts whole days between an ISO timestamp and now.
function daysSince(iso) {
  const t = new Date(iso).getTime();
  return Number.isFinite(t) ? Math.max(0, Math.floor((Date.now() - t) / 86400000)) : 0;
}

function toast(kind, msg) {
  const glyph = kind === 'err' ? 'error' : 'check_circle';
  const el = document.createElement('div');
  el.className = `toast${kind === 'err' ? ' err' : kind === 'ok' ? ' ok' : ''}`;
  el.innerHTML = `${ic(glyph)}${esc(msg)}`;
  $('toasts').appendChild(el);
  setTimeout(() => el.remove(), 5000);
}

init();
