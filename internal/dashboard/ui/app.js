'use strict';

// Dashboard for update-checker: no build step, no dependencies; reads /api/results and /api/status.

// Each category carries its project's official logo (logos/README.md).
const CATS = [
  { id: 'image', label: 'Container image', logo: 'kubernetes.svg' },
  { id: 'dockerfile', label: 'Dockerfile', logo: 'docker.svg' },
  { id: 'helm', label: 'Helm chart', logo: 'helm.svg' },
  { id: 'fluxcd', label: 'Flux release', logo: 'flux.svg' },
  { id: 'terraform', label: 'Terraform provider', logo: 'terraform.svg' },
];

const PAGES = {
  updates: { label: 'Updates', draw: listPage, only: (it) => isUpdate(it) },
  look: { label: 'Issues', draw: listPage, only: (it) => it.uses.some((r) => r.check_error || r.digest_changed || r.skipped?.length) },
  all: { label: 'All', draw: listPage, only: () => true },
  repos: { label: 'Repositories', draw: reposPage },
  history: { label: 'History', draw: historyPage },
};

// Every status, in the order lists and charts use: the updates first, then what needs a look. tokens.css has one .is-KEY colour each.
const STATUS = [
  { key: 'major', label: 'Major update', short: 'Major' },
  { key: 'minor', label: 'Minor update', short: 'Minor' },
  { key: 'patch', label: 'Patch update', short: 'Patch' },
  { key: 'update', label: 'Other update', short: 'Update' },
  { key: 'look', label: 'Worth a look', short: 'Worth a look' },
  { key: 'error', label: 'Lookup failed', short: 'Failed' },
  { key: 'ok', label: 'Up to date', short: 'Up to date' },
];
const UPDATES = ['major', 'minor', 'patch', 'update'];

// What a version's shape means, for the details row.
const KIND_HELP = {
  semver: 'version-shaped tag, compared by version',
  calver: 'date-shaped version (year.month), compared as a version',
  date: 'build date used as the tag, compared by date',
  build: 'build counter, compared by its number within the same variant',
  floating: 'mutable tag; the real version was read from image metadata',
  opaque: 'no version in the tag; candidates ranked by build/push date',
  unknown: 'tag could not be classified',
};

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
const STORE_KEY = 'update-checker:table';

// How many rows the overview shows before it points at the full list, and how many scans a chart holds.
const OVERVIEW_ROWS = 25;
const CHART_SCANS = 12;

let results = [];
let items = [];
let loaded = false;
let status = {};
let scanningTimer = null;
let polling = false;
let view = 'updates';
let closed = false;
let awaitingReports = 0;
let loadedAt;
let triggering = false;
let triggerEpoch = 0;
let openDep = '';
let visibleItems = new Map();
const filters = { q: '', status: '', cat: '', loc: '', repo: '' };
const prefs = { sort: 'status', dir: 1, ...loadPrefs() };
// The j/k cursor: which visible row the keyboard is on, -1 for none.
let cursor = -1;

const $ = (id) => document.getElementById(id);
const esc = (v) => String(v == null ? '' : v).replace(/[&<>"']/g, (c) => (
  { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const ic = (name) => `<span class="icon i-${name}" aria-hidden="true"></span>`;
const plural = (n, word, many) => `${n} ${n === 1 ? word : many || `${word}s`}`;

async function init() {
  applyHash();
  $('scan-btn').addEventListener('click', () => triggerScan());
  $('q').addEventListener('input', (e) => {
    filters.q = e.target.value.trim().toLowerCase();
    // Only the lists can show a search result.
    if (!PAGES[view].only) go('all', { q: filters.q });
    else render();
  });
  $('page').addEventListener('change', (e) => {
    const name = e.target.dataset.pick;
    if (name) { filters[name] = e.target.value; render(); }
  });
  document.addEventListener('click', onClick);
  document.addEventListener('keydown', onKey);
  document.addEventListener('pointermove', showTip);
  window.addEventListener('hashchange', () => { applyHash(); render(); revealOpen(); });
  syncAppearance();

  const linked = !!openDep;
  await refreshStatus();
  await loadResults();
  if (linked) revealOpen();
  schedulePoll();
}

// Per-viewer conveniences only; the page works the same without storage.
function loadPrefs() {
  try { return JSON.parse(localStorage.getItem(STORE_KEY)) || {}; } catch { return {}; }
}
function savePrefs() {
  try { localStorage.setItem(STORE_KEY, JSON.stringify(prefs)); } catch { /* storage unavailable */ }
}

// The menu's checks say what the page currently does.
function syncAppearance() {
  const theme = document.documentElement.getAttribute('data-theme') || 'system';
  for (const b of document.querySelectorAll('[data-theme-set]')) {
    b.setAttribute('aria-pressed', String(b.dataset.themeSet === theme));
  }
}

// ---------- data ----------

async function api(url, method) {
  const res = await fetch(url, { method, signal: AbortSignal.timeout(30000) });
  if (!res.ok) throw new Error(`${url}: HTTP ${res.status}`);
  return res.json();
}

async function loadResults() {
  try {
    const stamp = status.last_scan_at;
    results = (await api('/api/results')) || [];
    items = buildItems(results);
    loaded = true;
    loadedAt = stamp;
    reportWarning();
    render();
    return true;
  } catch (err) {
    loadedAt = null;
    reportWarning();
    return false;
  }
}

async function refreshStatus() {
  try {
    const epoch = triggerEpoch;
    const next = await api('/api/status');
    if (triggering || epoch !== triggerEpoch) return null;
    status = next;
  } catch {
    setChip('pill-down', 'Server unreachable');
    return null;
  }
  applyStatus(status);
  reportWarning();
  return status;
}

function reportWarning() {
  const banner = $('stale');
  if (status.reports_stale) banner.textContent = 'Reports could not be refreshed. Showing the last available snapshot.';
  else if (loadedAt === null) banner.textContent = 'Could not refresh results. Retrying…';
  banner.hidden = !status.reports_stale && loadedAt !== null;
}

const canScan = (st = status) => st.trigger_available && !st.scanning && !triggering;

// The scanner takes a one-scan-at-a-time Lease, so a second trigger would be refused anyway.
function applyScanBtn(st) {
  const btn = $('scan-btn');
  btn.hidden = !st.trigger_available;
  btn.disabled = !canScan(st);
  btn.title = st.scanning ? 'a scan is already running' : 'start a scan now (keyboard: r)';
  document.documentElement.toggleAttribute('data-scanning', !!st.scanning);
}

function applyStatus(st) {
  $('version-text').textContent = `Version ${st.version || 'dev'}`;
  applyScanBtn(st);

  if (st.scanning) setChip('pill-busy', 'Scanning');
  else if (st.last_error) setChip('pill-down', 'Last scan failed');
  else setChip('pill-ok', 'Idle');

  renderLastScan();

  const banner = $('scan-error');
  banner.hidden = !st.last_error;
  if (st.last_error) {
    const text = $('scan-error-text');
    // Per repository when the scanner names them; the raw message stays on hover.
    const repos = st.repo_errors || [];
    text.textContent = repos.length
      ? `Last scan could not sync ${plural(repos.length, 'repo')}: ${repos.map((f) => {
        const hint = errHint(f.kind);
        return `${f.repo}: ${errLabel(f.kind)}${hint ? ` (${hint})` : ''}`;
      }).join('; ')}`
      : `Last scan ${st.last_error_kind && st.last_error_kind !== 'other' ? `failed (${errLabel(st.last_error_kind)})` : 'reported'}: ${st.last_error}`;
    text.title = st.last_error;
  }
}

async function triggerScan() {
  const btn = $('scan-btn');
  triggering = true;
  triggerEpoch++;
  btn.disabled = true;
  try {
    await api('/api/scan/trigger', 'POST');
    triggerEpoch++;
    status.scanning = true; // a scan is running before the next /api/status says so
    toast('ok', 'Scan started');
    setChip('pill-busy', 'Scanning');
    schedulePoll();
  } catch (err) {
    toast('err', `Could not start a scan: ${err.message}`);
  } finally {
    triggering = false;
    applyScanBtn(status);
  }
}

function setChip(cls, text) {
  const chip = $('status-chip');
  chip.className = `pill ${cls}`;
  chip.textContent = text;
}

// One outstanding poll at a time, including the refresh after the scanner exits.
function schedulePoll() {
  clearTimeout(scanningTimer);
  scanningTimer = setTimeout(poll, status.scanning || awaitingReports || !loaded || loadedAt === null || status.reports_stale ? POLL_SCANNING : POLL_IDLE);
}

async function poll() {
  if (polling) return;
  polling = true;
  const running = status.scanning;
  try {
    const st = await refreshStatus();
    if (!st || st.scanning) return;
    if (running) {
      awaitingReports = Date.now();
      setChip('pill-busy', 'Refreshing reports');
      return;
    }
    if (awaitingReports && Date.now() - awaitingReports < 2 * POLL_SCANNING) {
      setChip('pill-busy', 'Refreshing reports');
      return;
    }
    if (st.reports_stale) { loadedAt = null; return; }
    if (awaitingReports || !loaded || loadedAt !== st.last_scan_at) {
      if (await loadResults()) awaitingReports = 0;
    }
  } finally {
    polling = false;
    schedulePoll();
  }
}

// ---------- model ----------

function statusOf(r) {
  if (r.check_error) return 'error';
  if (r.update_available) return UPDATES.includes(r.scope) ? r.scope : 'update';
  return r.digest_changed || (r.skipped || []).length ? 'look' : 'ok';
}
const rankOf = (key) => STATUS.findIndex((s) => s.key === key);
const isUpdate = (it) => UPDATES.includes(it.status);

const countOf = (list, key) => list.filter((it) => it.status === key).length;

// A file's location is its first two folders: deep enough to name an area, shallow enough to gather its files.
const locationOf = (r) => String(r.path || '').split('/').slice(0, -1).slice(0, 2).join('/') || `${r.source} (top level)`;

// One item per dependency and version in use, holding every place that uses it; its status is the most urgent of theirs.
function buildItems(rows) {
  const byKey = new Map();
  for (const r of rows) {
    const key = `${r.type}|${r.dependency}|${r.current_version || ''}`;
    if (!byKey.has(key)) byKey.set(key, []);
    byKey.get(key).push(r);
  }
  return [...byKey].map(([key, uses]) => {
    uses.sort((a, b) => rankOf(statusOf(a)) - rankOf(statusOf(b)));
    const lead = uses[0];
    return {
      key, lead, uses,
      status: statusOf(lead),
      name: String(lead.dependency).split('/').pop(),
      since: uses.map((r) => r.outdated_since).filter(Boolean).sort()[0] || '',
      acked: uses.every((r) => r.acked),
    };
  });
}

const SORT_VALUE = {
  status: (it) => rankOf(it.status),
  name: (it) => it.name.toLowerCase(),
  type: (it) => typeLabel(it.lead.type),
  from: (it) => it.lead.current_version || '',
  to: (it) => (isUpdate(it) ? it.lead.latest_version : ''),
  since: (it) => it.since || '9999',
  loc: (it) => locationOf(it.lead),
  what: (it) => lookText(it),
};
const collator = new Intl.Collator('en', { numeric: true });

function sortItems(list) {
  const value = SORT_VALUE[prefs.sort] || SORT_VALUE.status;
  return [...list].sort((a, b) => collator.compare(value(a), value(b)) * prefs.dir || collator.compare(a.name, b.name));
}

function matches(r) {
  if (filters.repo && r.source !== filters.repo) return false;
  if (filters.cat && r.type !== filters.cat) return false;
  if (filters.loc && locationOf(r) !== filters.loc) return false;
  if (!filters.q) return true;
  return [r.dependency, r.source, r.chart, r.path, r.current_version, r.latest_version, r.current_resolved,
    r.tag_kind, ...(r.skipped || []).map((s) => s.tag)]
    .join(' ').toLowerCase()
    .includes(filters.q);
}

const typeLabel = (id) => CATS.find((c) => c.id === id)?.label || id || 'Other';
const uniq = (list) => [...new Set(list)].sort(collator.compare);

// The repositories as the last scan left them.
const repositories = () => status.repositories || [];
const repoSkipped = (repo) => (status.repo_skipped || []).find((s) => s.repo === repo)?.skipped || [];
const repoError = (repo) => (status.repo_errors || []).find((e) => e.repo === repo);
const skippedTotal = (list) => list.reduce((n, s) => n + (s.count || 1), 0);

// Every repository keeps its own runs, so a scan is rebuilt from them: a new one starts when a repository comes round again.
function scans() {
  const runs = repositories().flatMap((r) => (r.history || []).map((h) => ({ ...h, repo: r.repo })))
    .sort((a, b) => new Date(a.time) - new Date(b.time));
  const out = [];
  for (const run of runs) {
    let scan = out[out.length - 1];
    if (!scan || scan.repos.has(run.repo)) {
      scan = { repos: new Set(), checked: 0, outdated: 0, failed: 0, broken: [] };
      out.push(scan);
    }
    scan.repos.add(run.repo);
    scan.time = run.time;
    for (const k of ['checked', 'outdated', 'failed']) scan[k] += run.counts[k];
    if (run.phase !== 'Succeeded') scan.broken.push(run.repo);
  }
  return out;
}

// The scanner's clock: last_scan_at is the latest attempt, last_success_at the latest successful run.
function renderLastScan() {
  $('last-scan-text').textContent = status.last_scan_at ? relTime(status.last_scan_at) : 'never';
  $('last-success-text').textContent = status.last_success_at ? relTime(status.last_success_at) : 'never';
  $('last-success').hidden = status.last_success_at === status.last_scan_at;
}

// ---------- rendering ----------

function render() {
  if (!PAGES[view].only || !results.length) { visibleItems.clear(); openDep = ''; }
  renderLastScan();
  renderNav();
  setPage(!loaded ? '<p class="empty">Loading results</p>'
    : results.length || repositories().length ? PAGES[view].draw()
      : '<p class="empty">Start a scan to see what is behind.</p>');
  renderDrawer();
  syncHash();
}

function renderNav() {
  const review = !!PAGES[view].only;
  $('heading').textContent = review ? 'Dependency review' : PAGES[view].label;
  $('nav').innerHTML = [['updates','Review'], ['repos','Repositories'], ['history','History']].map(([id,label]) =>
    `<button type="button" data-view="${id}"${(id === 'updates' ? review : id === view) ? ' aria-current="page"' : ''}>${label}</button>`).join('');
  const failed = (status.repo_errors || []).length;
  $('health').textContent = !repositories().length ? 'No scan yet'
    : failed ? `${plural(failed, 'repository', 'repositories')} failed` : 'All repositories scanned';
}

// setPage swaps the page, applies the sizes a style attribute may not carry and gives a control that had the focus it back.
function setPage(html) {
  const page = $('page');
  const had = page.contains(document.activeElement) ? document.activeElement : null;
  const focusedKey = had?.closest('tr.dep')?.dataset.key;
  const drawer = $('drawer');
  page.innerHTML = html;
  (page.querySelector('.columns') || document.body).append(drawer);
  for (const el of page.querySelectorAll('[data-share]')) el.style.setProperty('flex-grow', el.dataset.share);
  if (had) {
    const id = JSON.stringify(had.dataset);
    [...page.querySelectorAll(had.tagName)].find((el) => JSON.stringify(el.dataset) === id && (!focusedKey || el.closest('tr.dep')?.dataset.key === focusedKey))?.focus({ preventScroll: true });
  }
  tableRows()[cursor]?.classList.add('is-cursor');
}

const pageHead = (sub) => `<p class="page-head">${esc(sub)}</p>`;
const card = (title, body, extra) => `<section class="card"><header><h2>${esc(title)}</h2>${extra || ''}</header>${body}</section>`;
// A control that opens a page, narrowed by one filter when it names one.
const link = (to, name, value) => `type="button" data-view="${to}"${name ? ` data-filter="${name}" data-value="${esc(value)}"` : ''}`;
const statusTag = (key) => `<span class="tag is-${key}">${STATUS.find((s) => s.key === key).short}</span>`;

function reviewSummary() {
  const updates = items.filter(isUpdate);
  const sizes = STATUS.filter((s) => countOf(updates, s.key)).map((s) =>
    `<button ${link('updates', 'status', s.key)} class="tag is-${s.key}">${countOf(updates, s.key)} ${s.short}</button>`).join('');
  return `<section class="summary card"><div><h2>Pending updates</h2>
    <div class="number"><b>${updates.length}</b> of ${plural(items.length, 'dependency', 'dependencies')}</div>
    ${stackHTML(updates)}<div class="sizes">${sizes}</div></div>
    <div><h2>Outdated references per scan</h2>${scans().length ? chartHTML('outdated') : '<p class="empty">No history yet</p>'}</div></section>`;
}

function listPage() {
  const list = items.filter(PAGES[view].only);
  const shown = narrowed();
  visibleItems = new Map(shown.map((it) => [it.key, it]));
  const match = openDep && shown.find((it) => it.key === openDep || it.key.startsWith(openDep + '|'));
  if (match) openDep = match.key;
  else {
    openDep = !closed && shown.length && matchMedia('(min-width: 1051px)').matches ? shown[0].key : '';
  }
  const active = Object.values(filters).some(Boolean);
  const statuses = STATUS.filter((s) => list.some((it) => it.status === s.key)).map((s) => [s.key, s.label]);
  const uses = list.flatMap((it) => it.uses);
  const tabs = Object.entries(PAGES).filter(([, p]) => p.only).map(([id,p]) =>
    `<button ${link(id)} aria-pressed="${view === id}">${p.label} <b>${items.filter(p.only).length}</b></button>`).join('');
  const cols = view === 'look' ? ['name','from','status','what'] : ['name','from','to','status','since'];
  return reviewSummary() + `<div class="tools"><div class="tabs">${tabs}</div>
    <div class="filters">
    ${pickHTML('repo', 'All repositories', uniq(uses.map((r) => r.source)).map((r) => [r, r]))}
    ${pickHTML('status', 'All statuses', statuses)}
    ${pickHTML('cat', 'All types', uniq(uses.map((r) => r.type)).map((t) => [t, typeLabel(t)]))}
    ${pickHTML('loc', 'All locations', uniq(uses.map(locationOf)).map((l) => [l, l]))}
    <button class="btn" type="button" data-export>Export CSV</button></div></div>
    ${active ? `<p class="match-count">${shown.length} of ${list.length} · <button class="text-btn" type="button" data-clear>Clear filters</button></p>` : ''}
    <div class="columns"><section class="card">
    ${shown.length ? tableHTML(cols, shown) : `<p class="empty">${active ? 'Nothing matches your search or filters.' : view === 'updates' ? 'No pending updates.' : 'Nothing here.'}</p>`}
    </section></div>
    <div class="pair">${card('Status by location', locationsHTML())}${card('By type', typesHTML())}</div>`;
}

const narrowed = () => {
  const pool = filters.q || filters.repo || filters.cat || filters.loc ? buildItems(results.filter(matches)) : items;
  return sortItems(pool.filter((it) => PAGES[view].only(it) && (!filters.status || it.status === filters.status)));
};

// Redrawn with the page; the chosen value stays offered even when nothing has it any more.
function pickHTML(name, all, options) {
  const value = filters[name];
  if (value && !options.some(([v]) => v === value)) options.push([value, value]);
  return `<select data-pick="${name}" aria-label="${all}">${[['', all], ...options]
    .map(([v, text]) => `<option value="${esc(v)}"${v === value ? ' selected' : ''}>${esc(text)}</option>`).join('')}</select>`;
}

const COLUMNS = {
  name: ['Dependency', nameHTML],
  type: ['Type', (it) => esc(typeLabel(it.lead.type))],
  from: ['In use', (it) => esc(it.lead.current_version || 'no tag')],
  to: ['Available', (it) => (isUpdate(it) ? `<b>${esc(it.lead.latest_version)}</b>` : '')],
  status: ['Status', (it) => statusTag(it.status) + sideNote(it)],
  since: ['Waiting', (it) => (it.since ? `<span title="outdated since ${esc(day(it.since))}">${daysSince(it.since) ? plural(daysSince(it.since), 'day') : 'Today'}</span>` : '')],
  loc: ['Location', (it) => esc(locationOf(it.lead)).replaceAll('/', '/<wbr>') + (it.uses.length > 1 ? `<small>Used in ${it.uses.length} places</small>` : '')],
  what: ['What happened', (it) => esc(lookText(it))],
};

function tableHTML(cols, list) {
  return `<div class="table-wrap"><table class="deps"><thead><tr>${cols.map((c) => {
    const on = prefs.sort === c;
    return `<th aria-sort="${on ? (prefs.dir > 0 ? 'ascending' : 'descending') : 'none'}"><button type="button" data-sort="${c}">${COLUMNS[c][0]}${ic('expand_more')}</button></th>`;
  }).join('')}</tr></thead><tbody>${list.map((it) => rowHTML(it, cols)).join('')}</tbody></table></div>`;
}

function rowHTML(it, cols) {
  return `<tr class="dep${it.acked ? ' is-acked' : ''}${it.key === openDep ? ' is-open' : ''}" data-key="${esc(it.key)}">${cols.map((c) => `<td class="c-${c}">${COLUMNS[c][1](it)}</td>`).join('')}</tr>`;
}

function nameHTML(it) {
  const full = String(it.lead.dependency);
  return `<button class="row-link" type="button" aria-expanded="${it.key === openDep}"><span class="mark">${logo(it.lead.type)}</span><span><b>${esc(it.name)}</b><small>${esc(it.lead.source)} / ${full === it.name ? esc(typeLabel(it.lead.type)) : esc(full).replaceAll('/', '/<wbr>')}</small></span></button>`;
}

// What an update's own status leaves out: an image that moved as well, a use that failed, silenced alerts.
function sideNote(it) {
  const notes = [];
  if (isUpdate(it) && it.uses.some((r) => r.digest_changed)) notes.push('Image moved');
  if (it.status !== 'error' && it.uses.some((r) => r.check_error)) notes.push('Partly failed');
  if (it.acked) notes.push('Acknowledged');
  return notes.length ? `<small>${notes.join(', ')}</small>` : '';
}

function lookText(it) {
  const failed = it.uses.find((r) => r.check_error);
  if (failed) return `The lookup failed: ${errLabel(failed.check_error_kind)}`;
  if (it.uses.some((r) => r.digest_changed)) return 'Same tag, different image than before';
  const n = it.uses.reduce((n,r) => Math.max(n, r.skipped?.length || 0), 0);
  return n ? `${plural(n, 'newer tag')} rejected as stray` : '';
}

// ---------- charts ----------

// One bar split by status; the figures are in the label, the tooltip and the text beside it.
function stackHTML(list) {
  const parts = STATUS.map((s) => [s, countOf(list, s.key)]).filter(([, n]) => n);
  return `<div class="stack" role="img" aria-label="${parts.map(([s, n]) => `${s.label}: ${n}`).join(', ')}">${parts
    .map(([s, n]) => `<span class="is-${s.key}" data-share="${n}" data-tip="${s.label}: ${n} of ${list.length}"></span>`).join('')}</div>`;
}

function locationsHTML() {
  const groups = new Map();
  for (const row of results) {
    const loc = locationOf(row);
    if (!groups.has(loc)) groups.set(loc, []);
    groups.get(loc).push(row);
  }
  const rows = [...groups].map(([loc, group]) => [loc, buildItems(group)])
    .map(([loc, list]) => [loc, list, list.filter(isUpdate).length])
    .sort((a, b) => b[2] - a[2] || b[1].length - a[1].length);
  const more = rows.length - OVERVIEW_ROWS;
  return `<div class="table-wrap"><table><thead><tr><th>Location</th><th>Dependencies</th><th class="wide">Status</th><th>Updates</th></tr></thead><tbody>${rows.slice(0, OVERVIEW_ROWS)
    .map(([loc, list, n]) => `<tr><td><button class="text-btn" ${link('all', 'loc', loc)}>${esc(loc)}</button></td><td>${list.length}</td><td>${stackHTML(list)}</td><td>${n || 'None'}</td></tr>`).join('')}</tbody></table></div>`
    + (more > 0 ? `<p class="card-note">and ${plural(more, 'more location')}, in the location filter of All dependencies</p>` : '');
}

function typesHTML() {
  return `<div class="bars">${uniq(items.map((it) => it.lead.type)).map((t) => [t, items.filter((it) => it.lead.type === t)]).sort((a, b) => b[1].length - a[1].length)
    .map(([t, list]) => `<button ${link('all', 'cat', t)}><span>${esc(typeLabel(t))}</span>${stackHTML(list)}<span>${list.length}</span></button>`).join('')}</div>`;
}

// Hollow points mark incomplete scans.
function chartHTML(key) {
  const list = scans().slice(-CHART_SCANS);
  const max = Math.max(1, ...list.map((s) => s[key]));
  const points = list.map((s, i) => [list.length === 1 ? 300 : 14 + i * 572 / (list.length - 1), 92 - s[key] * 66 / max]);
  const path = 'M' + points.map((p) => p.join(' ')).join(' L');
  const dots = list.map((s,i) => {
    const [x,y] = points[i];
    return `<g data-tip="${esc(when(s.time))}: ${s.checked} checked, ${s.outdated} outdated${s.broken.length ? ', incomplete: ' + esc(s.broken.join(', ')) : ''}">
      <circle class="${s.broken.length ? 'is-partial' : ''}" cx="${x}" cy="${y}" r="5"/>
      <text x="${x}" y="${y-11}">${s[key]}</text></g>`;
  }).join('');
  return `<svg class="trend" role="img" aria-label="${key} per scan: ${list.map((s) => s[key]).join(', ')}" viewBox="0 0 600 106">
    <path class="grid" d="M14 26H586M14 59H586M14 92H586"/><path d="${path}"/>${dots}</svg>
    <div class="chart-ends"><span>${esc(when(list[0].time))}</span>${list.length > 1 ? `<span>${esc(when(list.at(-1).time))}</span>` : ''}</div>
    ${list.some((s) => s.broken.length) ? '<p class="card-note">Hollow points mark incomplete scans.</p>' : ''}`;
}

// ---------- repositories and history ----------

const outcome = (ok, text, title) => `<span class="outcome ${ok ? 'is-good' : 'is-bad'}"${title ? ` title="${esc(title)}"` : ''}>${ok ? ic('check_circle') : ic('error')}${esc(text)}</span>`;

function reposPage() {
  const repos = repositories();
  const failed = (status.repo_errors || []).length;
  const rows = repos.map((r) => {
    const err = repoError(r.repo);
    return `<tr><td><button class="text-btn" ${link('all', 'repo', r.repo)}>${esc(r.repo)}</button></td>
      <td>${err ? outcome(false, `Failed: ${errLabel(err.kind)}`, err.message) : outcome(true, 'Succeeded')}</td>
      <td>${esc(when(r.last_scan_at))}</td><td>${r.duration_seconds ? `${Math.max(1, Math.round(r.duration_seconds))} s` : ''}</td>
      <td>${r.counts.checked}</td><td>${r.counts.outdated}</td><td>${r.counts.failed}</td><td>${skippedTotal(repoSkipped(r.repo))}</td></tr>`;
  }).join('');
  return pageHead(`${plural(repos.length, 'repository', 'repositories')}, ${failed || 'none'} failed in the latest scan`)
    + card('Latest scan', `<div class="table-wrap"><table><thead><tr><th>Repository</th><th>Result</th><th>Scanned</th><th>Took</th><th>Checked</th><th>Outdated</th><th>Failed</th><th>Skipped</th></tr></thead><tbody>${rows}</tbody></table></div>`
      + `<p class="card-note">Counted once for every place a dependency is used.${failed ? ' A failed repository keeps the figures of its last good scan.' : ''}</p>`)
    + repos.filter((r) => repoSkipped(r.repo).length).map((r) => card(`Not checked in ${r.repo}`,
      `<div class="table-wrap"><table><thead><tr><th class="wide">Name</th><th>Why no registry can answer for it</th><th>Times</th></tr></thead><tbody>${repoSkipped(r.repo)
        .map((s) => `<tr><td>${esc(s.name)}</td><td>${esc(s.reason)}</td><td>${s.count || 1}</td></tr>`).join('')}</tbody></table></div>`)).join('');
}

function historyPage() {
  const list = scans();
  if (!list.length) return pageHead('') + '<p class="empty">No scan has been recorded yet.</p>';
  return pageHead(`The last ${plural(list.length, 'scan')}, all repositories together`)
    + `<div class="pair">${card('Outdated references', chartHTML('outdated'))}${card('References checked', chartHTML('checked'))}</div>`
    + card('Scans', `<div class="table-wrap"><table><thead><tr><th>Finished</th><th>Result</th><th>Repositories</th><th>Checked</th><th>Outdated</th><th>Failed lookups</th></tr></thead><tbody>${[...list].reverse()
      .map((s) => `<tr><td>${esc(when(s.time))}</td><td>${s.broken.length ? outcome(false, `Failed: ${s.broken.join(', ')}`) : outcome(true, 'Succeeded')}</td><td>${s.repos.size}</td><td>${s.checked}</td><td>${s.outdated}</td><td>${s.failed}</td></tr>`).join('')}</tbody></table></div>`);
}

// ---------- details ----------

const findItem = (key) => items.find((it) => it.key === key) || (key && items.find((it) => it.key.startsWith(`${key}|`)));

function renderDrawer() {
  const box = $('drawer');
  const it = PAGES[view].only && openDep && visibleItems.get(openDep);
  box.hidden = !it;
  if (!it) { box.replaceChildren(); return; }
  const top = box.dataset.shown === it.key ? box.scrollTop : 0;
  box.dataset.shown = it.key;
  box.innerHTML = drawerHTML(it);
  box.scrollTop = top;
}

function drawerHTML(it) {
  const r = it.lead;
  const failed = it.uses.find((u) => u.check_error);
  const rejected = [...new Map(it.uses.flatMap((u) => u.skipped || []).map((s) => [s.tag, s])).values()];
  const muted = (text) => `<span class="muted">${esc(text)}</span>`;
  const digest = (d) => `${esc(shortDigest(d))} <button class="text-btn" type="button" data-copy="${esc(d)}">Copy digest</button>`;
  const facts = [
    ['Status', statusTag(it.status) + sideNote(it)],
    ['What happened', esc(lookText(it))],
    ['Outdated since', it.since && esc(day(it.since))],
    ['Released', isUpdate(it) && r.latest_pushed_at && esc(when(r.latest_pushed_at))],
    ['Type', esc(typeLabel(r.type))],
    ['Repository', esc(uniq(it.uses.map((u) => u.source)).join(', '))],
    ['Version style', r.tag_kind && `${esc(r.tag_kind)} ${muted(KIND_HELP[r.tag_kind] || '')}`],
    ['Points at', r.current_resolved && r.current_resolved !== r.current_version && esc(r.current_resolved)],
    ['In use since', r.current_pushed_at && `${esc(day(r.current_pushed_at))} ${muted('when this tag was pushed')}`],
    ['Image digest', r.image_digest && digest(r.image_digest)],
    ['Pinned digest', r.pinned_digest && digest(r.pinned_digest)],
    ['Build stage', r.final_stage && 'Final, the image this build publishes'],
    ['Scanner note', esc(otherNote(r))],
  ].filter(([, v]) => v);

  return `<div class="drawer-head">${logo(r.type)}<div><h2>${esc(it.name)}</h2><p class="muted">${esc(r.dependency)}</p></div>
    <button class="btn is-icon" type="button" data-close aria-label="Close details" title="Close">${ic('close')}</button></div>
  <div class="versions"><div><span>In use</span><b>${esc(r.current_version || 'no tag')}</b></div>${isUpdate(it) ? `${ic('expand_more')}<div><span>Available</span><b>${esc(r.latest_version)}</b></div>` : ''}</div>
  <div class="drawer-actions">${isUpdate(it) ? `<button class="btn is-primary" type="button" data-copy="${esc(r.latest_version)}">${ic('content_copy')}Copy new version</button>` : ''}
    <button class="btn copy-link" type="button" data-copy-link="${esc(it.key)}">${ic('link')}Copy link</button></div>
  ${failed ? `<div class="alert">${ic('error')}<span><b>${esc(errLabel(failed.check_error_kind))}</b>: ${esc(failed.check_error)}${errHint(failed.check_error_kind) ? `<br>${esc(errHint(failed.check_error_kind))}` : ''}</span></div>` : ''}
  <h3>${isUpdate(it) ? 'Files to change' : 'Used in'}</h3>
  <ul>${it.uses.map((u) => `<li><div>${esc(u.path || u.source)}<small>${esc([u.chart, u.source].filter(Boolean).join(', '))}</small></div>${u.path ? `<button class="text-btn" type="button" data-copy="${esc(u.path)}">Copy path</button>` : ''}</li>`).join('')}</ul>
  <h3>Summary</h3><dl>${facts.map(([k, v]) => `<dt>${k}</dt><dd>${v}</dd>`).join('')}</dl>
  ${rejected.length ? `<h3>Rejected tags</h3><ul>${rejected.map((s) => `<li>${ic('block')}<div>${esc(s.tag)}<small>${esc((s.reasons || []).join('; '))}</small></div></li>`).join('')}</ul>` : ''}`;
}

// The kind's project logo, named after the kind.
function logo(type) {
  const cat = CATS.find((c) => c.id === type);
  if (!cat) return '';
  const cls = `icon logo-${cat.logo.replace('.svg', '')}`;
  return `<span class="${cls}" role="img" aria-label="${esc(cat.label)}" title="${esc(cat.label)}"></span>`;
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
  const parts = [`view=${view}`];
  for (const name of Object.keys(filters)) if (filters[name]) parts.push(`${name}=${encodeURIComponent(filters[name])}`);
  return parts;
}

// syncHash writes what is on screen into the URL; replaceState keeps every keystroke out of the history.
function syncHash() {
  history.replaceState(null, '', linkURL(openDep));
}

// linkURL is the shareable address of the current view with one dependency open.
function linkURL(key) {
  const parts = hashParts();
  if (key) parts.push(`dep=${encodeURIComponent(key)}`);
  return location.origin + location.pathname + location.search + (parts.length ? `#${parts.join('&')}` : '');
}

// applyHash restores the URL state; a filter without a page means the list it can narrow.
function applyHash() {
  const h = parseHash();
  for (const name of Object.keys(filters)) filters[name] = h[name] || '';
  filters.q = filters.q.toLowerCase();
  if (!STATUS.some((s) => s.key === filters.status)) filters.status = '';
  view = Object.hasOwn(PAGES, h.view || '') ? h.view : Object.values(filters).some(Boolean) ? 'all' : 'updates';
  closed = false;
  openDep = findItem(h.dep)?.key || h.dep || '';
  cursor = -1;
  $('q').value = filters.q;
}

// go opens a page with only the given filters, as a step the browser's Back button undoes.
function go(to, only) {
  history.pushState(null, '', location.href);
  closed = false;
  view = to;
  for (const name of Object.keys(filters)) filters[name] = only?.[name] || '';
  $('q').value = document.activeElement === $('q') ? $('q').value : filters.q;
  openDep = '';
  cursor = -1;
  render();
  window.scrollTo(0, 0);
}

function setOpen(key) {
  const was = findItem(openDep)?.key;
  const inside = $('drawer').contains(document.activeElement);
  closed = !key;
  openDep = key;
  for (const row of tableRows()) {
    const active = row.dataset.key === key;
    row.classList.toggle('is-open', active);
    row.querySelector('.row-link').setAttribute('aria-expanded', String(active));
  }
  renderDrawer();
  syncHash();
  // Closing from inside the panel hands the focus back to the row it belongs to.
  if (key && innerWidth <= 1050) $('drawer').querySelector('[data-close]')?.focus();
  if (!key && inside) tableRows().find((r) => r.dataset.key === was)?.querySelector('.row-link').focus({ preventScroll: true });
}

function onClick(e) {
  const at = (sel) => e.target.closest(sel);
  if (!at('#theme-menu') || at('[data-theme-set]')) $('theme-menu').open = false;
  let el;
  if ((el = at('[data-theme-set]'))) return setTheme(el.dataset.themeSet);
  if ((el = at('[data-copy]'))) return copy(el.dataset.copy, `Copied ${el.dataset.copy}`);
  if ((el = at('[data-copy-link]'))) return copy(linkURL(el.dataset.copyLink), 'Link copied');
  if ((el = at('[data-view]'))) return go(el.dataset.view, el.dataset.filter && { [el.dataset.filter]: el.dataset.value });
  if (at('[data-export]')) return exportCSV();
  if (at('[data-close]')) return setOpen('');
  if ((el = at('[data-sort]'))) {
    prefs.dir = prefs.sort === el.dataset.sort ? -prefs.dir : 1;
    prefs.sort = el.dataset.sort;
    savePrefs();
    return render();
  }
  if (at('[data-clear]')) {
    for (const name of Object.keys(filters)) filters[name] = '';
    $('q').value = '';
    return render();
  }
  // Selecting a version to copy it by hand is not a click on the row.
  if ((el = at('#page [data-key]')) && !String(getSelection())) return setOpen(openDep === el.dataset.key ? '' : el.dataset.key);
  return undefined;
}

function onKey(e) {
  if (e.key === 'Escape' && $('theme-menu').open) { $('theme-menu').open = false; return; }
  if (e.key === 'Escape' && openDep) { setOpen(''); return; }
  if (e.metaKey || e.ctrlKey || e.altKey || /^(INPUT|SELECT|TEXTAREA)$/.test(e.target.tagName)) return;
  if (e.key === '/') { e.preventDefault(); $('q').focus(); }
  if (e.key === 'r' && canScan()) { e.preventDefault(); triggerScan(); }
  if (e.key === 'j' || e.key === 'k') { e.preventDefault(); moveCursor(e.key === 'j' ? 1 : -1); }
  if (e.key === 'Enter' && !/^(BUTTON|A|SUMMARY)$/.test(e.target.tagName)) enterCursor();
}

// Appearance: theme.js applied the stored choice before the page painted; this keeps the menu in step.
function setTheme(value) {
  const root = document.documentElement;
  if (value === 'system') root.removeAttribute('data-theme');
  else root.setAttribute('data-theme', value);
  try { localStorage.setItem('update-checker-theme', value === 'system' ? '' : value); } catch { /* storage refused */ }
  syncAppearance();
}

async function copy(text, done) {
  try {
    await navigator.clipboard.writeText(text);
    toast('ok', done);
  } catch {
    toast('err', 'Clipboard unavailable');
  }
}

// exportCSV saves the rows the page is about. A cell a spreadsheet would run as a formula is quoted as text: names come from scanned repositories.
function exportCSV() {
  const list = narrowed();
  const cell = (v) => `"${String(v == null ? '' : v).replace(/^[=+\-@\t\r]/, "'$&").replaceAll('"', '""')}"`;
  const rows = [['Dependency', 'Type', 'In use', 'Available', 'Status', 'Outdated since', 'Repositories', 'Files'],
    ...list.map((it) => [it.lead.dependency, typeLabel(it.lead.type), it.lead.current_version, isUpdate(it) ? it.lead.latest_version : '',
      STATUS.find((s) => s.key === it.status).label, it.since, uniq(it.uses.map((u) => u.source)).join(' '), it.uses.map((u) => u.path).filter(Boolean).join(' ')])];
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([rows.map((r) => r.map(cell).join(',')).join('\r\n')], { type: 'text/csv' }));
  a.download = `${view}.csv`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  toast('ok', `Exported ${plural(list.length, 'row')}`);
}

const tableRows = () => [...document.querySelectorAll('#page tr.dep')];

// paintCursor marks the cursor row and scrolls it into view; block is how far the scroll may move.
function paintCursor(block) {
  const rows = tableRows();
  for (const r of rows) r.classList.remove('is-cursor');
  rows[cursor]?.classList.add('is-cursor');
  rows[cursor]?.scrollIntoView({ block });
}

// moveCursor walks the j/k cursor over the visible rows.
function moveCursor(step) {
  cursor = Math.min(tableRows().length - 1, Math.max(0, cursor + step));
  paintCursor('nearest');
}

// revealOpen brings the deep-linked dependency to the middle of the view, cursor on it.
function revealOpen() {
  if (!parseHash().dep) return;
  const key = findItem(openDep)?.key;
  const i = tableRows().findIndex((r) => r.dataset.key === key);
  if (i < 0) return;
  cursor = i;
  paintCursor('center');
}

// enterCursor opens or closes the row the j/k cursor is on.
function enterCursor() {
  const key = tableRows()[cursor]?.dataset.key;
  if (key) setOpen(openDep === key ? '' : key);
}

function showTip(e) {
  const el = e.target.closest?.('[data-tip]');
  const tip = $('tip');
  tip.textContent = el ? el.dataset.tip : '';
  if (!el) return;
  tip.style.setProperty('left', `${Math.min(e.clientX + 12, innerWidth - tip.offsetWidth - 8)}px`);
  tip.style.setProperty('top', `${Math.min(e.clientY + 18, innerHeight - tip.offsetHeight - 8)}px`);
}

// ---------- helpers ----------

// when is a moment in the viewer's own time zone.
function when(iso) {
  const t = new Date(iso);
  return Number.isFinite(t.getTime()) ? t.toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : iso;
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
