// Run against a disposable local Go server and database only.
import assert from 'node:assert/strict';
import { chromium, firefox, webkit } from 'playwright';

const base = new URL(process.env.AZUL_TEST_ORIGIN || 'http://127.0.0.1:8080');
assert(['127.0.0.1', 'localhost'].includes(base.hostname));
const engines = { chromium, firefox, webkit };
const table = '.game-table';
const layer = '.opponent-draft-flight';
const tile = 'button.tile-group[data-source]:not([tabindex="-1"])';
const postsMove = request => request.method() === 'POST' && request.url().endsWith('/moves');
const slot = (source, index) => `${tile}[data-source="${source}"][data-draft-slot="${index}"]`;

async function placeWithPointer(page, source) {
  const sourceFilter = source === undefined ? '' : `[data-source="${source}"]`;
  await page.locator(`${tile}${sourceFilter}:enabled`).first().click();
  const result = page.waitForResponse(response => postsMove(response.request()));
  await page.locator('.own button[data-row="1"]:enabled').click();
  const response = await result;
  assert.equal(response.status(), 200);
  return (await response.json()).game;
}

async function openPrivateRoom(host, guest) {
  await host.goto(base.href);
  await host.getByRole('button', { name: /Create a game/ }).click();
  await host.getByRole('button', { name: 'Create private game' }).click();
  const invite = await host.locator('#invite-link').inputValue();
  assert.equal(new URL(invite).origin, base.origin);
  await guest.goto(invite);
  await host.getByRole('button', { name: 'Start game', exact: true }).click();
  await Promise.all([host, guest].map(page => page.locator(table).waitFor()));
  const seat = Number(await host.locator(table).getAttribute('data-turn'));
  assert.ok(seat === 1 || seat === 2);
  return seat === 1 ? [host, guest] : [guest, host];
}

async function openRoomSettings(viewer) {
  await viewer.getByRole('button', { name: 'More', exact: true }).click();
  await viewer.getByRole('button', { name: 'Room settings', exact: true }).click();
  const animations = viewer.getByRole('switch', { name: 'Tile animations', exact: true });
  const description = await animations.evaluate(button => document.getElementById(button.getAttribute('aria-describedby'))?.textContent);
  assert.equal(description, 'Animate live opponent drafts when you play another person.');
  return animations;
}

async function enableKeyboard(viewer, motion) {
  const animations = await openRoomSettings(viewer);
  const keys = viewer.getByRole('switch', { name: 'Keyboard shortcuts', exact: true });
  assert.equal(await keys.getAttribute('aria-checked'), 'false');
  assert.equal(await animations.getAttribute('aria-checked'), 'true');
  await keys.click();
  if (motion === 'off') await animations.click();
  assert.equal(await keys.getAttribute('aria-checked'), 'true');
  assert.equal(await animations.getAttribute('aria-checked'), motion === 'off' ? 'false' : 'true');
  await viewer.getByRole('button', { name: 'Done', exact: true }).click();
}

async function prepareReply(viewer) {
  // Prefer the lower row. A repeated color can occupy the visible second tile
  // without creating a second keyboard stop. The upper-left tile of each full
  // factory is always a keyboard stop, so a real random deal can always run.
  const lower = await viewer.locator(slot(3, 2)).count() > 0 &&
    await viewer.locator(`${slot(2, 2)}, ${slot(2, 3)}`).count() > 0;
  const from = slot(3, lower ? 2 : 0);
  const to = viewer.locator(`${slot(2, lower ? 2 : 0)}, ${slot(2, lower ? 3 : 1)}`).last();
  const color = await to.getAttribute('data-color');
  const [start, end] = await Promise.all([
    viewer.locator(`${from} > .ceramic`).boundingBox(),
    to.locator('.ceramic').boundingBox(),
  ]);
  assert.ok(start && end && end.x < start.x);
  assert.ok(Math.abs(end.y + end.height / 2 - start.y - start.height / 2) < start.height / 2);
  const endSlot = await to.getAttribute('data-draft-slot');
  const revision = Number(await viewer.locator(table).getAttribute('data-game-revision')) + 1;
  await viewer.evaluate(({ from, revision }) => {
    const table = document.querySelector('.game-table');
    const motion = '.opponent-draft-flight';
    const probe = { start: null, presses: [], placement: null, removedAtRevision: null };
    window.keyboardMotionProbe = probe;
    new MutationObserver((_, observer) => {
      if (Number(table.dataset.gameRevision) !== revision) return;
      const source = table.querySelector(from);
      if (!source || source.disabled) return;
      observer.disconnect();
      const flight = table.querySelector(motion);
      probe.start = {
        turn: table.querySelector('.turn[role=status]').textContent.trim(),
        flight: Boolean(flight),
        decorative: flight?.inert && flight.getAttribute('aria-hidden') === 'true',
        durations: flight ? [...new Set(flight.getAnimations({ subtree: true }).map(animation =>
          animation.effect.getTiming().duration))] : [],
      };
      // Put focus on the test's starting tile as soon as its real control is
      // enabled. All movement, selection and placement below use keyboard input.
      source.focus({ preventScroll: true });
    }).observe(table, { attributes: true, childList: true, subtree: true });
    document.addEventListener('keydown', event => {
      const { source, draftSlot, row } = event.target.dataset;
      probe.presses.push({
        key: event.key, source, slot: draftSlot, row, trusted: event.isTrusted,
        flight: Boolean(table.querySelector(motion)),
      });
    }, true);
    document.addEventListener('click', event => {
      if (!event.target.closest('.own button[data-row]')) return;
      const flight = table.querySelector(motion);
      probe.placement = {
        row: event.target.closest('button').dataset.row,
        trusted: event.isTrusted,
        flight: Boolean(flight),
      };
      if (!flight) return;
      // The flight has run normally through the placement. Pause only now
      // so its original finish cannot hide a failure to clean up on commit.
      for (const animation of flight.getAnimations({ subtree: true })) animation.pause();
      new MutationObserver((_, observer) => {
        if (flight.isConnected) return;
        observer.disconnect();
        probe.removedAtRevision = Number(table.dataset.gameRevision);
      }).observe(table, { childList: true });
    }, true);
  }, { from, revision });
  return { color, fromSlot: lower ? '2' : '0', endSlot, revision };
}

async function checkReply(browser, direction, motion) {
  const options = { viewport: { width: 1440, height: 1000 }, reducedMotion: motion === 'reduced' ? 'reduce' : 'no-preference' };
  const host = await browser.newPage(options);
  const guest = await browser.newPage(options); // independent cookie jar
  try {
    const [actor, viewer] = await openPrivateRoom(host, guest);
    await enableKeyboard(viewer, motion);
    const expected = await prepareReply(viewer);
    const requests = [];
    viewer.on('request', request => {
      if (postsMove(request)) requests.push(request.postDataJSON());
    });

    const incoming = await placeWithPointer(actor, 1);
    assert.equal(incoming.revision, expected.revision);
    await viewer.waitForFunction(() => window.keyboardMotionProbe.start);
    const saved = viewer.waitForResponse(response => postsMove(response.request()), { timeout: 5000 });
    await viewer.keyboard.press(direction);
    await viewer.keyboard.press('Enter');
    await viewer.keyboard.press('Enter');
    const response = await saved;
    assert.equal(response.status(), 200, await response.text());
    const reply = (await response.json()).game;
    assert.equal(reply.revision, incoming.revision + 1);
    await viewer.locator(`${table}[data-game-revision="${reply.revision}"]`).waitFor();
    assert.equal(await viewer.locator(layer).count(), 0);
    assert.equal(await viewer.locator('[data-draft-arriving]').count(), 0);

    const { start, presses, placement, removedAtRevision } = await viewer.evaluate(() => window.keyboardMotionProbe);
    const animated = motion === 'on';
    assert.equal(start.turn, 'Your turn');
    assert.equal(start.flight, animated);
    assert.deepEqual(start.durations, animated ? [310] : []);
    if (animated) assert.equal(start.decorative, true);
    assert.equal(removedAtRevision, animated ? reply.revision : null);
    assert.deepEqual(presses.map(event => [event.key, event.source, event.slot, event.row]), [
      [direction, '3', expected.fromSlot, undefined],
      ['Enter', '2', expected.endSlot, undefined],
      ['Enter', undefined, undefined, '1'],
    ]);
    assert.ok(presses.every(event => event.trusted && event.flight === animated));
    assert.deepEqual(placement, { row: '1', trusted: true, flight: animated });
    await actor.locator(`${table}[data-game-revision="${reply.revision}"]`).waitFor();
    assert.deepEqual(requests, [{ source: 2, color: expected.color, row: 1, revision: incoming.revision }]);
    console.log(`PASS ${direction}, ${motion}. Factory 3 slot ${expected.fromSlot} → Factory 2 slot ${expected.endSlot}. One accepted reply at revision ${reply.revision}.`);
  } finally {
    await Promise.all([host.close(), guest.close()]);
  }
}

async function checkBeginner(browser) {
  const page = await browser.newPage({ viewport: { width: 390, height: 844 }, reducedMotion: 'no-preference' });
  try {
    await page.goto(base.href);
    await page.getByRole('button', { name: /Play the computer/ }).click();
    await page.getByRole('button', { name: 'Start against Beginner', exact: true }).click();
    const animations = await openRoomSettings(page);
    assert.equal(await animations.getAttribute('aria-checked'), 'true');
    await page.getByRole('button', { name: 'Done', exact: true }).click();

    const revision = Number(await page.locator(table).getAttribute('data-game-revision'));
    await page.locator(table).evaluate(node => {
      window.beginnerFlightCount = 0;
      new MutationObserver(records => {
        for (const { addedNodes } of records) {
          for (const child of addedNodes) {
            if (child instanceof HTMLElement && child.matches('.opponent-draft-flight')) window.beginnerFlightCount++;
          }
        }
      }).observe(node, { childList: true });
    });
    const reply = await placeWithPointer(page);
    assert.equal(reply.revision, revision + 2);
    assert.equal(reply.lastMove.seat, 2);
    await page.locator(`${table}[data-game-revision="${reply.revision}"]`).waitFor();
    assert.equal(await page.locator('.turn[role=status]').innerText(), 'Your turn');
    assert.equal(await page.evaluate(() => window.beginnerFlightCount), 0);
    console.log(`PASS Beginner. The combined draft and bot reply advanced revision ${revision} → ${reply.revision} with no flight.`);
  } finally {
    await page.close();
  }
}

for (const engine of process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']) {
  const browser = await engines[engine].launch(engine === 'chromium' && process.env.CHROMIUM_EXECUTABLE ?
    { executablePath: process.env.CHROMIUM_EXECUTABLE } : {});
  try {
    console.log(engine, browser.version());
    await checkBeginner(browser);
    for (const [direction, motion] of [['ArrowLeft', 'on'], ['h', 'on'], ['ArrowLeft', 'off'], ['h', 'reduced']]) {
      await checkReply(browser, direction, motion);
    }
  } finally {
    await browser.close();
  }
}
