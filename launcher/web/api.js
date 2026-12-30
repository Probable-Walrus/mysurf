
const GONE = 'MySurf didn\'t answer. Is it still open?';

export function connect({ token, onState, onLost, reload = () => location.reload(), fetch = (...a) => globalThis.fetch(...a), EventSource = globalThis.EventSource, wait = (f, ms) => setTimeout(f, ms), stopWaiting = id => clearTimeout(id) }) {
  let run = '', seq = -1, lost = false, timer = 0, live;

  function take(state) {
    if (run && state.run !== run) { run = 'reloading'; live.close(); reload(); return; } // a new app with a new token
    if (state.seq < seq || run === 'reloading') return;
    run = state.run; seq = state.seq;
    onState(state);
  }
  function open() {
    live?.close();
    live = new EventSource('/api/events');
    const mine = live;
    live.onmessage = e => {
      stopWaiting(timer); timer = 0;
      if (lost) { lost = false; onLost(false); }
      take(JSON.parse(e.data));
    };
    live.onerror = () => {
      if (timer) return;
      timer = wait(() => {
        timer = 0;
        if (!lost) { lost = true; onLost(true); }
        if (mine.readyState === 2) open(); // the browser only retries by itself after some kinds of failure
      }, 2500);
    };
  }
  open();

  async function ask(url, options) {
    let r;
    try { r = await fetch(url, options); } catch { throw new Error(GONE); }
    if (r.ok) return r;
    let e = {};
    try { e = await r.json(); } catch { /* not from the app */ }
    throw Object.assign(new Error(e.message || GONE), { fields: e.fields || {} });
  }
  const send = async (path, body) => (await ask('/api/' + path, { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Surf-Token': token }, body: JSON.stringify(body ?? {}) })).json();
  return {
    analysis: async map => (await ask('/api/analysis?map=' + encodeURIComponent(map))).json(),
    mesh: async map => (await ask('/api/mesh?map=' + encodeURIComponent(map))).arrayBuffer(),
    maps: async () => (await ask('/api/maps')).json(),
    picture: async (map, blob) => { take(await (await ask('/api/picture?map=' + encodeURIComponent(map), { method: 'POST', headers: { 'Content-Type': 'image/jpeg', 'X-Surf-Token': token }, body: blob })).json()); },
    diagnostics: async () => (await ask('/api/diagnostics')).text(),
    post: async (path, body) => { take(await send(path, body)); },
    checkFolder: (kind, path) => send('setup/check', { kind, path }),
    browse: async kind => (await send('setup/browse', { kind })).path,
    importMap: async path => (await send('import', { path })).map,
  };
}
