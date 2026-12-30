export const maps = () => [
  { name: 'surf_1998', tier: 1, kind: 'staged', parts: 5, bonuses: 1, maxVelocity: 0, zones: true, picture: -1, size: 7.5e6, downloadSize: 7.5e6 },
  { name: 'surf_kitsune', tier: 1, kind: 'staged', parts: 9, bonuses: 0, maxVelocity: 0, zones: true, picture: 25, size: 19e6, downloadSize: 6.3e6 },
  { name: 'surf_kitsune2', tier: 2, kind: 'staged', parts: 8, bonuses: 2, maxVelocity: 0, zones: true, picture: 26, size: 9e6, downloadSize: 400e3 },
  { name: 'surf_not_kitsune', tier: 4, kind: 'linear', parts: 3, bonuses: 0, maxVelocity: 5000, zones: true, picture: 1, size: 9e6, downloadSize: 8e6 },
  { name: 'surf_unknown', tier: 0, kind: '', parts: 0, bonuses: 0, maxVelocity: 0, zones: false, picture: -1, size: 9e6, downloadSize: 151e6 },
  { name: 'surf_utopia_njv', tier: 1, kind: 'linear', parts: 0, bonuses: 2, maxVelocity: 0, zones: true, picture: 2, size: 9e6, downloadSize: 8e6 },
];
const set = { tickrate: 66, airAccelerate: 150, maxVelocity: 3500, gravity: 800, autoBhop: true, bhopLimit: 4, replayBot: true, worldRecords: true, saveRuns: true, extraCommands: '' };
export const state = (over = {}) => ({
  run: 'r1', seq: 1, list: 1, settings: { ...set }, recommended: { ...set }, restartNeeded: false, server: null, job: null,
  favorites: ['surf_kitsune'], recent: ['surf_utopia_njv', 'surf_1998'], completed: ['surf_1998'], best: { surf_kitsune: 112380 }, records: {}, newRuns: [],
  installed: { surf_kitsune: 19e6 }, freeBytes: 412e9, importing: false, updates: { available: [], canUndo: false },
  setup: { done: true, installing: false, parts: [{ name: 'Game server', progress: 0 }], error: '', gameDir: 'D:\\Counter-Strike Source', serverDir: 'D:\\SurfServer', recommendedServerDir: 'D:\\SurfServer' },
  ...over,
});
