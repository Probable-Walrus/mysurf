import * as L from './logic.js';
import { art } from './art.js';

export const esc = s => String(s).replace(/[&<>"']/g, c => '&#' + c.charCodeAt(0) + ';');
const svg = (box, size, inner) => `<svg viewBox="0 0 ${box} ${box}" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${inner}</svg>`;
const STAR = svg(20, 18, '<path stroke-width="1.5" d="M10 2l2.4 5.2 5.6.7-4.1 3.9 1 5.7L10 14.7 5.1 17.5l1-5.7L2 7.9l5.6-.7z"/>');
const CROSS = svg(24, 20, '<path stroke-width="2.2" d="M5.500 5.500l13 13M18.500 5.500l-13 13"/>');
const ARROW = svg(24, 20, '<path stroke-width="2.6" d="M4 12h15M13 5.500l6.500 6.500-6.500 6.500"/>');

const GEAR = svg(24, 20, '<circle cx="12" cy="12" r="3.2"/><path d="M19.400 15a1.650 1.650 0 00.330 1.820l.060.060a2 2 0 11-2.830 2.830l-.060-.060a1.650 1.650 0 00-2.800 1.170V21a2 2 0 11-4 0v-.090A1.650 1.650 0 007.260 19.700l-.060.060a2 2 0 11-2.830-2.830l.060-.060A1.650 1.650 0 003.100 14H3a2 2 0 110-4h.090A1.650 1.650 0 004.300 7.200l-.060-.060a2 2 0 112.830-2.830l.060.060A1.650 1.650 0 0010 3.100V3a2 2 0 114 0v.090a1.650 1.650 0 002.800 1.170l.060-.060a2 2 0 112.830 2.830l-.060.060A1.650 1.650 0 0020.900 10H21a2 2 0 110 4h-.090a1.650 1.650 0 00-1.510 1z"/>');
const UPLOAD = svg(24, 19, '<path d="M12 15.500V4M7 8.500L12 3.500l5 5M4 15v5h16v-5"/>');
const TRASH = svg(24, 20, '<path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5.500M14 11v5.500"/>');

// A button. act and v say what it does (see ACT in app.js); on = pressed state, off = disabled, label = text for screen readers.
export const btn = (act, text, o = {}) => `<button type="button" data-act="${act}"${o.v !== undefined ? ` data-v="${esc(o.v)}"` : ''}${o.id ? ` id="${esc(o.id)}"` : ''}${o.c ? ` class="${o.c}"` : ''}${o.on !== undefined ? ` aria-pressed="${!!o.on}"` : ''}${o.label ? ` aria-label="${esc(o.label)}"` : ''}${o.title ? ` title="${esc(o.title)}"` : ''}${o.off ? ' disabled' : ''}>${text}</button>`;

/* ---------- pictures ---------- */
const sheet = (i, per) => String(Math.floor(i / per) + 1).padStart(2, '0');
// 20 to a sheet, 4 across and 5 down.
const own = (m, c) => `<div class="${c} own" style="background-image:url(api/picture?map=${encodeURIComponent(m.name)}&amp;v=${esc(m.image)})"></div>`;
export const smallPicture = m => m.image ? own(m, 'pic') : m.picture < 0 ? `<div class="pic">${art(m, 320, 180)}</div>`
  : `<div class="pic" style="background-image:url(pictures/small/${sheet(m.picture, 20)}.jpg);background-position:${m.picture % 4 / 3 * 100}% ${Math.floor(m.picture % 20 / 4) / 4 * 100}%"></div>`;
// 10 to a sheet, one above the other. The small one lies underneath and shows until this has loaded.
export const widePicture = m => m.image ? own(m, 'wide') : smallPicture(m) + (m.picture < 0 ? '' : `<div class="wide" style="background-image:url(pictures/wide/${sheet(m.picture, 10)}.webp);background-position:0 ${m.picture % 10 / 9 * 100}%"></div>`);

/* ---------- top bar ---------- */
const star = (m, state, id) => btn('favorite', STAR, { v: m.name, id: id + m.name, c: 'star', on: state.favorites.includes(m.name), label: 'Favorite ' + m.name });
const best = (m, state) => m.name in state.best ? `PB ${L.time(state.best[m.name])}` : '';

const record = r => r?.time ? `<li class="wr" title="${esc(r.player)}">WR ${L.time(r.time)}</li>` : '';

export const mapInfo = (m, state) => `<h1${m.name.length > 22 ? ' class="long"' : ''}>${esc(m.name).replace(/_/g, '_<wbr>')}</h1>
  <ul class="facts">${L.facts(m, state).map(f => `<li>${f}</li>`).join('')}${best(m, state) ? `<li class="pb">${best(m, state)}</li>` : ''}${record(state.records[m.name])}</ul>`
  + (m.maxVelocity ? `<p class="note">Max velocity is ${m.maxVelocity} on this map.</p>` : '')
  + (m.zones && state.records[m.name]?.problem ? `<p class="note">${esc(state.records[m.name].problem)}</p>` : '')
  + (m.zones ? '' : '<p class="note warn">No timer zones yet. You can surf it, but the timer won\'t run. To add them yourself, type !zones in the game\'s chat.</p>');

const cog = (m, id) => L.isCustom(m) ? btn('mapsettings', GEAR, { v: m.name, id, c: 'cog', label: 'Settings of ' + m.name }) : '';
export const mine = (m, state) => cog(m, 'mapgear') + star(m, state, 'bar-')
  + btn('completed', L.isDone(state, m.name) ? 'Completed' : 'Mark completed', { v: m.name, id: 'completed', c: 'quiet compl', on: L.isDone(state, m.name), off: m.name in state.best });

export function launchArea(state, ui) {
  const j = state.job;
  if (j?.error) return `<div class="prog bad" role="alert"><b>${esc(j.error)}</b><span>${esc(j.detail)}</span><div class="row">${btn('launch', 'Try again', { v: j.map, id: 'go', c: 'go' })}${btn('dismiss', 'Cancel', { id: 'cancel', c: 'quiet' })}</div></div>`;
  if (j) {
    const v = L.jobView(j);
    return `<div class="prog"><b role="status">${esc(v.title)}</b><div class="bar"><i style="width:${v.percent}%"></i></div><ol>${v.steps.map((s, i) => `<li${i === v.at ? ' class="here" aria-current="step"' : ''}>${s}</li>`).join('')}</ol>${btn('cancel', 'Cancel', { id: 'cancel', c: 'quiet' })}</div>`;
  }
  return btn('launch', L.launchLabel(state, ui.sel), { v: ui.sel, id: 'go', c: 'go' });
}

export const serverLine = (state, ui) => state.server ? `<div class="srv"><span class="dot"></span><span class="where">Server running: <b>${esc(state.server.map)}</b>, ${state.server.tick} tick</span>${offNote(state.server.off)}<span class="copy">${btn('copy', ui.copied === 'connect' ? 'Copied' : 'Copy connect command', { id: 'copy', c: 'quiet' })}${ui.copied === 'connect' ? '<span class="hint" role="status">Paste into the developer console (~)</span>' : ''}</span>${btn('stop', 'Stop server', { id: 'stop', c: 'quiet' })}</div>` : '';
export function offNote(off) {
  if (!off?.length) return '';
  const why = `Since the last game update, ${off.join(' and ')} ${off.length > 1 ? 'are' : 'is'} off until updated by ${off.length > 1 ? 'their authors' : 'its author'}. MySurf checks again each time the server starts.`;
  return `<span class="warn" id="addons-off" role="status" tabindex="0" title="${esc(why)}" aria-label="${esc(why)}">${esc(off.join(', '))} off</span>`;
}

/* ---------- search and filters ---------- */
export const ghost = (q, rest) => `<span>${esc(q)}</span>${esc(rest)}`;

export const tabs = ui => `<div class="tabs" role="group" aria-label="Show">${[['all', 'All maps'], ['favorites', 'Favorites'], ['recent', 'Recent']].map(([v, t]) => btn('tab', t, { v, id: 'tab-' + v, on: ui.tab === v })).join('')}</div>`;

const pick = (id, label, value, options) => `<label class="pick"><span>${label}</span><select id="${id}" data-filter="${id}">${options.map(([v, t]) => `<option value="${v}"${value === v ? ' selected' : ''}>${t}</option>`).join('')}</select></label>`;
export const filters = ui => `<div class="tiers" role="group" aria-label="Tier">${[1, 2, 3, 4, 5, 6, 7, 8].map(t => btn('tier', t, { v: t, id: 'tier' + t, on: ui.tiers.includes(t), label: 'Tier ' + t, c: 't' + t })).join('')}</div>`
  + pick('kind', 'Type', ui.kind, [['', 'Any type'], ['staged', 'Staged'], ['linear', 'Linear'], ['custom', 'Custom']])
  + pick('done', 'Progress', ui.done, [['', 'Any progress'], ['no', 'Not completed'], ['yes', 'Completed']])
  + btn('clear', 'Clear', { id: 'clear', c: 'quiet', off: !L.hasFilters(ui) });

/* ---------- gallery ---------- */
export const card = (m, state, ui) => `<article class="card t${m.tier}" data-sel="${+(m.name === ui.sel)}"><div class="shot">${smallPicture(m)}<div class="labels">${state.server?.map === m.name ? '<span class="ok">Playing</span>' : ''}${L.isDone(state, m.name) ? '<span class="ok">Completed</span>' : ''}${best(m, state) ? `<span class="pb">${best(m, state)}</span>` : ''}${m.zones ? '' : '<span class="warn">No zones</span>'}</div></div><span class="tier">${L.tierText(m)}</span><div class="tx"><b title="${esc(m.name)}"${m.name.length > 20 ? ' class="long"' : ''}>${esc(m.name)}</b><p><span>${[L.kindText(m), L.partText(m)].filter(Boolean).join(', ')}</span>${state.installed[m.name] ? '<span>Installed</span>' : ''}</p></div>${btn('select', '', { v: m.name, id: 'card-' + m.name, c: 'hit', label: 'Select ' + m.name })}${cog(m, 'cog-' + m.name)}${star(m, state, 'star-')}</article>`;

const EMPTY = { favorites: 'No favorites yet. Press the star on a map to add it.', recent: 'Maps you play show up here.' };
export const gallery = (list, state, ui) => list.length ? `<div class="grid">${list.slice(0, ui.limit).map(m => card(m, state, ui)).join('')}</div>`
  : `<div class="empty"><p>${!L.hasFilters(ui) && EMPTY[ui.tab] || 'No maps match.'}</p>${L.hasFilters(ui) ? btn('clear', 'Clear filters', { id: 'clear2', c: 'quiet' }) : ''}</div>`;

/* ---------- settings: each tab runs from easy to hard ---------- */
const shown = (k, state, ui) => ui.draft[k] ?? String(state.settings[k]);
const oops = (k, ui) => ui.fieldErrors[k] ? `<small class="warn" id="why-${k}">${esc(ui.fieldErrors[k])}</small>` : '';
const invalid = (k, ui) => ui.fieldErrors[k] ? ` aria-invalid="true" aria-describedby="why-${k}"` : '';

function number(k, label, state, ui, hint = '') {
  const v = shown(k, state, ui), rec = v.trim() === String(state.recommended[k]);
  const small = [rec ? '' : 'Recommended: ' + state.recommended[k], hint].filter(Boolean).join('. ');
  return `<label class="f"><span>${label}${small ? `<small>${small}</small>` : ''}${oops(k, ui)}</span><span class="in"><input id="set-${k}" data-set="${k}" inputmode="numeric" autocomplete="off" value="${esc(v)}"${invalid(k, ui)}><em>${rec ? '(Recommended)' : ''}</em></span></label>`;
}
const toggle = (k, label, hint, state) => `<label class="f sw"><span>${label}<small>${hint}</small></span><input type="checkbox" role="switch" id="set-${k}" data-set="${k}"${state.settings[k] ? ' checked' : ''}></label>`;
const tickrate = (state, ui, hint) => `<label class="f"><span>Tickrate${hint ? `<small>${hint}</small>` : ''}${oops('tickrate', ui)}</span><select id="set-tickrate" data-set="tickrate">${[66, 100].map(v => `<option value="${v}"${state.settings.tickrate === v ? ' selected' : ''}>${v}${v === state.recommended.tickrate ? ' (Recommended)' : ''}</option>`).join('')}</select></label>`;

export const hasUpdate = state => state.updates.available.length > 0 && !state.updates.busy;

export function settingsPanel(state, ui, maps) {
  const s = state.settings, up = state.updates, running = !!state.server;
  const general = () => {
    const have = Object.keys(state.installed).sort(), custom = new Set(maps.filter(L.isCustom).map(m => m.name)), lost = [...custom].filter(n => !(n in state.installed)), used = have.reduce((a, n) => a + state.installed[n], 0), inUse = [state.server?.map, state.job?.map], inPlay = running || L.isBusy(state);
    const row = n => n === ui.removing && !inUse.includes(n)
      ? `<li><span>Remove ${esc(n)}? You imported it, so MySurf can't download it again.</span>${btn('keep', 'Keep', { id: 'keep', c: 'quiet' })}${btn('remove', 'Remove', { v: n, id: 'remove-' + n, c: 'quiet', label: 'Remove ' + n })}</li>`
      : `<li><span>${esc(n)}</span><span>${n in state.installed ? L.size(state.installed[n]) : 'File missing'}</span>${btn('remove', 'Remove', { v: n, id: 'remove-' + n, c: 'quiet', label: 'Remove ' + n, off: inUse.includes(n) })}</li>`;
    return `<section><h3>Gameplay</h3>${toggle('autoBhop', 'Auto-bhop', 'Hold jump to keep hopping.' + (s.bhopLimit ? ` Pre-hop limit of ${s.bhopLimit}.` : ''), state)}${toggle('replayBot', 'Replay bot', 'Plays back your best run.', state)}${toggle('worldRecords', 'World records', 'Gets the best run from Momentum Mod for maps you launch, if it fits our version of the map. In game: !wrbot (needs the replay bot) and !line.', state)}${toggle('saveRuns', 'Save runs for analytics', 'Keeps finished runs and stages. In game: !analytics.', state)}</section>
  <section><h3>Updates</h3><p>The game server updates itself to match your copy of CS:S when you launch.</p>${up.busy ? '<p role="status">Changing the plugins. This can take a minute.</p>' : up.available.length ? `<p class="line"><span><i class="new" aria-hidden="true"></i>This version of MySurf has newer ${up.available.map(esc).join(', ')}.</span>${btn('plugins/update', 'Update', { id: 'plugins', c: 'quiet', off: inPlay })}</p>` : `<p class="line"><span>Plugins are up to date.</span>${up.canUndo ? btn('plugins/undo', 'Undo last update', { id: 'plugins', c: 'quiet', off: inPlay }) : ''}</p>`}${inPlay && (up.available.length || up.canUndo) ? '<p class="soft">Stop the server first.</p>' : ''}</section>
  <section><h3>Storage</h3><p>${L.plural(have.length, 'map')} installed, ${have.length ? L.size(used) : '0 MB'}. ${L.size(state.freeBytes)} free.</p><p class="line"><span${state.importing ? ' role="status"' : ''}>${state.importing ? 'Importing. This can take a minute.' : 'Add your own map'}</span>${btn('import', UPLOAD + 'Import map', { id: 'import', c: 'quiet up', off: state.importing })}</p><ul class="store">${[...have, ...lost].sort().map(row).join('')}</ul></section>`;
  };
  const advanced = () => `<section><h3>Server</h3>${tickrate(state, ui, 'Needs a server restart')}${number('airAccelerate', 'Air acceleration', state, ui)}${number('maxVelocity', 'Max velocity', state, ui, 'Some maps set their own')}${number('gravity', 'Gravity', state, ui)}${number('bhopLimit', 'Pre-hop limit', state, ui, 'Hops in a row in a start zone before speed is cut. 0 turns it off')}
  <label class="f wide"><span>Extra server commands<small>One per line. Only if you know what they do</small>${oops('extraCommands', ui)}</span><textarea id="set-extraCommands" data-set="extraCommands" rows="3" spellcheck="false" placeholder="sv_friction 4"${invalid('extraCommands', ui)}>${esc(shown('extraCommands', state, ui))}</textarea></label>${btn('reset', 'Reset to recommended', { id: 'reset', c: 'quiet' })}</section>
  <section><h3>Setup and help</h3><p class="line"><span>Change the game or server folder</span>${btn('setup', 'Run setup again', { id: 'setup', c: 'quiet', off: running || !!state.job })}</p>${running ? '<p class="soft">Stop the server first.</p>' : ''}<p class="line"><span>Details for reporting a problem</span>${btn('diagnostics', ui.copied === 'diagnostics' ? 'Copied' : 'Copy diagnostics', { id: 'diagnostics', c: 'quiet' })}</p><p class="line"><span>Remove MySurf from this PC</span>${btn('uninstall', 'Uninstall', { id: 'uninstall', c: 'quiet' })}</p></section>`;
  return `<header><h2>Settings</h2>${btn('settings', CROSS, { id: 'closeset', label: 'Close' })}</header>
  <div class="tabs" role="group" aria-label="Settings">${[['general', 'General'], ['advanced', 'Advanced']].map(([v, t]) => btn('panel', t, { v, id: 'panel-' + v, on: ui.panel === v })).join('')}</div>
  ${state.restartNeeded ? `<div class="pend" role="status"><span>The new tickrate needs a server restart. You will be reconnected on the same map.</span>${btn('restart', 'Apply &amp; restart', { id: 'restart', c: 'go', off: L.isBusy(state) })}</div>` : ''}${ui.panel === 'advanced' ? advanced() : general()}`;
}

export function mapPanel(m, state, ui) {
  const inUse = [state.server?.map, state.job?.map].includes(m.name);
  return `<header><h2>${esc(m.name)}</h2>${btn('settings', CROSS, { id: 'closeset', label: 'Close' })}</header>
  <section><h3>Picture</h3><div class="ownpic">${smallPicture(m)}<div>${btn('picture', m.image ? 'Change picture' : 'Choose picture', { id: 'picture-choose', c: 'quiet' })}${m.image ? btn('nopicture', 'Remove picture', { id: 'picture-none', c: 'quiet' }) : ''}</div></div></section>
  <section><h3>Map</h3><label class="f"><span>Tier</span><select id="own-tier" data-own="tier">${[0, 1, 2, 3, 4, 5, 6, 7, 8].map(t => `<option value="${t}"${t === m.tier ? ' selected' : ''}>${t || 'Unrated'}</option>`).join('')}</select></label>
  <label class="f"><span>Max velocity<small>Only if this map needs more than ${state.settings.maxVelocity}</small>${ui.wrong ? `<small class="warn" id="why-own">${esc(ui.wrong)}</small>` : ''}</span><span class="in"><input id="own-velocity" data-own="velocity" inputmode="numeric" autocomplete="off" placeholder="${state.settings.maxVelocity}" value="${esc(ui.velocity ?? (m.maxVelocity || ''))}"${ui.wrong ? ' aria-invalid="true" aria-describedby="why-own"' : ''}></span></label>${state.server ? '<p class="soft">The tier shown in the game changes when the server starts next.</p>' : ''}</section>
  <section><div class="row end">${ui.removing === m.name && !inUse ? `<small>Remove it? MySurf can't download it again.</small>${btn('keep', 'Keep', { id: 'keep', c: 'quiet' })}${btn('remove', TRASH + 'Remove', { v: m.name, id: 'remove-' + m.name, c: 'trash' })}` : btn('remove', TRASH, { v: m.name, id: 'remove-' + m.name, c: 'trash', label: 'Remove this map', title: inUse ? 'Stop the server first' : 'Remove this map', off: inUse })}</div></section>`;
}

/* ---------- first-run setup. The main button is always first and in the same place, with Back to its right ---------- */
const driveOf = p => /^[a-z]:/i.exec(p)?.[0].toUpperCase() || '';

export function wizard(state, ui) {
  const n = ui.wizard, su = state.setup, finished = su.done && !ui.rerun;
  const nav = (act, text, ok, back = n > 1) => `<div class="row nav">${btn(act, text, { v: n + 1, id: 'next', c: 'go', off: !ok })}${back ? btn('step', 'Back', { v: n - 1, id: 'back', c: 'quiet' }) : n === 1 && ui.rerun ? btn('closesetup', 'Cancel', { id: 'back', c: 'quiet' }) : ''}</div>`;
  const path = (kind, label, value) => `<label class="f wide"><span>${label}</span><input id="${kind}Dir" data-path="${kind}" spellcheck="false" autocomplete="off" value="${esc(value)}"></label>`;
  const answer = f => f ? `<p class="${f.ok ? 'soft' : 'warn'}" role="status">${esc(f.message)}${f.freeBytes ? ` ${L.size(f.freeBytes)} free.` : ''}</p>` : '<p class="soft" role="status">Checking&hellip;</p>';
  const steps = [null,
    () => {
      const f = ui.folder.game;
      return `<h2>Where is Counter-Strike: Source?</h2><p>${su.gameDir && ui.gameDir === su.gameDir ? 'We found it. Change this only if it is wrong.' : f?.ok ? 'That folder has the game in it.' : 'We couldn\'t find it on this PC. Browse to the folder, or paste its path.'}</p>${path('game', 'Game folder', ui.gameDir)}${btn('browse', 'Browse', { v: 'game', id: 'browse', c: 'quiet' })}${answer(f)}${nav('step', 'Next', f?.ok)}`;
    },
    () => {
      const rec = su.recommendedServerDir, usesRec = ui.serverDir.trim().toLowerCase() === rec.toLowerCase(), d = driveOf(rec), f = ui.folder.server;
      return `<h2>Where should the server go?</h2><p>The usual place is a new folder directly on your ${esc(d)} drive, which we'll create for you.</p>${path('server', `Server folder${usesRec ? ' (Recommended)' : ''}`, ui.serverDir)}<div class="row">${btn('browse', 'Choose another folder', { v: 'server', id: 'browse', c: 'quiet' })}${usesRec ? '' : btn('recommended', 'Use ' + esc(rec), { id: 'recommended', c: 'quiet' })}</div>${answer(f)}${nav('step', 'Next', f?.ok)}`;
    },
    () => `<h2>Configuration</h2><p>These are set up to play like KSF. If you're not sure, leave them and press Next. You can change them later.</p>${toggle('autoBhop', 'Auto-bhop', state.settings.autoBhop === state.recommended.autoBhop ? (state.settings.autoBhop ? 'On' : 'Off') + ' (Recommended)' : 'Recommended: ' + (state.recommended.autoBhop ? 'on' : 'off'), state)}${tickrate(state, ui, '')}${number('airAccelerate', 'Air acceleration', state, ui)}${nav('step', 'Next', true)}`,
    () => {
      const [title, text] = finished ? ['Your server is ready', 'Next time, open MySurf from the Start menu.']
        : su.installing ? ['Installing', 'This can take a while. If it is interrupted, setup continues where it stopped.']
          : su.error ? ['Setup stopped', ''] : ['Ready to install', 'This downloads several GB from Valve, then adds the surf plugins.'];
      return `<h2>${title}</h2>${text ? `<p>${text}</p>` : `<p class="warn" role="alert">${esc(su.error)}</p>`}<ul class="parts">${su.parts.map(p => { const x = ui.rerun && !su.installing ? 0 : p.progress; return `<li><span>${esc(p.name)}</span><span>${x >= 1 ? 'Done' : x > 0 ? Math.round(x * 100) + '%' : 'Waiting'}</span><div class="bar"><i style="width:${x * 100}%"></i></div></li>`; }).join('')}</ul>${finished ? nav('closesetup', 'Pick your first map ' + ARROW, true, false) : su.installing ? '' : nav('install', su.error ? 'Try again' : 'Install', true)}`;
    }];
  return `<div class="wizbox"><ol class="steps" aria-label="Setup steps">${['Game', 'Server folder', 'Configuration', 'Install'].map((t, i) => `<li${i + 1 === n ? ' class="here" aria-current="step"' : ''}>${t}</li>`).join('')}</ol>${steps[n]()}</div>`;
}

export const uninstallAsk = ui => `<div class="wizbox" role="alertdialog" aria-labelledby="ask-uninstall"><h2 id="ask-uninstall">Uninstall MySurf?</h2><p>This deletes the game server with your times and runs, the maps MySurf gave the game, and MySurf itself.</p><div class="row end">${btn('stay', 'Cancel', { id: 'stay', c: 'quiet', off: ui.leaving })}${btn('goodbye', ui.leaving ? 'Removing...' : 'Uninstall', { id: 'goodbye', c: 'trash', off: ui.leaving })}</div></div>`;
export const removedNotice = state => `<div class="wizbox" role="alert"><h2>MySurf is removed</h2><p>You can close this tab.</p>${state.left?.length ? `<p>Still on this PC:</p><ul>${state.left.map(p => `<li>${esc(p)}</li>`).join('')}</ul>` : ''}</div>`;
export const lostNotice = () => '<div class="wizbox" role="alert"><h2>MySurf is closed</h2><p>Open MySurf from the Start menu. This page reconnects by itself, or you can close it.</p></div>';
