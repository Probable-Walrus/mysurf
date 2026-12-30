import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as A from '../analytics.js';

const ui = over => ({ section: 1, t: 0, playing: false, slow: false, wr: false, ...over });
const path = (...p) => Buffer.from(new Float32Array(p.flat()).buffer).toString('base64');
const way = path([0, 0, 0, 0, 0], [1, 100, 0, 0, 0], [2, 500, 50, 0, 1], [4, 700, 50, 0, 0]);
const now = new Date(2026, 4, 20, 22, 0), on = (d, h = 18) => Math.floor(new Date(2026, 4, d, h, 5) / 1000);
const t = (time, over = {}) => ({ time, when: on(20), ofPB: false, retried: false, path: way, ...over });
const section = (number, gain, over = {}) => ({ number, gain, pb: t(10000 + gain, { ofPB: true }), best: gain ? t(10000) : t(10000, { ofPB: true }), wr: null, spots: [], ...over });
const raw = (over = {}) => ({ stages: true, pb: 145590, gain: 3280, compared: true, sections: [section(1, 700), section(2, 0), section(3, 2010), section(4, 170), section(5, 400), section(6, 90)], ...over });
const load = over => A.unpack(raw(over));
const text = html => html.replace(/<svg.*?<\/svg>/gs, '').replace(/<wbr>/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const side = (a, over, saving = true) => text(A.side('surf_a', a, ui(over), saving));

test('the best runs put together, then the whole course and every stage in order with what there is to gain', () => {
  const a = load();
  assert.equal(side(a), 'Maps surf_a Your best runs put together: 2:22.31 3.28s faster than your PB of 2:25.59 Where you can gain Whole course 3.28s Stage 1 0.70s Stage 2 Best in your PB Stage 3 2.01s Stage 4 0.17s Stage 5 0.40s Stage 6 0.09s');
  const html = A.side('surf_a', a, ui({ section: 0 }), true);
  assert.deepEqual([...html.matchAll(/<li class="(\w+)">.*?<span>([^<]+)</g)].map(m => m[1] + ' ' + m[2]), ['course Whole course', 'most Stage 1', 'most Stage 3', 'most Stage 5']);
  assert.equal(html.match(/<button[^>]*aria-pressed="true"[^>]*>/)[0].includes('id="section-0"'), true);
  assert.equal(A.firstSection(a), 0);
  assert.doesNotMatch(html, /all-sections|aria-expanded/);
  assert.match(text(A.side('surf_a', a, ui(), true, '', 2)), /Stage 6 0\.09s Only the main course is analyzed, not the bonuses\.$/);
  assert.match(text(A.side('surf_a', a, ui(), true, '', 1)), /not the bonus\.$/);
  assert.match(text(A.side('surf_a', null, ui(), true)), /^Maps surf_a Reading your runs\.\.\.$/);
});

test('the whole course: every part after the one before, on one clock', () => {
  const spot = (lost, from) => ({ pos: [1, 2, 3], from, lost });
  const a = load({ sections: [section(1, 700, { spots: [spot(300, 1000)] }), section(2, 0), section(3, 2010, { spots: [spot(900, 500), spot(100, 0), spot(200, 0), spot(250, 0), spot(50, 0)] })] });
  const c = a.course;
  assert.equal(A.find(a, 0), c);
  assert.deepEqual([c.number, c.gain, c.best.time, c.pb.time, c.wr], [0, 3280, 30000, 32710, null]);
  assert.deepEqual([...c.best.path].filter((_, i) => i % 5 === 0), [0, 1, 2, 4, 4, 5, 6, 8, 8, 9, 10, 12]); // each part's clock goes on from the last
  assert.deepEqual([...c.best.path].filter((_, i) => i % 5 === 4), [0, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0]); // a new part is a jump, not a flight
  assert.equal(A.length(c), 12);
  assert.deepEqual(A.at(c.best.path, 3.99).map(Math.round), [699, 50, 0]);
  assert.deepEqual(A.at(c.best.path, 4).map(Math.round), [0, 0, 0]);
  assert.deepEqual(A.at(c.best.path, 4.5).map(Math.round), [50, 0, 0]);
  assert.deepEqual(c.spots.map(x => [x.lost, x.from]), [[900, 8500], [300, 1000], [250, 8000], [200, 8000], [100, 8000]]);
  assert.equal(c.best.ofPB, false);
  const card = (over, u) => text(A.card(load(over), ui({ section: 0, ...u }), now));
  assert.equal(card({ sections: a.sections.map(s => ({ ...s, best: { ...s.best, path: way }, pb: { ...s.pb, path: way } })) }), 'Whole course Your best runs put together 2:22.31 Your PB 2:25.59');
  assert.equal(card({ gain: 0, sections: [section(1, 0), section(2, 0)] }), 'Whole course Your PB 0:20.00');
  assert.equal(card({ sections: [section(1, 700, { wr: t(8000) }), section(2, 0, { wr: t(8500) })] }), 'Whole course Your best runs put together 2:22.31 Your PB 2:25.59 WR Route 0:16.50');
  assert.equal(card({ pb: 0, gain: 0, sections: [section(1, 0, { pb: null }), section(2, 0, { pb: null })] }), 'Whole course Your best stages, one after the other 0:20.00');
  assert.equal(load({ sections: [section(1, 700, { wr: t(8000) }), section(2, 0)] }).course.wr, null);
  assert.equal(load({ sections: [section(1, 700)] }).course, null);
  assert.equal(load({ sections: [section(1, 700), section(2, 0, { best: null, pb: null })] }).course, null);
  const d = A.drawing(c, ui({ section: 0, t: 4.5 }));
  assert.deepEqual([d.paths.map(p => p.kind), d.dots.map(x => x.name), d.pins.length], [['pb', 'best'], ['PB', 'Best try'], 5]);
});

test('a map without stages has sections, and says what that means', () => {
  const s = side(load({ stages: false }));
  assert.match(s, /no stages, so each section depends on the speed you bring into it/);
  assert.match(s, /Section 3 2\.01s/);
  assert.doesNotMatch(s, /Stage/);
});

test('too few runs', () => {
  const none = side(load({ pb: 0, gain: 0, compared: false, sections: [section(1, 0, { pb: null, best: null })] }));
  assert.equal(none, 'Maps surf_a After a few completions, MySurf analyzes your runs and shows where you can gain time.');
  const one = { gain: 0, compared: false, sections: [section(1, 0), section(2, 0)] };
  assert.match(side(load(one)), /Your PB 2:25\.59 One more completion and MySurf can show where you can gain time\. A single stage works too\. Your runs Whole course Stage 1 Stage 2$/);
  assert.doesNotMatch(side(load({ ...one, stages: false })), /single stage/);
  assert.match(side(load(one), {}, false), /Save runs for analytics is off/);
  const stageOnly = side(load({ pb: 0, gain: 0, sections: [section(1, 0, { pb: null, best: null }), section(2, 0, { pb: null }), section(3, 0, { pb: null })] }));
  assert.match(stageOnly, /After a few completions.*Your runs Whole course Stage 2 .*Stage 3/);
  assert.doesNotMatch(stageOnly, /Stage 1|2:/);
});

test('nothing to gain, no zones, and an error', () => {
  assert.match(side(load({ gain: 0, sections: [section(1, 0), section(2, 0)] })), /Your PB has your best try at every stage\./);
  assert.match(side(load({ gain: 0, stages: false, sections: [section(1, 0)] })), /no stages or checkpoints/);
  assert.match(side(load({ pb: 0, sections: [] })), /no timer zones yet.*type !zones in the game's chat/);
  assert.match(A.side('surf_<i>', null, ui(), true, '<u>'), /surf_<wbr>&#60;i&#62;.*&#60;u&#62;/);
});

test('the times of a section', () => {
  const card = (s, over) => text(A.card(load({ sections: [s, section(2, 0)] }), ui(over), now));
  assert.equal(card(section(1, 700)), 'Stage 1 Your best try, today 18:05 10.00s In your PB 10.70s');
  assert.equal(card(section(1, 0, { wr: t(8000) })), 'Stage 1 Your best try is your PB 10.00s WR Route 8.00s');
  assert.equal(card(section(1, 5000, { pb: t(15000, { ofPB: true, retried: true }), best: t(10000, { ofPB: true }) })), 'Stage 1 Your best try 10.00s PB with retries ? In your PB you did this more than once. Your best try was the last of those, so both have the same line. This time counts all of them. 15.00s');
  assert.match(card(section(1, 5000, { pb: t(15000, { ofPB: true, retried: true }) })), /Your best try, today 18:05 10\.00s PB with retries \? .*The line is the last try/);
  assert.equal(card(section(1, 0, { best: null, pb: null, wr: t(8000) })), '');
  assert.match(A.card(load({ sections: [section(1, 0)] }), ui(), now), /The whole map/);
});

test('when a run was', () => {
  for (const [d, want] of [[20, 'today 18:05'], [19, 'yesterday 18:05'], [16, 'Saturday 18:05'], [13, '13 May']]) assert.equal(A.when(on(d), now), want);
  assert.equal(A.when(new Date(2025, 11, 31, 9, 0) / 1000, now), '31 December 2025');
  assert.equal(A.when(on(19, 23), new Date(2026, 4, 20, 0, 1)), 'yesterday 23:05');
});

test('where a path is: between its points, but not inside a teleport', () => {
  const p = A.points(way);
  for (const [at, want] of [[-1, [0, 0, 0]], [0.5, [50, 0, 0]], [1.5, [100, 0, 0]], [2, [500, 50, 0]], [3, [600, 50, 0]], [9, [700, 50, 0]]]) assert.deepEqual(A.at(p, at), want, at);
  const o = A.overview(p);
  assert.deepEqual(o.at, [350, 25, 0]);
  assert.equal(o.dist, 1200);
});

test('what is drawn: the best try on top, the PB if it is another run, the WR only when asked', () => {
  const s = load({ sections: [section(1, 700, { wr: t(8000), spots: [{ pos: [1, 2, 3], from: 500, lost: 440 }] })] }).sections[0], kinds = d => d.paths.map(p => p.kind).join();
  const d = A.drawing(s, ui({ t: 0.5 }));
  assert.equal(kinds(d), 'pb,best');
  assert.deepEqual(d.dots.map(x => [x.name, x.pos[0]]), [['PB', 50], ['Best try', 50]]);
  assert.deepEqual(d.pins, [{ i: 0, pos: [1, 2, 3], text: '0.4s lost here' }]);
  assert.equal(kinds(A.drawing(s, ui({ wr: true }))), 'wr,pb,best');
  assert.equal(kinds(A.drawing(load({ sections: [section(1, 0)] }).sections[0], ui())), 'best');
  assert.deepEqual(A.drawing(undefined, ui()), { paths: [], dots: [], pins: [] });
  assert.equal(A.length(s), 4);
});

test('the size of a whole map', () => {
  const b = new ArrayBuffer(8 + 3 * 12);
  new Uint32Array(b, 0, 2).set([3, 0]);
  new Int16Array(b, 8).set([-1000, 0, 0, 1, 0, 0, 3000, 0, 0, 1, 0, 0, 0, 500, 2000, 1, 0, 0]);
  assert.deepEqual(A.overview(A.meshPath(b)).at, [1000, 250, 1000]);
});
