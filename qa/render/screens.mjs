// This catalog is also the matrix: each exported screen runs on each selected
// device. Drive the production bundle through its rendered controls.
import assert from 'node:assert/strict';
import { verifyTutorialHandoff } from './tutorial-handoff.mjs';
import { prepareTutorial, prepareBeginnerExchange } from './tutorial.mjs';
import { fixtureID, fixtureSlug, installMockApi } from './mock-api.mjs';
import { homeScreenApp, openHomeScreenApp } from './home-screen-app.mjs';
import { openAllGames, openRecentGames, recentGamesDialog, recentGamesTrigger } from './recent-games.mjs';

export const screens = [];
const home = n => n === 5 ? '/' : '/experimental';
const roomPath = n => (n === 5 ? '' : '/experimental') + '/room/' + fixtureSlug(n);
const visible = (p, selector) => p.locator(selector).first().waitFor({state: 'visible'});
const textVisible = (p, string) => p.getByText(string, {exact: true}).first().waitFor({state: 'visible'});
const button = (p, name) => p.getByRole('button', {name, exact: true});
const heading = (p, name) => p.getByRole('heading', {name, exact: true}).waitFor();
const botChip = (p, name) => button(p, `${name}, computer opponent`);
const botPicker = p => p.getByRole('dialog', {name:'Choose a bot', exact:true});
const openPublicLobby = p => p.locator('.public-lobby > summary').click();
const inviteFriend = p => p.getByRole('button', {name:/^Invite a friend/}).click();
const active = {stage: 'active'};
const final = {stage: 'final'};
function add(id, title, family, variant, path, fixture, prepare, extra = {}) {
  screens.push({id, title, family, variant, path, fixture, fixtureId: id, prepare, ...extra});
}
function onHome(id, title, n, fixture, prepare, extra) {
  add(id, title, 'Entry', n, home(n), fixture, prepare, extra);
}
function inRoom(id, title, family, n, fixture, prepare, extra) {
  add(id, title, family, n, roomPath(n), fixture, prepare, extra);
}
async function chooseSize(page, n) {
  if (n === 5) return;
  await page.locator(`label:has(input[name="board-size"][value="${n}"])`).click();
  await visible(page, `input[name="board-size"][value="${n}"]:checked + span`);
}
const difficultyPicker = p => p.getByRole('group', {name:'Computer difficulty', exact:true});
async function chooseIntermediate(p) {
  const picker = difficultyPicker(p);
  await picker.getByRole('radio', {name:'Beginner', checked:true}).waitFor({state:'attached'});
  if (await picker.getByRole('radio').count() !== 2) throw Error('Large boards must offer Beginner and Intermediate');
  await picker.getByText('Intermediate', {exact:true}).click();
  await picker.getByRole('radio', {name:'Intermediate', checked:true}).waitFor({state:'attached'});
}
async function showBoard(p, game) {
  await visible(p, `.game-table[data-game-revision="${game.revision}"][data-turn="${game.turn}"]`);
}
async function showSoloOpening(p, fixtures, size, level) {
  await showBoard(p,fixtures.soloOpenings[level.toLowerCase()].game); await p.waitForURL(url => url.pathname === roomPath(size));
  await p.locator('.opponent-overview').getByRole('heading',{name:'Azul Bot (' + level + ')',exact:true}).waitFor();
  await textVisible(p,'Your turn'); await visible(p,'button.tile-group[data-source]:enabled');
}
async function chooseGroup(p, move) {
  const selector = `button[data-source="${move.source}"][data-color="${move.color}"]`;
  await p.locator(selector).first().click();
  await visible(p, selector + '[aria-pressed="true"]');
}
async function openHistory(p) {
  await button(p, 'History').click();
  await visible(p, 'dialog[aria-label="Move history"][open]');
}
async function showResults(p) {
  await visible(p, '.results');
  await visible(p, '.score-history-figure');
  await button(p, 'Replay match').waitFor();
}
async function menu(p, pane) {
  await p.locator('#table-more').click();
  await heading(p, 'Table actions');
  if (!pane) return;
  await p.locator(`[data-open-pane="${pane}"]`).click();
  await heading(p, pane === 'help' ? 'How to play' : 'Room settings');
}
async function showRematch(p) {
  await p.locator('dialog.rematch-invitation[open]').waitFor();
}
const offerFromGuest = {stage:'final', rematch:{attempt:1, offeredBy:2, status:'offered'}};

async function tabToClassicUndo(page) {
  const picker = botPicker(page);
  await botChip(page, 'Beginner').press('Enter');
  await picker.getByRole('heading', {name:'Choose a bot', exact:true}).and(page.locator(':focus')).waitFor();
  const opponents = picker.getByRole('list', {name:'Computer opponents', exact:true}).getByRole('button');
  const undo = button(picker, 'Undo off').and(picker.locator('button[aria-expanded]'));
  for (const control of [button(picker, 'Close computer difficulty'), ...await opponents.all(), undo]) {
    await page.keyboard.press('Tab');
    await control.and(page.locator(':focus')).waitFor();
  }
  return undo;
}

async function assertUndoOutlineFits(trigger) {
  const result = await trigger.evaluate(node => {
    const style = getComputedStyle(node);
    const outlineWidth = parseFloat(style.outlineWidth);
    const outset = Math.max(0, outlineWidth + parseFloat(style.outlineOffset));
    const rect = node.getBoundingClientRect();
    const clip = {left:0, top:0, right:document.documentElement.clientWidth, bottom:document.documentElement.clientHeight};
    for (const container of [node.closest('.entry-options-scroll'), node.closest('dialog')]) {
      const bounds = container.getBoundingClientRect();
      const left = bounds.left + container.clientLeft;
      const top = bounds.top + container.clientTop;
      clip.left = Math.max(clip.left, left);
      clip.top = Math.max(clip.top, top);
      clip.right = Math.min(clip.right, left + container.clientWidth);
      clip.bottom = Math.min(clip.bottom, top + container.clientHeight);
    }
    return {
      visible: node.matches(':focus-visible') && style.outlineStyle !== 'none' && outlineWidth > 0,
      clipped: Math.max(0, clip.left - rect.left + outset, clip.top - rect.top + outset,
        rect.right + outset - clip.right, rect.bottom + outset - clip.bottom),
    };
  });
  assert.ok(result.visible, 'Keyboard focus on Undo must have an outline');
  assert.ok(result.clipped <= 1, `Undo focus outline is clipped by ${result.clipped.toFixed(1)}px`);
}

onHome('home', 'Classic entry with empty lobby and Beginner selected', 5, {}, async p => {
  await botChip(p, 'Beginner').waitFor();
  await button(p, 'Start game').waitFor();
  const rules = p.locator('summary[aria-label="Game rules"]');
  await rules.click();
  await p.getByRole('link', {name:'Publisher’s rulebook', exact:true}).waitFor();
  await rules.click();
  await p.getByRole('link', {name:'Publisher’s rulebook', exact:true}).waitFor({state:'hidden'});
});
add('labs-disabled', 'Private Labs disabled', 'Entry', 5, '/labs', {}, async p => {
  await textVisible(p, 'Labs is turned off.');
  await p.getByRole('link', {name: 'Back to game', exact: true}).waitFor();
});
onHome('lobby', 'Open Classic public seats', 5, {lobby:'populated', resume:true}, async p => {
  await openPublicLobby(p);
  await visible(p, '.lobby-list');
  await p.locator('.entry-resume').waitFor({state:'detached'});
});
onHome('lobby-error', 'Lobby refresh unavailable', 5, {lobby:'error'}, async p => {
  await openPublicLobby(p);
  await textVisible(p, 'Couldn’t update the lobby. Refresh to try again.');
});
onHome('recent-games-empty', 'Recent games for a new browser', 5, {yourSeat:0}, async page => {
  const release = Promise.withResolvers();
  const recentURL = new URL('/api/my-games/recent-rooms', page.url()).href;
  await page.route(recentURL, async route => {
    await release.promise;
    return route.fulfill({status: 503, json: {error: 'Temporarily unavailable. Try again.'}});
  }, {times: 1});
  let dialog;
  try {
    dialog = await openRecentGames(page);
    await dialog.getByText('Loading recent games…', {exact: true}).waitFor();
    await dialog.getByRole('link', {name:'View all games', exact: true}).waitFor();
  } finally {
    release.resolve();
  }
  await dialog.getByRole('alert').filter({hasText:'Couldn’t load recent games.'}).waitFor();
  assert.equal(await dialog.getByText('No recent games yet.', {exact: true}).count(), 0);
  await dialog.getByRole('button', {name:'Retry', exact:true}).click();
  await dialog.getByText('No recent games yet.', {exact: true}).waitFor();
});
onHome('recent-games', 'Recent games mixed by activity', 5, {stage:'active', myGames:true, recentGames:true}, async (page, data) => {
  const writes = [];
  page.on('request', request => { if (request.method() !== 'GET') writes.push(request.method() + ' ' + new URL(request.url()).pathname); });
  const trigger = recentGamesTrigger(page);
  const dialog = recentGamesDialog(page);
  await trigger.press('Enter');
  await dialog.getByRole('heading', {name:'Recent games', exact:true}).and(page.locator(':focus')).waitFor();
  await page.keyboard.press('Tab');
  await dialog.getByRole('button', {name:'Close My Games', exact:true}).and(page.locator(':focus')).waitFor();
  await page.keyboard.press('Escape');
  await dialog.waitFor({state:'hidden'});
  await trigger.and(page.locator(':focus')).waitFor();

  await openRecentGames(page);
  if (await page.evaluate(() => navigator.maxTouchPoints > 0)) await page.touchscreen.tap(1, 1);
  else await page.mouse.click(1, 1);
  await dialog.waitFor({state:'hidden'});
  await trigger.and(page.locator(':focus')).waitFor();

  await openRecentGames(page);
  const rows = dialog.getByRole('listitem');
  await rows.nth(2).waitFor();
  assert.equal(await rows.count(), 3);
  assert.deepEqual(await rows.getByRole('link').allTextContents(), ['Resume', 'Replay', 'Open room']);
  const paths = await rows.getByRole('link').evaluateAll(links => links.map(link => link.getAttribute('href')));
  assert.deepEqual(paths, [roomPath(5), `/my-games/${encodeURIComponent(data.rooms.final.game.matchId)}/replay`, roomPath(6)]);
  const bounds = await dialog.boundingBox();
  assert(bounds.x >= 0 && bounds.x + bounds.width <= page.viewportSize().width + 1, 'Recent games dialog fits the viewport');
  assert.deepEqual(writes, [], 'Opening, dismissing and reopening Recent games must stay read-only');
});
async function openMyGames(p) {
  await openAllGames(p);
  await p.getByRole('list', {name:'Completed matches'}).getByRole('listitem').nth(2).waitFor();
}
add('my-games', 'Guest history with matches and stats', 'My Games', 5, '/', {myGames:true}, openMyGames);
add('my-games-replay', 'Archived 7 × 7 match replay', 'My Games', 7, '/', {myGames:true}, async p => {
  await openMyGames(p);
  await p.getByLabel('Board size', {exact:true}).selectOption('7');
  await p.getByRole('link', {name:'Replay match', exact:true}).click();
  await p.waitForURL(url => /^\/my-games\/[^/]+\/replay$/.test(url.pathname));
  await heading(p, 'Match replay');
  await visible(p, '[data-history-board][data-variant="7"][data-history-kind="opening"]');
});
for (const [id, title, stage] of [
  ['learn-factory', 'First guided factory draft', 'factory'],
  ['learn-choice', 'Two legal pattern lines', 'choose'],
  ['learn-floor', 'An extra tile and marker on the floor', 'placed'],
  ['learn-score', 'Compare both outcomes and score adjacent wall tiles', 'scored'],
]) {
  onHome(id, title, 5, {}, page => prepareTutorial(page, stage));
}
for (const [id, title, stage] of [
  ['learn-opponent', 'Beginner responds to the guided draft', 'opponent'],
  ['learn-independent', 'Choose a center group without a tap cue', 'free-pick'],
  ['learn-placement', 'Independent choice of pattern line or floor', 'free-place'],
  ['learn-practice-score', 'Change the draft, compare the round scores and start a game', 'white-result'],
]) {
  onHome(id, title, 5, {}, page => prepareBeginnerExchange(page, stage));
}
onHome('learn-handoff', 'Recover an interrupted Classic Beginner game start', 5, {}, verifyTutorialHandoff);
onHome('learn-quick-start', 'Start a fresh Beginner game directly from the opening lesson', 5, {}, async (page, data) => {
  await prepareTutorial(page, 'factory');
  await button(page, 'Play against Beginner').click();
  await showSoloOpening(page, data, 5, 'Beginner');
});
onHome('create-private', 'Create a link-only game', 5, {}, async p => {
  await inviteFriend(p); await button(p,'Create private game').waitFor();
});
onHome('create-timed', 'Set a clock for a link-only game', 5, {}, async p => {
  await inviteFriend(p);
  await p.getByRole('checkbox',{name:'Use a chess clock'}).check();
  await p.getByLabel('Minutes per player').waitFor();
  await button(p,'Create private game').waitFor();
});
onHome('bot-picker', 'Classic computer opponents', 5, {}, async p => {
  await botChip(p, 'Beginner').press('Enter');
  const picker = botPicker(p);
  await picker.getByRole('heading', {name:'Choose a bot', exact:true}).and(p.locator(':focus')).waitFor();
  const opponents = picker.getByRole('list', {name:'Computer opponents', exact:true}).getByRole('button');
  assert.deepEqual(await opponents.evaluateAll(items => items.map(item => item.getAttribute('aria-label'))),
    ['First-timer', 'Beginner', 'Intermediate', 'Competitive', 'Tactical', 'Advanced', 'Master']);
  const current = button(picker, 'Beginner');
  assert.equal(await current.getAttribute('aria-pressed'), 'true');
  assert.equal(await current.evaluate(node => getComputedStyle(node).borderTopLeftRadius), '0px');
  assert.equal(await button(picker, 'Undo off').getAttribute('aria-expanded'), 'false');
  await p.keyboard.press('Tab');
  await button(picker, 'Close computer difficulty').and(p.locator(':focus')).waitFor();
  await p.keyboard.press('Escape');
  await picker.waitFor({state:'hidden'});
  await botChip(p, 'Beginner').and(p.locator(':focus')).waitFor();
  await botChip(p, 'Beginner').click();
});
onHome('bot-undo-focus', 'Classic Undo chip retains visible focus after closing options', 5, {}, async p => {
  const undo = await tabToClassicUndo(p);
  assert.equal(await undo.getAttribute('aria-expanded'), 'false');
  await assertUndoOutlineFits(undo);
  await p.keyboard.press('Enter');
  assert.equal(await undo.getAttribute('aria-expanded'), 'true');
  await assertUndoOutlineFits(undo);
  await p.keyboard.press('Escape');
  await undo.and(p.locator('button[aria-expanded="false"]:focus')).waitFor();
  await assertUndoOutlineFits(undo);
});
onHome('bot-undo-open', 'Classic Undo choices with one undo per round selected', 5, {}, async p => {
  const opponent = botChip(p, 'Beginner');
  const picker = botPicker(p);
  const chip = name => button(picker, name).and(picker.locator('button[aria-expanded]'));
  const options = picker.getByRole('group', {name:'Undo options', exact:true});
  const choice = name => button(options, name);
  const off = chip('Undo off');
  const once = 'Undo once per round';
  const scope = picker.getByText('Current round only', {exact:true});

  await tabToClassicUndo(p);
  await p.keyboard.press('Enter');
  await off.and(p.locator(':focus')).waitFor();
  assert.equal(await off.getAttribute('aria-expanded'), 'true');
  await assertUndoOutlineFits(off);
  await scope.waitFor();
  assert.equal(await choice('Undo off').getAttribute('aria-pressed'), 'true');
  await choice('Unlimited undo').waitFor();
  await p.keyboard.press('Tab');
  await choice('Undo off').and(p.locator(':focus')).waitFor();
  await p.keyboard.press('Escape');
  await off.and(p.locator(':focus')).waitFor();
  assert.equal(await off.getAttribute('aria-expanded'), 'false');
  await assertUndoOutlineFits(off);
  await picker.waitFor();
  await options.waitFor({state:'hidden'});
  await scope.waitFor({state:'hidden'});
  await p.keyboard.press('Escape');
  await picker.waitFor({state:'hidden'});
  await opponent.and(p.locator('button[aria-expanded="false"]:focus')).waitFor();

  await opponent.press('Enter');
  await off.press('Enter');
  await choice(once).press('Enter');
  const selected = chip(once);
  await selected.and(p.locator(':focus')).waitFor();
  assert.equal(await selected.getAttribute('aria-expanded'), 'false');
  await scope.waitFor();
  await selected.press('Enter');
  assert.equal(await choice(once).getAttribute('aria-pressed'), 'true');
  assert.equal(await choice('Undo off').getAttribute('aria-pressed'), 'false');
  await choice('Unlimited undo').scrollIntoViewIfNeeded();
});
onHome('bot-picker-master', 'Last of seven computer opponents', 5, {}, async p => {
  await botChip(p, 'Beginner').click();
  await button(botPicker(p), 'Master').press('Enter');
  await botPicker(p).waitFor({state:'hidden'});
  await botChip(p, 'Master').and(p.locator(':focus')).waitFor();
  await botChip(p, 'Master').click();
  assert.equal(await button(botPicker(p), 'Master').getAttribute('aria-pressed'), 'true');
});
onHome('classic-bot-preference', 'Classic bot choice, failed start, and confirmed retry', 5, {}, async (p, data) => {
  const entry = p.url();
  const writes = [];
  p.on('request', request => {
    if (request.method() !== 'GET') writes.push({path: new URL(request.url()).pathname, body: request.postDataJSON()});
  });
  async function choose(current, next) {
    await botChip(p, current).click();
    await button(botPicker(p), next).click();
    await botPicker(p).waitFor({state:'hidden'});
    await botChip(p, next).waitFor();
  }
  await choose('Beginner', 'Tactical');
  await p.reload();
  await botChip(p, 'Beginner').waitFor();
  assert.deepEqual(writes, [], 'Choosing a bot must not start or remember a game');
  await choose('Beginner', 'Tactical');
  await button(p, 'Start game').click();
  await showSoloOpening(p, data, 5, 'Tactical');
  await p.goto(entry);
  await botChip(p, 'Tactical').waitFor();

  await choose('Tactical', 'Master');
  await p.route(new URL('/api/solo-games', entry).href, route =>
    route.fulfill({status:503, json:{error:'The start was interrupted.'}}), {times:1});
  await button(p, 'Start game').click();
  await p.getByRole('alert').filter({hasText:'The start was interrupted.'}).waitFor();
  await p.reload();
  await botChip(p, 'Tactical').waitFor();
  await button(p, 'Retry against Master').click();
  await showSoloOpening(p, data, 5, 'Master');
  const starts = writes.filter(write => write.path === '/api/solo-games').map(write => write.body);
  assert.deepEqual(starts.map(start => start.level), ['tactical', 'master', 'master']);
  assert.deepEqual(starts[2], starts[1], 'Retry must preserve the interrupted start');
  assert.notEqual(starts[0].id, starts[1].id);
  await p.goto(entry);
  await botChip(p, 'Master').waitFor();
  await button(p, 'Retry against Master').waitFor({state:'detached'});
});
onHome('player-menu', 'Open player menu', 5, {}, async p => {
  await button(p, 'Player menu').click(); await visible(p, '.appearance-toggle');
  await homeScreenApp(p).getByText('Home Screen app', {exact:true}).waitFor();
});
onHome('home-screen-install', 'iPhone installation directions in Player menu', 5, {}, async p => {
  const trigger = button(p, 'Player menu');
  const settings = p.getByRole('region', {name:'Player settings', exact:true});
  const app = homeScreenApp(p);
  const directions = app.getByText(/On iPhone,.*Safari.*Add to Home Screen.*Open as Web App/);
  assert.equal(await p.getByText('Home Screen app', {exact:true}).isVisible(), false);
  await trigger.press('Enter');
  for (const control of [button(settings, 'Display name'), settings.getByRole('button', {name:/^Appearance:/}), app.locator('summary')]) {
    await p.keyboard.press('Tab');
    await control.and(p.locator(':focus')).waitFor();
  }
  await p.keyboard.press('Enter');
  await directions.waitFor();
  assert.equal(await app.getByLabel('Invite link', {exact:true}).count(), 0);
  await p.keyboard.press('Escape');
  await settings.waitFor({state:'hidden'});
  await trigger.and(p.locator(':focus')).waitFor();
  await openHomeScreenApp(p);
  await directions.waitFor();
});
onHome('home-screen-invite', 'Installed guest previews a friend’s invitation', 5, {yourSeat:0}, async p => {
  const roomReads = [];
  const writes = [];
  p.on('request', request => {
    const path = new URL(request.url()).pathname;
    if (request.method() !== 'GET') writes.push(path);
    if (path.startsWith('/api/rooms/')) roomReads.push(path);
  });
  const app = await openHomeScreenApp(p);
  const invite = app.getByLabel('Invite link', {exact:true});
  await invite.fill('https://example.invalid/room/not-this-site');
  await invite.press('Enter');
  await app.getByRole('alert').filter({hasText:'Paste a room invitation from this site.'}).waitFor();
  assert.deepEqual(roomReads, [], 'Another site’s invitation must not send a room request');
  await invite.fill(new URL(roomPath(5), p.url()).href);
  await invite.press('Enter');
  const join = button(app, 'Join open seat');
  await join.scrollIntoViewIfNeeded();
  assert.deepEqual(roomReads, [`/api/rooms/${fixtureSlug(5)}`]);
  assert.deepEqual(writes, [], 'Checking an invitation must not claim a seat or create a guest');
}, {standalone:true});
onHome('display-name', 'Edit guest display name', 5, {}, async p => {
  await button(p,'Player menu').click(); await button(p,'Display name').click(); await visible(p,'#guest-name:enabled');
});
onHome('display-name-error', 'Display name validation', 5, {}, async p => {
  await button(p,'Player menu').click(); await button(p, 'Display name').click(); await p.locator('#guest-name').fill('');
  await button(p,'Save name').click(); await visible(p, '#name-error');
});
onHome('experimental', 'Experimental board-size selection', 4, {}, async p => {
  await visible(p, '.board-size-picker');
  if (await difficultyPicker(p).count()) throw Error('4 × 4 should offer Beginner only');
  assert.equal(await p.getByRole('combobox', {name:'Undo', exact:true}).inputValue(), 'off');
  assert.equal(await p.getByRole('link', {name:'My Games', exact:true}).getAttribute('href'), '/my-games');
  await visible(p, '.entry-community .home-screen-app > summary');
});
onHome('experimental-resume', 'Experimental resumable 7 × 7 game', 7, {resume:true}, async p => {
  await chooseSize(p,7); await visible(p, '.entry-resume');
});
onHome('experimental-rules', '7 × 7 board rules expanded', 7, {}, async p => {
  await chooseSize(p,7); await p.locator('.board-size-rules summary').click(); await visible(p,'.board-size-rules[open] p');
});
onHome('experimental-solo-retry', 'Interrupted 6 × 6 start against Intermediate', 6, {failedSoloLevel:'intermediate'}, async p => {
  await chooseSize(p,6); await chooseIntermediate(p); await p.locator('.entry-solo').click();
  await textVisible(p,'Retry 6 × 6 against Intermediate'); await visible(p, '[role=alert]');
});
onHome('experimental-bot-preference', 'Separate experimental bot choices and unsupported-level fallback', 6, {}, async (p, data) => {
  const entry = p.url();
  await chooseSize(p, 6);
  await chooseIntermediate(p);
  await p.reload();
  await chooseSize(p, 6);
  await chooseIntermediate(p);
  await p.locator('.entry-solo').click();
  await showSoloOpening(p, data, 6, 'Intermediate');
  await p.goto(entry);
  await chooseSize(p, 6);
  await difficultyPicker(p).getByRole('radio', {name:'Intermediate', checked:true}).waitFor();
  await chooseSize(p, 7);
  await difficultyPicker(p).getByRole('radio', {name:'Beginner', checked:true}).waitFor();
  await p.evaluate(() => {
    localStorage.setItem('azul.bot-preference.v1.4', 'intermediate');
    localStorage.setItem('azul.bot-preference.v1.6', 'master');
  });
  await p.reload();
  await chooseSize(p, 4);
  await p.locator('.entry-solo').getByText('Against Beginner on a 4 × 4 board.', {exact:true}).waitFor();
  await chooseSize(p, 6);
  await difficultyPicker(p).getByRole('radio', {name:'Beginner', checked:true}).waitFor();
});

for (const n of [5, 4, 6, 7]) {
  const tag = n === 5 ? 'classic' : n + 'x' + n;
  const label = n === 5 ? 'Classic' : n + ' × ' + n;
  const atBoard = (suffix, title, family, fixture, fn, extra) =>
    inRoom(tag + '-' + suffix, label + ' · ' + title, family, n, fixture, fn, extra);
  onHome(tag + '-private-room', label + ' · create private room and invite', n, {}, async p => {
    await chooseSize(p,n); await inviteFriend(p);
    if (n === 5) await button(p, 'Create private game').click();
    await visible(p, '.seats .open-seat'); await p.waitForURL(url => url.pathname === roomPath(n));
    if (n === 4) {
      await button(p,'Add Beginner computer').waitFor();
      if (await difficultyPicker(p).count()) throw Error('4 × 4 waiting rooms should offer Beginner only');
    }
    if (n === 6 || n === 7) {
      await p.getByText('Add a computer',{exact:true}).click();
      await chooseIntermediate(p);
      await button(p,'Add computer').click();
      await textVisible(p,'Azul Bot (Intermediate)');
      if (n === 6) {
        await difficultyPicker(p).getByText('Beginner',{exact:true}).click();
        await textVisible(p,'Azul Bot (Beginner)');
      }
      await button(p,'Remove computer').click();
      await visible(p,'.seats .open-seat');
    }
  });
  onHome(tag + '-solo', label + ' · start a solo match', n, {}, async (p,d) => {
    await chooseSize(p,n);
    const large = n === 6 || n === 7;
    if (large) {
      const entry = p.url();
      await p.locator('.entry-solo').click();
      await showSoloOpening(p,d,n,'Beginner');
      await p.goto(entry,{waitUntil:'domcontentloaded'}); await chooseSize(p,n);
      await chooseIntermediate(p);
    }
    if (n === 5) {
      const resumable = 'sable-round-mosaic-table';
      const path = new URL('/api/my-games/recent-rooms', p.url()).href;
      await p.route(path, route => route.fulfill({json:{rooms:[{
        slug:resumable, variant:5, state:'active', opponentName:'Morgan Lee', activityAt:'2025-01-15T10:00:00Z',
      }]}}));
      const recent = await openRecentGames(p);
      assert.equal(await recent.getByRole('link', {name:'Resume', exact:true}).getAttribute('href'), `/room/${resumable}`);
      await button(recent, 'Close My Games').click();
      await recent.waitFor({state:'hidden'});
      await button(p, 'Start game').press('Enter');
    } else await p.locator('.entry-solo').click();
    await showSoloOpening(p,d,n,large ? 'Intermediate' : 'Beginner');
  });
  atBoard('your-turn', 'two friends, your turn', 'Match', active, async (p,d) => {
    await showBoard(p,d.rooms.active.game); await textVisible(p,'Your turn'); await visible(p,'.tile-group:enabled');
    const {players, anticipatedScores} = d.rooms.active.game;
    for (const [index, player] of players.entries()) {
      const total = anticipatedScores[index];
      const board = p.locator(`[data-draft-seat="${index + 1}"]`);
      const preview = board.locator('.score-preview');
      if (total === player.score) await preview.waitFor({state:'detached'});
      else {
        await preview.waitFor();
        if (await preview.textContent() !== `(${total})`) throw Error('Wrong anticipated score');
      }
    }
  });
  atBoard('opponent-turn', 'two friends, opponent thinking', 'Match', {stage:'opponent'}, async (p,d) => {
    await showBoard(p,d.rooms.opponent.game); await textVisible(p,'Morgan Lee’s turn');
  });
  atBoard('factory-pick', 'select the last factory and inspect its supply', 'Draft', active, async (p,d) => {
    const factory = d.rooms.active.game.factories[n - 1];
    await chooseGroup(p,{source:n, color:factory[0]});
    await visible(p,'.supply-summary');
    await p.locator('.supply').evaluate(node => node.scrollIntoView({block:'start',behavior:'instant'}));
  });
  atBoard('overflow', 'center selection, marker and floor overflow', 'Draft', {stage:'pressure'}, async (p,d) => {
    const move = d.picks.pressure;
    await chooseGroup(p,move); await visible(p, `.own [data-row="${move.row}"] .overflow-note`);
    const labels = await p.locator('.own .overflow-note').allTextContents();
    if (labels.some(label => !/^\d+ to floor$/.test(label.trim()))) throw Error('Overflow labels must use consistent wording');
    await visible(p,'.own [data-row="0"]:enabled');
    await p.locator(`.own [data-row="${move.row}"]`).scrollIntoViewIfNeeded();
  });
  for (const branch of ['active','floor']) {
    const isFloor = branch === 'floor';
    atBoard(isFloor ? 'floor-move' : 'pattern-move', isFloor ? 'send draft to floor' : 'place draft on a pattern line', 'Draft', active, async (p,d) => {
      const move = d.picks[branch];
      await chooseGroup(p,move); await p.locator(`.own [data-row="${move.row}"]:enabled`).click();
      await showBoard(p,d.rooms[isFloor ? 'afterFloor' : 'afterActive'].game);
    });
  }
  atBoard('history', 'live move history', 'Review', active, async p => {
    await openHistory(p); await visible(p,'.history-draft-entry');
  });
  atBoard('snapshot', 'inspect a past draft and the other board', 'Review', active, async (p,d) => {
    await openHistory(p);
    const i = d.landmarks.pastDraft;
    await p.locator(`.history-draft-entry[data-history-index="${i}"]`).click();
    await visible(p,`[data-history-board][data-history-index="${i}"]`);
    await p.locator('.history-board-choices button').nth(1).click();
    await visible(p,'.history-board-choices button[aria-pressed="true"]:nth-of-type(2)');
  });
  atBoard('final', 'final scores, chart and rematch', 'Results', final, async (p,d) => {
    await showResults(p);
    const {players, winners} = d.rooms.final.game;
    const winner = winners[0];
    const outcome = winners.length === 2 ? 'You tied' : winner === 1 ? 'You won' : `${d.rooms.final.seats[1].displayName} won`;
    await heading(p, `${outcome} ${players[winner - 1].score}–${players[2 - winner].score}`);
    if (await p.locator('.player-board .score-preview').count()) throw Error('Final boards must use awarded scores');
    const ordered = await p.locator('.results').evaluate(result => {
      const actions = [...result.querySelectorAll('button, table, .score-history-figure')];
      const rematch = actions.findIndex(action => action.textContent === 'Offer rematch');
      const breakdown = actions.findIndex(action => action.matches('table'));
      const chart = actions.findIndex(action => action.matches('.score-history-figure'));
      const replay = actions.findIndex(action => action.matches('.open-replay'));
      return rematch >= 0 && rematch < breakdown && breakdown < chart && chart < replay;
    });
    if (!ordered) throw Error('Offer rematch and scoring breakdown must precede the chart and replay');
  });
  atBoard('replay', 'replay, final scoring step', 'Review', final, async (p,d) => {
    await showResults(p); await button(p,'Replay match').click();
    await visible(p, 'dialog[aria-label="Match replay"] [data-replay-range]');
    await p.locator('[data-replay-range]').press('End');
    await visible(p, `[data-history-board][data-history-index="${d.landmarks.final}"]`);
    await p.locator('[data-replay-step="-1"]').click();
    await visible(p,'[data-history-board][data-history-kind="scoring"]');
  });
}
inRoom('room-not-found','Unavailable invitation','Room',5,{missing:true},p=>heading(p,'Room not found'));
inRoom('room-unavailable','Room read and retry','Room',7,{roomError:true},p=>textVisible(p,'Connection interrupted. Reconnecting to the room…'));
inRoom('room-full','Both seats taken','Room',6,{seats:'full',yourSeat:0},p=>textVisible(p,'Both seats are taken.'));
inRoom('guest-invite','Guest follows invitation and claims second seat','Room',7,{yourSeat:0},p=>textVisible(p,'Waiting for the host to start.'));
onHome('public-guest','Guest joins an open Classic seat',5,{lobby:'populated',yourSeat:0},async p=>{
  await openPublicLobby(p);
  await p.getByRole('button',{name:/^Join Amber/}).click(); await textVisible(p,'Waiting for the host to start.');
});
onHome('public-host','Host opens a listed Classic game',5,{},async p=>{
  await openPublicLobby(p);
  await button(p,'Open a public game').click(); await visible(p,'.listing-control input:checked');
});
inRoom('room-bot-settings','Select difficulty before seating a Classic computer','Room',5,{},async p=>{
  const open = p.locator('.seats .open-seat');
  await open.getByText('Add a computer',{exact:true}).click();
  await open.getByLabel('Computer difficulty',{exact:true}).selectOption('tactical');
  await open.getByText('Looks past your reply to plan a follow-up draft.',{exact:true}).waitFor();
  const selected = p.waitForResponse(response => response.request().method() === 'POST' && response.url().endsWith('/bot'));
  await open.getByRole('button',{name:'Add computer',exact:true}).click();
  if ((await selected).request().postDataJSON().level !== 'tactical') throw Error('The room did not seat the selected computer');
  await button(p,'Remove computer').waitFor();
  assert.equal(await p.getByRole('combobox', {name:'Undo', exact:true}).inputValue(), 'off');
});
inRoom('room-start','Host starts a two-player 6 × 6 game','Room',6,{seats:'full'},async (p,d)=>{
  await button(p,'Start 6 × 6 game').click(); await showBoard(p,d.rooms.opening.game);
});
inRoom('room-ready','7 × 7 seated bot changed to Intermediate','Room',7,{},async p=>{
  await p.getByText('Add a computer',{exact:true}).click();
  await button(p,'Add computer').click(); await textVisible(p,'Azul Bot (Beginner)');
  await chooseIntermediate(p); await textVisible(p,'Azul Bot (Intermediate)');
  await button(p,'Start 7 × 7 game').waitFor();
});
add('legacy-invite','Legacy UUID invite resolves to canonical Classic room','Room',5,'/r/'+fixtureID(5),{},async p=>{
  await visible(p,'.seats'); await p.waitForURL(url=>url.pathname===roomPath(5));
});
inRoom('copy-link-manual','Blocked clipboard reveals a selectable invitation','Room',7,{},async p=>{
  const open = p.locator('.seats .open-seat');
  await open.getByRole('button',{name:'Copy invite link',exact:true}).click();
  const field = open.getByLabel('Invite link',{exact:true});
  await field.waitFor();
  if (!await field.evaluate(node => node.readOnly && document.activeElement === node &&
    node.selectionStart === 0 && node.selectionEnd === node.value.length)) throw Error('The invite URL was not selected for manual copy');
},{unavailableClipboard:true});
inRoom('match-menu','Table actions and draft hints','Match controls',5,active,p=>menu(p));
inRoom('match-guide','7 × 7 how to play','Match controls',7,active,p=>menu(p,'help'));
inRoom('match-settings','6 × 6 room settings and guest name','Match controls',6,active,async p=>{
  await menu(p,'settings');
  const guide = p.locator('.keyboard-guide');
  const summary = guide.getByText('Keyboard shortcut guide',{exact:true});
  await summary.click();
  await guide.getByText(/Esc clears your pick/).waitFor();
  await summary.click();
  await button(p,'Display name').click();
  await visible(p,'#guest-name:enabled');
});
inRoom('match-leave','Solo leave confirmation','Match controls',7,{...active,bot:'beginner'},async p=>{
  await menu(p); await p.locator('.table-leave').click(); await heading(p,'Leave and close this room?');
});
inRoom('match-interrupted','7 × 7 turn paused on loss of updates','Match',7,active,async (p,d,api)=>{
  await showBoard(p,d.rooms.active.game); api.interruptRoomReads();
  await p.evaluate(()=>window.dispatchEvent(new Event('online'))); await textVisible(p,'Updates interrupted');
});
inRoom('match-dark','7 × 7 active game in dark theme','Match',7,active,async (p,d)=>{
  await showBoard(p,d.rooms.active.game); await button(p,'Switch to light mode').waitFor();
},{theme:'dark'});
inRoom('history-empty','Move history before either player drafts','Review',5,{stage:'opening'},async p=>{
  await openHistory(p); await textVisible(p,'The next draft will appear here.');
});
inRoom('history-partial','Historical room with incomplete recording','Review',6,{...active,history:'partial'},async p=>{
  await openHistory(p); await textVisible(p,'Partial history · Numbers count recorded moves.');
});
inRoom('history-error','History load error and retry','Review',7,{...active,history:'error'},async p=>{
  await openHistory(p); await button(p,'Retry history').waitFor();
});
inRoom('replay-opening','7 × 7 opening replay and full factory supply','Review',7,final,async p=>{
  await showResults(p); await button(p,'Replay match').click(); await visible(p,'[data-history-kind="opening"]'); await visible(p,'.history-factory');
});
inRoom('guest-solo-replay','Guest reviews their Classic solo draft','Review',5,{...final,bot:'beginner'},async (p,data)=>{
  await showResults(p);
  await button(p,'Replay match').click();
  const humanDraft = data.history.events.findIndex(event => event.kind === 'draft' && event.table.lastMove?.seat === 1);
  if (humanDraft < 1) throw Error('Expected a recorded human draft in the Classic solo match');
  const slider = p.getByRole('slider', {name:'Choose a recorded step'});
  for (let i = 0; i < humanDraft; i++) await slider.press('ArrowRight');
  await visible(p,`[data-history-kind="draft"][data-history-index="${humanDraft}"]`);
  await visible(p,'[data-replay-seat="1"][aria-pressed="true"]');
  await p.locator('[data-explain-move]').waitFor({state:'detached'});
});
inRoom('guest-solo-turn','Guest chooses a legal draft against Beginner','Play',5,{...active,bot:'beginner'},async (p,data)=>{
  await showBoard(p,data.rooms.active.game);
  await heading(p,'Azul Bot (Beginner)');
  await textVisible(p,'Your turn');
  const move = data.picks.active;
  await chooseGroup(p,move);
  await visible(p,`.own button[data-row="${move.row}"]:enabled`);
  await p.locator('[data-live-coach]').waitFor({state:'detached'});
});
inRoom('score-checkpoints','Accessible final chart data expanded','Results',7,final,async p=>{
  await showResults(p); await p.locator('.score-history-data summary').click(); await visible(p,'.score-history-data[open] table');
});
inRoom('bot-result','Completed solo game and rematch action','Results',6,{...final,bot:'beginner'},async p=>{
  await showResults(p); await button(p,'Rematch').waitFor();
});
inRoom('rematch-outgoing','Offer a second human game','Results',5,final,async p=>{
  await showResults(p); await button(p,'Offer rematch').click(); await button(p,'Cancel offer').waitFor();
});
inRoom('rematch-incoming','Friend offers another 7 × 7 game','Results',7,offerFromGuest,showRematch);
inRoom('rematch-declined','Decline a 7 × 7 rematch','Results',7,offerFromGuest,async p=>{
  await showRematch(p); await button(p,'Decline').click(); await textVisible(p,'You declined the rematch.');
});

export async function prepareScreen(page, screen, baseURL, fixtureData) {
  const guard = await installMockApi(page, baseURL, screen, fixtureData);
  if (screen.standalone) {
    await page.addInitScript(() => Object.defineProperty(navigator, 'standalone', {value:true}));
  }
  if (screen.unavailableClipboard) {
    await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', {configurable:true, value:undefined}));
  }
  try {
    await page.goto(new URL(screen.path, baseURL).href, {waitUntil:'domcontentloaded'});
    await screen.prepare(page,fixtureData.variants[screen.variant],guard);
    guard.assertClean();
  } catch (error) {
    guard.assertClean();
    throw error;
  }
  return guard;
}
