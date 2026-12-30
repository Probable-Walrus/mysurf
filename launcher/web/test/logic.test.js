import test from 'node:test';
import assert from 'node:assert/strict';
import * as L from '../logic.js';
import { maps, state } from './helpers.js';

const names = list => list.map(m => m.name);
const find = (ui = {}, st = state()) => names(L.filterMaps(maps(), st, { ...L.noFilters(), tab: 'all', ...ui }));

test('search: works with or without surf_, names that start with it come first', () => {
  assert.deepEqual(find({ q: 'kitsune' }), ['surf_kitsune', 'surf_kitsune2', 'surf_not_kitsune']);
  assert.deepEqual(find({ q: 'SURF_KITSUNE' }), ['surf_kitsune', 'surf_kitsune2', 'surf_not_kitsune']);
  assert.deepEqual(find({ q: ' kitsune not ' }), ['surf_not_kitsune']);
  assert.deepEqual(find({ q: 'nothing' }), []);
});

test('filters combine', () => {
  assert.deepEqual(find({ tiers: [2, 4] }), ['surf_kitsune2', 'surf_not_kitsune']);
  assert.deepEqual(find({ tiers: [1], kind: 'linear' }), ['surf_utopia_njv']);
  assert.deepEqual(find({ q: 'kitsune', tiers: [1, 2], kind: 'staged', done: 'no' }), ['surf_kitsune2']);
});

test('completed means finished in game or marked by hand', () => {
  assert.deepEqual(find({ done: 'yes' }), ['surf_1998', 'surf_kitsune']);
  assert.equal(find({ done: 'no' }).length, 4);
});

test('tabs: favorites by name, recent newest first, unknown names ignored', () => {
  assert.deepEqual(find({ tab: 'favorites' }), ['surf_kitsune']);
  assert.deepEqual(find({ tab: 'recent' }, state({ recent: ['surf_utopia_njv', 'surf_gone', 'surf_1998'] })), ['surf_utopia_njv', 'surf_1998']);
});

test('filtering leaves the map list as it was', () => {
  const all = maps(), before = names(all);
  L.filterMaps(all, state(), { ...L.noFilters(), tab: 'all', q: 'kitsune' });
  assert.deepEqual(names(all), before);
});

test('autocomplete: the rest of the first match', () => {
  const list = maps().slice(1, 3);
  assert.equal(L.completion('surf_kit', list), 'sune');
  assert.equal(L.completion('kit', list), 'sune');
  assert.equal(L.completion('KIT', list), 'sune');
  assert.equal(L.completion('itsune', list), '');
  assert.equal(L.completion('', list), '');
  assert.equal(L.completion('kit', []), '');
});

test('random: never the selected map, stays inside the filters', () => {
  const list = maps().slice(0, 3);
  for (const r of [0, .4, .999]) assert.notEqual(L.pickRandom(list, 'surf_kitsune', () => r), 'surf_kitsune');
  assert.equal(L.pickRandom(list, 'surf_kitsune', () => .999), 'surf_kitsune2');
  assert.equal(L.pickRandom(list.slice(1, 2), 'surf_kitsune', () => 0), 'surf_kitsune');
  assert.equal(L.pickRandom([], 'surf_kitsune', () => 0), '');
});

test('arrow keys: across and by row, stopping at the edges', () => {
  const list = maps(), at = (i, key) => L.stepSelection(list, list[i].name, key, 4);
  assert.equal(at(0, 'ArrowRight'), list[1].name);
  assert.equal(at(0, 'ArrowDown'), list[4].name);
  assert.equal(at(4, 'ArrowUp'), list[0].name);
  assert.equal(at(0, 'ArrowLeft'), list[0].name);
  assert.equal(at(3, 'ArrowDown'), list[3].name);
  assert.equal(L.stepSelection(list, 'surf_filtered_away', 'ArrowDown', 4), list[0].name);
  assert.equal(L.stepSelection([], 'x', 'ArrowDown', 4), '');
});

test('wording', () => {
  assert.equal(L.time(112380), '1:52.38');
  assert.equal(L.time(59999), '0:59.99');
  assert.equal(L.time(3723450), '1:02:03.45');
  assert.equal(L.size(6.3e6), '6 MB');
  assert.equal(L.size(4e5), '1 MB');
  assert.equal(L.size(412e9), '412 GB');
  const [a, k, , n, u, z] = maps();
  assert.deepEqual(L.facts(a, state()), ['Tier 1', 'Staged', '5 stages', '1 bonus', '8 MB']);
  assert.deepEqual(L.facts(k, state()), ['Tier 1', 'Staged', '9 stages', 'Installed']);
  assert.deepEqual(L.facts(n, state()), ['Tier 4', 'Linear', '3 checkpoints', '8 MB']);
  assert.deepEqual(L.facts(u, state()), ['Unrated', 'Type unknown', '151 MB']);
  assert.deepEqual(L.facts(z, state()), ['Tier 1', 'Linear', '2 bonuses', '8 MB']);
});

test('the Launch button says what it will do', () => {
  assert.equal(L.launchLabel(state(), 'surf_1998'), 'Launch');
  const on = state({ server: { map: 'surf_1998', tick: 66 } });
  assert.equal(L.launchLabel(on, 'surf_1998'), 'Rejoin');
  assert.equal(L.launchLabel(on, 'surf_kitsune'), 'Switch to this map');
});

test('launch progress', () => {
  const job = over => L.jobView({ map: 'surf_1998', step: 'download', got: 2e6, total: 8e6, changing: false, error: '', detail: '', ...over });
  assert.deepEqual(job(), { title: 'Downloading surf_1998: 2 of 8 MB', percent: 25, steps: ['Download', 'Start server', 'Open game'], at: 0 });
  assert.equal(job({ step: 'server' }).title, 'Starting your server');
  assert.equal(job({ step: 'server', changing: true }).title, 'Changing map to surf_1998');
  assert.equal(job({ step: 'server', changing: true }).steps[1], 'Change map');
  assert.equal(job({ step: 'game' }).at, 2);
  assert.equal(job({ total: 0 }).percent, 0);
});

test('which map is selected at first', () => {
  assert.equal(L.firstSelection(maps(), state()), 'surf_utopia_njv');
  assert.equal(L.firstSelection(maps(), state({ recent: [] })), 'surf_kitsune');
  assert.equal(L.firstSelection(maps(), state({ recent: ['surf_gone'], favorites: [] })), 'surf_1998');
});

test('number fields: only whole numbers are sent', () => {
  assert.equal(L.wholeNumber(' 150 '), 150);
  for (const bad of ['', 'abc', '1.5', '-1', '1e3', '99999999999999999999']) assert.equal(L.wholeNumber(bad), null, bad);
});

test('theme: follows Windows until you choose, then keeps your choice', () => {
  assert.equal(L.themeMode(null, true), 'dark');
  assert.equal(L.themeMode(null, false), 'light');
  assert.equal(L.themeMode('light', true), 'light');
  assert.equal(L.themeMode('dark', false), 'dark');
  assert.equal(L.themeMode('nonsense', true), 'dark');
});

test('launch progress: while the game server is updated the bar shows that', () => {
  const v = L.jobView({ map: 'surf_x', step: 'server', got: 40, total: 100, changing: false, updating: true });
  assert.equal(v.percent, 40);
  assert.match(v.title, /Updating the game server/);
});
