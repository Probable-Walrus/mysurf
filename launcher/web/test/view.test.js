import test from 'node:test';
import assert from 'node:assert/strict';
import * as V from '../view.js';
import { newUI } from '../logic.js';
import { maps, state } from './helpers.js';

const ui = over => ({ ...newUI(), sel: 'surf_1998', ...over });
const text = html => html.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ').trim();
const M = n => maps().find(m => m.name === n);

test('anything typed or received is escaped', () => {
  const evil = '"><img src=x onerror=1>';
  for (const html of [
    V.settingsPanel(state({ settings: { ...state().settings, extraCommands: evil } }), ui({ panel: 'advanced' }), maps()),
    V.wizard(state({ setup: { ...state().setup, done: false, error: evil } }), ui({ wizard: 1, gameDir: evil, folder: { game: { ok: false, message: evil } } })),
    V.wizard(state(), ui({ wizard: 2, serverDir: evil })),
    V.launchArea(state({ job: { map: 'surf_1998', error: evil, detail: evil } }), ui()),
    V.serverLine(state({ server: { map: evil, tick: 66, connect: evil } }), ui()),
    V.ghost(evil, 'x'),
  ]) assert.ok(!html.includes('<img'), html);
});

test('card: completed and best time on the picture, no zones, installed', () => {
  const card = (n, st) => text(V.card(M(n), st || state(), ui()));
  assert.match(card('surf_kitsune'), /Completed PB 1:52\.38/);
  assert.match(card('surf_kitsune'), /Installed/);
  assert.match(card('surf_1998'), /Completed/);
  assert.doesNotMatch(card('surf_1998'), /PB/);
  assert.match(card('surf_unknown'), /No zones/);
  assert.doesNotMatch(card('surf_utopia_njv'), /checkpoint/);
  assert.match(card('surf_1998', state({ server: { map: 'surf_1998', tick: 66 } })), /Playing/);
});

test('a map finished in game cannot be unmarked, a hand-marked one can', () => {
  assert.match(V.mine(M('surf_kitsune'), state()), /Completed<\/button>/);
  assert.match(V.mine(M('surf_kitsune'), state()), /data-act="completed"[^>]*disabled/);
  assert.doesNotMatch(V.mine(M('surf_1998'), state()), /data-act="completed"[^>]*disabled/);
  assert.match(V.mine(M('surf_utopia_njv'), state()), /Mark completed/);
});

test('picture position: sheet and slot', () => {
  assert.match(V.smallPicture(M('surf_kitsune')), /small\/02\.jpg\);background-position:33\.3\d*% 25%/); // 25 = sheet 2, column 1, row 1
  assert.match(V.widePicture(M('surf_kitsune')), /wide\/03\.webp\);background-position:0 55\.5\d*%/);     // 25 = sheet 3, slot 5
  assert.match(V.smallPicture(M('surf_1998')), /<svg/);
});

test('map notes', () => {
  assert.match(text(V.mapInfo(M('surf_not_kitsune'), state())), /Max velocity is 5000 on this map/);
  assert.match(text(V.mapInfo(M('surf_unknown'), state())), /timer won't run\. To add them yourself, type !zones in the game's chat/);
  assert.doesNotMatch(text(V.mapInfo(M('surf_kitsune'), state())), /!zones/);
});

test('launch area: button, progress, failure', () => {
  assert.match(text(V.launchArea(state(), ui())), /^Launch$/);
  const job = { map: 'surf_1998', step: 'download', got: 1e6, total: 4e6, changing: false, error: '', detail: '' };
  assert.match(text(V.launchArea(state({ job }), ui())), /1 of 4 MB.*Cancel/);
  assert.match(text(V.launchArea(state({ job: { ...job, error: 'Could not', detail: 'Why' } }), ui())), /Could not Why Try again Cancel/);
});

test('settings: easy things first, server numbers only under Advanced', () => {
  const g = text(V.settingsPanel(state(), ui({ panel: 'general' }), maps())), a = text(V.settingsPanel(state(), ui({ panel: 'advanced' }), maps()));
  assert.ok(g.indexOf('Auto-bhop') < g.indexOf('Updates') && g.indexOf('Updates') < g.indexOf('Storage'));
  assert.doesNotMatch(g, /Tickrate|Gravity/);
  assert.match(a, /Tickrate.*Air acceleration.*Max velocity.*Gravity.*Pre-hop limit.*Extra server commands/);
  assert.match(g, /Pre-hop limit of 4/);
  assert.doesNotMatch(text(V.settingsPanel(state({ settings: { ...state().settings, bhopLimit: 0 } }), ui({ panel: 'general' }), maps())), /limit of 0/);
});

test('settings: recommended marks follow what is typed, errors sit with their field', () => {
  const adv = over => V.settingsPanel(state(), ui({ panel: 'advanced', ...over }), maps());
  assert.equal(adv().match(/\(Recommended\)/g).length, 5);
  const typed = adv({ draft: { gravity: '60' }, fieldErrors: { gravity: 'Use a number from 1 to 5000.' } });
  assert.match(text(typed), /Gravity Recommended: 800 Use a number from 1 to 5000\./);
  assert.match(typed, /id="set-gravity"[^>]*value="60"[^>]*aria-invalid="true"/);
});

test('settings: restart notice on both tabs', () => {
  const on = { server: { map: 'surf_1998', tick: 66 }, restartNeeded: true };
  for (const panel of ['general', 'advanced']) assert.match(V.settingsPanel(state(on), ui({ panel }), maps()), /data-act="restart"/);
  assert.doesNotMatch(V.settingsPanel(state(), ui({ panel: 'advanced' }), maps()), /data-act="restart"/);
});

test('storage: the map in use cannot be removed', () => {
  const html = V.settingsPanel(state({ server: { map: 'surf_kitsune', tick: 66 } }), ui({ panel: 'general' }), maps());
  assert.match(html, /data-act="remove"[^>]*disabled/);
  assert.match(text(html), /1 map installed, 19 MB\. 412 GB free/);
});

const fresh = over => state({ setup: { ...state().setup, done: false, serverDir: '', ...over } });
test('wizard: Next comes before Back, and waits for a good folder', () => {
  const w = (step, over) => V.wizard(fresh(), ui({ wizard: step, gameDir: 'D:\\x', serverDir: 'D:\\SurfServer', ...over }));
  assert.match(w(1), /id="next"[^>]*disabled/);
  assert.doesNotMatch(w(1), /id="back"/);
  assert.doesNotMatch(w(1, { folder: { game: { ok: true, message: 'Good' } } }), /id="next"[^>]*disabled/);
  const two = w(2, { folder: { server: { ok: true, message: 'Space', freeBytes: 412e9 } } });
  assert.ok(two.indexOf('id="next"') < two.indexOf('id="back"'));
  assert.match(text(two), /go\? The usual place is a new folder directly on your D: drive, which we'll create for you\. Server folder \(Recommended\)/);
});

test('wizard: a folder that already has a server in it can\'t be used', () => {
  const f = { folder: { server: { ok: false, message: 'Choose a new or empty folder. This one already has other files in it.' } } };
  const two = V.wizard(fresh(), ui({ wizard: 2, serverDir: 'D:\\Old', ...f }));
  assert.match(two, /id="next"[^>]*disabled/);
  assert.match(text(two), /already has other files in it/);
});

test('wizard: install, failure, finished', () => {
  const at = over => text(V.wizard(fresh(over), ui({ wizard: 4 })));
  assert.match(at(), /Ready to install.*Install Back/);
  assert.match(at({ installing: true, parts: [{ name: 'Game server', progress: .5 }] }), /Installing.*50%/);
  assert.match(at({ error: 'Valve did not answer.' }), /Valve did not answer\..*Try again/);
  assert.match(at({ done: true }), /Your server is ready.*Pick your first map/);
});

test('copy connect command: says where to paste it, only while it says Copied', () => {
  const server = { map: 'surf_1998', tick: 66, connect: '127.0.0.1:27015' };
  const line = copied => text(V.serverLine(state({ server }), { ...ui(), copied }));
  assert.match(line('connect'), /Copied Paste into the developer console \(~\)/);
  assert.doesNotMatch(line(''), /Paste/);
  assert.doesNotMatch(line('diagnostics'), /Paste/);
});

test('updates: refused while the server runs, and a message while busy', () => {
  const panel = over => V.settingsPanel(state(over), ui({ panel: 'general' }), maps());
  const updates = { available: ['surf plugins'], canUndo: false, busy: false };
  assert.ok(V.hasUpdate({ updates }) && !V.hasUpdate({ updates: { ...updates, busy: true } }) && !V.hasUpdate({ updates: { ...updates, available: [] } }));
  assert.doesNotMatch(panel({ updates }), /id="plugins"[^>]*disabled/);
  assert.match(panel({ updates, server: { map: 'surf_1998', tick: 66, connect: 'connect x' } }), /id="plugins"[^>]*disabled/);
  assert.match(panel({ updates: { ...updates, busy: true } }), /Changing the plugins/);
});

test('world record: the time beside yours, or the reason why there is none', () => {
  const info = (n, r) => V.mapInfo(M(n), state({ records: { [n]: { time: 0, player: '', problem: '', ...r } } }));
  assert.match(text(info('surf_kitsune', { time: 98340, player: 'A' })), /PB 1:52\.38 WR 1:38\.34/);
  assert.match(info('surf_kitsune', { time: 98340, player: '<img>' }), /title="&#60;img&#62;"/);
  assert.match(text(info('surf_1998', { problem: 'No WR demo: why.' })), /No WR demo: why\./);
  assert.doesNotMatch(info('surf_unknown', { problem: 'No WR demo: why.' }), /WR/);
  assert.doesNotMatch(text(V.mapInfo(M('surf_kitsune'), state())), /WR/);
});

const own = (over = {}) => ({ name: 'surf_own', tier: 0, kind: 'custom', parts: 0, bonuses: 0, maxVelocity: 0, zones: false, picture: -1, size: 84e6, downloadSize: 0, ...over });
test('imported maps: say Custom, and Remove asks first', () => {
  const st = state({ installed: { surf_kitsune: 19e6, surf_own: 84e6 } }), panel = over => V.settingsPanel(st, ui({ panel: 'general', ...over }), [...maps(), own()]);
  assert.match(text(V.mapInfo(own(), st)), /Unrated Custom Installed/);
  assert.match(text(V.card(own(), st, ui())), /No zones .*Custom/);
  assert.doesNotMatch(panel(), /can't download it again/);
  assert.match(text(panel({ removing: 'surf_own' })), /Remove surf_own\? You imported it, so MySurf can't download it again\. Keep Remove/);
  assert.match(text(panel({ removing: 'surf_own' })), /surf_kitsune 19 MB Remove/);
});

test('imported maps: one whose file is gone can still be removed', () => {
  const html = V.settingsPanel(state(), ui({ panel: 'general' }), [...maps(), own()]);
  assert.match(text(html), /1 map installed/);
  assert.match(text(html), /surf_own File missing Remove/);
  assert.match(text(V.mapInfo(own(), state())), /Custom File missing/);
});

test('import: one at a time', () => {
  const panel = importing => V.settingsPanel(state({ importing }), ui({ panel: 'general' }), maps());
  assert.match(panel(false), /<button type="button" data-act="import" id="import" class="quiet up">/);
  assert.match(panel(true), /Importing\. This can take a minute\..*data-act="import"[^>]*disabled/);
});

test('imported maps: a gear beside the star opens their own settings', () => {
  assert.match(V.mine(own(), state()), /id="mapgear".*data-act="favorite"/);
  assert.doesNotMatch(V.mine(M('surf_kitsune'), state()), /mapgear/);
  const panel = (over = {}, u = {}, s = {}) => V.mapPanel(own(over), state(s), ui({ panel: 'map', ...u }));
  assert.match(panel({ tier: 3 }), /<option value="3" selected>3</);
  assert.match(panel({ maxVelocity: 9000 }), /value="9000"/);
  assert.match(panel({ maxVelocity: 9000 }, { velocity: '9<', wrong: 'No <b>' }), /No &#60;b&#62;.*value="9&#60;"/);
  assert.match(text(panel()), /Choose picture Map /);
  assert.match(text(panel({ image: 'ab12' })), /Change picture Remove picture/);
  assert.match(V.card(own({ image: 'ab12' }), state(), ui()), /api\/picture\?map=surf_own&amp;v=ab12/);
  assert.match(V.widePicture(own({ image: 'ab12' })), /^<div class="wide own"/);
  assert.match(text(panel({}, { removing: 'surf_own' })), /can't download it again.*Keep Remove$/);
  assert.match(panel(), /class="trash" aria-label="Remove this map"/);
  assert.match(panel({}, {}, { server: { map: 'surf_own', tick: 66, connect: 'x' } }), /data-act="remove"[^>]*title="Stop the server first" disabled/);
  assert.match(V.card(own(), state(), ui()), /id="cog-surf_own".*id="star-surf_own"/);
  assert.doesNotMatch(V.card(M('surf_kitsune'), state(), ui()), /cog/);
});

test('uninstall: asked first, then a last page that says what is still there', () => {
  assert.match(text(V.settingsPanel(state(), { ...ui(), panel: 'advanced' }, maps())), /Remove MySurf from this PC Uninstall/);
  assert.equal(text(V.uninstallAsk(ui())), 'Uninstall MySurf? This deletes the game server with your times and runs, the maps MySurf gave the game, and MySurf itself. Cancel Uninstall');
  assert.match(V.uninstallAsk({ ...ui(), leaving: true }), /id="goodbye"[^>]*disabled[^>]*>Removing\.\.\.|disabled[^>]*id="goodbye"[^>]*>Removing\.\.\./);
  assert.equal(text(V.removedNotice(state({ removed: true, left: [] }))), 'MySurf is removed You can close this tab.');
  assert.equal(text(V.removedNotice(state({ removed: true, left: ['D:\\Old <server>'] }))), 'MySurf is removed You can close this tab. Still on this PC: D:\\Old &#60;server&#62;');
});

test('server line: add-ons that wait for their authors after a game update are named', () => {
  const server = { map: 'surf_kitsune', tick: 66, connect: 'connect 1.2.3.4:27015' }, line = off => V.serverLine(state({ server: { ...server, off } }), ui());
  assert.doesNotMatch(line(null), /addons-off/);
  assert.doesNotMatch(line([]), /addons-off/);
  assert.match(text(line(['MomSurfFix'])), /66 tick MomSurfFix off Copy connect command/);
  assert.match(line(['MomSurfFix']), /title="Since the last game update, MomSurfFix is off until updated by its author\. MySurf checks again each time the server starts\."/);
  assert.match(line(['MomSurfFix', 'eventqueue-fix']), /aria-label="Since the last game update, MomSurfFix and eventqueue-fix are off until updated by their authors\./);
  assert.match(text(line(['MomSurfFix', 'eventqueue-fix'])), /MomSurfFix, eventqueue-fix off/);
  assert.ok(!line(['<b>x']).includes('<b>x'));
});
