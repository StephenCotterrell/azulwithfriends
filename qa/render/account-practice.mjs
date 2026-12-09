// These ordinary accounts receive free practice and are outside the paid allowlist.
// Only the two isolated owners’ opening deals and Clerk sessions are fixtures.
import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { checkYellow, stageDraft, tryAgain } from './staged-coach.mjs';
import { readInviteLink } from './invite-link.mjs';

const root = '/api/practice/rooms/';
const yellow = {source: 5, color: 'yellow', row: 1};
const floorText = 'If the round scored now, the floor would cost 1 point with line 1 and 0 with line 2.';
const coach = page => page.getByRole('switch', {name: 'Coach mode', exact: true});
const start = page => page.getByRole('button', {name: 'Start practice game', exact: true});
const panel = page => page.getByRole('region', {name: 'Tentative draft', exact: true});
const pathname = request => new URL(request.url()).pathname;

async function payload(response, status = 200) {
  assert.equal(response.status(), status, pathname(response));
  return response.json();
}

async function position(page, slug, headers) {
  const [room, history] = await Promise.all(['', '/history'].map(async suffix =>
    payload(await page.request.get(root + slug + suffix, {headers}))));
  return {room, history};
}

async function capture(page, width, label = 'account-practice') {
  const directory = process.env.AZUL_ACCOUNT_PRACTICE_SCREENSHOTS;
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
  if (!directory) return;
  await mkdir(directory, {recursive: true});
  await page.screenshot({path: join(directory, `${label}-${width}.png`), fullPage: true});
}

async function playOwnPractice({page, name, width, openMyGames, bearer}) {
  const touch = width === 390;
  const headers = bearer(name);
  const requests = [];
  page.on('request', request => requests.push(request));
  await page.setViewportSize({width, height: touch ? 844 : 900});
  await openMyGames(page);
  if (name === 'other') {
    const signIn = page.getByRole('button', {name: 'Sign in', exact: true});
    await signIn.waitFor();
    assert.equal(await start(page).count(), 0);
    await signIn.tap();
  }
  await start(page).waitFor();
  await capture(page, width, 'my-games-practice-entry');
  const creation = page.waitForResponse(r => pathname(r) === '/api/practice/solo-games' && r.request().method() === 'POST');
  if (touch) await start(page).tap();
  else await start(page).click();
  const created = await creation;
  assert.equal(created.status(), 201);
  assert.equal(await created.request().headerValue('authorization'), headers.Authorization);
  const {id} = created.request().postDataJSON();
  await page.waitForURL(url => url.pathname.startsWith('/practice/room/'));
  const slug = new URL(page.url()).pathname.split('/').filter(Boolean).at(-1);
  const before = await position(page, slug, headers);
  assert.equal(before.room.id, id);
  assert.equal(before.room.yourSeat, 1);
  assert.equal(before.room.seats[1].botLevel, 'beginner');
  assert.equal(before.room.listed, false);
  assert.deepEqual(before.history.events.map(event => event.kind), ['opening']);
  await coach(page).waitFor();
  assert.equal(await coach(page).getAttribute('aria-checked'), 'true', 'practice must open in coaching mode');
  const stagePath = root + id + '/coach/stage';
  const draft = async () => stageDraft(page, stagePath, before.room.game, yellow, !touch, false);
  const first = await draft();
  checkYellow(first.advice);
  assert.notEqual(first.advice.questionsAvailable, true);
  const why = panel(page).getByRole('button', {name: 'Why this move?', exact: true});
  if (touch) await why.tap();
  else await why.press('Enter');
  const answer = panel(page).locator('[data-stage-explanation]');
  await answer.getByRole('heading', {name: 'Why this matters', exact: true}).waitFor();
  assert.deepEqual(await answer.locator('p').allTextContents(), [floorText]);
  assert.equal(await panel(page).getByRole('button', {name: 'Explain with AI'}).count(), 0);
  assert.equal(await panel(page).getByRole('button', {name: 'Ask about this move'}).count(), 0);
  const unentitled = await page.request.post(stagePath + '/question', {headers, data: {
    matchId: before.room.game.matchId, revision: before.room.game.revision, move: yellow,
    receipt: first.advice.receipt, question: 'How would this affect my score?',
  }});
  await rejected(unentitled, [404]);
  assert.equal(await page.locator('[data-live-coach], [data-live-bot-pick], [data-explain-move]').count(), 0);
  await capture(page, width);
  await tryAgain(page, yellow, !touch, first.scroll);
  assert.deepEqual(await position(page, slug, headers), before, 'Try again changed the protected room or replay');

  // Return through the room’s own link and resume the same revision.
  await page.getByRole('link', {name: 'Back to My Games', exact: true}).click();
  const resume = page.getByRole('link', {name: 'Resume practice', exact: true});
  await resume.click();
  await page.waitForURL(url => url.pathname === '/practice/room/' + slug);
  assert.equal(await coach(page).getAttribute('aria-checked'), 'true');
  assert.deepEqual(await position(page, slug, headers), before);
  const reviewed = await draft();
  const kept = page.waitForResponse(r => pathname(r).endsWith('/coach/stage/keep') && r.request().method() === 'POST');
  const keep = panel(page).getByRole('button', {name: 'Keep move', exact: true});
  if (touch) await keep.tap();
  else await keep.press('Enter');
  const commit = await kept;
  assert.deepEqual(commit.request().postDataJSON(),
    {matchId: before.room.game.matchId, revision: before.room.game.revision, move: yellow, receipt: reviewed.advice.receipt});
  const saved = await payload(commit);
  await page.locator(`.game-table[data-game-revision="${saved.game.revision}"]`).waitFor();
  const after = await position(page, slug, headers);
  const moves = after.history.events.slice(before.history.events.length).filter(e => e.kind === 'draft').map(e => e.table.lastMove);
  assert.deepEqual(moves.map(move => move.seat), [1, 2]);
  assert.deepEqual([moves[0].source, moves[0].color, moves[0].row], [5, 'yellow', 1]);
  assert.equal(requests.filter(r => pathname(r) === '/api/practice/solo-games' && r.method() === 'POST').length, 1);
  assert.equal(requests.filter(r => pathname(r).endsWith('/coach/stage/keep') && r.method() === 'POST').length, 1);
  assert(!requests.some(r => pathname(r).startsWith('/api/labs') || pathname(r).endsWith('/explain') ||
    pathname(r).endsWith('/moves') || pathname(r).startsWith('/api/rooms/')), 'practice contacted a Labs, paid or ordinary room route');
  return {slug, id, game: saved.game};
}

async function practiceWithoutStaging(page, room, headers) {
  await coach(page).tap();
  assert.equal(await coach(page).getAttribute('aria-checked'), 'false');
  // Exercise the same bfcache page lifecycle the authenticated board listens
  // to without depending on the local window manager hiding a background tab.
  await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pagehide', {persisted: true})));
  await page.locator('.game-table').waitFor({state: 'detached'});
  await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pageshow', {persisted: true})));
  await coach(page).waitFor();
  assert.equal(await coach(page).getAttribute('aria-checked'), 'false', 'returning to this signed room changed Coach mode');

  const before = await position(page, room.slug, headers);
  const move = before.room.game.legalMoves.find(m => m.source > 0 && m.row > 0);
  assert(move);
  await page.locator(`button.tile-group[data-source="${move.source}"][data-color="${move.color}"]:enabled`).first().tap();
  const committed = page.waitForResponse(r => pathname(r).endsWith('/moves') && r.request().method() === 'POST');
  await page.locator(`.own button[data-row="${move.row}"]:enabled`).tap();
  const response = await committed;
  assert(pathname(response).startsWith(root));
  const saved = await payload(response);
  await page.locator(`.game-table[data-game-revision="${saved.game.revision}"]`).waitFor();
  assert.equal(await panel(page).count(), 0);
  const undone = page.waitForResponse(r => pathname(r).endsWith('/undo') && r.request().method() === 'POST');
  await page.getByRole('button', {name: 'Undo', exact: true}).tap();
  const undoResponse = await undone;
  assert(pathname(undoResponse).startsWith(root));
  const restored = await payload(undoResponse);
  await page.locator(`.game-table[data-game-revision="${restored.game.revision}"]`).waitFor();
  assert.deepEqual((await position(page, room.slug, headers)).history.events, before.history.events);
  return restored.game;
}

async function rejected(response, statuses) {
  assert(statuses.includes(response.status()), `${pathname(response)} returned ${response.status()}`);
  assert(!/"(?:players|factories|receipt|events|lessons)"\s*:/.test(await response.text()), 'denied response exposed coaching or game data');
}

async function otherSeatOrAccount(page, room, headers) {
  const path = root + room.slug;
  const move = room.game.legalMoves[0];
  const data = {matchId: room.game.matchId, revision: room.game.revision, move};
  await rejected(await page.request.get(path, {headers}), [403, 404]);
  await rejected(await page.request.get(path + '/history', {headers}), [403, 404]);
  await rejected(await page.request.post(path + '/coach/stage', {data, headers}), [403, 404]);
  await rejected(await page.request.post(path + '/moves', {data: {matchId: data.matchId, revision: data.revision, ...move}, headers}), [403, 404]);
}

async function publicMultiplayer(host, guest) {
  await host.goto('/');
  await host.getByRole('button', {name: /^Invite a friend/}).click();
  await host.getByRole('button', {name: 'Create private game'}).click();
  await guest.goto(await readInviteLink(host));
  await host.getByRole('button', {name: 'Start game', exact: true}).click();
  for (const page of [host, guest]) {
    await page.locator('.game-table').waitFor();
    assert.equal(await coach(page).count(), 0);
    assert.equal(await panel(page).count(), 0);
  }
  return new URL(host.url()).pathname.split('/').filter(Boolean).at(-1);
}

export async function checkAccountPractice({openProfile, openMyGames, bearer}) {
  const profiles = [];
  try {
    for (const opts of [{initial: 'owner'}, {signInAs: 'other', touch: true}, {}]) profiles.push(await openProfile(opts));
    const [a, b, guest] = await Promise.all(profiles.map(profile => profile.context.newPage()));
    const first = await playOwnPractice({page: a, name: 'owner', width: 1280, openMyGames, bearer});
    const second = await playOwnPractice({page: b, name: 'other', width: 390, openMyGames, bearer});
    assert.notEqual(first.id, second.id);
    await practiceWithoutStaging(b, second, bearer('other'));
    const baseline = await position(a, first.slug, bearer('owner'));
    await otherSeatOrAccount(a, first, bearer('other'));  // original seat, wrong account
    await otherSeatOrAccount(b, first, bearer('owner'));  // right account, other owner's seat
    await otherSeatOrAccount(b, first, bearer('other'));  // unrelated account and seat
    await rejected(await a.request.get(root + first.slug), [401]);  // correct seat, signed out
    await rejected(await a.request.get('/api/rooms/' + first.slug), [403, 404]);
    await rejected(await a.request.get('/api/rooms/' + first.slug + '/history'), [403, 404]);
    await rejected(await a.request.get('/api/labs', {headers: bearer('owner')}), [404]);
    assert.deepEqual(await position(a, first.slug, bearer('owner')), baseline);
    await guest.bringToFront();
    await guest.goto('/practice/room/' + first.slug);
    await guest.getByText('Sign in to open this practice game.', {exact: true}).waitFor();
    assert.equal(await guest.locator('.game-table').count(), 0);
    await guest.getByRole('link', {name: 'Back to My Games', exact: true}).click();
    await guest.getByRole('heading', {name: 'My Games', exact: true}).waitFor();
    assert.equal(await start(guest).count(), 0);
    const multiplayer = await publicMultiplayer(a, guest);
    await rejected(await a.request.get(root + multiplayer, {headers: bearer('owner')}), [403, 404]);
    await b.bringToFront();
    await b.goto('/practice/room/' + first.slug);
    await b.getByText('This practice game is unavailable for this account and browser.', {exact: true}).waitFor();
    assert.equal(await b.locator('.game-table').count(), 0);

    // A second tab signs out through the real account controls while the
    // original tab still holds its owner’s active practice URL and seat cookie.
    await b.goto('/practice/room/' + second.slug);
    await coach(b).waitFor();
    const accountTab = await b.context().newPage();
    await openMyGames(accountTab);
    await accountTab.getByRole('button', {name: 'Sign out', exact: true}).click();
    await accountTab.getByRole('button', {name: 'Sign in', exact: true}).waitFor();
    await b.bringToFront();
    await b.getByText('Sign in to open this practice game.', {exact: true}).waitFor();
    assert.equal(await b.locator('.game-table').count(), 0);
    assert.equal(await panel(b).count(), 0);
    await b.reload();
    await b.getByText('Sign in to open this practice game.', {exact: true}).waitFor();
    assert.equal(await b.locator('.game-table').count(), 0);
    for (const profile of profiles) assert.deepEqual(profile.offOrigin, []);
    console.log('Two ordinary accounts started and resumed separate free practice games through My Games. Desktop keyboard and 390px touch revealed the rule-based yellow lesson; Try again restored the board, and Keep recorded one draft plus one bot reply. Guest, wrong-account, wrong-seat, public-room and multiplayer paths were denied coaching.');
  } finally { await Promise.all(profiles.map(profile => profile.context.close())); }
}

export { panel, pathname, payload, position, start };
