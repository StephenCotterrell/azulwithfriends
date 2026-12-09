// Invoked by TestMyGamesAccountsInBrowser with two real loopback Go apps and test-only Clerk identities.
import assert from 'node:assert/strict';
import { mkdir, readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { chromium } from 'playwright';
import { checkAccountPractice } from './account-practice.mjs';
import { checkPracticeQuestions } from './practice-questions.mjs';
import { openAllGames, openRecentGames } from './recent-games.mjs';

const enabled = loopback(process.env.AZUL_MY_GAMES_ACCOUNT_TEST_ORIGIN);
const disabled = loopback(process.env.AZUL_MY_GAMES_ACCOUNT_TEST_DISABLED_ORIGIN);
const sessions = JSON.parse(await readFile(process.env.AZUL_MY_GAMES_ACCOUNT_TEST_SESSIONS, 'utf8'));
const screenshots = process.env.AZUL_MY_GAMES_ACCOUNT_SCREENSHOTS;
const guestPath = '/api/my-games';
const accountPath = '/api/my-games/account';
const claimPath = `${accountPath}/claim`;
const historyCookie = 'azul_history_local';
const autoLinkNotice = 'Sign in or create an account to save games from this browser automatically and keep them if you switch devices or clear your browser data.';

function loopback(value) {
  const url = new URL(value);
  assert.equal(url.protocol, 'http:');
  assert(['localhost', '127.0.0.1', '[::1]'].includes(url.hostname));
  return url.origin;
}

// Present the browser resources that the React Clerk SDK normally obtains
// from ClerkJS. The API is still responsible for validating every bearer.
function offlineClerk({origin, sessions, initial, signInAs, signUpAs, standalone}) {
  if (location.origin !== origin) return;
  if (standalone) Object.defineProperty(navigator, 'standalone', {value: true});
  if (location.pathname !== '/' && !/^\/my-games(?:\/|$)/.test(location.pathname) && !location.pathname.startsWith('/practice/room/')) return;
  const key = 'azul.test.clerk-status';
  const listeners = new Set();
  function activate(name, save = true) {
    if (save) localStorage.setItem(key, name || 'signed-out');
    const identity = sessions[name];
    const user = identity ? {id: identity.claims.sub, firstName: name === 'other' ? 'Test player B' : 'Test player A'} : null;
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
    openSignIn() { activate(signInAs); },
    openSignUp() { activate(signUpAs); },
    async signOut() { activate(null); },
  };
  activate(localStorage.getItem(key) || initial);
  window.addEventListener('storage', event => {
    if (event.key === key) activate(event.newValue, false);
  });
}

async function openContext(browser, origin, {initial = null, signInAs = null, signUpAs = signInAs, standalone = false, touch = false} = {}) {
  const context = await browser.newContext({baseURL: origin, viewport: {width: 390, height: 844}, hasTouch: touch, serviceWorkers: 'block'});
  const offOrigin = [];
  // Leave the loopback requests to the page's transfer/retry handlers.
  await context.route(url => url.origin !== origin, route => {
    offOrigin.push(new URL(route.request().url()).origin);
    return route.abort('blockedbyclient');
  });
  if (origin === enabled) await context.addInitScript(offlineClerk, {origin, sessions, initial, signInAs, signUpAs, standalone});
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
  await page.bringToFront();
  await page.goto('/');
  const home = page.getByRole('region', {name: 'Play the computer'});
  await home.getByRole('button', {name: /computer opponent/}).waitFor();
  assert.equal(await home.getByRole('button', {name: 'Start game', exact: true}).isEnabled(), true);
  await openAllGames(page);
}

async function startSolo(page) {
  await page.goto('/');
  const card = page.getByRole('region', {name: 'Play the computer'});
  assert.equal(await card.getByRole('button', {name: 'Beginner, computer opponent', exact: true}).innerText(), 'Beginner');
  await card.getByRole('button', {name: 'Start game', exact: true}).click();
  await page.locator('.game-table').waitFor();
  assert.equal(await page.locator('[data-live-coach]').count(), 0, 'ordinary Classic Beginner matches keep guest play free of coaching controls');
  return roomGame(page);
}

async function roomGame(page) {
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
  return finishRoom(page, await startSolo(page));
}

async function finishRoom(page, game) {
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

async function assertAccountGames(page, name, matchIds) {
  const matches = await accountGames(page, name);
  assert.equal(matches.length, matchIds.length);
  assert.deepEqual(new Set(matches.map(match => match.matchId)), new Set(matchIds));
}

async function browserGames(page) {
  const response = await page.request.get(guestPath);
  assert.equal(response.status(), 200);
  return (await response.json()).matches.map(match => match.matchId);
}

function guestReplay(matchId) {
  return `${guestPath}/${encodeURIComponent(matchId)}/replay`;
}

async function assertNoManualTransfer(page) {
  assert.equal(await page.getByRole('button', {name: 'Add games to account', exact: true}).count(), 0);
  assert.equal(await page.getByRole('button', {name: 'Confirm transfer', exact: true}).count(), 0);
}

function claimResponse(response) {
  return new URL(response.url()).pathname === claimPath && response.request().method() === 'POST';
}

async function verifyEmptyGuest(page, showAccount) {
  await openMyGames(page);
  await page.getByText('No completed games yet.', {exact: true}).waitFor();
  assert.equal(await page.getByRole('group', {name: 'Filter completed matches'}).count(), 0);
  const play = page.getByRole('link', {name: 'Play a game', exact: true});
  await play.waitFor();
  const signIn = page.getByRole('button', {name: 'Sign in', exact: true});
  if (showAccount) {
    await page.getByText(autoLinkNotice, {exact: true}).waitFor();
    await signIn.waitFor();
    assert((await play.boundingBox()).y < (await signIn.boundingBox()).y, 'empty-state play link must precede sign-in');
    await screenshot(page, 'signed-out-empty');
  } else {
    assert.equal(await signIn.count(), 0);
    assert.equal(await page.getByRole('button', {name: 'Create account', exact: true}).count(), 0);
    assert.equal(await page.getByText(autoLinkNotice, {exact: true}).count(), 0);
  }
  await play.click();
  await page.waitForURL(url => url.pathname === '/');
  await page.getByRole('button', {name: 'Start game', exact: true}).waitFor();
}

async function verifyHistoryFirst(page, matchId) {
  const releaseConfig = Promise.withResolvers();
  const configURL = `${enabled}${accountPath}/config`;
  const configRequested = Promise.withResolvers();
  const holdConfig = async route => {
    configRequested.resolve();
    await releaseConfig.promise;
    await route.continue();
  };
  await page.route(configURL, holdConfig);
  const browserHistory = page.getByRole('region', {name: 'Browser game history'});
  const row = matchList(browserHistory).first();
  const opponent = browserHistory.getByLabel('Opponent', {exact: true});
  const noMatches = browserHistory.getByText('No games match these filters.', {exact: true});
  try {
    // The lobby menu also reads account configuration. Load this history
    // page directly so the delayed request is unambiguously its own.
    await page.bringToFront();
    await page.goto('/my-games');
    await Promise.all([configRequested.promise, row.waitFor()]);
    assert.equal(await page.getByRole('button', {name: 'Sign in', exact: true}).count(), 0,
      'guest history should render while account configuration is pending');
    await opponent.selectOption({label: 'People'});
    await noMatches.waitFor();
  } finally {
    releaseConfig.resolve();
    await page.unroute(configURL, holdConfig);
  }

  const prompt = page.getByRole('region', {name: 'Save your games'});
  const stats = page.locator('dl[aria-label="Stats for the selected filters"]');
  const filters = page.getByRole('group', {name: 'Filter completed matches'});
  await prompt.getByText(autoLinkNotice, {exact: true}).waitFor();
  await noMatches.waitFor();
  assert.equal(await opponent.inputValue(), 'human', 'account readiness should preserve guest filters');
  await browserHistory.getByRole('button', {name: 'Clear filters', exact: true}).click();
  await row.waitFor();
  assert.equal(await stats.locator('dd').first().innerText(), '1');
  for (const width of [320, 1280]) {
    await page.setViewportSize({width, height: 900});
    const promptBounds = await prompt.boundingBox();
    assert(promptBounds, 'the optional account prompt should be visible');
    for (const control of [stats, filters, row]) {
      const bounds = await control.boundingBox();
      assert(bounds && bounds.y + bounds.height <= promptBounds.y,
        `history content must sit above the account prompt at ${width}px`);
    }
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
      `My Games must fit a ${width}px viewport`);
    await screenshot(page, `history-first-${width}`);
  }
  await page.setViewportSize({width: 390, height: 844});

  const archivedPath = guestReplay(matchId).slice('/api'.length).replace(/replay$/, 'results');
  await opponent.selectOption({label: 'Bots'});
  await row.getByRole('link', {name: /Final scores against/}).click();
  await page.waitForURL(url => url.pathname === archivedPath);
  await page.getByRole('heading', {name: 'Final scores', exact: true}).waitFor();
  const outcome = page.getByRole('region', {name: 'Game result'});
  await outcome.getByRole('table', {name: 'Scoring breakdown'}).waitFor();
  await outcome.getByRole('region', {name: 'Score history'}).waitFor();
  assert.equal(await outcome.getByRole('button', {name: 'Rematch', exact: true}).count(), 0);
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({width, height: 844});
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
      `Archived results must fit a ${width}px viewport`);
    await screenshot(page, `final-scores-${width}`);
  }
  await outcome.getByRole('link', {name: 'Replay match', exact: true}).click();
  await page.getByRole('heading', {name: 'Opening deal', exact: true}).waitFor();
  await page.getByRole('link', {name: 'My Games', exact: true}).click();
  await row.waitFor();
  assert.equal(await opponent.inputValue(), 'bot', 'replay back-link retains match filters');
  await opponent.selectOption({label: 'All opponents'});

  // A successfully loaded older archive can have outcome metadata but no score snapshots.
  for (const recordedHistory of [false, true]) {
    await page.route(`${enabled}/api${archivedPath}`, async route => {
      const response = await route.fetch();
      const data = await response.json();
      if (recordedHistory) data.history.events = null;
      else delete data.history;
      await route.fulfill({response, json: data});
    }, {times: 1});
    await row.getByRole('link', {name: /Final scores against/}).click();
    await page.getByText('Detailed final scores weren’t recorded for this match.', {exact: true}).waitFor();
    assert.equal(await outcome.getByRole('link', {name: 'Replay match', exact: true}).count(), 0);
    await page.getByRole('link', {name: 'My Games', exact: true}).click();
    await row.waitFor();
  }
  await page.setViewportSize({width: 390, height: 844});
  await row.getByRole('link', {name: 'Replay match', exact: true}).click();
  await page.waitForURL(url => `/api${url.pathname}` === guestReplay(matchId));
  await page.getByRole('heading', {name: 'Opening deal', exact: true}).waitFor();
  await page.getByRole('slider', {name: 'Choose a recorded step'}).press('End');
  await page.locator('[data-history-kind="final"]').waitFor();
  assert.equal(await page.getByRole('button', {name: 'Sign in', exact: true}).count(), 0);
  await screenshot(page, 'signed-out-private-replay');
  await page.getByRole('link', {name: 'My Games', exact: true}).click();
  await row.waitFor();
  console.log('Guest history rendered before Clerk loaded. Empty play, optional prompt, filters and private replay worked while signed out.');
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
    await verifyEmptyGuest(page, false);
    assert.equal((await page.request.get(accountPath)).status(), 404);
    assert.deepEqual(offOrigin, []);
    console.log('Account-disabled app: standalone-style guest entry, draft, resume and My Games passed.');
  } finally { await context.close(); }
}

async function signUpWithLinkRecovery(page, matchId) {
  await page.bringToFront();
  const releaseFailure = Promise.withResolvers();
  const releaseAccount = Promise.withResolvers();
  const writes = [];
  let failures = 0;
  const url = enabled + claimPath;
  const forward = async route => {
    if (route.request().method() !== 'POST') return route.fallback();
    if (failures < 2) {
      if (++failures === 1) await releaseFailure.promise;
      return route.fulfill({status: 503, json: {error: 'Test transfer unavailable.'}});
    }
    const input = route.request().postDataJSON();
    const response = await route.fetch();
    writes.push({input, status: response.status(), receipt: await response.json()});
    if (writes.length === 1 && response.ok()) return route.abort('failed');
    return route.fulfill({response});
  };
  await page.route(enabled + accountPath, async route => {
    await releaseAccount.promise;
    if (!route.request().failure()) await route.continue();
  }, {times: 1});
  await page.route(url, forward);
  try {
    const pending = page.waitForRequest(request => request.url() === url && request.method() === 'POST');
    const accountPending = page.waitForRequest(request => request.url() === enabled + accountPath && request.method() === 'GET');
    await page.getByRole('button', {name: 'Create account', exact: true}).click();
    await Promise.all([pending, accountPending]);
    const replay = page.getByRole('link', {name: 'Replay match', exact: true});
    await replay.waitFor();
    assert.equal(await replay.getAttribute('href'), guestReplay(matchId).slice('/api'.length));
    assert.equal(await page.getByRole('list', {name: 'Completed matches'}).count(), 1);
    releaseAccount.resolve();
    releaseFailure.resolve();

    await page.getByRole('alert').filter({hasText: 'Couldn’t add browser games.'}).waitFor();
    assert.equal(await replay.getAttribute('href'), guestReplay(matchId).slice('/api'.length));
    assert.equal((await page.request.get(guestReplay(matchId))).status(), 200,
      'the original guest replay must remain usable after a failed link');
    await screenshot(page, 'guest-history-link-retry');

    const recovered = page.waitForResponse(claimResponse);
    await page.getByRole('button', {name: 'Retry transfer', exact: true}).click();
    assert.equal((await recovered).status(), 200);
    await page.getByText('Added 1 game to your account.', {exact: true}).waitFor();
    assert.equal(writes.length, 2, 'a lost response must trigger one automatic retry');
    for (const write of writes) {
      assert.equal(write.input.count, 1, 'the receipt must count completed games only');
      assert.equal(write.status, 200);
      assert.deepEqual(write.receipt, {gameCount: 1, addedCount: 1});
    }
    assert(typeof writes[0].input.confirmation === 'string' && writes[0].input.confirmation.length > 0);
    assert(writes[0].input.confirmation === writes[1].input.confirmation,
      'automatic retry must use the original browser-and-account proof');
  } finally {
    releaseAccount.resolve();
    releaseFailure.resolve();
    await page.unroute(url, forward);
  }
}

async function verifyOwner(browser) {
  const {context, offOrigin} = await openContext(browser, enabled, {signUpAs: 'owner', signInAs: 'other'});
  try {
    const [page, game] = await Promise.all([context.newPage(), context.newPage()]);
    const config = await page.request.get(`${accountPath}/config`);
    assert.equal(config.status(), 200);
    assert((await config.json()).publishableKey?.startsWith('pk_test_'));
    await verifyEmptyGuest(page, true);
    const first = await finishSolo(game);
    const active = await draft(game, await startSolo(game));
    assert(!active.finished && active.matchId !== first);

    await verifyHistoryFirst(page, first);
    await openMyGames(page);
    await page.getByText(autoLinkNotice, {exact: true}).waitFor();
    await matchList(page).first().waitFor();
    assert.equal(await matchList(page).count(), 1);
    assert.deepEqual(await browserGames(page), [first]);
    assert.equal((await page.request.get(accountPath)).status(), 401, 'guest history credential must not authorize account history');
    assert.equal((await page.request.post(claimPath, {data: {count: 1}, headers: {Origin: enabled}})).status(), 401);
    const cookie = (await context.cookies()).find(cookie => cookie.name === historyCookie);
    assert(cookie?.httpOnly);
    await assertNoManualTransfer(page);
    await screenshot(page, 'automatic-link-notice');
    const otherPreview = await page.request.get(claimPath, {headers: bearer('other')});
    assert.equal(otherPreview.status(), 200);
    const {confirmation: otherConfirmation, count: previewCount} = await otherPreview.json();
    assert.equal(previewCount, 1);
    assert(typeof otherConfirmation === 'string' && otherConfirmation.length > 0);

    await signUpWithLinkRecovery(page, first);
    const accountReplay = `/my-games/account/${encodeURIComponent(first)}/replay`;
    await page.getByRole('link', {name: 'Replay match', exact: true})
      .and(page.locator(`[href="${accountReplay}"]`)).waitFor();
    await page.getByText('Test player A', {exact: true}).waitFor();
    await assertNoManualTransfer(page);
    assert.equal(await page.getByRole('button', {name: 'Account games', exact: true}).count(), 0);
    assert.equal(await page.getByRole('button', {name: 'Browser games', exact: true}).count(), 0);
    assert.equal(await page.getByRole('list', {name: 'Completed matches'}).count(), 1);
    assert.equal(await page.getByRole('link', {name: 'Replay match', exact: true}).getAttribute('href'), accountReplay);
    await assertAccountGames(page, 'owner', [first]);
    assert.deepEqual(await browserGames(page), []);
    assert.equal((await page.request.get(guestReplay(first))).status(), 404);
    await screenshot(page, 'automatically-linked-history');
    const recent = await context.newPage();
    try {
      await recent.setViewportSize({width: 320, height: 700});
      await recent.bringToFront();
      const writes = [];
      recent.on('request', request => { if (request.method() !== 'GET') writes.push(request.method()); });
      const accountRead = recent.waitForResponse(response => response.url() === `${enabled}${accountPath}` && response.ok());
      await recent.goto('/');
      const dialog = await openRecentGames(recent);
      await accountRead;
      const replay = dialog.locator(`a[href="${accountReplay}"]`);
      await replay.waitFor();
      await dialog.locator(`a[href="${new URL(game.url()).pathname}"]`).waitFor();
      assert.equal(await dialog.locator(`a[href="${guestReplay(first).slice('/api'.length)}"]`).count(), 0);
      assert.deepEqual(writes, [], 'A signed-in menu must not claim history or write game state');
      await screenshot(recent, 'signed-in-recent-320');
      await replay.click();
      await recent.waitForURL(url => url.pathname === accountReplay);
      await recent.getByRole('heading', {name: 'Opening deal', exact: true}).waitFor();
    } finally { await recent.close(); }

    await page.reload();
    await matchList(page).first().waitFor();
    assert.equal(await matchList(page).count(), 1);
    await assertAccountGames(page, 'owner', [first]);
    const parallel = await context.newPage();
    await openMyGames(parallel);
    await matchList(parallel).first().waitFor();
    await page.getByRole('button', {name: 'Sign out', exact: true}).click();
    await page.getByRole('button', {name: 'Sign in', exact: true}).waitFor();
    await page.getByText('No completed games yet.', {exact: true}).waitFor();
    assert.equal(await matchList(page).count(), 0, 'account-only results survived sign-out');
    await parallel.getByRole('button', {name: 'Sign in', exact: true}).waitFor();
    assert.equal(await matchList(parallel).count(), 0, 'account-only results survived sign-out in another tab');
    await parallel.close();

    const freshRoom = await context.newPage();
    const freshMatch = await finishSolo(freshRoom);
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
    assert.deepEqual(await browserGames(page), [freshMatch]);

    // B uses the rotated browser profile while A's already-started game is
    // still open. That game must finish under A's original ownership.
    await page.reload();
    await page.getByText(autoLinkNotice, {exact: true}).waitFor();
    await page.bringToFront();
    const linkedB = page.waitForResponse(claimResponse);
    await page.getByRole('button', {name: 'Sign in', exact: true}).click();
    const receiptB = await linkedB;
    assert.equal(receiptB.status(), 200);
    assert.deepEqual(await receiptB.json(), {gameCount: 1, addedCount: 1});
    await page.getByText('Added 1 game to your account.', {exact: true}).waitFor();
    await page.getByText('Test player B', {exact: true}).waitFor();
    await assertAccountGames(page, 'other', [freshMatch]);

    await game.reload();
    const resumed = await roomGame(game);
    assert.equal(resumed.matchId, active.matchId);
    assert.equal(resumed.revision, active.revision);
    const late = await finishRoom(game, resumed);
    assert.equal(late, active.matchId);

    await page.reload();
    await matchList(page).first().waitFor();
    assert.equal(await matchList(page).count(), 1);
    assert.equal(await page.getByRole('link', {name: 'Replay match'}).getAttribute('href'),
      `/my-games/account/${encodeURIComponent(freshMatch)}/replay`);
    await assertAccountGames(page, 'owner', [first, late]);
    await assertAccountGames(page, 'other', [freshMatch]);
    assert.deepEqual(await browserGames(page), []);
    for (const matchId of [first, late, freshMatch]) {
      assert.equal((await page.request.get(guestReplay(matchId))).status(), 404);
    }
    assert.deepEqual(offOrigin, []);
    console.log('One history list retained guest replay during a delayed or failed link, then switched to account replay after retry. An in-flight game stayed with A after cookie rotation and B sign-in.');
    return {matches: [first, late], otherMatch: freshMatch, consumedCookie: cookie, otherConfirmation};
  } finally { await context.close(); }
}

async function verifySeparateProfiles(browser, {matches, otherMatch, consumedCookie, otherConfirmation}) {
  for (const identity of ['elsewhere', 'other', 'unverified']) {
    const {context, offOrigin} = await openContext(browser, enabled, identity === 'elsewhere'
      ? {signInAs: identity} : {initial: identity});
    try {
      const page = await context.newPage();
      assert.equal((await context.cookies()).length, 0, 'separate profile inherited a guest cookie');
      const replayPath = `/my-games/account/${encodeURIComponent(matches[1])}/replay`;
      const replayAPI = `/api${replayPath}`;
      const resultsPath = replayPath.replace(/replay$/, 'results');
      const resultsAPI = `/api${resultsPath}`;
      if (identity === 'elsewhere') {
        await openMyGames(page);
        await page.route(enabled + claimPath, route => route.fulfill({
          status: 503, json: {error: 'Test browser preview unavailable.'},
        }), {times: 1});
        const unavailable = page.waitForResponse(response =>
          response.url() === enabled + claimPath && response.status() === 503);
        await page.getByRole('button', {name: 'Sign in', exact: true}).click();
        await unavailable;
        await matchList(page).nth(1).waitFor();
        await assertAccountGames(page, identity, matches);
        await page.getByRole('link', {name: /Final scores against/}).and(page.locator(`[href="${resultsPath}"]`)).click();
        await page.waitForURL(url => url.pathname === resultsPath);
        const result = await page.request.get(resultsAPI, {headers: bearer(identity)});
        assert.equal(result.status(), 200);
        assert.match(result.headers()['cache-control'], /no-store/);
        assert.equal((await result.json()).history.matchId, matches[1]);
        await page.getByRole('region', {name: 'Game result'}).getByRole('table', {name: 'Scoring breakdown'}).waitFor();
        await page.getByRole('link', {name: 'Replay match', exact: true}).click();
        await page.getByRole('heading', {name: 'Opening deal', exact: true}).waitFor();
        const replay = await page.request.get(replayAPI, {headers: bearer(identity)});
        assert.equal(replay.status(), 200);
        const {history} = await replay.json();
        const humanEvent = history.events.findIndex(event => event.kind === 'draft' && event.table.lastMove?.seat === 1);
        assert(humanEvent > 0);
        const slider = page.getByRole('slider', {name: 'Choose a recorded step'});
        for (let step = 0; step < humanEvent; step++) await slider.press('ArrowRight');
        await page.locator(`[data-history-kind="draft"][data-history-index="${humanEvent}"]`).waitFor();
        assert.equal(await page.locator('[data-live-coach], [data-explain-move]').count(), 0,
          'a saved account replay in another browser does not grant private coaching');
        await slider.press('End');
        await page.locator('[data-history-kind="final"]').waitFor();
        await screenshot(page, 'account-replay-second-browser');
      } else {
        const replay = await page.request.get(replayAPI, {headers: bearer(identity)});
        assert.equal(replay.status(), identity === 'other' ? 404 : 401);
        assert.match(replay.headers()['cache-control'], /no-store/);
        assert.equal(await replay.text().then(body => body.includes('"events"')), false);
        const result = await page.request.get(resultsAPI, {headers: bearer(identity)});
        assert.equal(result.status(), identity === 'other' ? 404 : 401);
        assert.match(result.headers()['cache-control'], /no-store/);
        assert.equal(await result.text().then(body => body.includes('"names"') || body.includes('"events"')), false);
        await page.goto(resultsPath);
        if (identity === 'other') await page.getByText('This result is unavailable for this account.', {exact: true}).waitFor();
        else await page.getByRole('alert').filter({hasText: /Couldn’t load final scores\. Sign in with a verified session/}).waitFor();
        assert.equal(await page.getByRole('region', {name: 'Game result'}).count(), 0);
        await page.goto(replayPath);
        await page.getByRole('heading', {name: 'Match replay', exact: true}).waitFor();
        if (identity === 'other') await page.getByText('This replay is unavailable for this account.', {exact: true}).waitFor();
        else await page.getByRole('alert').filter({hasText: /Couldn’t load the replay\. Sign in with a verified session/}).waitFor();
        assert.equal(await page.getByRole('slider').count(), 0);
        assert.equal(await page.locator('[data-live-coach], [data-explain-move]').count(), 0);
        const confirmation = {count: 1, confirmation: otherConfirmation};
        const headers = {...bearer(identity), Origin: enabled};
        await context.addCookies([consumedCookie]);
        assert.deepEqual(await browserGames(page), []);
        assert.equal((await page.request.get(guestReplay(matches[1]))).status(), 404);
        const claim = await page.request.post(claimPath, {data: confirmation, headers});
        assert.equal(claim.status(), identity === 'other' ? 404 : 401);
        if (identity === 'other') await assertAccountGames(page, identity, [otherMatch]);
      }
      assert.deepEqual(offOrigin, []);
    } finally { await context.close(); }
  }
  console.log('The same verified account in another browser profile recovered both matches and replay despite an unavailable browser preview. Other and unverified identities were denied.');
}

const browser = await chromium.launch({executablePath: process.env.CHROMIUM_EXECUTABLE});
try {
  await verifyDisabled(browser);
  const fixture = {openProfile: options => openContext(browser, enabled, options), openMyGames, bearer};
  await checkAccountPractice(fixture);
  await checkPracticeQuestions(fixture);
  await verifySeparateProfiles(browser, await verifyOwner(browser));
} finally { await browser.close(); }
