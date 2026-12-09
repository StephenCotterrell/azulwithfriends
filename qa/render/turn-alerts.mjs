// Run with a disposable local Go server, database and test-only VAPID key.
// The browser mocks the OS permission prompt and push subscription only. All room
// and subscription API calls use the real app; no moves occur while subscribed.
import assert from 'node:assert/strict';
import { createECDH, randomBytes } from 'node:crypto';
import { chromium, devices } from 'playwright';
import { openHomeScreenApp } from './home-screen-app.mjs';
import { readInviteLink } from './invite-link.mjs';

const base = new URL(process.env.AZUL_TEST_ORIGIN || 'http://127.0.0.1:8080');
assert(['127.0.0.1', 'localhost'].includes(base.hostname));
const browser = await chromium.launch(process.env.CHROMIUM_EXECUTABLE
  ? { executablePath: process.env.CHROMIUM_EXECUTABLE } : {});

async function createRoom(host, experimental = false) {
  await host.goto(base.origin);
  if (experimental) await host.getByRole('link', { name: 'Experimental boards' }).click();
  await host.getByRole('button', {name:/^Invite a friend/}).click();
  if (!experimental) await host.getByRole('button', { name: 'Create private game' }).click();
  const invite = new URL(await readInviteLink(host));
  assert.equal(invite.origin, base.origin);
  return invite;
}

async function room(page, invite) {
  const response = await page.request.get(new URL('/api/rooms/' + invite.pathname.split('/').at(-1), base).href);
  assert.equal(response.status(), 200);
  return response.json();
}

async function inspectInvite(installed, invite) {
  await installed.goto(base.origin);
  const app = await openHomeScreenApp(installed);
  await app.getByLabel('Invite link', { exact: true }).fill(invite.href);
  await app.getByRole('button', { name: 'Check invitation' }).click();
}

async function installSurface(page) {
  const manifestURL = await page.locator('link[rel=manifest]').getAttribute('href');
  const response = await page.request.get(new URL(manifestURL, base).href);
  assert.equal(response.status(), 200);
  const manifest = await response.json();
  assert.equal(manifest.start_url, '/');
  assert.equal(manifest.display, 'standalone');
  assert.equal(manifest.scope, '/');
  const icons = [...manifest.icons, {
    src: await page.locator('link[rel=apple-touch-icon]').getAttribute('href'), sizes: '180x180'
  }];
  for (const { src, sizes } of icons) {
    const icon = await page.request.get(new URL(src, base).href);
    assert.equal(icon.status(), 200);
    assert.equal(icon.headers()['content-type'], 'image/png');
    const png = await icon.body();
    assert.equal(png.readUInt32BE(16) + 'x' + png.readUInt32BE(20), sizes);
  }
}

async function classicPlay(host, installed) {
  const invite = await createRoom(host);
  await inspectInvite(installed, invite);
  await installed.getByRole('button', { name: 'Join open seat' }).waitFor();
  assert.equal((await room(installed, invite)).seats.length, 1);
  // A stale notification in another storage context must never autojoin.
  await installed.goto(invite.href + '?turn-alert=1');
  await installed.getByRole('heading', { name: 'This app has no seat in this room' }).waitFor();
  assert.equal((await room(installed, invite)).seats.length, 1);

  // A link preview reads the waiting room. Opening its normal invitation claims
  // the open seat through the same route as a shared link in a browser.
  const preview = await browser.newPage();
  await preview.goto(base.origin);
  await preview.evaluate(href => {
    const iframe = document.createElement('iframe');
    iframe.src = href;
    document.body.append(iframe);
  }, invite.href);
  const open = preview.frameLocator('iframe').getByRole('link', { name: 'Open room', exact: true });
  await open.waitFor();
  assert.equal((await room(preview, invite)).yourSeat, 0);
  const [guest] = await Promise.all([preview.waitForEvent('popup'), open.click()]);
  await host.getByRole('button', { name: 'Start game', exact: true }).click();
  await guest.locator('.game-table').waitFor();
  let state = await room(host, invite);
  assert.equal(state.yourSeat, 1);
  assert.equal((await room(guest, invite)).yourSeat, 2);
  const actor = state.game.turn === 1 ? host : guest;
  const waiting = actor === host ? guest : host;
  await actor.locator('button.tile-group:enabled').first().click();
  const saved = actor.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/moves'));
  await actor.locator('.own button[data-row]:enabled').first().click();
  assert.equal((await saved).status(), 200);
  state = await room(host, invite);
  await waiting.locator('.game-table[data-game-revision="' + state.game.revision + '"]').waitFor();
  await waiting.reload();
  await waiting.getByText('Your turn', { exact: true }).waitFor();
  await inspectInvite(installed, invite);
  await installed.getByText(/Both seats are taken/).waitFor();
  assert.equal((await room(installed, invite)).yourSeat, 0);
  await preview.context().close();
  console.log('Classic shared invitation, embedded preview, committed draft, reload and isolated seat checks passed.');
}

async function installedGuest(host, installed) {
  const invite = await createRoom(host, true);
  await inspectInvite(installed, invite);
  await installed.getByRole('button', { name: 'Join open seat' }).click();
  await host.getByRole('button', { name: /Start .*game/ }).click();
  await installed.locator('.game-table').waitFor();
  assert.equal(new URL(installed.url()).pathname, invite.pathname);
  assert.equal((await room(installed, invite)).yourSeat, 2);
  await inspectInvite(installed, invite);
  await installed.getByRole('link', { name: 'Resume your seat' }).click();
  await installed.locator('.game-table').waitFor();
  assert.equal(new URL(installed.url()).pathname, invite.pathname);
  return invite;
}

async function controlledDevice(context) {
  const p256dh = createECDH('prime256v1').generateKeys('base64url');
  const auth = randomBytes(16).toString('base64url');
  const endpoint = 'https://web.push.apple.com/QAAzu26-' + randomBytes(12).toString('hex');
  await context.addInitScript(({ endpoint, p256dh, auth }) => {
    Object.defineProperty(navigator, 'standalone', { value: true });
    // iOS 16.4 supports Home Screen Web Push but predates AbortSignal.any.
    delete AbortSignal.any;
    Object.defineProperty(Notification, 'permission', { get: () => localStorage.qaPermission || 'default' });
    Notification.requestPermission = async () => {
      if (!navigator.userActivation.isActive) throw new Error('Permission requested without a user gesture');
      localStorage.qaPrompts = String(Number(localStorage.qaPrompts || 0) + 1);
      return localStorage.qaPermission = 'granted';
    };
    const subscription = {
      endpoint, keys: { p256dh, auth }, toJSON: () => ({ endpoint, keys: { p256dh, auth } }),
      unsubscribe: async () => { localStorage.removeItem('qaSubscription'); return true; }
    };
    PushManager.prototype.getSubscription = async () => localStorage.qaSubscription ? subscription : null;
    PushManager.prototype.subscribe = async options => {
      if (Notification.permission !== 'granted' || !options.userVisibleOnly || !options.applicationServerKey) {
        throw new Error('Missing user consent or push key');
      }
      localStorage.qaSubscription = 'yes';
      return subscription;
    };
  }, { endpoint, p256dh, auth });
}

async function alertSettings(installed) {
  await installed.getByRole('button', { name: 'More', exact: true }).click();
  await installed.getByRole('button', { name: 'Room settings', exact: true }).click();
}

async function noticeLink(installed, invite) {
  const worker = installed.context().serviceWorkers().find(worker => new URL(worker.url()).pathname === '/sw.js');
  assert(worker, 'The installed app has an active service worker');
  const variant = (await room(installed, invite)).variant;
  // Exercise the actual listeners. Supply the OS notification surface and
  // window clients; native activation and lock-screen UI need an iPhone.
  const actions = await worker.evaluate(async ({ room, variant }) => {
    let notice;
    const actions = [];
    const show = self.registration.showNotification;
    const open = self.clients.openWindow;
    const match = self.clients.matchAll;
    async function dispatch(type, fields) {
      const pending = [];
      const event = Object.assign(new Event(type), fields, { waitUntil: promise => pending.push(promise) });
      self.dispatchEvent(event);
      await Promise.all(pending);
    }
    try {
      self.registration.showNotification = async (title, options) => { notice = { title, ...options }; };
      let windows = [];
      self.clients.matchAll = async () => windows;
      self.clients.openWindow = async target => {
        actions.push(['open', new URL(target, self.location.origin).href]);
      };
      await dispatch('push', { data: { json: () => ({ room, variant }) } });
      if (!notice?.title) throw new Error('The worker did not display a turn notification');
      const click = () => dispatch('notificationclick', { notification: { ...notice, close() {} } });
      await click();
      const client = {
        type: 'window', frameType: 'top-level', url: self.location.origin + '/room/a-different-test-room',
        async navigate(target) {
          this.url = new URL(target, self.location.origin).href;
          actions.push(['navigate', this.url]);
          return this;
        },
        async focus() { actions.push(['focus', this.url]); return this; }
      };
      windows = [client];
      await click();
      return actions;
    } finally {
      self.registration.showNotification = show;
      self.clients.matchAll = match;
      self.clients.openWindow = open;
    }
  }, { room: invite.pathname.split('/').at(-1), variant });
  const target = invite.href + '?turn-alert=1';
  assert.deepEqual(actions, [['open', target], ['navigate', target], ['focus', target]]);
  await installed.goto(target);
  await installed.locator('.game-table').waitFor();
  assert.equal((await room(installed, invite)).yourSeat, 2);
  console.log('Cold and warm notification clicks routed to the authorized experimental seat.');
}

async function alerts(installed) {
  await alertSettings(installed);
  const enable = installed.getByRole('button', { name: 'Enable turn alerts', exact: true });
  const disable = installed.getByRole('button', { name: 'Turn off turn alerts', exact: true });
  await enable.waitFor();
  assert.equal(await installed.evaluate(() => localStorage.qaPrompts), undefined);
  const subscribed = installed.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/turn-alerts'));
  await enable.click();
  assert((await subscribed).ok(), 'The device subscription was accepted by the room API');
  await disable.waitFor();
  assert.equal(await installed.evaluate(() => localStorage.qaPrompts), '1');
  const gameURL = installed.url();
  await installed.goto(base.origin);
  const app = await openHomeScreenApp(installed);
  const lobbyDisable = app.getByRole('button', { name: 'Turn off turn alerts', exact: true });
  const unsubscribed = installed.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/unsubscribe'));
  await lobbyDisable.click();
  assert((await unsubscribed).ok(), 'The server removed the device subscription');
  await installed.goto(gameURL);
  await alertSettings(installed);
  await enable.waitFor();
  assert.equal(await installed.evaluate(() => localStorage.qaSubscription), undefined);
  assert.equal(await installed.evaluate(() => localStorage.qaPrompts), '1');
  console.log('Explicit opt-in, persistent device status and unsubscribe passed.');
}

try {
  const host = await browser.newPage();
  const context = await browser.newContext(devices['iPhone 15']);
  await controlledDevice(context);
  const installed = await context.newPage();
  await host.goto(base.origin);
  await installSurface(host);
  const install = await openHomeScreenApp(host);
  await install.getByText(/Add to Home Screen/).waitFor();
  await classicPlay(host, installed);
  const invite = await installedGuest(host, installed);
  await alerts(installed);
  await noticeLink(installed, invite);
} finally {
  await browser.close();
}
