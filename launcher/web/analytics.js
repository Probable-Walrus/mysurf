import { btn, esc } from './view.js';
import { time } from './logic.js';

/* ---------- numbers ---------- */
// Five numbers for each point: seconds, x, y, z, and 1 if a teleport leads there.
export const points = base64 => new Float32Array(Uint8Array.from(atob(base64), c => c.charCodeAt(0)).buffer);
export function unpack(a) {
  const out = { ...a, sections: a.sections.map(s => ({ ...s, ...Object.fromEntries(['pb', 'best', 'wr'].map(k => [k, s[k] && { ...s[k], path: points(s[k].path) }])) })) };
  return { ...out, course: course(out) };
}

export function at(path, t) {
  let a = 0, b = path.length / 5 - 1;
  while (a < b) { const m = (a + b + 1) >> 1; if (path[m * 5] <= t) a = m; else b = m - 1; }
  const i = a * 5, n = i + 5, jump = n >= path.length || path[n + 4];
  const share = jump ? 0 : Math.max(0, (t - path[i]) / (path[n] - path[i]));
  return [1, 2, 3].map(k => path[i + k] + (jump ? 0 : (path[n + k] - path[i + k]) * share));
}
const end = t => t?.path.length ? t.path[t.path.length - 5] : 0;
export const length = s => Math.max(end(s?.best), end(s?.pb));

// The whole course is one more section, number 0: every part's line after the one before, on a clock that runs on. A line
// only exists if every part has one. The places where the PB lost the most are the five biggest of all parts.
export function course(a) {
  const parts = a.sections.filter(s => s.best);
  if (parts.length < 2) return null;
  const join = key => {
    if (!parts.every(s => s[key])) return null;
    const path = new Float32Array(parts.reduce((n, s) => n + s[key].path.length, 0));
    let n = 0, base = 0;
    for (const s of parts) {
      const p = s[key].path;
      for (let i = 0; i < p.length; i += 5, n += 5) { path.set(p.subarray(i, i + 5), n); path[n] += base; if (!i && n) path[n + 4] = 1; }
      base += end(s[key]);
    }
    return { time: parts.reduce((t, s) => t + s[key].time, 0), when: 0, ofPB: parts.every(s => s[key].ofPB), retried: false, path };
  };
  const pb = join('pb'), spots = [];
  let base = 0;
  if (pb) for (const s of parts) { for (const x of s.spots) spots.push({ ...x, from: x.from + base * 1000 }); base += end(s.pb); }
  return { number: 0, gain: a.gain, best: join('best'), pb, wr: join('wr'), spots: spots.sort((x, y) => y.lost - x.lost).slice(0, 5) };
}

export function overview(path) {
  const lo = [Infinity, Infinity, Infinity], hi = lo.map(v => -v);
  for (let i = 0; i < path.length; i += 5) for (let k = 0; k < 3; k++) { lo[k] = Math.min(lo[k], path[i + 1 + k]); hi[k] = Math.max(hi[k], path[i + 1 + k]); }
  return { at: lo.map((v, k) => (v + hi[k]) / 2), dist: Math.max(1200, Math.hypot(...hi.map((v, k) => v - lo[k])) * 0.95), yaw: hi[0] - lo[0] > hi[1] - lo[1] ? -1.95 : -0.4, pitch: 0.6 };
}
export function meshPath(mesh) {
  const [n] = new Uint32Array(mesh, 0, 1), p = new Int16Array(mesh, 8, n * 6), out = new Float32Array(n * 5);
  for (let i = 0; i < n; i++) for (let k = 0; k < 3; k++) out[i * 5 + 1 + k] = p[i * 6 + k];
  return out;
}

/* ---------- what there is to gain ---------- */
export const toGain = a => a.sections.filter(s => s.gain > 0).sort((x, y) => y.gain - x.gain);
export const situation = a => !a.sections.length ? 'zones' : !a.pb ? 'unfinished' : !a.compared ? 'one' : toGain(a).length ? 'gain' : 'even';
export const firstSection = a => a.course ? 0 : (toGain(a)[0] || a.sections.find(s => s.best) || a.sections[0])?.number || 0;
export const find = (a, number) => number ? a?.sections.find(s => s.number === number) : a?.course;

/* ---------- wording ---------- */
export const secs = (ms, digits = 2) => (ms / 1000).toFixed(digits) + 's';
const title = (a, s) => a.sections.length === 1 ? 'The whole map' : !s.number ? 'Whole course' : `${a.stages ? 'Stage' : 'Section'} ${s.number}`;
const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'], MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
export function when(seconds, now = new Date()) {
  const d = new Date(seconds * 1000), days = Math.round((new Date(now).setHours(0, 0, 0, 0) - new Date(d).setHours(0, 0, 0, 0)) / 864e5);
  if (days < 0 || days > 6) return `${d.getDate()} ${MONTHS[d.getMonth()]}${d.getFullYear() === now.getFullYear() ? '' : ' ' + d.getFullYear()}`;
  return `${['today', 'yesterday'][days] || DAYS[d.getDay()]} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

/* ---------- the pieces ---------- */
const svg = inner => `<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">${inner}</svg>`, line = d => svg(`<path d="${d}" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"/>`), solid = d => svg(`<path d="${d}" fill="currentColor"/>`);
const BACK = line('M15 5l-7 7 7 7'), PLAY = solid('M6 4l14 8-14 8z'), PAUSE = solid('M6 4h4v16H6zM14 4h4v16h-4z');

function list(a, ui) {
  const rows = [a.course, ...a.sections.filter(s => s.best)].filter(Boolean), most = toGain(a).slice(0, 3);
  if (rows.length < 2) return '';
  return `<ul class="sections">${rows.map(s => `<li${!s.number ? ' class="course"' : most.includes(s) ? ' class="most"' : ''}>${btn('section', `<span>${title(a, s)}</span>${s.gain > 0 ? `<b>${secs(s.gain)}</b>` : a.compared && s.number ? '<small>Best in your PB</small>' : ''}`, { v: s.number, id: 'section-' + s.number, on: s.number === ui.section })}</li>`).join('')}</ul>`;
}

export function side(map, a, ui, saving, problem = '', bonuses = 0) {
  const head = `<header>${btn('maps', BACK + 'Maps', { id: 'back-maps', c: 'back' })}<h1>${esc(map).replace(/_/g, '_<wbr>')}</h1></header>`;
  if (problem) return `${head}<p class="warn" role="alert">${esc(problem)}</p>`;
  if (!a) return `${head}<p class="soft" role="status">Reading your runs...</p>`;
  const now = situation(a), part = a.stages ? 'stage' : 'section', off = saving ? '' : '<p class="warn">Save runs for analytics is off, so new runs aren\'t kept. Turn it on in Settings.</p>';
  const rows = list(a, ui), main = bonuses && now !== 'zones' ? `<p class="soft">Only the main course is analyzed, not ${bonuses > 1 ? 'the bonuses' : 'the bonus'}.</p>` : '';
  const look = rows ? `<h2>Your runs</h2>${rows}${main}` : main;
  const pb = `<div class="total"><span>Your PB</span><b>${time(a.pb)}</b></div>`;
  switch (now) {
    case 'zones': return `${head}<p>This map has no timer zones yet, so there are no runs to analyze. To add them yourself, type !zones in the game's chat.</p>`;
    case 'unfinished': return `${head}<p>After a few completions, MySurf analyzes your runs and shows where you can gain time.</p>${off}${look}`;
    case 'one': return `${head}${pb}<p>One more completion and MySurf can show where you can gain time.${a.stages ? ' A single stage works too.' : ''}</p>${off}${look}`;
    case 'even': return `${head}${pb}<p>${a.sections.length > 1 ? `Your PB has your best try at every ${part}.` : 'This map has no stages or checkpoints, so there are no parts to compare.'}</p>${off}${look}`;
  }
  return `${head}<div class="total"><span>Your best runs put together:</span><b>${time(a.pb - a.gain)}</b><span><strong>${secs(a.gain)}</strong> faster than your PB of ${time(a.pb)}</span></div>`
    + (a.stages ? '' : '<p class="soft">This map has no stages, so each section depends on the speed you bring into it. Doing all your best sections in one run may not be possible.</p>')
    + `${off}<h2>Where you can gain</h2>${rows}${main}`;
}

export function card(a, ui, now) {
  const s = find(a, ui.section);
  if (!s?.best) return '';
  const row = (key, text, ms) => `<li><i class="key ${key}"></i>${text}<b>${s.number ? secs(ms) : time(ms)}</b></li>`;
  const wr = s.wr ? [row('wr', `<label>WR Route<input type="checkbox" role="switch" id="wr-route"${ui.wr ? ' checked' : ''}></label>`, s.wr.time)] : [];
  if (!s.number) {
    const whole = [row('best', `<span>${!a.pb ? `Your best ${a.stages ? 'stages' : 'sections'}, one after the other` : s.best.ofPB ? 'Your PB' : 'Your best runs put together'}</span>`, a.pb && !s.best.ofPB ? a.pb - a.gain : s.best.time)];
    if (s.pb && a.pb && !s.best.ofPB) whole.push(row('pb', '<span>Your PB</span>', a.pb));
    return `<h2>${title(a, s)}</h2><ul class="tries">${[...whole, ...wr].join('')}</ul>`;
  }
  const same = s.best.ofPB, again = s.pb?.retried; // again: the PB has more than one try here, and its time counts them all
  const rows = [row('best', `<span>${!same ? 'Your best try, ' + when(s.best.when, now) : again ? 'Your best try' : 'Your best try is your PB'}</span>`, s.best.time)];
  const why = same ? 'In your PB you did this more than once. Your best try was the last of those, so both have the same line. This time counts all of them.' : 'In your PB you did this more than once. The line is the last try. The time counts all of them.';
  if (s.pb && (again || !same)) rows.push(row(same ? 'best' : 'pb', `<span>${again ? `PB with retries</span><span class="why" id="why-pb" tabindex="0" role="note" aria-label="${why}">?<span>${why}</span>` : 'In your PB'}</span>`, s.pb.time));
  return `<h2>${title(a, s)}</h2><ul class="tries">${[...rows, ...wr].join('')}</ul>`;
}

export const playButton = ui => `<button type="button" id="play" data-act="play" aria-label="${ui.playing ? 'Pause' : 'Play'}">${ui.playing ? PAUSE : PLAY}</button>`;
export const slowButton = ui => btn('slow', 'Slow', { id: 'slow', on: ui.slow });
export const clock = (t, total) => `${t.toFixed(1)} / ${total.toFixed(1)}s`;

export function drawing(s, ui) {
  const out = { paths: [], dots: [], pins: [] };
  if (!s) return out;
  const add = (kind, name) => { out.paths.push({ kind, points: s[kind].path, px: kind === 'best' ? 4 : 2 }); if (name) out.dots.push({ kind, name, pos: at(s[kind].path, ui.t) }); };
  if (s.wr && s.best && ui.wr) add('wr');
  if (s.pb && s.best && !s.best.ofPB) add('pb', 'PB');
  if (s.best) add('best', 'Best try');
  out.pins = s.spots.map((x, i) => ({ i, pos: x.pos, text: `${secs(x.lost, 1)} lost here` }));
  return out;
}
