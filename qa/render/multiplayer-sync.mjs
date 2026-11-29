// Run against a disposable local Go server and database only.
import assert from 'node:assert/strict';
import { chromium, firefox, webkit } from 'playwright';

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

async function play(browser) {
  const host = await browser.newPage();
  const guest = await browser.newPage(); // independent cookie jar
  await host.goto(base.href);
  await host.locator('.entry-create').click();
  await host.getByRole('button', {name:'Create private game'}).click();
  const invite = await host.locator('#invite-link').inputValue();
  assert.equal(new URL(invite).origin, base.origin);
  await guest.goto(invite);
  await host.getByRole('button', {name:'Start game', exact:true}).click();
  await guest.locator('.game-table').waitFor();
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
