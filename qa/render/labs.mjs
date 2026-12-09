// Local browser regression. The app, @clerk/react, Go API and PostgreSQL are real.
// Playwright supplies an offline ClerkJS session only on private Labs pages.
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { chromium, devices, webkit } from 'playwright';
import { checkIPhonePreview, checkLiveCoach } from './live-coach.mjs';
import { checkReplayCoach } from './replay-coach.mjs';
import { checkFreeStagedCoach, checkStagedCoach, checkStageOwner } from './staged-coach.mjs';
import { readInviteLink } from './invite-link.mjs';
import { openRecentGames } from './recent-games.mjs';

const disabled = localOrigin(process.env.AZUL_LABS_TEST_DISABLED_ORIGIN || 'http://127.0.0.1:8080');
const guestOnly = process.argv.includes('--guest-only');
const enabled = !guestOnly && localOrigin(process.env.AZUL_LABS_TEST_ENABLED_ORIGIN);

function localOrigin(value) {
  assert(value, 'supply the enabled loopback origin or run --guest-only');
  const url = new URL(value);
  assert.equal(url.protocol, 'http:');
  assert(['127.0.0.1', 'localhost', '[::1]'].includes(url.hostname), 'only disposable loopback servers are supported');
  return url.origin;
}

async function withPage(browser, origin, run, options = {}) {
  const context = await browser.newContext({baseURL: origin, viewport: {width: 375, height: 812}, ...options, serviceWorkers: 'block'});
  const offOrigin = [];
  await context.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin === origin) return route.continue();
    offOrigin.push(url.origin);
    return route.abort('blockedbyclient');
  });
  try {
    const page = await context.newPage();
    page.setDefaultTimeout(15_000);
    await run(page, context);
    assert.deepEqual(offOrigin, [], 'the browser attempted to contact an external service');
  } finally { await context.close(); }
}

async function playDraft(page) {
  await page.locator('.game-table[data-turn="1"]').waitFor();
  await page.locator('button.tile-group:enabled').first().click();
  const accepted = page.waitForResponse(r => r.url().endsWith('/moves') && r.request().method() === 'POST');
  await page.locator('.own button[data-row]:enabled').first().click();
  const response = await accepted;
  assert.equal(response.status(), 200);
  const room = await response.json();
  assert.equal(room.yourSeat, 1);
  return room;
}

async function guestPlay(browser) {
  await withPage(browser, disabled, async page => {
    const config = await page.request.get('/api/labs/config');
    assert.equal(config.status(), 200);
    assert.deepEqual(await config.json(), {enabled: false});
    const authCalls = [];
    page.on('request', request => {
      const {pathname} = new URL(request.url());
      if (pathname.startsWith('/api/labs')) authCalls.push(pathname);
    });
    await page.goto('/');
    await page.getByRole('button', {name: 'Beginner, computer opponent', exact: true}).waitFor();
    assert.equal(await page.getByRole('link', {name: 'Labs', exact: true}).count(), 0);
    await page.getByRole('button', {name: 'Start game', exact: true}).click();
    const board = page.locator('.game-table[data-turn="1"]');
    await board.waitFor();
    await assertNoCoaching(page);
    const roomURL = page.url();
    const {revision} = (await playDraft(page)).game;
    await page.reload();
    await page.locator(`.game-table[data-game-revision="${revision}"]`).waitFor();
    assert.deepEqual(authCalls, [], 'normal guest play fetched a Labs endpoint');
    assert.equal(await page.evaluate(() => !!window.Clerk), false);
    await page.goto('/labs/');
    await page.getByText('Labs is turned off.', {exact: true}).waitFor();
    assert.equal(await page.getByRole('button', {name: 'Sign in', exact: true}).count(), 0);
    assert(!authCalls.includes('/api/labs'), 'disabled Labs requested private content');
    assert.equal((await page.request.get('/api/labs')).status(), 404, 'disabled server exposed the private API');
    await page.getByRole('link', {name: 'Back to game'}).click();
    await page.goto(roomURL);
    await page.locator(`.game-table[data-game-revision="${revision}"]`).waitFor();
    console.log(`Disabled config: anonymous guest started a solo game, drafted, returned to revision ${revision}; Labs stayed off.`);
  });
}

async function readFixtureToken(path, origin) {
  assert(path, 'provide a short-lived synthetic session token file from the local fixture issuer');
  const token = (await readFile(path, 'utf8')).trim();
  const [, payload] = token.split('.');
  const claims = JSON.parse(Buffer.from(payload, 'base64url').toString());
  assert.equal(claims.azp, origin, 'fixture token must name this exact loopback origin');
  assert(claims.sub && claims.sid && claims.exp * 1000 > Date.now(), 'fixture token is missing a session or is expired');
  return {token, claims};
}

// The production React SDK uses Clerk's browser global. Providing its session
// resources before app startup avoids loading Clerk's hosted script or UI. The
// Go server still verifies each real bearer using the local fixture public key.
function offlineBrowserClient({origin, identity, recentGames = false}) {
  const labs = /^\/labs\/?$/.test(location.pathname);
  const privateRoom = /^\/room\/[^/]+\/?$/.test(location.pathname) && new URLSearchParams(location.search).get('coach') === '1';
  const history = location.pathname === '/my-games' || /^\/my-games\/account\/[^/]+\/results$/.test(location.pathname);
  if (location.origin !== origin || !(labs || privateRoom || history || (recentGames && location.pathname === '/'))) return;
  const listeners = new Set();
  const user = identity ? {id: identity.claims.sub} : null;
  const session = identity ? {
    id: identity.claims.sid, user, status: 'active', lastActiveToken: {jwt: {claims: identity.claims}},
    getToken: async () => identity.token,
  } : null;
  const snapshot = () => ({client: window.Clerk.client, session: window.Clerk.session, user: window.Clerk.user, organization: null});
  window.Clerk = {
    loaded: true, status: 'ready', user, session, client: {sessions: session ? [session] : []},
    on(event, listener) { if (event === 'status') queueMicrotask(() => listener('ready')); },
    off() {},
    addListener(listener, options) {
      listeners.add(listener);
      if (!options?.skipInitialEmit) listener(this.__internal_lastEmittedResources);
      return () => listeners.delete(listener);
    },
    openSignIn() { document.body.dataset.fixtureSignInOpened = 'true'; },
    async signOut() {
      this.session = null;
      this.user = null;
      this.client = {sessions: []};
      this.__internal_lastEmittedResources = snapshot();
      for (const listener of listeners) listener(this.__internal_lastEmittedResources);
    },
  };
  window.Clerk.__internal_lastEmittedResources = snapshot();
}

async function signedOut(browser) {
  await withPage(browser, enabled, async (page, context) => {
    await context.addInitScript(offlineBrowserClient, {origin: enabled, identity: null});
    const config = await page.request.get('/api/labs/config');
    assert.equal(config.status(), 200);
    const settings = await config.json();
    assert.equal(settings.enabled, true);
    assert(settings.publishableKey?.startsWith('pk_test_'), 'expected a synthetic Clerk publishable key');
    assert.equal((await page.request.get('/api/labs')).status(), 401);
    const privateRequests = [];
    page.on('request', req => {
      const {pathname} = new URL(req.url());
      if (pathname.startsWith('/api/labs') || /\/assets\/Labs(?:Auth)?-/.test(pathname)) privateRequests.push(pathname);
    });
    const loaded = page.waitForResponse(r => new URL(r.url()).pathname === '/api/lobby');
    await page.goto('/');
    const lobby = await loaded;
    assert.equal(lobby.status(), 200);
    assert(!Object.hasOwn(await lobby.json(), 'labsEnabled'), 'ordinary lobby API advertised Labs');
    const publicLobby = page.locator('.public-lobby > summary');
    assert.equal(await page.locator('.public-lobby .lobby').isVisible(), false, 'ordinary lobby opened automatically');
    await publicLobby.click();
    await page.locator('.lobby-list').or(page.getByText('No open games right now.', {exact: true})).waitFor();
    await page.getByRole('button', {name: 'Player menu'}).click();
    assert.equal(await page.locator('a[href*="/labs"], a[href*="coach=1"]').count(), 0);
    assert.doesNotMatch(await page.locator('main').innerText(), /\b(?:labs|coach|coaching)\b/i);
    await assertNoCoaching(page);
    assert.equal(await page.evaluate(() => !!window.Clerk), false, 'guest lobby loaded Clerk');
    assert.deepEqual(privateRequests, [], 'ordinary lobby loaded private configuration or modules');
    await page.goto('/labs');
    const signIn = page.getByRole('button', {name: 'Sign in', exact: true});
    await signIn.click();
    await page.locator('body[data-fixture-sign-in-opened="true"]').waitFor();
    assert(!privateRequests.includes('/api/labs'), 'signed-out Labs requested protected content');
    assert.equal(await page.getByRole('heading', {name: 'Private Labs', exact: true}).count(), 0);
    console.log('Enabled Labs stayed absent from the ordinary lobby and player menu. Direct /labs sign-in used offline ClerkJS; the private API returned 401.');
  });
}

async function checkIdentity(browser, identity, allow) {
  await withPage(browser, enabled, async (page, context) => {
    const guest = await page.request.post('/api/session/guest', {data: {}});
    assert.equal(guest.status(), 201);
    const guestIdentity = await guest.json();
    assert(guestIdentity.player?.id);
    assert.equal((await page.request.get('/api/labs')).status(), 401, 'guest cookie granted Labs access');
    let solo;
    if (!allow) {
      const created = await page.request.post('/api/solo-games', {data: {id: randomUUID(), level: 'beginner'}});
      assert.equal(created.status(), 201);
      solo = await created.json();
      await assertDraftsDenied(page, solo, identity, 403);
    }
    await context.addInitScript(offlineBrowserClient, {origin: enabled, identity, recentGames: !allow});
    const returned = page.waitForResponse(r => new URL(r.url()).pathname === '/api/labs');
    await page.goto('/labs');
    const result = await returned;
    assert.equal(result.request().method(), 'GET');
    assert.equal(result.status(), allow ? 200 : 403);
    // Avoid printing even a synthetic bearer in assertion output.
    assert((await result.request().headerValue('authorization')) === `Bearer ${identity.token}`, 'wrong session token');
    assert(!(await result.request().headerValue('cookie')), 'private request sent a guest cookie');
    const shell = page.getByRole('heading', {name: 'Private Labs', exact: true});
    if (allow) {
      await shell.waitFor();
      await page.getByRole('button', {name: 'Sign out', exact: true}).click();
    } else {
      await page.getByRole('heading', {name: 'Invite required', exact: true}).waitFor();
      assert.equal(await shell.count(), 0);
      await page.getByRole('link', {name: 'Back to game'}).click();
      const recent = await openRecentGames(page);
      await recent.getByRole('link', {name: 'Resume', exact: true}).and(recent.locator(`a[href="/room/${solo.slug}"]`)).click();
      const resumed = await playDraft(page);
      assert.equal(resumed.id, solo.id, 'Labs denial lost the original guest room');
      assert(resumed.game.revision > solo.game.revision);
      console.log('Denied user resumed the same guest room and submitted a seat-one draft.');
      await page.goto('/room/' + solo.slug + '?coach=1');
      await page.getByRole('heading', {name: 'Invite required', exact: true}).waitFor();
      await assertNoCoaching(page);
      await page.getByRole('link', {name: 'Play without coaching'}).click();
      await page.locator(`.game-table[data-game-revision="${resumed.game.revision}"]`).waitFor();
      await assertNoCoaching(page);
      await page.goto('/labs');
      await page.getByRole('button', {name: 'Use another account', exact: true}).click();
    }
    await page.getByRole('button', {name: 'Sign in', exact: true}).waitFor();
    assert.equal(await shell.count(), 0, 'private content survived sign-out');
    assert.deepEqual(await (await page.request.get('/api/me')).json(), guestIdentity, 'Labs changed the guest identity');
    console.log(`Synthetic ${allow ? 'allowlisted' : 'unlisted'} session: actual Go API returned ${result.status()}, browser displayed the matching state and signed out.`);
  });
}

async function staleAuthorization(browser, identity) {
  await withPage(browser, enabled, async (page, context) => {
    await context.addInitScript(offlineBrowserClient, {origin: enabled, identity});
    const arrived = Promise.withResolvers();
    const release = Promise.withResolvers();
    const delivered = Promise.withResolvers();
    await page.route(enabled + '/api/labs', async route => {
      try {
        const response = await route.fetch();
        assert.equal(response.status(), 200);
        arrived.resolve();
        await release.promise;
        await route.fulfill({response});
      } catch (error) {
        arrived.reject(error);
        throw error;
      } finally { delivered.resolve(); }
    }, {times: 1});
    try {
      const requested = page.waitForRequest(enabled + '/api/labs');
      await page.goto('/labs');
      await requested;
      await arrived.promise;
      // A provider can announce sign-out from another tab while authorization is in flight.
      await page.evaluate(() => window.Clerk.signOut());
      await page.getByRole('button', {name: 'Sign in', exact: true}).waitFor();
      release.resolve();
      await delivered.promise;
      await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
      assert.equal(await page.getByRole('heading', {name: 'Private Labs', exact: true}).count(), 0);
    } finally { release.resolve(); }
    console.log('A delayed real 200 response could not restore private content after fixture sign-out.');
  });
}

async function assertDraftsDenied(page, room, identity, status) {
  for (const action of ['coach', 'bot-pick']) {
    const response = await page.request.post('/api/labs/rooms/' + room.id + '/' + action, {
      headers: {Authorization: 'Bearer ' + identity.token}, data: {matchId: room.game.matchId, revision: room.game.revision},
    });
    assert.equal(response.status(), status, `${action} authorization`);
  }
}

async function assertIneligibleRoom(page) {
  await page.getByRole('heading', {name: 'Private coaching', exact: true}).waitFor();
  await page.getByText('Coaching is available in your own unlisted Classic solo games against Beginner.', {exact: true}).waitFor();
  assert.equal(await page.locator('.game-table').count(), 0);
  await assertNoCoaching(page);
}

async function assertNoCoaching(page) {
  assert.equal(await page.locator('[data-live-coach], [data-live-bot-pick], [data-explain-move], [data-coach-board-preview]').count(), 0);
  assert.equal(await page.getByRole('region', {name: 'Coach tip', exact: true}).count(), 0);
  assert.equal(await page.getByRole('switch', {name: 'Coach mode'}).count(), 0);
  assert.equal(await page.getByRole('region', {name: 'Tentative draft'}).count(), 0);
}

async function startCoachingGame(page, {touch = false} = {}) {
  await page.goto('/labs');
  await page.getByRole('heading', {name: 'Private Labs', exact: true}).waitFor();
  const created = page.waitForResponse(r => r.url().endsWith('/api/labs/solo-games') && r.request().method() === 'POST');
  const start = page.getByRole('button', {name: 'Start coaching game', exact: true});
  if (touch) await start.tap();
  else await start.click();
  const response = await created;
  assert.equal(response.status(), 201);
  const {id} = response.request().postDataJSON();
  assert.deepEqual(response.request().postDataJSON(), {id}, 'private game options should be fixed by its server');
  assert(await response.request().headerValue('authorization'), 'private game creation requires a session bearer');
  // The handoff immediately navigates away. Read the committed room by its
  // idempotency ID instead of asking Chromium for the previous document's body.
  const saved = await page.request.get('/api/rooms/' + id);
  assert.equal(saved.status(), 200);
  const room = await saved.json();
  assert.equal(room.id, id);
  assert.equal(room.yourSeat, 1);
  await page.waitForURL(url => url.origin === new URL(response.url()).origin && url.pathname === '/room/' + room.slug && url.searchParams.get('coach') === '1');
  await page.locator('.game-table[data-turn="1"]').waitFor();
  return room;
}

async function privateCoaching(browser, identity, width, otherInvitee) {
  await withPage(browser, enabled, async (page, context) => {
    await page.setViewportSize({width, height: width === 320 ? 640 : 812});
    await context.addInitScript(offlineBrowserClient, {origin: enabled, identity});
    const requests = [];
    page.on('request', req => {
      if (new URL(req.url()).pathname.startsWith('/api/')) requests.push(req);
    });
    const room = await checkLiveCoach(page, startCoachingGame, width);
    if (width === 320) {
      await checkStageOwner(page, room, identity, otherInvitee);
      const event = await checkReplayCoach(page, room, {identity, otherInvitee});
      await checkOtherSeat(browser, identity, room, event);
      await checkOtherTipOwner(browser, otherInvitee, room.game.matchId);
    } else {
      await page.evaluate(() => window.Clerk.signOut());
      await page.getByRole('button', {name: 'Sign in', exact: true}).waitFor();
      await assertNoCoaching(page);
      await page.getByRole('link', {name: 'Play without coaching'}).click();
      await page.locator('.game-table[data-turn="1"]').waitFor();
      await assertNoCoaching(page);
    }
    const actions = new Set();
    for (const req of requests) {
      const {pathname} = new URL(req.url());
      const bearer = await req.headerValue('authorization');
      if (/\/(coach|bot-pick|history\/explain)$/.test(pathname)) {
        const prefix = '/api/labs/rooms/' + room.id + '/';
        assert(pathname.startsWith(prefix), 'coaching used the wrong room or API');
        actions.add(pathname.slice(prefix.length));
        assert(bearer === 'Bearer ' + identity.token, 'private coaching omitted the verified identity');
        assert(/(?:^|; )azul_guest_local=/.test(await req.headerValue('cookie') || ''), 'private coaching omitted the guest seat');
      } else if (!pathname.startsWith('/api/labs') && !pathname.startsWith('/api/my-games/account')) {
        assert(!bearer, 'ordinary gameplay received a Labs bearer');
      }
    }
    const expected = width === 320 ? ['bot-pick', 'coach', 'history/explain'] : ['bot-pick', 'coach'];
    assert.deepEqual([...actions].sort(), expected);
  });
}

async function multiplayer(browser, identity) {
  await withPage(browser, enabled, async (host, hostContext) => {
    await hostContext.addInitScript(offlineBrowserClient, {origin: enabled, identity});
    await withPage(browser, enabled, async guest => {
      const privateReads = [];
      for (const page of [host, guest]) page.on('request', req => {
        if (new URL(req.url()).pathname.startsWith('/api/labs/rooms/')) privateReads.push(req.url());
      });
      await host.goto('/');
      await host.getByRole('button', {name:/^Invite a friend/}).click();
      await host.getByRole('button', {name: 'Create private game'}).click();
      await guest.goto(await readInviteLink(host));
      await host.getByRole('button', {name: 'Start game', exact: true}).click();
      for (const page of [host, guest]) {
        await page.locator('.game-table').waitFor();
        await assertNoCoaching(page);
        assert.equal(await page.evaluate(() => !!window.Clerk), false);
      }
      // An invite to Labs and a seat still do not qualify a multiplayer room.
      await host.goto(new URL(host.url()).pathname + '?coach=1');
      await assertIneligibleRoom(host);
      await host.getByRole('link', {name: 'Play without coaching'}).click();
      await host.locator('.game-table').waitFor();
      await assertNoCoaching(host);
      assert.deepEqual(privateReads, []);
    });
  });
  console.log('Both seats of a real multiplayer game had no coaching, including an invited host opening the private link.');
}

async function checkOtherSeat(browser, identity, room, event) {
  await withPage(browser, enabled, async (other, context) => {
    await context.addInitScript(offlineBrowserClient, {origin: enabled, identity});
    assert.equal((await other.request.post('/api/session/guest', {data: {}})).status(), 201);
    await other.goto('/room/' + room.slug + '?coach=1');
    await assertIneligibleRoom(other);
    await assertDraftsDenied(other, room, identity, 403);
    const replay = await other.request.get('/api/labs/rooms/' + room.id + '/history/explain', {
      headers: {Authorization: 'Bearer ' + identity.token}, params: {matchId: room.game.matchId, event: String(event)},
    });
    assert.equal(replay.status(), 403, 'signed-in account saw a different guest seat’s private replay explanation');
    const saved = '/my-games/' + encodeURIComponent(room.game.matchId) + '/replay';
    const recorded = other.waitForResponse(r => decodeURIComponent(new URL(r.url()).pathname) === decodeURIComponent('/api' + saved));
    await other.goto(saved);
    assert.equal((await recorded).status(), 404);
    await other.getByText('This replay is unavailable in this browser.', {exact: true}).waitFor();
    assert.equal(await other.locator('[data-history-board]').count(), 0);
  });
  console.log('An invited account with a different guest seat could neither open the game coach nor read the completed replay.');
}

async function checkOtherTipOwner(browser, identity, id) {
  await withPage(browser, enabled, async (page, context) => {
    await context.addInitScript(offlineBrowserClient, {origin: enabled, identity});
    const headers = {Authorization: 'Bearer ' + identity.token};
    assert.equal((await page.request.get('/api/labs', {headers})).status(), 200, 'negative fixture must itself be invited');
    const encoded = encodeURIComponent(id);
    const result = '/my-games/account/' + encoded + '/results';
    const reads = [];
    page.on('request', request => {
      if (new URL(request.url()).pathname.endsWith('/final-score-tip')) reads.push(request.url());
    });
    const denied = page.waitForResponse(r => decodeURIComponent(new URL(r.url()).pathname) === '/api' + decodeURIComponent(result));
    await page.goto(result);
    assert.equal((await denied).status(), 404);
    await page.getByText('This result is unavailable for this account.', {exact: true}).waitFor();
    assert.equal(await page.getByRole('region', {name: 'Coach tip'}).count(), 0);
    assert.deepEqual(reads, [], 'an unavailable account result probed the tip API');
  });
}

async function listedBotRoom(browser, identity) {
  await withPage(browser, enabled, async (page, context) => {
    await context.addInitScript(offlineBrowserClient, {origin: enabled, identity});
    const created = await page.request.post('/api/rooms', {data: {listed: true}});
    assert.equal(created.status(), 201);
    const room = await created.json();
    const path = '/api/rooms/' + room.slug;
    assert.equal((await page.request.post(path + '/bot', {data: {enabled: true, level: 'beginner'}})).status(), 200);
    assert.equal((await page.request.post(path + '/start', {data: {}})).status(), 200);
    const requests = [];
    page.on('request', req => {
      if (new URL(req.url()).pathname.startsWith('/api/labs/rooms/')) requests.push(req.url());
    });
    await page.goto('/room/' + room.slug + '?coach=1');
    await assertIneligibleRoom(page);
    await page.getByRole('link', {name: 'Play without coaching'}).click();
    assert.equal((await playDraft(page)).id, room.id);
    assert.deepEqual(requests, [], 'listed room requested private coaching');
  });
}

async function otherDifficulty(browser, identity) {
  await withPage(browser, enabled, async (page, context) => {
    await context.addInitScript(offlineBrowserClient, {origin: enabled, identity});
    const created = await page.request.post('/api/solo-games', {data: {id: randomUUID(), level: 'competitive'}});
    assert.equal(created.status(), 201);
    const room = await created.json();
    await page.goto('/room/' + room.slug + '?coach=1');
    await assertIneligibleRoom(page);
    await assertDraftsDenied(page, room, identity, 409);
    await page.getByRole('link', {name: 'Play without coaching'}).click();
    assert.equal((await playDraft(page)).id, room.id);
  });
  console.log('A seated invited player could play Competitive normally and both private draft endpoints rejected it.');
}

const browser = await chromium.launch({executablePath: process.env.CHROMIUM_EXECUTABLE});
try {
  await guestPlay(browser);
  if (!guestOnly) {
    assert.notEqual(enabled, disabled, 'use separate disabled and enabled test origins');
    const allowed = await readFixtureToken(process.env.AZUL_LABS_ALLOWED_TOKEN_FILE, enabled);
    const denied = await readFixtureToken(process.env.AZUL_LABS_DENIED_TOKEN_FILE, enabled);
    const otherInvitee = await readFixtureToken(process.env.AZUL_LABS_OTHER_INVITED_TOKEN_FILE, enabled);
    assert.notEqual(allowed.claims.sub, denied.claims.sub);
    assert.notEqual(allowed.claims.sub, otherInvitee.claims.sub);
    await withPage(browser, enabled, async (page, context) => {
      await context.addInitScript(offlineBrowserClient, {origin: enabled, identity: allowed});
      await checkFreeStagedCoach(page, startCoachingGame);
    }, {hasTouch: true});
    if (process.env.AZUL_LABS_WEBKIT_PREVIEW === '1') {
      const safari = await webkit.launch();
      try {
        await withPage(safari, enabled, async (page, context) => {
          await context.addInitScript(offlineBrowserClient, {origin: enabled, identity: allowed});
          const room = await startCoachingGame(page, {touch: true});
          await checkIPhonePreview(page, room);
        }, devices['iPhone 13']);
      } finally { await safari.close(); }
    }
    await signedOut(browser);
    await checkIdentity(browser, denied, false);
    await checkIdentity(browser, allowed, true);
    await staleAuthorization(browser, allowed);
    await multiplayer(browser, allowed);
    await listedBotRoom(browser, allowed);
    await otherDifficulty(browser, allowed);
    const staged = localOrigin(process.env.AZUL_LABS_STAGED_ORIGIN);
    const stageOwner = await readFixtureToken(process.env.AZUL_LABS_STAGED_OWNER_FILE, staged);
    const stageDenied = await readFixtureToken(process.env.AZUL_LABS_STAGED_DENIED_FILE, staged);
    await withPage(browser, staged, async (page, context) => {
      await context.addInitScript(offlineBrowserClient, {origin: staged, identity: stageOwner});
      await checkStagedCoach(page, startCoachingGame, stageOwner, stageDenied);
    }, {hasTouch: true});
    await privateCoaching(browser, allowed, 320, otherInvitee);
    await privateCoaching(browser, allowed, 375);
  }
} finally { await browser.close(); }
