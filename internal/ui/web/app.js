'use strict';
// Pannello di RondoBackup. Tutto il testo proveniente dal sistema viene
// inserito con textContent, mai come HTML.

const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
let S = null; // ultimo stato

async function api(method, path, body) {
  const opt = { method, headers: { 'X-RondoBackup': '1' } };
  if (body !== undefined) {
    opt.headers['Content-Type'] = 'application/json';
    opt.body = JSON.stringify(body);
  }
  const r = await fetch(path, opt);
  const ct = r.headers.get('Content-Type') || '';
  const data = ct.includes('json') ? await r.json() : await r.text();
  if (!r.ok) throw new Error((data && data.error) || data || r.statusText);
  return data;
}

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === 'class') e.className = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (v !== undefined && v !== null && v !== false) e.setAttribute(k, v === true ? '' : v);
  }
  for (const c of children.flat()) {
    if (c === null || c === undefined) continue;
    e.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return e;
}

function toast(msg, bad) {
  const t = $('#toast');
  t.textContent = msg;
  t.className = 'toast' + (bad ? ' bad' : '');
  clearTimeout(toast.t);
  toast.t = setTimeout(() => t.classList.add('hidden'), 4500);
}

function busy(btn, fn) {
  return async (ev) => {
    if (ev) ev.preventDefault();
    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = 'Attendere…';
    try { await fn(); } catch (e) { toast(e.message, true); } finally { btn.disabled = false; btn.textContent = label; }
  };
}

const fmtDate = (s) => {
  if (!s || s.startsWith('0001')) return 'mai';
  return new Date(s).toLocaleString('it-IT', { dateStyle: 'short', timeStyle: 'short' });
};
function bytes(n) {
  if (!n) return '0 B';
  const u = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return n.toFixed(i ? 1 : 0) + ' ' + u[i];
}
const DAYS = ['Dom', 'Lun', 'Mar', 'Mer', 'Gio', 'Ven', 'Sab'];
function describeSchedule(s) {
  switch (s.mode) {
    case 'interval': return s.interval_minutes % 60 === 0 ? `ogni ${s.interval_minutes / 60} ore` : `ogni ${s.interval_minutes} minuti`;
    case 'daily': return `ogni giorno alle ${(s.times || []).join(', ')}`;
    case 'weekly': return `${(s.weekdays || []).map((d) => DAYS[d]).join(', ')} alle ${(s.times || []).join(', ')}`;
    default: return 'solo manuale';
  }
}
const STATUS = { ok: ['ok', 'Riuscito'], warning: ['warn', 'Con avvisi'], error: ['bad', 'Errore'], running: ['run', 'In corso'] };

// ---------- navigazione ----------
$$('#nav button').forEach((b) => b.addEventListener('click', () => showTab(b.dataset.tab)));
function showTab(name) {
  $$('#nav button').forEach((b) => b.classList.toggle('active', b.dataset.tab === name));
  $$('.tab').forEach((t) => t.classList.toggle('active', t.id === 'tab-' + name));
  if (name === 'log') loadLog();
  if (name === 'restore') fillRestoreJobs();
}

// ---------- destinazioni: aiuti ----------
const destNames = (ids) => (ids || []).map((id) => (S.destinations.find((d) => d.id === id) || { name: 'destinazione rimossa' }).name).join(', ');
// fillDests riempie un <select> con le destinazioni, tenendo la scelta fatta.
function fillDests(sel, list, value) {
  const cur = value !== undefined ? value : sel.value;
  sel.replaceChildren(...list.map((d) => el('option', { value: d.id }, d.name)));
  if (list.some((d) => d.id === cur)) sel.value = cur;
}

// ---------- stato ----------
async function refresh() {
  try {
    S = await api('GET', '/api/status');
  } catch (e) {
    $('#overall').textContent = 'Disconnesso';
    $('#overall').className = 'pill bad';
    return;
  }
  renderOverall();
  renderHome();
  renderJobsList();
  renderStorage(false);
  renderSys();
  renderVault();
  renderUpdate();
}

function renderUpdate() {
  const u = S.update;
  $('#upd-info').replaceChildren(
    el('span', {}, 'Versione installata'), el('span', { class: 'mono' }, u.current),
    el('span', {}, 'Ultimo controllo'), el('span', {}, fmtDate(u.checked)),
    el('span', {}, 'Disponibile'), el('span', { class: 'mono' }, u.available || 'nessun aggiornamento'));
  $('#upd-notes').textContent = u.available ? (u.notes || '').slice(0, 1500) : '';
  $('#upd-install').classList.toggle('hidden', !u.available);
  $('#upd-install').disabled = u.busy;
  $('#upd-install').textContent = u.busy ? 'Aggiornamento in corso…' : `Installa ${u.available}`;
  $('#upd-error').textContent = u.error || '';
  const b = $('#update-banner');
  b.classList.toggle('hidden', !u.available);
  b.textContent = u.available ? `È disponibile RondoBackup ${u.available}: installalo da Impostazioni.` : '';
}

function renderOverall() {
  const cls = ['ok', 'run', 'bad', 'warn'][S.overall] || 'warn';
  $('#overall').textContent = S.overall_msg;
  $('#overall').className = 'pill ' + cls;
}

function renderHome() {
  const banner = $('#setup-banner');
  banner.classList.toggle('hidden', !S.ready_error);
  banner.textContent = S.ready_error ? 'Da completare: ' + S.ready_error + '. Vai su "Destinazioni".' : '';

  const run = S.run;
  $('#run-card').classList.toggle('hidden', !run);
  if (run) {
    const kinds = { backup: 'Backup', check: 'Verifica integrità', prune: 'Pulizia', restore: 'Ripristino', move: 'Copia dell\'unità cifrata' };
    $('#run-title').textContent = [kinds[run.kind] || run.kind, run.job_name, run.dest].filter(Boolean).join(' · ');
    const p = run.progress || {};
    $('#run-bar').style.width = (p.percent || 0).toFixed(1) + '%';
    $('#run-detail').textContent = (run.kind === 'backup' || run.kind === 'move')
      ? `${(p.percent || 0).toFixed(1)}% · ${p.files_done || 0}/${p.total_files || 0} file · ${bytes(p.bytes_done)} di ${bytes(p.total_bytes)}` + (p.eta_sec ? ` · circa ${Math.ceil(p.eta_sec / 60)} min` : '') + (p.current ? `\n${p.current}` : '')
      : 'Iniziato ' + fmtDate(run.started);
  }

  const box = $('#home-jobs');
  box.replaceChildren();
  $('#home-empty').classList.toggle('hidden', (S.jobs || []).length > 0);
  for (const j of S.jobs || []) {
    const st = j.state || {};
    const [cls, label] = STATUS[st.last_status] || ['', 'Mai eseguito'];
    box.append(el('div', { class: 'card job' },
      el('div', { class: 'row space' }, el('h3', {}, j.name), el('span', { class: 'badge ' + cls }, j.enabled ? label : 'Disattivato')),
      el('div', { class: 'kv small' },
        el('span', {}, 'Ultimo backup riuscito'), el('span', {}, fmtDate(st.last_success)),
        el('span', {}, 'Prossimo'), el('span', {}, j.next_run ? fmtDate(j.next_run) : describeSchedule(j.schedule)),
        el('span', {}, 'Dove salva'), el('span', {}, destNames(j.destinations)),
        el('span', {}, 'Dati aggiunti'), el('span', {}, st.last_snapshot ? bytes(st.last_added_bytes) : '–')),
      st.last_message ? el('p', { class: 'small prewrap ' + (st.last_status === 'error' ? 'error' : 'muted') }, st.last_message) : null,
      el('div', { class: 'row gap' }, el('button', { class: 'small', onclick: (ev) => runJob(j.id, ev.target) }, 'Esegui ora'))));
  }

  const info = $('#repo-info');
  info.replaceChildren(...S.destinations.flatMap((d) => {
    const ds = (S.state.dests || {})[d.id] || {};
    return [el('span', {}, d.name), el('div', {},
      el('div', { class: 'mono' }, `${d.user}@${d.host}:${d.path}`),
      el('div', { class: 'muted small' }, d.initialized
        ? `verifica: ${fmtDate(ds.last_check)}${ds.last_check_status === 'error' ? ' (FALLITA)' : ''} · pulizia: ${fmtDate(ds.last_prune)}`
        : 'da completare'))];
  }));
  if (!S.destinations.length) info.append(el('span', {}, 'Nessuna destinazione'));
}

async function runJob(id, btn) {
  try { await api('POST', `/api/jobs/${id}/run`); toast('Backup avviato'); setTimeout(refresh, 500); } catch (e) { toast(e.message, true); }
}
$('#run-cancel').addEventListener('click', async () => { await api('POST', '/api/cancel'); toast('Interruzione richiesta'); });
$('#btn-check').addEventListener('click', async () => { try { await api('POST', '/api/maintenance/check'); toast('Verifica avviata'); } catch (e) { toast(e.message, true); } });
$('#btn-prune').addEventListener('click', async () => { try { await api('POST', '/api/maintenance/prune'); toast('Pulizia avviata'); } catch (e) { toast(e.message, true); } });

// ---------- lavori ----------
function renderJobsList() {
  if (!$('#job-form').classList.contains('hidden')) return;
  const box = $('#jobs-list');
  box.replaceChildren();
  for (const j of S.jobs || []) {
    box.append(el('div', { class: 'card row space' },
      el('div', {}, el('b', {}, j.name), el('div', { class: 'muted small' }, `${j.paths.length} cartelle · ${describeSchedule(j.schedule)} · ${destNames(j.destinations)}${j.enabled ? '' : ' · disattivato'}`)),
      el('div', { class: 'row gap' },
        el('button', { class: 'secondary small', onclick: () => editJob(j) }, 'Modifica'),
        el('button', { class: 'danger small', onclick: () => deleteJob(j) }, 'Elimina'))));
  }
}

const weekdays = $('#weekdays');
[1, 2, 3, 4, 5, 6, 0].forEach((d) => weekdays.append(el('label', { class: 'check' }, el('input', { type: 'checkbox', name: 'wd', value: d }), DAYS[d])));

let jobPaths = [];
function renderPaths() {
  const ul = $('#job-paths');
  ul.replaceChildren(...jobPaths.map((p, i) => el('li', {}, el('span', { class: 'mono' }, p),
    el('button', { type: 'button', class: 'link', onclick: () => { jobPaths.splice(i, 1); renderPaths(); } }, 'rimuovi'))));
  if (!jobPaths.length) ul.append(el('li', { class: 'muted' }, 'Nessuna cartella selezionata'));
}
$('#job-add-path').addEventListener('click', async () => {
  const p = await pickFolder();
  if (p && !jobPaths.includes(p)) { jobPaths.push(p); renderPaths(); }
});

function updateModeFields() {
  const m = $('#job-form [name=mode]').value;
  $$('.m-interval').forEach((e) => e.classList.toggle('hidden', m !== 'interval'));
  $$('.m-times').forEach((e) => e.classList.toggle('hidden', m !== 'daily' && m !== 'weekly'));
  $$('.m-weekdays').forEach((e) => e.classList.toggle('hidden', m !== 'weekly'));
  $$('.m-auto').forEach((e) => e.classList.toggle('hidden', m === 'manual' || m === 'interval'));
}
$('#job-form [name=mode]').addEventListener('change', updateModeFields);

function editJob(j) {
  const f = $('#job-form');
  j = j || { id: '', name: '', enabled: true, paths: [], excludes: [], exclude_caches: true,
    schedule: { mode: 'daily', times: ['12:30'], catch_up: true },
    retention: { keep_last: 0, keep_daily: 7, keep_weekly: 4, keep_monthly: 12, keep_yearly: 3 }, use_vss: false };
  $('#job-form-title').textContent = j.id ? 'Modifica lavoro' : 'Nuovo lavoro';
  f.id.value = j.id;
  f.name.value = j.name;
  f.enabled.checked = j.enabled;
  jobPaths = [...(j.paths || [])];
  renderPaths();
  const chosen = j.destinations || S.destinations.slice(0, 1).map((d) => d.id);
  $('#job-dests').replaceChildren(...S.destinations.map((d) => {
    const cb = el('input', { type: 'checkbox', name: 'dest', value: d.id });
    cb.checked = chosen.includes(d.id);
    return el('label', { class: 'check' }, cb, d.name + (d.initialized ? '' : ' (da completare)'));
  }));
  f.excludes.value = (j.excludes || []).join('\n');
  f.exclude_caches.checked = !!j.exclude_caches;
  f.exclude_larger_than.value = j.exclude_larger_than || '';
  const s = j.schedule;
  f.mode.value = s.mode;
  const im = s.interval_minutes || 240;
  if (im % 60 === 0) { f.interval_value.value = im / 60; f.interval_unit.value = '60'; } else { f.interval_value.value = im; f.interval_unit.value = '1'; }
  f.times.value = (s.times || []).join(', ');
  $$('[name=wd]', f).forEach((c) => { c.checked = (s.weekdays || []).includes(+c.value); });
  f.catch_up.checked = !!s.catch_up;
  for (const k of ['keep_last', 'keep_daily', 'keep_weekly', 'keep_monthly', 'keep_yearly']) f[k].value = j.retention[k] || 0;
  f.use_vss.checked = !!j.use_vss;
  $('#vss-note').textContent = S.elevated ? 'RondoBackup è avviato come amministratore: VSS disponibile.' : 'Attenzione: VSS funziona solo se RondoBackup è avviato come amministratore. Altrimenti i file aperti vengono saltati e segnalati.';
  $('#job-error').textContent = '';
  updateModeFields();
  $('#jobs-list').classList.add('hidden');
  f.classList.remove('hidden');
  showTab('jobs');
}
$('#job-new').addEventListener('click', () => editJob(null));
$('#job-cancel').addEventListener('click', () => { $('#job-form').classList.add('hidden'); $('#jobs-list').classList.remove('hidden'); renderJobsList(); });

$('#job-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  const mode = f.mode.value;
  const job = {
    id: f.id.value, name: f.name.value.trim(), enabled: f.enabled.checked, paths: jobPaths,
    destinations: $$('[name=dest]', f).filter((c) => c.checked).map((c) => c.value),
    excludes: f.excludes.value.split('\n').map((s) => s.trim()).filter(Boolean),
    exclude_caches: f.exclude_caches.checked, exclude_larger_than: f.exclude_larger_than.value.trim().toUpperCase(),
    schedule: {
      mode,
      interval_minutes: mode === 'interval' ? (+f.interval_value.value) * (+f.interval_unit.value) : 0,
      times: (mode === 'daily' || mode === 'weekly') ? f.times.value.split(',').map((s) => s.trim()).filter(Boolean).map((t) => t.padStart(5, '0')) : [],
      weekdays: mode === 'weekly' ? $$('[name=wd]', f).filter((c) => c.checked).map((c) => +c.value) : [],
      catch_up: f.catch_up.checked,
    },
    retention: Object.fromEntries(['keep_last', 'keep_daily', 'keep_weekly', 'keep_monthly', 'keep_yearly'].map((k) => [k, +f[k].value || 0])),
    use_vss: f.use_vss.checked,
  };
  try {
    await api('POST', '/api/jobs', job);
    toast('Lavoro salvato');
    $('#job-form').classList.add('hidden');
    $('#jobs-list').classList.remove('hidden');
    await refresh();
  } catch (e) { $('#job-error').textContent = e.message; }
});

async function deleteJob(j) {
  if (!window.confirm(`Eliminare il lavoro "${j.name}"? I backup già fatti restano nelle destinazioni.`)) return;
  try { await api('DELETE', `/api/jobs/${j.id}`); await refresh(); } catch (e) { toast(e.message, true); }
}

// ---------- selettore cartelle ----------
function pickFolder(start) {
  return new Promise((resolve) => {
    const modal = $('#picker');
    let current = '';
    async function load(p) {
      try {
        const r = await api('GET', '/api/fs?path=' + encodeURIComponent(p || ''));
        current = r.path;
        $('#picker-path').textContent = r.path || 'Risorse del computer';
        const list = $('#picker-list');
        list.replaceChildren();
        if (r.path) list.append(el('div', { class: 'item dir', onclick: () => load(r.parent) }, '⬑ ..'));
        for (const e of r.entries || []) list.append(el('div', { class: 'item dir', onclick: () => load(e.path) }, '📁 ' + e.name));
        $('#picker-ok').disabled = !r.path;
      } catch (e) { toast(e.message, true); }
    }
    function close(v) {
      modal.classList.add('hidden');
      $('#picker-ok').onclick = null;
      $('#picker-cancel').onclick = null;
      resolve(v);
    }
    $('#picker-ok').onclick = () => close(current);
    $('#picker-cancel').onclick = () => close(null);
    modal.classList.remove('hidden');
    load(start || '');
  });
}

// ---------- destinazioni ----------
let stID = null; // destinazione mostrata, '' se nuova
let probed = '';
const stCur = () => S.destinations.find((d) => d.id === stID);
function renderStorage(force) {
  if (stID === null || (stID && !stCur())) { stID = S.destinations.length ? S.destinations[0].id : ''; force = true; }
  const s = stCur() || {};
  const f = $('#storage-form');
  const list = stID ? S.destinations : [...S.destinations, { id: '', name: 'Nuova destinazione' }];
  if (document.activeElement !== $('#st-dest')) fillDests($('#st-dest'), list, stID);
  $('#st-add').disabled = !stID || S.destinations.length >= S.max_destinations;
  if (force) {
    probed = '';
    f.name.value = s.name || '';
    f.host.value = s.host || '';
    f.port.value = s.port || 22;
    f.user.value = s.user || '';
    f.path.value = s.path || ('rondobackup/' + (S.hostname || 'pc').toLowerCase());
    f.compression.value = s.compression || 'auto';
    f.limit_upload_kib.value = s.limit_upload_kib || 0;
  }
  if (!probed) $('#st-fp').textContent = s.host_key_fingerprint ? 'Confermata: ' + s.host_key_fingerprint : '';
  $('#st-confirm').classList.toggle('hidden', !probed);
  $('#st-pub').textContent = S.public_key || '(verrà generata al primo utilizzo)';
  $('#st-repo-ok').classList.toggle('hidden', !s.initialized);
  for (const b of ['remove', 'probe', 'install', 'test', 'create', 'connect']) $('#st-' + b).disabled = !stID;
}
function showDest(id) { stID = id; $('#st-error').textContent = ''; $('#st-dest').blur(); renderStorage(true); }
$('#st-dest').addEventListener('change', (ev) => showDest(ev.target.value));
$('#st-add').addEventListener('click', () => { showDest(''); $('#storage-form').name.focus(); });
$('#st-remove').addEventListener('click', async () => {
  if (!window.confirm(`Togliere la destinazione "${stCur().name}" da questo PC? I backup sul server restano, ma per rileggerli servirà il suo kit di recupero.`)) return;
  try { await api('DELETE', '/api/storage/' + stID); stID = null; await refresh(); } catch (e) { $('#st-error').textContent = e.message; }
});

$('#storage-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  try {
    const r = await api('POST', '/api/storage', { id: stID, name: f.name.value, host: f.host.value, port: +f.port.value, user: f.user.value, path: f.path.value,
      compression: f.compression.value, limit_upload_kib: +f.limit_upload_kib.value || 0 });
    stID = r.id;
    toast('Destinazione salvata');
    $('#st-error').textContent = '';
    await refresh();
  } catch (e) { $('#st-error').textContent = e.message; }
});

$('#st-probe').addEventListener('click', busy($('#st-probe'), async () => {
  const id = stID;
  const r = await api('POST', `/api/storage/${id}/probe`);
  if (id !== stID) return;
  probed = r.fingerprint;
  $('#st-fp').textContent = probed;
  $('#st-confirm').classList.remove('hidden');
}));
$('#st-confirm').addEventListener('click', busy($('#st-confirm'), async () => {
  await api('POST', `/api/storage/${stID}/confirm`, { fingerprint: probed });
  probed = '';
  toast('Impronta del server confermata');
  await refresh();
}));
$('#st-install').addEventListener('click', busy($('#st-install'), async () => {
  const pw = $('#st-pw').value;
  if (!pw) throw new Error('Inserisci la password dell\'utente sul server');
  await api('POST', `/api/storage/${stID}/install`, { password: pw });
  $('#st-pw').value = '';
  toast('Chiave installata, accesso con chiave verificato');
  await refresh();
}));
$('#st-test').addEventListener('click', busy($('#st-test'), async () => {
  await api('POST', `/api/storage/${stID}/test`);
  toast('Accesso con chiave riuscito');
}));
$('#st-create').addEventListener('click', busy($('#st-create'), async () => {
  const r = await api('POST', `/api/repo/${stID}/create`);
  showKit(r.kit);
  await refresh();
}));
$('#st-connect').addEventListener('click', busy($('#st-connect'), async () => {
  await api('POST', `/api/repo/${stID}/connect`, { password: $('#st-existing').value });
  $('#st-existing').value = '';
  toast('Repository collegato');
  await refresh();
}));

let kitIsVault = false;
function showKit(text, isVault) {
  kitIsVault = !!isVault || text.includes('UNITÀ CIFRATA');
  $('#kit-text').textContent = text;
  $('#kit-dialog').classList.remove('hidden');
}
async function downloadKit() {
  const text = kitIsVault && !$('#kit-dialog').classList.contains('hidden') ? $('#kit-text').textContent : await api('GET', `/api/repo/${stID}/kit`);
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
  const a = el('a', { href: url, download: kitIsVault ? 'RondoBackup-kit-unita-cifrata.txt' : 'RondoBackup-kit-di-recupero.txt' });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
$('#kit-download').addEventListener('click', () => downloadKit().catch((e) => toast(e.message, true)));
$('#kit-close').addEventListener('click', () => { $('#kit-dialog').classList.add('hidden'); $('#kit-text').textContent = ''; });
$('#st-kit').addEventListener('click', (ev) => { ev.preventDefault(); kitIsVault = false; downloadKit().catch((e) => toast(e.message, true)); });

// ---------- ripristino ----------
function fillRestoreJobs() {
  fillDests($('#rs-dest'), S.destinations.filter((d) => d.initialized));
  const sel = $('#rs-job');
  const cur = sel.value;
  sel.replaceChildren(el('option', { value: '' }, 'Tutti'), ...(S.jobs || []).map((j) => el('option', { value: j.id }, j.name)));
  sel.value = cur;
}
let rsSnap = null;
let rsDest = '';
let rsDir = '';
let rsSelected = new Set();
$('#rs-load').addEventListener('click', busy($('#rs-load'), async () => {
  rsDest = $('#rs-dest').value;
  $('#rs-browser').classList.add('hidden');
  const snaps = await api('GET', `/api/snapshots?dest=${encodeURIComponent(rsDest)}&job=` + encodeURIComponent($('#rs-job').value));
  const box = $('#rs-snaps');
  box.replaceChildren();
  if (!snaps.length) box.append(el('p', { class: 'muted' }, 'Nessuna versione trovata.'));
  for (const s of snaps) {
    const job = (S.jobs || []).find((j) => (s.tags || []).includes('job:' + j.id));
    box.append(el('div', { class: 'item', onclick: () => openSnap(s) },
      el('b', {}, fmtDate(s.time)), ' · ', job ? job.name : (s.paths || []).join(', '), ' · ', el('span', { class: 'mono muted' }, s.short_id),
      s.summary ? el('span', { class: 'muted' }, ` · ${s.summary.total_files_processed} file, ${bytes(s.summary.total_bytes_processed)}`) : null));
  }
}));

function openSnap(s) {
  rsSnap = s;
  rsSelected = new Set();
  $('#rs-title').textContent = 'Versione del ' + fmtDate(s.time);
  $('#rs-browser').classList.remove('hidden');
  $('#rs-error').textContent = '';
  browseSnap('');
}
async function browseSnap(dir) {
  try {
    const nodes = await api('GET', `/api/ls?dest=${encodeURIComponent(rsDest)}&snap=${rsSnap.id}&dir=${encodeURIComponent(dir)}`);
    rsDir = dir;
    $('#rs-crumbs').textContent = dir || '/';
    const box = $('#rs-files');
    box.replaceChildren();
    if (dir) box.append(el('div', { class: 'item dir', onclick: () => browseSnap(dir.replace(/\/[^/]*$/, '')) }, '⬑ ..'));
    for (const n of nodes) {
      const cb = el('input', { type: 'checkbox', onclick: (ev) => ev.stopPropagation(), onchange: (ev) => { ev.target.checked ? rsSelected.add(n.path) : rsSelected.delete(n.path); } });
      cb.checked = rsSelected.has(n.path);
      box.append(el('div', { class: 'item' + (n.type === 'dir' ? ' dir' : ''), onclick: () => { if (n.type === 'dir') browseSnap(n.path); } },
        cb, (n.type === 'dir' ? ' 📁 ' : ' 📄 ') + n.name, n.type !== 'dir' ? el('span', { class: 'muted small' }, ' ' + bytes(n.size)) : null));
    }
  } catch (e) { $('#rs-error').textContent = e.message; }
}
$('#rs-pick-target').addEventListener('click', async () => { const p = await pickFolder(); if (p) $('#rs-target').value = p; });
async function doRestore(includes) {
  const target = $('#rs-target').value.trim();
  if (!target) throw new Error('Scegli la cartella in cui ripristinare');
  await api('POST', '/api/restore', { dest: rsDest, snapshot: rsSnap.id, target, includes });
  toast('Ripristino avviato: l\'avanzamento è in Panoramica e nel Registro');
}
$('#rs-go').addEventListener('click', busy($('#rs-go'), async () => {
  if (!rsSelected.size) throw new Error('Seleziona almeno un file o una cartella');
  await doRestore([...rsSelected]);
}));
$('#rs-go-all').addEventListener('click', busy($('#rs-go-all'), () => doRestore([])));

// ---------- email ----------
let mailFilled = false;
function fillMail() {
  const m = S.smtp;
  const f = $('#mail-form');
  f.enabled.checked = m.enabled;
  f.host.value = m.host || '';
  f.port.value = m.port || 587;
  f.security.value = m.security || 'starttls';
  f.username.value = m.username || '';
  f.password.placeholder = S.smtp_has_password ? '(invariata)' : '';
  f.from.value = m.from || '';
  f.to.value = (m.to || []).join(', ');
  f.on_warning.checked = m.on_warning;
  f.on_success.checked = m.on_success;
  mailFilled = true;
}
$('#mail-form [name=security]').addEventListener('change', (ev) => { $('#mail-form').port.value = ev.target.value === 'tls' ? 465 : 587; });
$('#mail-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  try {
    await api('POST', '/api/smtp', {
      enabled: f.enabled.checked, host: f.host.value.trim(), port: +f.port.value, security: f.security.value,
      username: f.username.value.trim(), password: f.password.value, from: f.from.value.trim(),
      to: f.to.value.split(',').map((s) => s.trim()).filter(Boolean), on_warning: f.on_warning.checked, on_success: f.on_success.checked,
    });
    f.password.value = '';
    $('#mail-error').textContent = '';
    toast('Impostazioni email salvate');
    await refresh();
    fillMail();
  } catch (e) { $('#mail-error').textContent = e.message; }
});
$('#mail-test').addEventListener('click', busy($('#mail-test'), async () => {
  await api('POST', '/api/smtp/test');
  toast('Email di prova inviata');
}));

// ---------- impostazioni ----------
function fillSettings() {
  const f = $('#settings-form');
  f.autostart.checked = S.autostart;
  f.autostart_admin.checked = S.autostart_admin;
  $('#admin-note').textContent = S.elevated ? '' : 'Per attivare o disattivare l\'avvio come amministratore usa prima "Riavvia come amministratore" qui sotto.';
  $('#relaunch-admin').classList.toggle('hidden', S.elevated);
  f.prune_every_days.value = S.maintenance.prune_every_days;
  f.check_every_days.value = S.maintenance.check_every_days;
  f.check_read_data_percent.value = S.maintenance.check_read_data_percent;
}
$('#settings-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  try {
    await api('POST', '/api/settings', { autostart: f.autostart.checked, autostart_admin: f.autostart_admin.checked, maintenance: {
      prune_every_days: +f.prune_every_days.value, check_every_days: +f.check_every_days.value, check_read_data_percent: +f.check_read_data_percent.value } });
    toast('Impostazioni salvate');
    $('#settings-error').textContent = '';
  } catch (e) { $('#settings-error').textContent = e.message; }
});
function renderSys() {
  $('#sys-info').replaceChildren(
    el('span', {}, 'PC'), el('span', {}, S.hostname),
    el('span', {}, 'Amministratore'), el('span', {}, S.elevated ? 'sì (VSS disponibile)' : 'no (VSS non disponibile)'),
    el('span', {}, 'restic'), el('span', { class: 'mono' }, S.restic || 'NON TROVATO'),
    el('span', {}, 'OpenSSH'), el('span', { class: 'mono' }, S.ssh || 'NON TROVATO'),
    el('span', {}, 'Dati app'), el('span', { class: 'mono' }, S.data_dir));
}
$('#relaunch-admin').addEventListener('click', async () => {
  try { await api('POST', '/api/relaunch-admin'); toast('Conferma la richiesta di Windows: RondoBackup si riavvia e riapre il pannello'); } catch (e) { toast(e.message, true); }
});
$('#upd-check').addEventListener('click', busy($('#upd-check'), async () => {
  const u = await api('POST', '/api/update/check');
  toast(u.available ? `Disponibile ${u.available}` : 'Hai già l\'ultima versione');
  await refresh();
}));
$('#upd-install').addEventListener('click', async () => {
  if (!window.confirm('Installare l\'aggiornamento? RondoBackup chiude l\'unità cifrata, si aggiorna e si riavvia.')) return;
  try { await api('POST', '/api/update/install'); toast('Download e verifica in corso: l\'app si riavvierà da sola'); } catch (e) { toast(e.message, true); }
});
$('#open-data').addEventListener('click', () => api('POST', '/api/open-folder', { which: 'data' }).catch((e) => toast(e.message, true)));

// ---------- registro ----------
async function loadLog() {
  try {
    const t = await api('GET', '/api/log');
    const pre = $('#log-text');
    pre.textContent = t;
    pre.scrollTop = pre.scrollHeight;
  } catch (e) { $('#log-text').textContent = e.message; }
}
$('#log-refresh').addEventListener('click', loadLog);

// ---------- unità cifrata ----------
function renderVault() {
  const v = S.vault;
  const vc = S.vault_config;
  const homeCard = $('#home-vault');
  homeCard.classList.toggle('hidden', !(v.configured && !v.mounted && !v.busy));
  $('#v-create').classList.toggle('hidden', v.configured);
  $('#v-manage').classList.toggle('hidden', !v.configured);
  $('#v-unlock').classList.toggle('hidden', !v.configured || v.mounted || !!v.busy);
  $('#v-status').classList.toggle('hidden', !v.configured);
  if (document.activeElement !== $('#v-create').destination) fillDests($('#v-create').destination, S.destinations);
  if (!v.configured) {
    const f = $('#v-create');
    if (!f.path.value) f.path.value = 'rondovault/' + (S.hostname || 'pc').toLowerCase();
    return;
  }
  const state = v.busy === 'mounting' ? ['run', 'Montaggio…'] : v.busy === 'unmounting' ? ['run', `Caricamento e smontaggio… (${v.pending} file in attesa)`] : v.busy === 'moving' ? ['run', 'Copia sulla nuova destinazione…'] : v.mounted ? ['ok', 'Sbloccata'] : ['warn', 'Bloccata'];
  $('#v-title').textContent = `Unità ${vc.drive}:`;
  const sf = $('#v-settings-form');
  if (!sf.dataset.filled) { fillDests(sf.destination, S.destinations, vc.destination); sf.path.value = vc.path; sf.drive.value = vc.drive; sf.cache_max_size.value = vc.cache_max_size; sf.dataset.filled = '1'; }
  $('#v-badge').textContent = state[1];
  $('#v-badge').className = 'badge ' + state[0];
  $('#v-info').replaceChildren(
    el('span', {}, 'Destinazione'), el('span', {}, v.destination),
    el('span', {}, 'Cartella remota'), el('span', { class: 'mono' }, vc.path),
    el('span', {}, 'Cache locale massima'), el('span', {}, vc.cache_max_size),
    el('span', {}, 'Tentativi errati'), el('span', {}, String(v.fails) + (v.locked_until && !v.locked_until.startsWith('0001') && new Date(v.locked_until) > new Date() ? ` · bloccato fino alle ${new Date(v.locked_until).toLocaleTimeString('it-IT')}` : '')),
    el('span', {}, 'rclone'), el('span', { class: 'mono' }, v.rclone || 'NON TROVATO'));
  $('#v-open').disabled = !v.mounted;
  $('#v-lock').disabled = !v.mounted || !!v.busy;
  $('#v-error').textContent = v.error || '';
}
$('#home-vault-go').addEventListener('click', () => showTab('vault'));
$('#v-create').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  if (f.code.value !== f.code2.value) { $('#v-create-error').textContent = 'I due codici non coincidono'; return; }
  const btn = $('button[type=submit]', f);
  btn.disabled = true;
  try {
    const r = await api('POST', '/api/vault/create', { destination: f.destination.value, path: f.path.value, drive: f.drive.value, cache_max_size: f.cache_max_size.value, code: f.code.value });
    f.code.value = ''; f.code2.value = '';
    $('#v-create-error').textContent = '';
    showKit(r.kit);
    await refresh();
  } catch (e) { $('#v-create-error').textContent = e.message; } finally { btn.disabled = false; }
});
$('#v-unlock-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  const btn = $('button', f);
  btn.disabled = true;
  btn.textContent = 'Verifica…';
  try {
    await api('POST', '/api/vault/unlock', { code: f.code.value });
    $('#v-unlock-error').textContent = '';
    toast('Codice corretto: montaggio in corso');
    await refresh();
  } catch (e) { $('#v-unlock-error').textContent = e.message; } finally { f.code.value = ''; btn.disabled = false; btn.textContent = 'Sblocca unità'; }
});
$('#v-lock').addEventListener('click', async () => { await api('POST', '/api/vault/lock'); toast('Caricamento delle modifiche e smontaggio in corso'); refresh(); });
$('#v-open').addEventListener('click', () => api('POST', '/api/vault/open').catch((e) => toast(e.message, true)));
$('#v-change-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  if (f.new.value !== f.new2.value) { toast('I nuovi codici non coincidono', true); return; }
  try { await api('POST', '/api/vault/change-code', { old: f.old.value, new: f.new.value }); toast('Codice cambiato'); f.reset(); } catch (e) { toast(e.message, true); }
});
$('#v-settings-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  try { await api('POST', '/api/vault/settings', { destination: f.destination.value, path: f.path.value, drive: f.drive.value, cache_max_size: f.cache_max_size.value, code: f.code.value, copy_files: f.copy_files.checked }); f.code.value = ''; delete f.dataset.filled; toast('Impostazioni dell\'unità salvate'); refresh(); } catch (e) { toast(e.message, true); }
});
$('#v-kit-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  try { const r = await api('POST', '/api/vault/kit', { code: f.code.value }); f.reset(); showKit(r.kit, true); } catch (e) { toast(e.message, true); }
});
$('#v-forget-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const f = ev.target;
  if (!window.confirm('Scollegare l\'unità da questo PC? Servirà il kit di recupero per riaprirla.')) return;
  try { await api('POST', '/api/vault/forget', { code: f.code.value }); f.reset(); toast('Unità scollegata'); refresh(); } catch (e) { toast(e.message, true); }
});

// ---------- avvio ----------
(async () => {
  await refresh();
  if (S) { fillMail(); fillSettings(); if (S.ready_error) showTab('storage'); }
  const h = location.hash.slice(1);
  if (h && h !== 'vault' && document.getElementById('tab-' + h)) showTab(h);
  if (location.hash === '#vault') { showTab('vault'); const c = $('#v-unlock-form [name=code]'); if (c) c.focus(); }
  setInterval(refresh, 2000);
})();
