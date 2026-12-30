import test from 'node:test';
import assert from 'node:assert/strict';
import { connect } from '../api.js';
import { state } from './helpers.js';

class Live { constructor(url) { this.url = url; Live.last = this; } close() { this.closed = true; } say(s) { this.onmessage({ data: JSON.stringify(s) }); } }
const answer = (status, body) => ({ ok: status < 400, status, json: async () => body, text: async () => String(body) });
function start(reply = async () => answer(200, state({ seq: 2 }))) {
  const seen = { states: [], lost: [], calls: [], reloads: 0, timers: [] };
  const api = connect({
    token: 'T', EventSource: Live, wait: f => { seen.timers.push(f); return seen.timers.length; }, stopWaiting: i => { seen.timers[i - 1] = null; },
    fetch: async (url, o) => { seen.calls.push([url, o]); return reply(url, o); },
    onState: s => seen.states.push(s.seq), onLost: v => seen.lost.push(v), reload: () => { seen.reloads++; },
  });
  return { api, seen, live: Live.last, tick: () => seen.timers.splice(0).forEach(f => f?.()) };
}

test('sends JSON with the token and uses the state in the answer', async () => {
  const { api, seen } = start();
  await api.post('launch', { map: 'surf_1998' });
  const [url, o] = seen.calls[0];
  assert.equal(url, '/api/launch');
  assert.equal(o.headers['X-Surf-Token'], 'T');
  assert.equal(o.headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(o.body), { map: 'surf_1998' });
  assert.deepEqual(seen.states, [2]);
});

test('ignores a state older than the one on screen', () => {
  const { live, seen } = start();
  live.say(state({ seq: 5 })); live.say(state({ seq: 4 })); live.say(state({ seq: 6 }));
  assert.deepEqual(seen.states, [5, 6]);
});

test('a problem becomes an error with the message and fields', async () => {
  const { api } = start(async () => answer(422, { message: 'Some settings', fields: { gravity: 'Too low' } }));
  await assert.rejects(api.post('settings', {}), e => e.message === 'Some settings' && e.fields.gravity === 'Too low');
});

test('an answer that is not JSON still gives a readable error', async () => {
  const { api } = start(async () => ({ ok: false, status: 502, json: async () => { throw new SyntaxError('x'); } }));
  await assert.rejects(api.post('stop'), /didn't answer/);
});

test('no connection: says so, not "Failed to fetch"', async () => {
  const { api } = start(async () => { throw new TypeError('Failed to fetch'); });
  await assert.rejects(api.post('stop'), /didn't answer/);
});

test('says the app is closed only after a moment, and recovers', () => {
  const { live, seen, tick } = start();
  live.say(state());
  live.onerror();
  assert.deepEqual(seen.lost, []);
  tick();
  assert.deepEqual(seen.lost, [true]);
  live.say(state({ seq: 2 }));
  assert.deepEqual(seen.lost, [true, false]);
});

test('a short hiccup shows nothing', () => {
  const { live, seen, tick } = start();
  live.say(state()); live.onerror(); live.say(state({ seq: 2 })); tick();
  assert.deepEqual(seen.lost, []);
});

test('when the browser gives up, it opens a new connection', () => {
  const { live, tick } = start();
  live.readyState = 2; live.onerror(); tick();
  assert.notEqual(Live.last, live);
  assert.ok(live.closed);
});

test('the app was restarted: reload, because the old token is no longer valid', () => {
  const { live, seen } = start();
  live.say(state()); live.say(state({ run: 'r2', seq: 1 }));
  assert.equal(seen.reloads, 1);
  assert.deepEqual(seen.states, [1]);
});
