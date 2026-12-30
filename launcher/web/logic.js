
export const PAGE = 80;

export const noFilters = () => ({ q: '', tiers: [], kind: '', done: '' });
export const newUI = () => ({
  ...noFilters(), tab: 'all', limit: PAGE, sel: '',
  panel: '',
  draft: {}, fieldErrors: {},
  wizard: 0, rerun: false,        // setup step 1-4; rerun = opened from settings, nothing installed yet this time
  gameDir: '', serverDir: '', folder: {},
  analytics: '',
  velocity: null, wrong: '',
  removing: '',
  copied: '', notice: '', lost: false,
});

export const isDone = (state, name) => name in state.best || state.completed.includes(name);
export const isBusy = state => !!state.job && !state.job.error;
export const hasFilters = ui => !!(ui.q || ui.tiers.length || ui.kind || ui.done);

const short = name => name.replace(/^surf_/, '');

export function filterMaps(maps, state, ui) {
  const typed = ui.q.toLowerCase().trim(), words = typed.split(/[\s_]+/).filter(Boolean);
  let list = maps;
  if (ui.tab !== 'all') {
    const by = new Map(maps.map(m => [m.name, m]));
    list = state[ui.tab].map(n => by.get(n)).filter(Boolean);
    if (ui.tab === 'favorites') list.sort((a, b) => a.name < b.name ? -1 : 1);
  }
  list = list.filter(m => words.every(w => m.name.includes(w)) && (!ui.tiers.length || ui.tiers.includes(m.tier))
    && (!ui.kind || m.kind === ui.kind) && (!ui.done || (ui.done === 'yes') === isDone(state, m.name)));
  if (!typed) return list;
  const starts = m => m.name.startsWith(typed) || short(m.name).startsWith(typed);
  return [...list.filter(starts), ...list.filter(m => !starts(m))];
}

export function completion(q, list) {
  const typed = q.toLowerCase(), name = list[0]?.name;
  if (!typed || !name) return '';
  return name.startsWith(typed) ? name.slice(typed.length) : short(name).startsWith(typed) ? short(name).slice(typed.length) : '';
}

export function pickRandom(list, current, random = Math.random) {
  const others = list.filter(m => m.name !== current), from = others.length ? others : list;
  return from[Math.floor(random() * from.length)]?.name || '';
}

export function stepSelection(list, current, key, columns) {
  if (!list.length) return '';
  const i = list.findIndex(m => m.name === current);
  if (i < 0) return list[0].name;
  const n = i + { ArrowRight: 1, ArrowLeft: -1, ArrowDown: columns, ArrowUp: -columns }[key];
  return (list[n] || list[i]).name;
}

export const firstSelection = (maps, state) => {
  const known = new Set(maps.map(m => m.name));
  return [...state.recent, ...state.favorites].find(n => known.has(n)) || maps[0]?.name || '';
};

export const wholeNumber = text => /^\d{1,9}$/.test(text.trim()) ? Number(text.trim()) : null;

export const themeMode = (saved, night) => saved === 'light' || saved === 'dark' ? saved : night ? 'dark' : 'light';

/* ---------- wording ---------- */
export const plural = (n, word) => `${n} ${word}${n === 1 ? '' : word.endsWith('s') ? 'es' : 's'}`;
export const size = bytes => bytes >= 1e10 ? Math.round(bytes / 1e9) + ' GB' : Math.max(1, Math.round(bytes / 1e6)) + ' MB';
export function time(ms) {
  const c = Math.floor(ms / 10), two = n => String(n).padStart(2, '0');
  const h = Math.floor(c / 360000), m = Math.floor(c / 6000) % 60;
  return (h ? h + ':' + two(m) : m) + ':' + two(Math.floor(c / 100) % 60) + '.' + two(c % 100);
}
export const isCustom = m => m?.kind === 'custom';
export const tierText = m => m.tier ? 'Tier ' + m.tier : 'Unrated';
export const kindText = m => ({ staged: 'Staged', linear: 'Linear', custom: 'Custom' })[m.kind] || 'Type unknown';
export const partText = m => m.kind && m.parts ? plural(m.parts, m.kind === 'staged' ? 'stage' : 'checkpoint') : '';
export const facts = (m, state) => [tierText(m), kindText(m), partText(m), m.bonuses ? plural(m.bonuses, 'bonus') : '', state.installed[m.name] ? 'Installed' : isCustom(m) ? 'File missing' : size(m.downloadSize)].filter(Boolean);

export const launchLabel = (state, sel) => !state.server ? 'Launch' : state.server.map === sel ? 'Rejoin' : 'Switch to this map';

export function jobView(job) {
  const at = ['download', 'server', 'game'].indexOf(job.step), mb = b => Math.round(b / 1e6);
  return {
    title: [`Downloading ${job.map}: ${mb(job.got)} of ${Math.max(1, mb(job.total))} MB`, job.updating ? 'Updating the game server to match your game' : job.changing ? `Changing map to ${job.map}` : 'Starting your server', 'Opening Counter-Strike: Source'][at],
    percent: at > 0 && !job.updating ? 100 : job.total ? Math.round(job.got / job.total * 100) : 0,
    steps: ['Download', job.changing ? 'Change map' : 'Start server', 'Open game'],
    at,
  };
}
