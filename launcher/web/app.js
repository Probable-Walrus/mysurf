import * as L from './logic.js';
import * as V from './view.js';
import { connect } from './api.js';
import { viewer } from './viewer.js';

const $ = id => document.getElementById(id);
const root = document.documentElement;
const ui = L.newUI();
let maps = [], byName = new Map(), state = null;

/* ---------- theme: light and dark differ in shape as well as colour, so CSS needs to know which one is showing ---------- */
const night = matchMedia('(prefers-color-scheme: dark)');
let chosen = null;
try { chosen = localStorage.getItem('theme'); } catch { /* storage is blocked: follow Windows */ }
function theme() {
  const mode = L.themeMode(chosen, night.matches), text = `Switch to ${mode === 'dark' ? 'light' : 'dark'} mode`;
  root.dataset.mode = mode;
  $('theme').title = text; $('theme').setAttribute('aria-label', text);
}
theme(); night.addEventListener('change', () => { theme(); render(); });
addEventListener('storage', e => { if (e.key === 'theme') { chosen = e.newValue; theme(); render(); } });

/* ---------- drawing: a region is only replaced when its HTML changed, and keyboard focus stays where it was ---------- */
const drawn = {};
let drawing = false;
function put(id, html) {
  const e = $(id);
  if (drawn[id] === html) return;
  const a = document.activeElement, keep = e.contains(a) ? a.id : '', caret = keep && a.matches('input:not([type=checkbox]),textarea') ? [a.selectionStart, a.selectionEnd] : null;
  const scrolled = [...e.querySelectorAll('.store')].map(x => x.scrollTop);
  drawing = true;
  e.innerHTML = html; drawn[id] = html;
  e.querySelectorAll('.store').forEach((x, i) => { x.scrollTop = scrolled[i] || 0; });
  if (keep && $(keep)) { $(keep).focus({ preventScroll: true }); if (caret) $(keep).setSelectionRange(...caret); }
  drawing = false;
}
// Replacing a button between mouse down and mouse up would lose the click, for example on Cancel while progress arrives.
// So nothing is redrawn while one is held.
let held = false, waiting = false;
document.addEventListener('pointerdown', e => { held = !!e.target.closest('button,label,select'); });
document.addEventListener('click', () => { held = false; }, true);
const release = () => { if (held) setTimeout(() => { held = false; if (waiting) render(); }); };
for (const e of ['pointerup', 'pointercancel']) document.addEventListener(e, release);
addEventListener('blur', release);

let listed = [], lastQuery = '';
function render() {
  if (!state || !maps.length) return;
  waiting = held;
  if (held) return;
  listed = L.filterMaps(maps, state, ui);
  const m = byName.get(ui.sel);
  put('ghost', V.ghost(ui.q, L.completion(ui.q, listed)));
  put('tabs', V.tabs(ui)); put('filters', V.filters(ui)); put('count', L.plural(listed.length, 'map'));
  put('wall', V.gallery(listed, state, ui));
  if (lastQuery !== ui.q) { lastQuery = ui.q; $('wall').scrollTop = 0; }
  put('picture', V.widePicture(m)); put('glow', V.smallPicture(m));
  put('info', V.mapInfo(m, state)); put('launch', V.launchArea(state, ui)); put('mine', V.mine(m, state)); put('srv', V.serverLine(state, ui));
  if (ui.panel === 'map' && !L.isCustom(m)) ui.panel = '';
  put('settings', ui.panel === 'map' ? V.mapPanel(m, state, ui) : ui.panel ? V.settingsPanel(state, ui, maps) : ''); $('settings').hidden = !ui.panel;
  const gear = $('gear'), update = V.hasUpdate(state);
  gear.classList.toggle('hasnew', update); gear.title = update ? 'Settings (update available)' : 'Settings'; gear.setAttribute('aria-label', gear.title);
  const fresh = state.newRuns.includes(ui.sel), button = $('analytics');
  button.classList.toggle('hasnew', fresh); button.title = fresh ? 'New run' : ''; button.setAttribute('aria-label', fresh ? 'Analytics (new run)' : 'Analytics');
  const over = state.removed ? V.removedNotice(state) : ui.lost ? V.lostNotice() : ui.uninstall ? V.uninstallAsk(ui) : ui.wizard ? V.wizard(state, ui) : '';
  put('overlay', over); $('overlay').hidden = !over; $('runs').inert = $('settings').inert = !!over; $('app').inert = !!over || !!ui.analytics;
  analytics.render();
  put('toast', ui.notice ? `<span>${V.esc(ui.notice)}</span>${V.btn('okay', 'OK', { c: 'quiet' })}` : ''); $('toast').hidden = !ui.notice;
}
const focus = id => setTimeout(() => $(id)?.focus());
const show = () => requestAnimationFrame(() => document.querySelector('.card[data-sel="1"]')?.scrollIntoView({ block: 'nearest' }));
function select(name) {
  if (!name) return;
  ui.sel = name;
  ui.limit = Math.max(ui.limit, L.filterMaps(maps, state, ui).findIndex(m => m.name === name) + 20);
}

/* ---------- requests ---------- */
const api = connect({
  token: document.querySelector('meta[name=surf-token]').content,
  onState(s) {
    state = s;
    if (list !== s.list) { list = s.list; loadMaps(); }
    if (ui.analytics && s.newRuns.includes(ui.analytics)) { seen(ui.analytics); analytics.refresh(); }
    else if (ui.analytics && s.best[ui.analytics] !== bestThere) analytics.refresh();
    bestThere = s.best[ui.analytics];
    render();
  },
  onLost(lost) { ui.lost = lost; render(); },
});
const post = (path, body) => api.post(path, body).catch(e => { ui.notice = e.message; render(); });
let seenAt = 0, seenMap = '';
const seen = map => { if (map === seenMap && Date.now() - seenAt < 3000) return; seenMap = map; seenAt = Date.now(); post('seen', { map }); };

// The map list changes when a map is imported or removed, and when one gets its first zones. One request after another, so the newest wins.
let list = null, loading = Promise.resolve();
const loadMaps = () => loading = loading.then(async () => {
  const first = !maps.length;
  try { maps = await api.maps(); } catch (e) { list = null; if (first) $('wall').textContent = e.message; return; }
  byName = new Map(maps.map(m => [m.name, m]));
  if (first) begin(); else if (!byName.has(ui.sel)) ui.sel = L.firstSelection(maps, state);
  render();
});

function begin() {
  ui.sel = L.firstSelection(maps, state);
  if (!state.setup.done) openSetup(state.setup.installing || state.setup.error ? 4 : 1, false); else follow();
}

// Saves go one after another, each starting from what the app last accepted, so two quick changes can't undo each other.
let saving = Promise.resolve();
const save = changes => saving = saving.then(async () => {
  const keys = Object.keys(changes);
  try {
    await api.post('settings', { ...state.settings, ...changes });
    for (const k of keys) { delete ui.draft[k]; delete ui.fieldErrors[k]; }
  } catch (e) {
    for (const k of keys) if (e.fields?.[k]) ui.fieldErrors[k] = e.fields[k];
    if (!keys.some(k => e.fields?.[k])) ui.notice = e.message;
  }
  render();
});
function commit(k) {
  if (ui.draft[k] === undefined) return;
  const text = ui.draft[k], value = k === 'extraCommands' ? text : L.wholeNumber(text);
  if (value === null) { ui.fieldErrors[k] = 'Enter a whole number.'; render(); } else if (value === state.settings[k]) { delete ui.draft[k]; delete ui.fieldErrors[k]; render(); } else save({ [k]: value });
}

/* ---------- setup ---------- */
function openSetup(step, rerun) {
  Object.assign(ui, { wizard: step, rerun, panel: '', gameDir: state.setup.gameDir, serverDir: state.setup.serverDir || state.setup.recommendedServerDir, folder: {} });
  check('game'); check('server');
  focus('next');
}
const checks = { game: 0, server: 0 };
async function check(kind) {
  const mineNow = ++checks[kind];
  ui.folder[kind] = null; render();
  let answer;
  try { answer = await api.checkFolder(kind, ui[kind + 'Dir']); } catch (e) { answer = { ok: false, message: e.message }; }
  if (mineNow === checks[kind]) { ui.folder[kind] = answer; render(); }
}
const typing = { game: 0, server: 0 };
function setPath(kind, path, delay = 0) {
  ui[kind + 'Dir'] = path; ui.folder[kind] = null; checks[kind]++;
  clearTimeout(typing[kind]); typing[kind] = setTimeout(() => check(kind), delay);
}

let copiedTimer;
async function copy(what, text) {
  try { await navigator.clipboard.writeText(await text); ui.copied = what; clearTimeout(copiedTimer); copiedTimer = setTimeout(() => { ui.copied = ''; render(); }, 4000); } catch { ui.notice = what === 'connect' ? `Your browser blocked copying. Type this in the game's console: ${state.server?.connect}` : 'Your browser blocked copying.'; }
  render();
}

/* ---------- analytics: a page of its own at #analytics/surf_name, so the browser's Back returns to the maps ---------- */
const analytics = viewer({
  element: $('runs'), api, mode: () => root.dataset.mode, saving: () => state.settings.saveRuns, bonuses: name => byName.get(name)?.bonuses || 0,
  close: () => { if (history.state?.fromMaps) history.back(); else { history.replaceState(null, '', location.pathname); follow(); } },
});
let bestThere;
function follow() {
  if (location.hash === '#uninstall') { ui.uninstall = true; history.replaceState(null, '', location.pathname); } // from Windows' list of installed apps
  const asked = location.hash.match(/^#analytics\/([\w.-]+)$/)?.[1], name = byName.has(asked) && state.setup.done ? asked : '';
  if (name === ui.analytics) return;
  if (ui.analytics) { analytics.close(); focus('analytics'); }
  ui.analytics = name;
  if (name) { select(name); ui.panel = ''; bestThere = state.best[name]; if (state.newRuns.includes(name)) seen(name); analytics.open(name); }
  render();
}
addEventListener('popstate', follow);

/* ---------- an imported map's own settings ---------- */
let opener = '';
const setPicture = (map, blob) => api.picture(map, blob).catch(e => { ui.notice = e.message; render(); });
function choosePicture(map) {
  const input = Object.assign(document.createElement('input'), { type: 'file', accept: 'image/*' });
  input.onchange = async () => {
    try {
      const image = await createImageBitmap(input.files[0]), scale = Math.min(1, 1600 / image.width, 1600 / image.height);
      const c = Object.assign(document.createElement('canvas'), { width: Math.max(1, Math.round(image.width * scale)), height: Math.max(1, Math.round(image.height * scale)) });
      c.getContext('2d').drawImage(image, 0, 0, c.width, c.height);
      const blob = await new Promise(done => c.toBlob(done, 'image/jpeg', 0.86));
      await setPicture(map, blob);
    } catch { ui.notice = 'That file isn\'t a picture this browser can read.'; render(); }
  };
  input.click();
}
const setOwn = changes => { const m = byName.get(ui.sel); return api.post('properties', { map: m.name, tier: m.tier, maxVelocity: m.maxVelocity, ...changes }); };
async function commitVelocity() {
  if (ui.velocity === null) return;
  const text = ui.velocity.trim(), value = text ? L.wholeNumber(text) : 0;
  if (value === null) { ui.wrong = 'Enter a whole number.'; render(); return; }
  try { await setOwn({ maxVelocity: value }); await loadMaps(); ui.velocity = null; ui.wrong = ''; } catch (e) { ui.wrong = e.message; }
  render();
}

/* ---------- what buttons do; the name is the button's data-act ---------- */
const flip = (list, v) => list.includes(v) ? list.filter(x => x !== v) : [...list, v];
const ACT = {
  select, tier: v => { ui.tiers = flip(ui.tiers, +v); ui.limit = L.PAGE; }, tab: v => { ui.tab = v; ui.limit = L.PAGE; },
  clear: () => { Object.assign(ui, L.noFilters()); $('q').value = ''; focus('q'); },
  random: () => { select(L.pickRandom(listed, ui.sel)); show(); },
  favorite: v => post('favorite', { map: v, on: !state.favorites.includes(v) }),
  completed: v => post('completed', { map: v, on: !state.completed.includes(v) }),
  launch: v => { ui.notice = ''; post('launch', { map: v }); },
  cancel: () => post('cancel'), dismiss: () => post('dismiss'), stop: () => post('stop'), restart: () => post('restart'),
  remove: v => {
    if (L.isCustom(byName.get(v)) && ui.removing !== v) { ui.removing = v; focus('keep'); return; }
    ui.removing = '';
    return post('remove', { map: v });
  },
  keep: () => { const v = ui.removing; ui.removing = ''; focus('remove-' + v); },
  import: async () => {
    try {
      const path = await api.browse('map');
      if (!path) return;
      const name = await api.importMap(path);
      await loadMaps();
      if (byName.has(name)) select(name);
      ui.notice = `${name} is in your list.`;
    } catch (e) { ui.notice = e.message; }
  },
  'plugins/update': () => post('plugins/update'), 'plugins/undo': () => post('plugins/undo'),
  copy: () => copy('connect', state.server.connect), diagnostics: () => copy('diagnostics', api.diagnostics()),
  analytics: () => { history.pushState({ fromMaps: true }, '', '#analytics/' + ui.sel); follow(); },
  ...analytics.actions,
  settings: () => { const was = ui.panel; ui.panel = was ? '' : 'general'; ui.removing = ui.wrong = ''; ui.velocity = null; focus(!was ? 'closeset' : was === 'map' ? opener : 'gear'); },
  mapsettings: (v, id) => { opener = id; select(v); Object.assign(ui, { panel: 'map', removing: '', velocity: null, wrong: '' }); focus('closeset'); },
  picture: () => choosePicture(ui.sel), nopicture: () => setPicture(ui.sel, null),
  panel: v => { ui.panel = v; },
  uninstall: () => { ui.uninstall = true; focus('stay'); }, stay: () => { ui.uninstall = false; focus('uninstall'); },
  goodbye: async () => { ui.leaving = true; render(); try { await api.post('uninstall'); } catch (e) { ui.leaving = false; ui.notice = e.message; } },
  reset: () => { ui.draft = {}; ui.fieldErrors = {}; save({ ...state.recommended }); },
  setup: () => openSetup(1, true), closesetup: () => { ui.wizard = 0; ui.rerun = false; focus('q'); },
  step: async v => {
    await saving;
    if (+v > ui.wizard && ui.wizard === 3 && Object.keys(ui.fieldErrors).length) return;
    ui.wizard = +v; focus('next');
  },
  browse: async kind => { try { const p = await api.browse(kind); if (p) setPath(kind, p); } catch (e) { ui.notice = e.message; } },
  recommended: () => setPath('server', state.setup.recommendedServerDir),
  install: async () => { await api.post('setup/install', { gameDir: ui.gameDir, serverDir: ui.serverDir }).then(() => { ui.rerun = false; }, e => { ui.notice = e.message; }); },
  theme: () => { chosen = root.dataset.mode === 'dark' ? 'light' : 'dark'; try { localStorage.setItem('theme', chosen); } catch { /* lasts until the page closes */ } theme(); },
  okay: () => { ui.notice = ''; },
};
// A click beside the settings only closes them, so it can't launch something by accident. Selecting text from inside to outside doesn't.
let beside = false, closedAt = 0;
document.addEventListener('pointerdown', e => { beside = !!ui.panel && !e.target.closest('#settings,#toast'); }, true);
document.addEventListener('click', async e => {
  if (beside) { beside = false; if (ui.panel) { closedAt = e.timeStamp; ACT.settings(); render(); } return; }
  const b = e.target.closest('[data-act]');
  if (!b || b.disabled || b.matches('.trash') && e.detail > 1) return; // a double-click there would ask and answer at once
  const r = ACT[b.dataset.act](b.dataset.v, b.id);
  render();
  if (r) { await r; render(); }
});
document.addEventListener('dblclick', e => { const h = e.target.closest('.hit'); if (h && e.timeStamp - closedAt > 600 && !L.isBusy(state)) ACT.launch(h.dataset.v); });

document.addEventListener('input', e => {
  const t = e.target, d = t.dataset;
  if (t.id === 'q') { ui.q = t.value; ui.limit = L.PAGE; const first = ui.q && state && L.filterMaps(maps, state, ui)[0]; if (first) ui.sel = first.name; }
  else if (d.filter) { ui[d.filter] = t.value; ui.limit = L.PAGE; }
  else if (d.path) setPath(d.path, t.value, 300);
  else if (d.own === 'tier') setOwn({ tier: +t.value }).catch(e => { ui.notice = e.message; render(); });
  else if (d.own) { ui.velocity = t.value; ui.wrong = ''; }
  else if (d.check) ui[d.check] = t.checked;
  else if (d.set && t.type === 'checkbox') save({ [d.set]: t.checked });
  else if (d.set && t.matches('select')) save({ [d.set]: Number(t.value) });
  else if (d.set) { ui.draft[d.set] = t.value; delete ui.fieldErrors[d.set]; }
  else return;
  render();
});
// Typed settings are saved when you leave the field or press Enter, not on every key.
document.addEventListener('focusout', e => { if (drawing) return; if (e.target.dataset?.set) commit(e.target.dataset.set); else if (e.target.dataset?.own === 'velocity') commitVelocity(); });

document.addEventListener('keydown', e => {
  const t = e.target;
  if (e.key === 'Enter' && t.dataset.set && t.matches('input:not([type=checkbox])')) { commit(t.dataset.set); return; }
  if (e.key === 'Enter' && t.dataset.own === 'velocity') { commitVelocity(); return; }
  if (!state || ui.wizard || ui.lost) return;
  if (ui.analytics) { analytics.key(e); return; }
  if (e.key === 'Escape') { if (ui.panel) { if (t.dataset.set) commit(t.dataset.set); else if (t.dataset.own === 'velocity') commitVelocity(); ACT.settings(); render(); } return; }
  const inSearch = t.id === 'q';
  if (e.key === '/' && !t.matches('input,textarea')) { e.preventDefault(); $('q').focus(); return; }
  if (e.key === 'Tab' && inSearch && !e.shiftKey && L.completion(ui.q, listed)) {
    e.preventDefault(); select(listed[0].name); ui.q = $('q').value = listed[0].name; render(); return;
  }
  if (e.key === 'Enter' && inSearch && !L.isBusy(state) && listed.some(m => m.name === ui.sel)) { ACT.launch(ui.sel); render(); return; }
  const arrow = ['ArrowUp', 'ArrowDown'].includes(e.key) || !inSearch && ['ArrowLeft', 'ArrowRight'].includes(e.key);
  if (arrow && !ui.panel && (inSearch || !t.matches('input,textarea,select')) && !e.ctrlKey && !e.altKey && !e.metaKey) {
    e.preventDefault();
    const grid = document.querySelector('.grid');
    select(L.stepSelection(listed, ui.sel, e.key, grid ? getComputedStyle(grid).gridTemplateColumns.split(' ').length : 1));
    render(); show();
  }
});
$('wall').addEventListener('scroll', () => {
  const w = $('wall');
  if (w.scrollTop + w.clientHeight > w.scrollHeight - 600 && listed.length > ui.limit) { ui.limit += L.PAGE; render(); }
}, { passive: true });
