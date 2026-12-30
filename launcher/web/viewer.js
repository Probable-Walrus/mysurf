import * as A from './analytics.js';
import { esc } from './view.js';
import { scene } from './scene.js';

// The same colours as the keys in app.css, which WebGL can't read.
const rgb = h => [1, 3, 5].map(i => parseInt(h.slice(i, i + 2), 16) / 255), all = o => Object.fromEntries(Object.entries(o).map(([k, v]) => [k, rgb(v)]));
const COLORS = {
  dark: all({ bg: '#101217', wall: '#2b303b', ramp: '#8aa0ff', ink: '#8e95a6', best: '#ffd257', pb: '#c3c6cf', wr: '#4fb4f5' }),
  light: all({ bg: '#c4c0b4', wall: '#e9e6dc', ramp: '#0f6461', ink: '#6b675c', best: '#a86500', pb: '#55524a', wr: '#1666a0' }),
};

export function viewer({ element, api, mode, saving, bonuses, close }) {
  element.innerHTML = `<aside id="an-side"></aside><section class="view3d"><canvas id="map3d"></canvas><div id="pins"></div><div class="pane card3d" id="an-card"></div>
    <button type="button" id="whole" data-act="whole" hidden>Whole stage</button><p class="keys3d" id="an-keys" hidden>Drag to turn, scroll to zoom, WASD to move</p><p class="note3d" id="an-note" role="status" hidden></p>
    <div class="pane play3d" id="an-play"><span id="an-go"></span><input type="range" id="slide" min="0" step="0.01" aria-label="Time"><span id="an-clock"></span><span id="an-slow"></span></div></section>`;
  const $ = id => document.getElementById(id), fresh = () => ({ section: 0, t: 0, playing: false, slow: false, wr: false });
  let ui = fresh(), map = '', analysis = null, raw = '', mesh = { of: '', data: null }, problem = '', note = '', away = false, view = null, opened = 0, what = A.drawing();
  try { view = scene($('map3d'), { onDraw: place, onMove: () => { away = true; $('whole').hidden = false; }, onReset: whole }); } catch (e) { console.error(e); }

  const now = () => A.find(analysis, ui.section);
  const drawn = {};
  function put(id, html) {
    if (drawn[id] === html) return;
    const e = $(id), focused = e.contains(document.activeElement) ? document.activeElement.id : '';
    e.innerHTML = drawn[id] = html;
    if (focused) $(focused)?.focus({ preventScroll: true });
  }

  /* ---------- drawing: texts after a choice, the map in every frame ---------- */
  function render() {
    if (!map) return;
    put('an-side', A.side(map, analysis, ui, saving(), problem, bonuses(map))); put('an-card', analysis ? A.card(analysis, ui) : '');
    put('an-go', A.playButton(ui)); put('an-slow', A.slowButton(ui));
    const total = A.length(now()), text = view ? note : 'This browser can\'t show the 3D map.';
    $('an-card').hidden = !drawn['an-card']; $('an-play').hidden = !view || !total;
    $('an-keys').hidden = !view || mesh.of !== map;
    $('an-note').hidden = !text; $('an-note').textContent = text;
    $('whole').textContent = !ui.section && analysis?.course ? 'Whole course' : analysis?.stages ? 'Whole stage' : 'Whole section';
    $('slide').max = total;
    paint();
  }
  function paint() {
    const s = now(), total = A.length(s), colors = COLORS[mode()];
    what = A.drawing(s, ui);
    const dot = what.dots.at(-1);
    if (view && ui.playing && !away && dot) view.cam.at = [...dot.pos];
    put('pins', what.pins.map(p => `<button type="button" class="pin" id="pin-${p.i}" data-act="spot" data-v="${p.i}">${esc(p.text)}</button>`).join('') + what.dots.map(d => `<span class="dot3d ${d.kind}" id="dot-${d.kind}"><b>${esc(d.name)}</b></span>`).join(''));
    view?.show({ colors, paths: what.paths.map(p => ({ ...p, color: colors[p.kind] })) });
    $('slide').value = ui.t; $('slide').style.setProperty('--at', ui.t / (total || 1) * 100 + '%');
    $('an-clock').textContent = A.clock(ui.t, total);
    $('whole').hidden = !view || !away;
  }
  function place(project) { // labels follow the map; they are moved and not replaced, so that clicks on them work
    for (const [id, pos] of [...what.pins.map(p => ['pin-' + p.i, p.pos]), ...what.dots.map(d => ['dot-' + d.kind, d.pos])]) {
      const at = project(pos), e = $(id);
      e.hidden = !at;
      if (at) e.style.transform = `translate(${at[0].toFixed(1)}px,${at[1].toFixed(1)}px)`;
    }
  }

  function whole() {
    const path = now()?.best?.path || (mesh.data && A.meshPath(mesh.data));
    if (view && path?.length) Object.assign(view.cam, A.overview(path));
    ui.playing = false; away = false;
    render();
  }
  const choose = number => { ui.section = number; ui.t = 0; whole(); };
  const go = t => { ui.t = Math.max(0, Math.min(A.length(now()), t)); paint(); };
  let was = 0;
  function tick(time) {
    if (!ui.playing) return;
    go(ui.t + Math.max(0, time - was) / 1000 * (ui.slow ? 0.35 : 1));
    was = time;
    if (ui.t >= A.length(now())) { ui.playing = false; render(); } else requestAnimationFrame(tick);
  }
  function play(on) {
    if (on === ui.playing || !A.length(now())) return;
    ui.playing = on;
    if (on) {
      if (ui.t >= A.length(now()) - 0.01) ui.t = 0;
      if (view && !away) view.cam.dist = Math.min(view.cam.dist, 2200);
      was = performance.now(); requestAnimationFrame(tick);
    }
    render();
  }

  /* ---------- data ---------- */
  async function refresh() {
    const mine = opened;
    let next;
    try { next = await api.analysis(map); } catch (e) { if (mine === opened && !analysis) { problem = e.message; render(); } return; }
    if (mine !== opened) return;
    const text = JSON.stringify(next), first = !analysis;
    problem = '';
    if (text === raw) { render(); return; }
    raw = text; analysis = A.unpack(next);
    if (first || !now()) choose(A.firstSection(analysis)); else go(ui.t);
    render();
  }
  async function draw() {
    const mine = opened;
    if (!view || mesh.of === map) return;
    mesh = { of: '', data: null }; view.load(null);
    try {
      const data = await api.mesh(map);
      if (mine !== opened) return;
      mesh = { of: map, data }; view.load(data);
      if (analysis && !now()?.best) whole(); else render();
    } catch (e) { if (mine === opened) { note = e.message; render(); } }
  }

  $('slide').addEventListener('input', e => { ui.playing = false; ui.t = +e.target.value; render(); });
  element.addEventListener('input', e => { if (e.target.id === 'wr-route') { ui.wr = e.target.checked; render(); } });
  addEventListener('focus', () => { if (map) refresh(); });

  return {
    render,
    refresh: () => { if (map) refresh(); },
    open(name) {
      opened++;
      Object.assign(ui, fresh()); map = name; analysis = null; raw = problem = note = ''; away = false;
      element.hidden = false;
      render(); refresh(); draw();
      $('back-maps').focus();
    },
    close() { opened++; map = ''; ui.playing = false; view?.rest(); element.hidden = true; },
    actions: {
      maps: () => close(), section: v => choose(+v), whole, play: () => play(!ui.playing), slow: () => { ui.slow = !ui.slow; render(); },
      spot: v => { const x = now().spots[+v]; ui.playing = false; if (view) { view.cam.at = [...x.pos]; view.cam.dist = 1100; } away = true; ui.t = x.from / 1000; render(); },
    },
    key(e) {
      const typing = e.target.matches('button,input');
      if (e.key === 'Escape') close();
      else if (e.key === ' ' && !typing) play(!ui.playing);
      else if (['ArrowLeft', 'ArrowRight'].includes(e.key) && !e.altKey && A.length(now())) { ui.playing = false; go(ui.t + (e.key === 'ArrowLeft' ? -0.1 : 0.1)); render(); }
      else if (!view?.key(e)) return;
      e.preventDefault();
    },
  };
}
