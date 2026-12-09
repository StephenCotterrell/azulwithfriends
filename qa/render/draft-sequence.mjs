// Run against a disposable local Go server and database only.
import assert from 'node:assert/strict';
import { chromium, firefox, webkit } from 'playwright';
import { readInviteLink } from './invite-link.mjs';

const origin = new URL(process.env.AZUL_TEST_ORIGIN || 'http://127.0.0.1:8080');
assert.ok(['127.0.0.1', 'localhost'].includes(origin.hostname));
const engines = { chromium, firefox, webkit };
const table = '.game-table';
const flight = '.opponent-draft-flight';
const tile = 'button.tile-group[data-source]:not([tabindex="-1"])';
const onResponse = action => response => response.request().method() === 'POST' && response.url().endsWith('/' + action);

async function openPage(browser, options = {}) {
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 }, ...options });
  page.setDefaultTimeout(12000);
  return page;
}

async function watch(page) {
  await page.evaluate(() => {
    const table = document.querySelector('.game-table');
    const flight = '.opponent-draft-flight';
    const live = new Map();
    const probe = { steps: [], keys: [], focusOn: null };
    window.draftSequenceProbe = probe;

    new MutationObserver(() => {
      for (const [element, entry] of live) {
        if (element.isConnected) continue;
        entry.endedAt = performance.now();
        live.delete(element);
      }
      for (const element of table.querySelectorAll(flight)) {
        if (live.has(element)) continue;
        const entry = {
          seat: Number(element.dataset.seat),
          revision: Number(element.dataset.revision),
          committed: Number(table.dataset.gameRevision),
          turn: table.querySelector('.turn[role=status]').textContent.trim(),
          canDraft: Boolean(table.querySelector('button.tile-group:enabled')),
          decorative: element.inert && element.getAttribute('aria-hidden') === 'true' &&
            getComputedStyle(element).pointerEvents === 'none',
          durations: [...new Set(element.getAnimations({ subtree: true }).map(a => a.effect.getTiming().duration))],
          tracks: [...element.querySelectorAll('.opponent-draft-tile')].map(tile => [tile.dataset.from, tile.dataset.to, tile.dataset.tile]),
          beganAt: performance.now(),
        };
        probe.steps.push(entry);
        live.set(element, entry);
        if (probe.focusOn?.revision === entry.revision) {
          table.querySelector(probe.focusOn.selector).focus({ preventScroll: true });
          probe.focusOn = null;
        }
      }
    }).observe(table, { childList: true, subtree: true });

    document.addEventListener('keydown', event => {
      probe.keys.push({
        key: event.key,
        source: event.target.dataset.source,
        slot: event.target.dataset.draftSlot,
        row: event.target.dataset.row,
        trusted: event.isTrusted,
        flight: Number(table.querySelector(flight)?.dataset.revision),
      });
    }, true);
  });
}

async function revision(page, value) {
  await page.locator(`${table}[data-game-revision="${value}"]`).waitFor();
}

async function observed(page) {
  return page.evaluate(() => window.draftSequenceProbe.steps);
}

async function steps(page, expected, committed) {
  await page.waitForFunction(expected => expected.every(([revision, seat]) =>
    window.draftSequenceProbe.steps.some(step => step.revision === revision && step.seat === seat)), expected);
  const entries = (await observed(page)).filter(step => expected.some(([revision]) => revision === step.revision));
  assert.deepEqual(entries.map(({ revision, seat }) => [revision, seat]), expected);
  for (const step of entries) {
    assert.equal(step.committed, committed);
    assert.equal(step.decorative, true);
    assert.deepEqual(step.durations, [310]);
    assert.ok(step.tracks.length > 0);
  }
  return entries;
}

async function quiet(page, from, through) {
  await page.waitForTimeout(700);
  assert.deepEqual((await observed(page)).filter(step => step.revision > from && step.revision <= through), []);
}

async function settings(page, label, value) {
  await page.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('button', { name: 'Room settings', exact: true }).click();
  const toggle = page.getByRole('switch', { name: label, exact: true });
  const checked = String(value);
  if (await toggle.getAttribute('aria-checked') !== checked) await toggle.click();
  assert.equal(await toggle.getAttribute('aria-checked'), checked);
  await page.getByRole('button', { name: 'Done', exact: true }).click();
}

async function draft(page, source) {
  const button = page.locator(`${tile}${source == null ? '' : `[data-source="${source}"]`}:enabled`).first();
  await button.click();
  const pending = page.waitForResponse(onResponse('moves'));
  await page.locator('.own button[data-row]:enabled').first().click();
  const response = await pending;
  assert.equal(response.status(), 200, await response.text());
  return response.json();
}

async function startBeginner(page, undo = false) {
  await page.goto(origin.href);
  const opponent = page.getByRole('button', { name: 'Beginner, computer opponent', exact: true });
  await opponent.waitFor();
  if (undo) {
    await opponent.click();
    const picker = page.getByRole('dialog', { name: 'Choose a bot', exact: true });
    await picker.getByRole('button', { name: 'Undo off', exact: true }).click();
    await picker.getByRole('group', { name: 'Undo options', exact: true })
      .getByRole('button', { name: 'Unlimited undo', exact: true }).click();
    await picker.getByRole('button', { name: 'Close computer difficulty', exact: true }).click();
  }
  const started = undo ? page.waitForResponse(onResponse('solo-games')) : undefined;
  await page.getByRole('button', { name: 'Start game', exact: true }).click();
  await page.locator(table).waitFor();
  if (started) {
    const response = await started;
    assert.ok(response.ok());
    assert.equal(response.request().postDataJSON().undoMode, 'unlimited');
    const room = new URL(page.url()).pathname.split('/').at(-1);
    const snapshot = await page.request.get(new URL(`/api/rooms/${room}`, origin).href);
    assert.ok(snapshot.ok());
    assert.equal((await snapshot.json()).game.undoMode, 'unlimited');
  }
  await watch(page);
}

async function beginner(browser, preference) {
  const page = await openPage(browser, {
    viewport: { width: 390, height: 844 },
    reducedMotion: preference === 'reduced' ? 'reduce' : 'no-preference',
  });
  try {
    await startBeginner(page);
    await settings(page, 'Tile animations', preference !== 'off');
    assert.equal(await page.evaluate(() => matchMedia('(prefers-reduced-motion: reduce)').matches), preference === 'reduced');
    const from = Number(await page.locator(table).getAttribute('data-game-revision'));
    const { game, draftMotion } = await draft(page);
    assert.equal(game.revision, from + 2);
    assert.equal(game.turn, 1);
    assert.equal(game.lastMove.seat, 2);
    assert.equal(draftMotion.fromRevision, from);
    assert.equal(draftMotion.intermediate.length, 1);
    const [first] = draftMotion.intermediate;
    assert.equal(first.revision, from + 1);
    assert.equal(first.lastMove.seat, 1);
    assert.equal(first.turn, 2);
    await revision(page, game.revision);
    await page.getByText('Your turn', { exact: true }).waitFor();
    await page.locator(`${tile}:enabled`).first().waitFor();

    if (preference === 'on') {
      const [own, bot] = await steps(page, [[from + 1, 1], [from + 2, 2]], game.revision);
      assert.ok(own.endedAt && own.endedAt <= bot.beganAt);
      assert.ok([own, bot].every(step => step.turn === 'Your turn' && step.canDraft));
      await page.locator(flight).waitFor({ state: 'detached' });
      assert.equal(await page.locator('[data-draft-arriving]').count(), 0);
    } else {
      await quiet(page, from, game.revision);
    }
    console.log(`PASS Beginner 390px, ${preference}, r${from} → r${game.revision}. Own draft and bot reply use two authoritative steps; input stays enabled.`);
  } finally {
    await page.close();
  }
}

async function quickSolo(browser) {
  const page = await openPage(browser);
  try {
    await startBeginner(page);
    await settings(page, 'Keyboard shortcuts', true);
    const from = Number(await page.locator(table).getAttribute('data-game-revision'));
    const ownStep = from + 1;
    await page.evaluate(({ ownStep, selector }) => {
      window.draftSequenceProbe.focusOn = { revision: ownStep, selector };
      document.addEventListener('click', event => {
        if (!event.target.closest('.own button[data-row]')) return;
        const layer = document.querySelector('.opponent-draft-flight');
        if (Number(layer?.dataset.revision) !== ownStep) return;
        window.draftSequenceProbe.repliedDuring = { revision: ownStep, trusted: event.isTrusted };
        // This placement is already active. Preserve the old layer until the
        // new commit proves it can clear the bot step waiting behind it.
        for (const animation of layer.getAnimations({ subtree: true })) animation.pause();
      }, true);
    }, { ownStep, selector: `${tile}[data-source]:not([data-source="0"]):enabled` });

    const first = await draft(page);
    assert.equal(first.game.revision, from + 2);
    await steps(page, [[ownStep, 1]], first.game.revision);
    const reply = page.waitForResponse(onResponse('moves'));
    await page.keyboard.press('Enter');
    await page.keyboard.press('Enter');
    const response = await reply;
    assert.equal(response.status(), 200, await response.text());
    assert.equal(response.request().postDataJSON().revision, first.game.revision);
    const second = await response.json();
    await revision(page, second.game.revision);
    assert.deepEqual(await page.evaluate(() => window.draftSequenceProbe.repliedDuring),
      { revision: ownStep, trusted: true });

    if (second.draftMotion) {
      assert.equal(second.game.revision, first.game.revision + 2);
      await steps(page, [[first.game.revision + 1, 1], [second.game.revision, 2]], second.game.revision);
    }
    await page.locator(flight).waitFor({ state: 'detached' });
    assert.equal(await page.locator('[data-draft-arriving]').count(), 0);
    assert.equal((await observed(page)).some(step => step.revision === first.game.revision), false);
    console.log('PASS A rapid solo keyboard draft commits against the final revision and cancels the older queued bot flight.');
  } finally {
    await page.close();
  }
}

async function undo(browser) {
  const page = await openPage(browser);
  try {
    await startBeginner(page, true);
    await page.evaluate(() => {
      document.addEventListener('click', event => {
        if (!event.target.closest('.undo-draft')) return;
        const active = document.querySelector('.opponent-draft-flight');
        window.draftSequenceProbe.undoClick = { trusted: event.isTrusted, revision: Number(active?.dataset.revision) };
        // The draft has moved naturally up to this user action. Prevent a
        // natural finish from hiding failure to cancel queued motion on undo.
        for (const animation of active?.getAnimations({ subtree: true }) ?? []) animation.pause();
      }, true);
    });
    const from = Number(await page.locator(table).getAttribute('data-game-revision'));
    const { game } = await draft(page);
    await steps(page, [[from + 1, 1]], game.revision);
    const saved = page.waitForResponse(onResponse('undo'));
    await page.getByRole('button', { name: 'Undo', exact: true }).click();
    const response = await saved;
    assert.equal(response.status(), 200, await response.text());
    const undone = await response.json();
    assert.deepEqual(await page.evaluate(() => window.draftSequenceProbe.undoClick),
      { trusted: true, revision: from + 1 });
    assert.equal(undone.draftMotion, undefined);
    await revision(page, undone.game.revision);
    await page.locator(flight).waitFor({ state: 'detached' });
    assert.equal(await page.locator('[data-draft-arriving]').count(), 0);
    await quiet(page, from + 1, undone.game.revision);
    await page.getByText('Your turn', { exact: true }).waitFor();
    console.log('PASS Undo clears the active draft and skips the queued bot flight.');
  } finally {
    await page.close();
  }
}

async function friendRoom(host, guest) {
  await host.goto(origin.href);
  await host.getByRole('button', { name: /^Invite a friend/ }).click();
  await host.getByRole('button', { name: 'Create private game' }).click();
  const invite = new URL(await readInviteLink(host));
  assert.equal(invite.origin, origin.origin);
  await guest.goto(invite.href);
  await host.getByRole('button', { name: 'Start game', exact: true }).click();
  for (const page of [host, guest]) {
    await page.locator(table).waitFor();
    await watch(page);
  }
  const active = Number(await host.locator(table).getAttribute('data-turn'));
  const [actor, viewer] = active === 1 ? [host, guest] : [guest, host];
  const endpoint = new URL('/api/rooms/' + invite.pathname.split('/').at(-1), origin).href;
  return { actor, viewer, active, endpoint };
}

async function keyboardReply(actor, viewer, active) {
  await settings(viewer, 'Keyboard shortcuts', true);
  const incoming = Number(await viewer.locator(table).getAttribute('data-game-revision')) + 1;
  const from = `${tile}[data-source="3"][data-draft-slot="0"]`;
  const to = viewer.locator(`${tile}[data-source="2"][data-draft-slot="0"], ${tile}[data-source="2"][data-draft-slot="1"]`).last();
  const expectedSlot = await to.getAttribute('data-draft-slot');
  const color = await to.getAttribute('data-color');
  await viewer.evaluate(({ incoming, from }) => {
    window.draftSequenceProbe.focusOn = { revision: incoming, selector: from };
  }, { incoming, from });

  const first = await draft(actor, 1);
  assert.equal(first.draftMotion?.fromRevision, incoming - 1);
  assert.deepEqual(first.draftMotion.intermediate, []);
  assert.equal(first.game.revision, incoming);
  await viewer.waitForFunction(revision => window.draftSequenceProbe.steps.some(step => step.revision === revision), incoming);
  const posts = [];
  viewer.on('request', request => {
    if (request.method() === 'POST' && request.url().endsWith('/moves')) posts.push(request.postDataJSON());
  });
  const saved = viewer.waitForResponse(onResponse('moves'));
  await viewer.keyboard.press('ArrowLeft');
  await viewer.keyboard.press('Enter');
  await viewer.keyboard.press('Enter');
  const response = await saved;
  assert.equal(response.status(), 200, await response.text());
  const { game } = await response.json();
  assert.equal(game.revision, incoming + 1);

  const [own] = await steps(actor, [[incoming, active]], incoming);
  const [other] = await steps(viewer, [[incoming, active]], incoming);
  assert.equal(own.canDraft, false);
  assert.equal(other.canDraft, true);
  assert.equal(other.turn, 'Your turn');
  await steps(viewer, [[game.revision, 3 - active]], game.revision);
  await steps(actor, [[game.revision, 3 - active]], game.revision);
  assert.deepEqual(posts, [{ source: 2, color, row: 1, revision: incoming }]);
  const presses = await viewer.evaluate(() => window.draftSequenceProbe.keys);
  assert.deepEqual(presses.map(({ key, source, slot, row }) => [key, source, slot, row]), [
    ['ArrowLeft', '3', '0', undefined],
    ['Enter', '2', expectedSlot, undefined],
    ['Enter', undefined, undefined, '1'],
  ]);
  assert.ok(presses.every(key => key.trusted && key.flight === incoming));
  await Promise.all([actor, viewer].map(page => page.locator(flight).waitFor({ state: 'detached' })));
  console.log('PASS Both friend perspectives animate the same confirmed drafts. Left and Enter entered one reply before the incoming flight ended.');
  return game;
}

async function friend(browser) {
  const host = await openPage(browser);
  const guest = await openPage(browser); // independent guest session
  try {
    const { actor, viewer, active, endpoint } = await friendRoom(host, guest);
    const afterReply = await keyboardReply(actor, viewer, active);
    await viewer.route(endpoint, route => route.abort(), { times: 1 });
    await viewer.getByText('Updates interrupted', { exact: true }).waitFor();
    let { game } = await draft(actor);
    assert.equal(game.revision, afterReply.revision + 1);
    await viewer.getByRole('button', { name: 'Retry now', exact: true }).click();
    await revision(viewer, game.revision);
    await quiet(viewer, afterReply.revision, game.revision);
    console.log('PASS Reconnect catches up without replaying the missed draft.');

    for (let draftCount = 0; draftCount < 20; draftCount++) {
      const prior = game;
      const moving = game.turn === active ? actor : viewer;
      const reply = await draft(moving);
      game = reply.game;
      await Promise.all([actor, viewer].map(page => revision(page, game.revision)));
      if (game.round === prior.round) continue;
      assert.equal(reply.draftMotion, undefined);
      await Promise.all([actor, viewer].map(page => quiet(page, prior.revision, game.revision)));
      console.log(`PASS Round ${prior.round} → ${game.round} settles without a scoring or refill flight.`);
      return;
    }
    assert.fail('Expected to complete the first round');
  } finally {
    await Promise.all([host.close(), guest.close()]);
  }
}

for (const name of process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']) {
  const browser = await engines[name].launch(name === 'chromium' && process.env.CHROMIUM_EXECUTABLE ?
    { executablePath: process.env.CHROMIUM_EXECUTABLE } : {});
  try {
    console.log(name, browser.version());
    const cases = new Set((process.env.AZUL_DRAFT_CASES || 'beginner,off,reduced,quick-solo,undo,friend').split(','));
    if (cases.has('beginner')) await beginner(browser, 'on');
    if (cases.has('off')) await beginner(browser, 'off');
    if (cases.has('reduced')) await beginner(browser, 'reduced');
    if (cases.has('quick-solo')) await quickSolo(browser);
    if (cases.has('undo')) await undo(browser);
    if (cases.has('friend')) await friend(browser);
  } finally {
    await browser.close();
  }
}
