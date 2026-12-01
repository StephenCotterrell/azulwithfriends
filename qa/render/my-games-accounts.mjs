// Invoked by TestMyGamesAccountsInBrowser with two real loopback Go apps and test-only Clerk identities.
import assert from 'node:assert/strict';
import { mkdir, readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { chromium } from 'playwright';

const enabled = loopback(process.env.AZUL_MY_GAMES_ACCOUNT_TEST_ORIGIN);
const disabled = loopback(process.env.AZUL_MY_GAMES_ACCOUNT_TEST_DISABLED_ORIGIN);
const sessions = JSON.parse(await readFile(process.env.AZUL_MY_GAMES_ACCOUNT_TEST_SESSIONS, 'utf8'));
const screenshots = process.env.AZUL_MY_GAMES_ACCOUNT_SCREENSHOTS;
const guestPath = '/api/my-games';
const accountPath = '/api/my-games/account';
const claimPath = `${accountPath}/claim`;
const historyCookie = 'azul_history_local';

function loopback(value) {
  const url = new URL(value);
  assert.equal(url.protocol, 'http:');
  assert(['localhost', '127.0.0.1', '[::1]'].includes(url.hostname));
  return url.origin;
}

// Present the browser resources that the React Clerk SDK normally obtains
// from ClerkJS. The API is still responsible for validating every bearer.
function offlineClerk({origin, sessions, initial, chooser, standalone}) {
  if (location.origin !== origin) return;
  if (standalone) Object.defineProperty(navigator, 'standalone', {value: true});
  if (!/^\/my-games(?:\/|$)/.test(location.pathname)) return;
  const key = 'azul.test.clerk-status';
  const listeners = new Set();
  function activate(name, save = true) {
    if (save) localStorage.setItem(key, name || 'signed-out');
    const identity = sessions[name];
    const user = identity ? {id: identity.claims.sub, firstName: 'Test player'} : null;
    const session = identity ? {
      id: identity.claims.sid, user, status: 'active', lastActiveToken: {jwt: {claims: identity.claims}},
      getToken: async () => identity.token,
    } : null;
    Object.assign(window.Clerk, {user, session, client: {sessions: session ? [session] : []}});
    const resources = {client: window.Clerk.client, session, user, organization: null};
    window.Clerk.__internal_lastEmittedResources = resources;
    for (const listener of listeners) listener(resources);
  }
  window.Clerk = {
    loaded: true,
    status: 'ready',
    on(event, listener) { if (event === 'status') queueMicrotask(() => listener('ready')); },
    off() {},
    addListener(listener, options) {
      listeners.add(listener);
      if (!options?.skipInitialEmit) listener(this.__internal_lastEmittedResources);
      return () => listeners.delete(listener);
    },
    openSignIn() { activate(chooser); },
    openSignUp() { activate(chooser); },
    async signOut() { activate(null); },
  };
  activate(localStorage.getItem(key) || initial);
  window.addEventListener('storage', event => {
    if (event.key === key) activate(event.newValue, false);
  });
}

async function openContext(browser, origin, {initial = null, chooser = null, standalone = false} = {}) {
  const context = await browser.newContext({baseURL: origin, viewport: {width: 390, height: 844}, serviceWorkers: 'block'});
  const offOrigin = [];
  await context.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin === origin) return route.continue();
    offOrigin.push(url.origin);
    return route.abort('blockedbyclient');
  });
  if (origin === enabled) await context.addInitScript(offlineClerk, {origin, sessions, initial, chooser, standalone});
  else if (standalone) await context.addInitScript(() => Object.defineProperty(navigator, 'standalone', {value: true}));
  return {context, offOrigin};
}

async function screenshot(page, name) {
  if (!screenshots) return;
  await mkdir(screenshots, {recursive: true});
  await page.screenshot({fullPage: true, path: join(screenshots, `${name}.png`)});
}

function matchList(page) {
  return page.getByRole('list', {name: 'Completed matches'}).getByRole('listitem');
}

async function openMyGames(page) {
  await page.goto('/');
  await page.getByRole('link', {name: 'My Games', exact: true}).click();
  await page.getByRole('heading', {name: 'My Games', exact: true}).waitFor();
}

async function startSolo(page) {
  await page.goto('/');
  await page.getByRole('button', {name: /Play the computer/}).click();
  await page.getByRole('button', {name: 'Start against Beginner', exact: true}).click();
  await page.locator('.game-table').waitFor();
  const slug = new URL(page.url()).pathname.split('/').at(-1);
  const response = await page.request.get(`/api/rooms/${slug}`);
  assert.equal(response.status(), 200);
  const room = await response.json();
  assert.equal(room.yourSeat, 1);
  return room.game;
}

async function draft(page, game) {
  assert.equal(game.turn, 1);
  assert(game.legalMoves.length > 0);
  const {source, color, row} = game.legalMoves.reduce((best, move) =>
    move.row > 0 && (best.row === 0 || move.row < best.row) ? move : best);
  const table = page.locator(`.game-table[data-game-revision="${game.revision}"]`);
  await table.locator(`button[data-source="${source}"][data-color="${color}"]:enabled`).first()
    .evaluate(button => button.click());
  const accepted = page.waitForResponse(response => response.url().endsWith('/moves') && response.request().method() === 'POST');
  await table.locator(`.own button[data-row="${row}"]:enabled`).evaluate(button => button.click());
  const response = await accepted;
  assert.equal(response.status(), 200);
  return (await response.json()).game;
}

async function finishSolo(page) {
  let game = await startSolo(page);
  const start = game.revision;
  while (!game.finished) {
    assert(game.revision < start + 600, 'solo test game did not finish');
    game = await draft(page, game);
  }
  await page.getByRole('region', {name: 'Game result'}).waitFor();
  return game.matchId;
}

function bearer(name) {
  return {Authorization: `Bearer ${sessions[name].token}`};
}

async function accountGames(page, name) {
  const response = await page.request.get(accountPath, {headers: bearer(name)});
  assert.equal(response.status(), 200);
  assert.match(response.headers()['cache-control'], /no-store/);
  return (await response.json()).matches;
}

async function openClaim(page, count) {
  await page.getByRole('button', {name: 'Add games to account', exact: true}).click();
  await page.getByText(new RegExp(`\\b${count} completed games?\\b`, 'i')).waitFor();
  await page.getByRole('button', {name: 'Confirm transfer', exact: true}).waitFor();
}

function claimResponse(response) {
  return new URL(response.url()).pathname === claimPath && response.request().method() === 'POST';
}

async function verifyDisabled(browser) {
  const {context, offOrigin} = await openContext(browser, disabled, {standalone: true});
  try {
    const page = await context.newPage();
    const config = await page.request.get(`${accountPath}/config`);
    assert.equal(config.status(), 200);
    assert.deepEqual(await config.json(), {enabled: false});
    const accountRequests = [];
    page.on('request', request => {
      if (new URL(request.url()).pathname.startsWith(accountPath)) accountRequests.push(request);
    });
    const game = await draft(page, await startSolo(page));
    await page.reload();
    await page.locator(`.game-table[data-game-revision="${game.revision}"]`).waitFor();
    assert.equal(accountRequests.length, 0, 'guest entry loaded the account feature');
    assert.equal(await page.evaluate(() => !!window.Clerk), false);
    await openMyGames(page);
    await page.getByText('No completed games yet.', {exact: true}).waitFor();
    assert.equal(await page.getByRole('button', {name: 'Sign in', exact: true}).count(), 0);
    assert.equal((await page.request.get(accountPath)).status(), 404);
    assert.deepEqual(offOrigin, []);
    console.log('Account-disabled app: standalone-style guest entry, draft, resume and My Games passed.');
  } finally { await context.close(); }
}

async function verifyConcurrentClaim(context, page, parallel, count) {
  const responses = [];
  const bothArrived = Promise.withResolvers();
  let arrived = 0;
  const url = enabled + claimPath;
  const forward = async route => {
    if (route.request().method() !== 'POST') return route.fallback();
    if (++arrived === 2) bothArrived.resolve();
    await bothArrived.promise;
    const response = await route.fetch();
    responses.push({status: response.status(), body: await response.json()});
    if (route.request().frame().page() === page) return route.abort('failed');
    return route.fulfill({response});
  };
  await context.route(url, forward);
  try {
    const accepted = parallel.waitForResponse(claimResponse);
    await Promise.all([page, parallel].map(tab => tab.getByRole('button', {name: 'Confirm transfer', exact: true}).click()));
    assert.equal((await accepted).status(), 200);
    await page.getByRole('button', {name: 'Retry transfer', exact: true}).waitFor();
  } finally {
    bothArrived.resolve();
    await context.unroute(url, forward);
  }
  const returned = page.waitForResponse(claimResponse);
  await page.getByRole('button', {name: 'Retry transfer', exact: true}).click();
  const retried = await returned;
  responses.push({status: retried.status(), body: await retried.json()});
  const receipt = {status: 200, body: {gameCount: count, addedCount: count}};
  assert.deepEqual(responses, [receipt, receipt, receipt], 'concurrent confirmations and a lost response must return the same receipt');
}

async function verifyOwner(browser) {
  const {context, offOrigin} = await openContext(browser, enabled, {chooser: 'owner'});
  try {
    const [page, game] = await Promise.all([context.newPage(), context.newPage()]);
    const config = await page.request.get(`${accountPath}/config`);
    assert.equal(config.status(), 200);
    assert((await config.json()).publishableKey?.startsWith('pk_test_'));
    const first = await finishSolo(game);
    const roomURL = game.url();
    await openMyGames(page);
    await matchList(page).first().waitFor();
    assert.equal(await matchList(page).count(), 1);
    assert.equal((await page.request.get(accountPath)).status(), 401, 'guest history credential must not authorize account history');
    assert.equal((await page.request.post(claimPath, {data: {count: 1}, headers: {Origin: enabled}})).status(), 401);
    const cookie = (await context.cookies()).find(cookie => cookie.name === historyCookie);
    assert(cookie?.httpOnly);

    await page.getByRole('button', {name: 'Create account', exact: true}).click();
    await page.getByRole('button', {name: 'Account games', exact: true}).waitFor();
    assert.deepEqual(await accountGames(page, 'owner'), [], 'sign-in must not import history');
    await openClaim(page, 1);
    await page.getByRole('button', {name: 'Cancel', exact: true}).click();
    assert.deepEqual(await accountGames(page, 'owner'), [], 'cancel must leave the guest history unclaimed');
    await openClaim(page, 1);

    const second = await finishSolo(game);
    assert.notEqual(first, second);
    const changed = page.waitForResponse(claimResponse);
    await page.getByRole('button', {name: 'Confirm transfer', exact: true}).click();
    const stale = await changed;
    assert.equal(stale.status(), 409);
    assert.equal((await stale.json()).count, 2);
    await page.getByText(/\b2 completed games\b/i).waitFor();
    assert.deepEqual(await accountGames(page, 'owner'), [], 'a changed count must wait for a new confirmation');
    await openClaim(page, 2);
    await screenshot(page, 'account-transfer-confirmation');
    const otherPreview = await page.request.get(claimPath, {headers: bearer('other')});
    assert.equal(otherPreview.status(), 200);
    const {confirmation: otherConfirmation, count: previewCount} = await otherPreview.json();
    assert.equal(previewCount, 2);
    assert(typeof otherConfirmation === 'string' && otherConfirmation.length > 0);

    const parallel = await context.newPage();
    await openMyGames(parallel);
    await openClaim(parallel, 2);
    await verifyConcurrentClaim(context, page, parallel, 2);
    await matchList(page).nth(1).waitFor();
    const owned = await accountGames(page, 'owner');
    assert.equal(owned.length, 2);
    assert.deepEqual(new Set(owned.map(match => match.matchId)), new Set([first, second]));
    assert.deepEqual((await (await page.request.get(guestPath)).json()).matches, []);
    assert.equal((await page.request.get(`${guestPath}/${encodeURIComponent(first)}/replay`)).status(), 404);
    await screenshot(page, 'imported-account-history');

    await page.getByRole('button', {name: 'Sign out', exact: true}).click();
    await page.getByRole('button', {name: 'Sign in', exact: true}).waitFor();
    await page.getByText('No completed games yet.', {exact: true}).waitFor();
    assert.equal(await matchList(page).count(), 0, 'account-only results survived sign-out');
    await parallel.getByRole('button', {name: 'Sign in', exact: true}).waitFor();
    assert.equal(await matchList(parallel).count(), 0, 'account-only results survived sign-out in another tab');
    await game.goto(roomURL);
    await game.getByRole('region', {name: 'Game result'}).waitFor();
    const freshGames = [await finishSolo(game), await finishSolo(game)];
    const fresh = (await context.cookies()).find(next => next.name === historyCookie);
    assert(fresh && fresh.value !== cookie.value,
      'guest play after sign-out reused a consumed history credential');
    const rotated = await page.request.get(claimPath, {headers: bearer('other')});
    assert.equal(rotated.status(), 200);
    assert.equal((await rotated.json()).count, previewCount);
    const mismatched = await page.request.post(claimPath, {
      data: {count: previewCount, confirmation: otherConfirmation}, headers: {...bearer('other'), Origin: enabled},
    });
    assert.equal(mismatched.status(), 409, 'an earlier consent could be used with a different cookie and the same count');
    const currentGames = (await (await page.request.get(guestPath)).json()).matches;
    assert.deepEqual(new Set(currentGames.map(match => match.matchId)), new Set(freshGames));
    assert.deepEqual(offOrigin, []);
    console.log('Concurrent confirmations and a dropped response imported the two confirmed games. Sign-out preserved guest play, and the old consent could not claim two new games.');
    return {matches: [first, second], consumedCookie: cookie, otherConfirmation};
  } finally { await context.close(); }
}

async function verifySeparateProfiles(browser, {matches, consumedCookie, otherConfirmation}) {
  for (const identity of ['elsewhere', 'other', 'unverified']) {
    const {context, offOrigin} = await openContext(browser, enabled, identity === 'elsewhere'
      ? {chooser: identity} : {initial: identity});
    try {
      const page = await context.newPage();
      assert.equal((await context.cookies()).length, 0, 'separate profile inherited a guest cookie');
      const replayPath = `/my-games/account/${encodeURIComponent(matches[0])}/replay`;
      const replayAPI = `/api${replayPath}`;
      if (identity === 'elsewhere') {
        await openMyGames(page);
        await page.getByRole('button', {name: 'Sign in', exact: true}).click();
        await matchList(page).nth(1).waitFor();
        assert.deepEqual(new Set((await accountGames(page, identity)).map(match => match.matchId)), new Set(matches));
        await page.getByRole('link', {name: 'Replay match'}).and(page.locator(`[href="${replayPath}"]`)).click();
        await page.getByRole('heading', {name: 'Opening deal', exact: true}).waitFor();
        await page.getByRole('slider', {name: 'Choose a recorded step'}).press('End');
        await page.locator('[data-history-kind="final"]').waitFor();
        await screenshot(page, 'account-replay-second-browser');
      } else {
        const replay = await page.request.get(replayAPI, {headers: bearer(identity)});
        assert.equal(replay.status(), identity === 'other' ? 404 : 401);
        assert.match(replay.headers()['cache-control'], /no-store/);
        assert.equal(await replay.text().then(body => body.includes('"events"')), false);
        await page.goto(replayPath);
        await page.getByRole('heading', {name: 'Match replay', exact: true}).waitFor();
        if (identity === 'other') await page.getByText('This replay is unavailable for this account.', {exact: true}).waitFor();
        else await page.getByRole('alert').filter({hasText: 'Sign in with a verified session'}).waitFor();
        assert.equal(await page.getByRole('slider').count(), 0);
        const confirmation = {count: matches.length, confirmation: otherConfirmation};
        const headers = {...bearer(identity), Origin: enabled};
        await context.addCookies([consumedCookie]);
        const claim = await page.request.post(claimPath, {data: confirmation, headers});
        assert.equal(claim.status(), identity === 'other' ? 404 : 401);
        if (identity === 'other') assert.deepEqual(await accountGames(page, identity), []);
      }
      assert.deepEqual(offOrigin, []);
    } finally { await context.close(); }
  }
  console.log('Same verified account in another browser profile recovered both matches and replay. Other and unverified identities were denied.');
}

const browser = await chromium.launch({executablePath: process.env.CHROMIUM_EXECUTABLE});
try {
  await verifyDisabled(browser);
  await verifySeparateProfiles(browser, await verifyOwner(browser));
} finally { await browser.close(); }
