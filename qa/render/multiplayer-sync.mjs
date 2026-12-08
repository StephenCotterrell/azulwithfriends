// Run against a disposable local Go server and database only.
import assert from 'node:assert/strict';
import { chromium, firefox, webkit } from 'playwright';
import { readInviteLink } from './invite-link.mjs';

const base = new URL(process.env.AZUL_TEST_ORIGIN || 'http://127.0.0.1:8080');
assert(['127.0.0.1', 'localhost'].includes(base.hostname));
const engines = {chromium, firefox, webkit};

async function move(page) {
  await page.locator('button.tile-group:enabled').first().click();
  const saved = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/moves'));
  await page.locator('.own button[data-row]:enabled').first().click();
  const response = await saved;
  assert.equal(response.status(), 200);
  return (await response.json()).game;
}

async function caughtUp(page, game, timeout) {
  await page.locator(`.game-table[data-game-revision="${game.revision}"][data-turn="${game.turn}"]`).waitFor({timeout});
  await page.getByText('Your turn', {exact:true}).waitFor();
  await page.locator('button.tile-group:enabled').first().waitFor();
  assert.equal(await page.locator('.compact-recap .recap-visible:not(.draft-sizer) .recap-piece b').innerText(),
    game.lastMove.count + ' ' + game.lastMove.color);
}

async function watchDraftFlights(page) {
  await page.evaluate(() => {
    const table = document.querySelector('.game-table');
    window.draftFlights = [];
    new MutationObserver(records => {
      for (const {addedNodes} of records) {
        for (const node of addedNodes) {
          if (!(node instanceof HTMLElement) || !node.matches('.opponent-draft-flight')) continue;
          window.draftFlights.push({
            revision: Number(table.dataset.gameRevision),
            canDraft: Boolean(table.querySelector('button.tile-group:enabled')),
            decorative: node.inert && node.getAttribute('aria-hidden') === 'true',
          });
        }
      }
    }).observe(table, {childList:true});
  });
}

async function renameGuest(host, guest, invite) {
  const ownName = guest.locator('.occupied-seat').filter({has: guest.getByText('You', {exact:true})}).locator('.seat-name');
  await ownName.getByText('Player 2', {exact:true}).waitFor();
  const roomURL = new URL('/api/rooms/' + new URL(invite).pathname.split('/').at(-1), base).href;
  const oldRead = Promise.withResolvers();
  const releaseReads = Promise.withResolvers();
  // Hold a pre-save snapshot and every subsequent room read. The POST still
  // reaches the real server, and the host polls independently.
  await guest.route(roomURL, async route => {
    const response = await route.fetch();
    oldRead.resolve();
    await releaseReads.promise;
    await route.fulfill({response});
  });
  try {
    await guest.evaluate(() => window.dispatchEvent(new Event('focus')));
    await oldRead.promise;
    await guest.getByRole('button', {name:'Display name'}).click();
    await guest.getByLabel('Your display name').fill('  Blue  ');
    await guest.getByRole('button', {name:'Save name'}).click();
    await guest.getByText('Name saved.', {exact:true}).waitFor();
    assert.equal(await ownName.innerText(), 'Blue', 'own seat must update before the next room GET');
    await ownName.evaluate(el => {
      const observer = new MutationObserver(() => {
        if (el.textContent !== 'Blue') el.dataset.reverted = 'true';
      });
      observer.observe(el, {subtree:true, characterData:true, childList:true});
    });
  } finally {
    releaseReads.resolve();
    await guest.unrouteAll({behavior:'wait'});
  }
  await host.locator('.seat-name').getByText('Blue', {exact:true}).waitFor();
  assert.equal(await ownName.innerText(), 'Blue');
  await guest.getByRole('button', {name:'Display name'}).click();
  const field = guest.getByLabel('Your display name');
  await field.fill('');
  await guest.getByRole('button', {name:'Save name'}).click();
  await guest.getByText('Use a name with 1 to 24 visible characters.').waitFor();
  await guest.route('**/api/session', route => route.fulfill({status:503, json:{error:'Save unavailable'}}), {times:1});
  await field.fill('Unsaved');
  await guest.getByRole('button', {name:'Save name'}).click();
  await guest.getByText('Save unavailable').waitFor();
  assert.equal(await ownName.innerText(), 'Blue');
  assert.equal(await host.locator('.seat-name').last().innerText(), 'Blue');
  assert.equal(await ownName.getAttribute('data-reverted'), null);
  await guest.getByRole('button', {name:'Cancel'}).click();
  console.log('Guest rename persisted across a delayed poll, reached the host, and survived failed saves');
}

async function play(browser) {
  const host = await browser.newPage({reducedMotion:'no-preference'});
  const guest = await browser.newPage({reducedMotion:'no-preference'}); // independent cookie jar
  await host.goto(base.href);
  await host.getByRole('button', {name:/^Invite a friend/}).click();
  await host.getByRole('button', {name:'Create private game'}).click();
  const invite = await readInviteLink(host);
  assert.equal(new URL(invite).origin, base.origin);
  const emptySeat = host.locator('.seats .open-seat');
  assert.equal(await emptySeat.getByRole('button', {name:'Copy invite link', exact:true}).count(), 1);
  await emptySeat.getByText('Add a computer', {exact:true}).click();
  assert.equal(await emptySeat.getByLabel('Computer difficulty', {exact:true}).inputValue(), 'noob');
  await guest.goto(invite);
  await renameGuest(host, guest, invite);
  await host.getByRole('button', {name:'Start game', exact:true}).click();
  await Promise.all([host, guest].map(page => page.locator('.game-table').waitFor()));
  await Promise.all([host, guest].map(watchDraftFlights));
  let actor = Number(await host.locator('.game-table').getAttribute('data-turn')) === 1 ? host : guest;
  let waiting = actor === host ? guest : host;

  for (const wake of ['foreground', 'retry', 'visibilitychange', 'focus', 'pageshow', 'timer-only']) {
    if (wake === 'retry') {
      const roomURL = new URL('/api/rooms/' + new URL(invite).pathname.split('/').at(-1), base).href;
      await waiting.route(roomURL, route => route.abort(), {times:1});
      await waiting.getByText('Updates interrupted', {exact:true}).waitFor();
    } else if (wake !== 'foreground') {
      // Deterministic lifecycle simulation: the host hides the view but need
      // not deliver a matching visibility event when restoring it.
      await waiting.evaluate(() => {
        Object.defineProperty(document,'hidden',{configurable:true,value:true});
        document.dispatchEvent(new Event('visibilitychange'));
      });
    }
    const game = await move(actor);
    if (!['foreground','retry'].includes(wake)) {
      await waiting.evaluate(event => {
        delete document.hidden;
        if (event !== 'timer-only') (event === 'visibilitychange' ? document : window).dispatchEvent(new Event(event));
      }, wake);
    }
    await caughtUp(waiting, game, ['focus', 'pageshow', 'visibilitychange'].includes(wake) ? 4000 : 12000);
    const flights = await waiting.evaluate(revision => window.draftFlights.filter(flight => flight.revision === revision), game.revision);
    assert.deepEqual(flights, wake === 'foreground' ? [{revision:game.revision, canDraft:true, decorative:true}] : [], wake);
    console.log(wake, 'recovered revision', game.revision, 'last draft seat', game.lastMove.seat);
    [actor, waiting] = [waiting, actor];
  }
}

for (const engine of process.argv.slice(2).length ? process.argv.slice(2) : Object.keys(engines)) {
  const browser = await engines[engine].launch(engine === 'chromium' && process.env.CHROMIUM_EXECUTABLE ?
    {executablePath:process.env.CHROMIUM_EXECUTABLE} : {});
  try { console.log(engine, browser.version()); await play(browser); }
  finally { await browser.close(); }
}
