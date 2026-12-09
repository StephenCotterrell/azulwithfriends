// Two real guest sessions on the production frontend and a disposable local server.
import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { chromium, webkit } from 'playwright';
import { openHomeScreenApp } from './home-screen-app.mjs';
import { readInviteLink } from './invite-link.mjs';

const base = new URL(process.env.AZUL_TEST_ORIGIN || 'http://127.0.0.1:8080');
assert(['127.0.0.1', 'localhost'].includes(base.hostname));
const evidence = process.env.AZUL_CLOCK_SCREENSHOTS;
const rules = /1 min per player.*\+3 sec per move/i;
const clock = '.match-clocks';
const table = '.game-table';
const running = '[data-running="true"] .clock-time';

async function screenshot(page, name) {
  if (!evidence) return;
  await mkdir(evidence, {recursive: true});
  const engine = page.context().browser().browserType().name();
  await page.screenshot({path: join(evidence, engine + '-' + name + '.png')});
}

async function phone(browser, width, height) {
  const page = await browser.newPage({
    viewport: {width, height}, isMobile: true, hasTouch: true, deviceScaleFactor: 2,
  }); // Each page has an independent cookie jar.
  page.setDefaultTimeout(15000);
  return page;
}

async function create(host, timed) {
  await host.goto(base.href);
  await host.getByRole('button', {name: /^Invite a friend/}).click();
  const enable = host.getByRole('checkbox', {name: 'Use a chess clock'});
  assert.equal(await enable.isChecked(), false, 'new games must default to untimed');
  if (timed) {
    await enable.check();
    const minutes = host.getByLabel('Minutes per player');
    const increment = host.getByLabel('Seconds added per move');
    assert.equal(await minutes.inputValue(), '10');
    assert.equal(await increment.inputValue(), '5');
    await minutes.fill('1');
    await increment.fill('3');
  }
  await host.getByRole('button', {name: 'Create private game'}).click();
  const invite = await readInviteLink(host);
  assert.equal(new URL(invite).origin, base.origin);
  return invite;
}

async function start(host, guest) {
  await host.getByRole('button', {name:'Start game', exact:true}).click();
  await Promise.all([host, guest].map(page => page.locator(table).waitFor()));
  return Number(await host.locator(table).getAttribute('data-turn'));
}

async function draft(page) {
  await page.locator('button.tile-group:enabled').first().click();
  const saved = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/moves'));
  await page.locator('.own button[data-row]:enabled').first().click();
  const response = await saved;
  assert.equal(response.status(), 200);
  return (await response.json()).game;
}

async function untimedGame(browser) {
  const host = await phone(browser, 390, 844);
  const guest = await phone(browser, 320, 568);
  try {
    await guest.goto(await create(host, false));
    const firstSeat = await start(host, guest);
    const saved = await draft(firstSeat === 1 ? host : guest);
    assert.equal(saved.clock, undefined);
    for (const page of [host, guest]) {
      await page.locator(`${table}[data-game-revision="${saved.revision}"]`).waitFor();
      assert.equal(await page.locator(clock).count(), 0);
    }
    console.log('Untimed default: both seats saw the accepted draft without clocks');
  } finally {
    await Promise.all([host.close(), guest.close()]);
  }
}

// Measure document positions without scrolling to (or interacting with) the boards.
async function geometry(page) {
  return page.evaluate(() => {
    const rect = element => {
      const {x, y, width, height} = element.getBoundingClientRect();
      return [x, y, width, height];
    };
    const times = [...document.querySelectorAll('.clock-time')];
    return {
      widths: [document.documentElement.clientWidth, document.documentElement.scrollWidth],
      clocks: times.map(rect),
      boards: ['.opponent-overview', '.supply', '.player-board.own'].map(s => rect(document.querySelector(s))),
    };
  });
}

async function stableDuringTick(page) {
  const readout = page.locator(running);
  await readout.waitFor();
  const initial = await geometry(page);
  assert.deepEqual(initial.widths, [page.viewportSize().width, page.viewportSize().width]);
  assert.equal(initial.clocks.length, 2);
  for (const [x, y, width, height] of initial.clocks) {
    assert(x >= 0 && width > 0 && x + width <= initial.widths[0]);
    assert(y >= 0 && height > 0 && y + height <= page.viewportSize().height, 'both clocks should be visible on entry');
  }
  const before = await readout.innerText();
  await page.waitForFunction(({selector, before}) => {
    const element = document.querySelector(selector);
    return element && element.textContent !== before;
  },
    {selector: running, before}, {timeout: 6000});
  assert.deepEqual(await geometry(page), initial, 'ticking must preserve clock and board rectangles');
  console.log(`${initial.widths[0]}px: both clocks fit; boards and clocks stayed fixed from ${before} to ${await readout.innerText()}`);
}

async function timedGame(browser) {
  const host = await phone(browser, 390, 844);
  const guest = await phone(browser, 320, 568);
  const pages = [host, guest];
  try {
    const invite = await create(host, true);
    // Exercise the Home Screen app invitation entry with its standalone display signal.
    await guest.addInitScript(() => Object.defineProperty(navigator, 'standalone', {value: true}));
    await guest.goto(base.href);
    const install = await openHomeScreenApp(guest);
    await install.getByLabel('Invite link').fill(invite);
    await install.getByRole('button', {name: 'Check invitation'}).click();
    await install.getByText(rules).waitFor();
    await install.getByRole('button', {name: 'Join open seat'}).click();
    await Promise.all(pages.map(page => page.getByText(rules).first().waitFor()));
    await screenshot(host, 'configured-rules');
    const firstSeat = await start(host, guest);
    const actor = pages[firstSeat - 1];
    const opponentSeat = 3 - firstSeat;
    const opponent = pages[opponentSeat - 1];
    await Promise.all(pages.map(stableDuringTick));
    await screenshot(host, 'mobile-clocks');

    const saved = await draft(actor);
    for (const page of pages) {
      await page.reload();
      await page.locator(`${table}[data-game-revision="${saved.revision}"] [data-clock-seat="${opponentSeat}"][data-running="true"]`).waitFor();
    }
    // Wait the real one-minute deadline without another move from either player.
    const result = page => page.getByRole('region', {name: 'Game result'});
    await Promise.all(pages.map(page => result(page).waitFor({timeout: 80000})));
    await result(actor).getByRole('heading', {name: 'You won on time', exact: true}).waitFor();
    await result(opponent).getByRole('heading', {name: /won on time$/i}).waitFor();
    assert.match(await actor.locator('.turn[role="status"]').ariaSnapshot(), /You won on time\./);
    assert.match(await opponent.locator('.turn[role="status"]').ariaSnapshot(), /You lost on time\./);
    for (const page of pages) assert.match(await result(page).innerText(), /ran out of time/i);
    await screenshot(opponent, 'timeout-result');
    await host.getByRole('button', {name: 'Replay match'}).click();
    const replay = host.getByRole('dialog', {name: 'Match replay'});
    await replay.getByRole('slider').press('End');
    const timeout = replay.locator('[data-history-kind="timeout"]');
    await timeout.waitFor();
    assert.match(await timeout.innerText(), /ran out of time|on time/i);
    await replay.getByRole('button', {name: 'Final scores'}).click();

    await host.getByRole('button', {name: 'Offer rematch'}).click();
    const offer = guest.getByRole('dialog', {name: 'Rematch offered'});
    await offer.getByText(rules).first().waitFor();
    await offer.getByRole('button', {name: 'Accept'}).click();
    await Promise.all(pages.map(page => page.waitForURL(url => url.href !== invite && url.pathname.startsWith('/room/'))));
    assert.equal(host.url(), guest.url(), 'both players must enter the same fresh room');
    for (const [i, page] of pages.entries()) {
      await page.getByText('Opening draft', {exact: true}).waitFor();
      const active = page.locator(running);
      await active.waitFor();
      assert.match(await active.innerText(), /^(0:[45]\d|1:00)$/, 'the new running clock should have nearly a full minute');
      const stopped = page.locator('[data-clock-seat]:not([data-running="true"]) .clock-time');
      assert.equal(await stopped.innerText(), '1:00');
      const slug = new URL(page.url()).pathname.split('/').at(-1);
      const response = await page.request.get(new URL('/api/rooms/' + slug, base).href);
      assert.equal(response.status(), 200);
      const rematch = await response.json();
      assert.equal(rematch.yourSeat, i + 1);
      assert.deepEqual(rematch.clockRules, {initialMinutes: 1, incrementSeconds: 3});
      assert.deepEqual(rematch.game.clock.remainingMs, [60000, 60000]);
    }
    await host.goto(invite);
    await result(host).getByRole('heading', {name: /on time/i}).waitFor();
    console.log('Both seats restored after reload, observed idle timeout, replayed it, and joined a fresh rematch with the original rules');
  } finally {
    await Promise.all(pages.map(page => page.close()));
  }
}

const engines = {chromium, webkit};
async function run(engine) {
  const executablePath = engine === 'chromium' ? process.env.CHROMIUM_EXECUTABLE : undefined;
  const browser = await engines[engine].launch({executablePath});
  try {
    console.log(engine, browser.version());
    await untimedGame(browser);
    await timedGame(browser);
  } finally {
    await browser.close();
  }
}
await Promise.all((process.argv.length > 2 ? process.argv.slice(2) : Object.keys(engines)).map(run));
