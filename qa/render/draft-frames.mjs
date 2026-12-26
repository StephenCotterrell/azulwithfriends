// Run against a disposable local Go server and database.
import assert from 'node:assert/strict';
import { chromium, firefox, webkit } from 'playwright';

const origin = new URL(process.env.AZUL_TEST_ORIGIN || 'http://127.0.0.1:8080');
assert.ok(['127.0.0.1', 'localhost'].includes(origin.hostname));
const engines = { chromium, firefox, webkit };
const live = '.supply:not([data-draft-stage])';

function observePaints() {
  const probe = window.draftPaints = { phases: [], firstPaint: {}, placements: [] };
  const flight = '.opponent-draft-flight';
  const palette = ['blue', 'yellow', 'red', 'black', 'white', 'green', 'purple', 'first'];
  const color = node => palette.find(name => node.classList.contains(name));
  const visible = node => node.getClientRects().length && getComputedStyle(node).visibility === 'visible' && Number(getComputedStyle(node).opacity) > 0;
  const colors = nodes => [...nodes].filter(visible).map(color).filter(Boolean);
  const landingRects = new WeakMap();
  const centerSlots = layer => {
    const outlines = [...(layer?.querySelectorAll('[data-draft-resting="centerSlot"]') ?? [])];
    if (!outlines.length) return [];
    if (!landingRects.has(layer)) {
      const landings = [...layer.querySelectorAll('[data-to="center"]')].map(piece => {
        const end = piece.getAnimations()[0].effect.getKeyframes().at(-1);
        const matrix = new DOMMatrix(end.transform);
        return { color: piece.dataset.tile, rect: [matrix.e, matrix.f,
          matrix.a * parseFloat(piece.style.width), matrix.d * parseFloat(piece.style.height)] };
      });
      landingRects.set(layer, landings);
    }
    const origin = layer.getBoundingClientRect();
    return outlines.map(slot => {
      const { x, y, width, height } = slot.getBoundingClientRect();
      const style = getComputedStyle(slot);
      if (!visible(slot) || !slot.matches('span.ceramic.blank:empty') || !layer.inert ||
          style.pointerEvents !== 'none' || style.borderTopStyle !== 'solid' ||
          style.borderTopColor === 'rgba(0, 0, 0, 0)') return 'not a visible decorative slot';
      const rect = [x - origin.x, y - origin.y, width, height];
      return landingRects.get(layer).find(landing => landing.rect.every((edge, i) =>
        Math.abs(edge - rect[i]) < 1))?.color ?? 'missed the landing position';
    }).sort();
  };
  const surface = window.draftSurface = () => {
    const table = document.querySelector('.game-table');
    const supply = table.querySelector('.supply:not([data-draft-stage])');
    const layer = table.querySelector(flight);
    const center = [];
    const group = (node, badges) => {
      if (!visible(node)) return;
      const counts = [...badges].filter(visible);
      const count = counts.length ? Number(counts[0].textContent.slice(1)) : 1;
      if (counts.length > 1) throw new Error('Overlapping visible center quantities');
      for (let i = 0; i < count; i++) center.push(color(node));
    };
    for (const button of supply.querySelectorAll('button[data-source="0"]')) {
      group(button.querySelector('.ceramic'), button.querySelectorAll('.tile-quantity'));
    }
    const held = layer?.querySelector('[data-draft-resting="center"]');
    if (held) group(held, layer.querySelectorAll('[data-draft-resting="count"]'));
    const markers = [...supply.querySelectorAll('.first-marker:not(.draft-sizer) > .ceramic'),
      ...table.querySelectorAll(flight + ' [data-draft-resting="centerMarker"]')].filter(visible);
    const factories = colors([...supply.querySelectorAll('.plate .ceramic'),
      ...table.querySelectorAll(flight + ' [data-draft-resting="factory"]')]);
    const players = [1, 2].map(seat => {
      const board = table.querySelector(`[data-draft-seat="${seat}"]`);
      const blank = board.querySelector('.ceramic.blank');
      const blankStyle = blank && getComputedStyle(blank);
      const slots = nodes => [...nodes].map(tile => {
        if (!visible(tile)) return 'missing slot';
        if (tile.classList.contains('blank')) return 'blank';
        const motif = tile.querySelector('svg');
        if (motif && visible(motif)) return color(tile);
        const style = getComputedStyle(tile);
        if (blankStyle && !['backgroundColor', 'borderTopColor', 'borderTopStyle', 'borderTopWidth']
          .every(property => style[property] === blankStyle[property])) return 'wrong slot paint';
        return 'blank';
      });
      return {
        lines: [...board.querySelectorAll('[data-draft-pattern]')].map(row => slots(row.querySelectorAll('.ceramic'))),
        floor: slots(board.querySelectorAll('[data-draft-floor] > .ceramic')),
      };
    });
    return { center: center.sort(), centerSlots: centerSlots(layer), markers: markers.length, factories: factories.sort(), players };
  };
  let revision = 0;
  const seen = new WeakSet();
  new MutationObserver(() => {
    const table = document.querySelector('.game-table');
    if (!table) return;
    const current = Number(table.dataset.gameRevision);
    if (revision !== current) {
      revision = current;
      requestAnimationFrame(() => { probe.firstPaint[current] = Number(table.querySelector(flight)?.dataset.revision ?? 0); });
    }
    const layer = table.querySelector(flight);
    if (!layer || seen.has(layer)) return;
    seen.add(layer);
    const lead = layer.querySelector('.opponent-draft-tile').getAnimations()[0];
    const phase = { revision: Number(layer.dataset.revision), frames: 0, snapshots: [], scrollY,
      ready: table.querySelector('.turn').textContent.trim() === 'Your turn' && !!table.querySelector('button.tile-group:enabled'),
      duration: lead.effect.getTiming().duration, endDelay: lead.effect.getTiming().endDelay, start: null };
    probe.phases.push(phase);
    function sample() {
      if (!layer.isConnected) return;
      const painted = JSON.stringify(surface());
      if (!phase.snapshots.includes(painted)) phase.snapshots.push(painted);
      phase.start = lead.startTime;
      phase.frames++;
      requestAnimationFrame(sample);
    }
    requestAnimationFrame(sample);
  }).observe(document, { childList: true, subtree: true });
  window.addEventListener('scroll', () => {
    const layer = document.querySelector(flight);
    if (layer) probe.lastFlightScroll = { revision: layer.dataset.revision, y: scrollY };
  }, { passive: true, capture: true });
  document.addEventListener('click', event => {
    if (event.target.closest('.own button[data-row]')) probe.placements.push({ trusted: event.isTrusted, detail: event.detail });
  }, true);
}

function expected(table, departing, after = table) {
  return {
    center: table.center.filter(color => departing?.source !== 0 || color !== departing.color).sort(),
    centerSlots: [...new Set(after.center.filter(color => !table.center.includes(color)))].sort(),
    markers: Number(table.markerInCenter && departing?.source !== 0),
    factories: table.factories.flatMap((tiles, index) => departing?.source === index + 1 ? [] : tiles).sort(),
    players: table.players.map(player => ({
      lines: player.lines.map((line, i) => [...Array(i + 1 - line.count).fill('blank'), ...Array(line.count).fill(line.color)]),
      floor: [...player.floor, ...Array(7 - player.floor.length).fill('blank')],
    })),
  };
}

async function settled(page, game) {
  await page.waitForFunction(revision => window.draftPaints.firstPaint[revision] !== undefined &&
    !document.querySelector('.opponent-draft-flight'), game.revision);
  const state = await page.evaluate(() => ({ ...window.draftPaints, board: window.draftSurface(),
    masks: document.querySelectorAll('[data-draft-arriving]').length }));
  assert.equal(state.masks, 0);
  assert.deepEqual(state.board, expected(game));
  return state;
}

function checkPhase(state, before, after) {
  const matches = state.phases.filter(entry => entry.revision === after.revision);
  assert.equal(matches.length, 1, 'one flight for the confirmed draft at r' + after.revision);
  const [phase] = matches;
  assert.ok(phase.ready && phase.frames > 0);
  assert.equal(phase.duration, 310);
  assert.deepEqual(phase.snapshots.map(JSON.parse), [expected(before, after.lastMove, after)],
    'each board slot and new center landing stays visible until its tiles arrive');
  return phase;
}

async function settings(page, label, enabled) {
  await page.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('button', { name: 'Room settings', exact: true }).click();
  const toggle = page.getByRole('switch', { name: label, exact: true });
  if (await toggle.getAttribute('aria-checked') !== String(enabled)) await toggle.click();
  await page.getByRole('button', { name: 'Done', exact: true }).click();
  await page.locator('#table-actions').waitFor({ state: 'detached' });
}

async function botFirst(page, motion, accepts = () => true) {
  for (let i = 0; i < 24; i++) {
    await page.goto(origin.href);
    await page.getByRole('button', { name: 'Start game', exact: true }).click();
    await page.locator('.game-table').waitFor();
    const url = new URL('/api/rooms/' + new URL(page.url()).pathname.split('/').at(-1), origin).href;
    const room = await (await page.request.get(url)).json();
    const state = await settled(page, room.game);
    assert.equal(room.openingMotion, undefined);
    if (!room.game.lastMove) {
      assert.equal(state.phases.length, 0);
      continue;
    }
    assert.equal(state.phases.length, motion ? 1 : 0);
    if (motion) {
      const history = await (await page.request.get(url + '/history')).json();
      checkPhase(state, history.events[0].table, room.game);
      assert.equal(state.firstPaint[room.game.revision], room.game.revision, 'opener on the first board paint');
    }
    if (accepts(room.game)) return room.game;
  }
  assert.fail('No eligible bot-first game in 24 actual deals');
}

async function placeWithPointer(page, move) {
  const saved = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/moves'));
  await page.locator(`${live} button[data-source="${move.source}"][data-color="${move.color}"]:enabled`).first().click();
  await page.locator(`.own button[data-row="${move.row}"]:enabled`).click();
  const response = await saved;
  assert.equal(response.status(), 200);
  return (await response.json()).game;
}

async function interruptDuringFlight(page, interruption) {
  await page.setViewportSize({ width: 1440, height: 1000 });
  const withNewCenterGroup = game => game.legalMoves.find(move => move.source > 0 && move.row === 0 &&
    game.factories[move.source - 1].some(color => color !== move.color && !game.center.includes(color)));
  const game = await botFirst(page, true, withNewCenterGroup);
  if (interruption === 'viewport scroll') {
    assert.ok(await page.evaluate(() => navigator.maxTouchPoints > 0), 'touch viewport is enabled');
  }
  // Let the real write start the flight. Pause it only to synchronize the
  // interruption across browser speeds.
  await page.evaluate(() => {
    document.addEventListener('click', event => {
      if (event.target.closest('[role="switch"]')) {
        window.switchedDuringFlight = Boolean(document.querySelector('[data-draft-resting="centerSlot"]')) &&
          Boolean(document.querySelector('[data-draft-arriving]'));
      }
    }, true);
    new MutationObserver((_, observer) => {
      const layer = document.querySelector('.opponent-draft-flight');
      if (!layer) return;
      observer.disconnect();
      for (const animation of layer.getAnimations({ subtree: true })) animation.pause();
    }).observe(document.querySelector('.game-table'), { childList: true });
  });
  const after = await placeWithPointer(page, withNewCenterGroup(game));
  await page.locator('[data-draft-resting="centerSlot"]').first().waitFor();
  assert.deepEqual(await page.evaluate(() => window.draftSurface().players), expected(game).players,
    'both boards keep all their slots while the floor placement is in flight');
  if (interruption === 'viewport scroll') {
    const cleared = await page.evaluate(() => {
      const before = [window.scrollX, window.scrollY];
      const viewport = window.visualViewport;
      viewport.dispatchEvent(new Event('scroll'));
      const unchangedKeptFlight = Boolean(document.querySelector('.opponent-draft-flight')) &&
        Boolean(document.querySelector('[data-draft-arriving]'));
      const initialOffset = viewport.offsetTop;
      Object.defineProperty(viewport, 'offsetTop', { configurable: true, value: initialOffset + 24 });
      try {
        viewport.dispatchEvent(new Event('scroll'));
        return { unchangedKeptFlight, cleared: before[0] === window.scrollX && before[1] === window.scrollY &&
          !document.querySelector('.opponent-draft-flight, [data-draft-arriving]') };
      } finally {
        delete viewport.offsetTop;
      }
    });
    assert.equal(cleared.unchangedKeptFlight, true, 'a mirrored scroll with unchanged visual offsets keeps the flight');
    assert.equal(cleared.cleared, true, 'an independent visual viewport pan drops the flight and reveals the live board');
  } else {
    await settings(page, 'Tile animations', false);
    assert.equal(await page.evaluate(() => window.switchedDuringFlight), true);
  }
  await settled(page, after);
}

async function coverage(browser) {
  const page = await browser.newPage({ viewport: { width: 390, height: 420 }, reducedMotion: 'no-preference' });
  const requests = [];
  page.on('request', request => {
    if (request.method() === 'POST' && request.url().endsWith('/moves')) requests.push(request.postDataJSON());
  });
  page.on('requestfailed', request => {
    if (request.url().endsWith('/moves')) console.error('Move request failed', request.failure());
  });
  try {
    await page.addInitScript(observePaints);
    let game = await botFirst(page, true);
    await page.reload();
    await page.locator('.game-table').waitFor();
    assert.equal((await settled(page, game)).phases.length, 0);
    await settings(page, 'Keyboard shortcuts', true);
    // The native dialog first restores focus to More. Its close handler then
    // hands keyboard input back to the board.
    await page.locator(`${live} button[data-source]:enabled:focus`).waitFor();
    let overlap = false;
    let consumedNewGroup = false;
    let immediate = false;
    let batches = 0;
    for (let n = 0; n < 36 && (!overlap || !consumedNewGroup || !immediate); n++) {
      const legal = game.legalMoves.filter(move => move.source > 0 && move.row > 0);
      const score = move => {
        const rest = game.factories[move.source - 1].filter(color => color !== move.color);
        const prior = rest.reduce((sum, color) => sum + 4 * game.center.filter(tile => tile === color).length + 1, 0);
        const newGroup = Math.max(0, ...rest.filter(color => !game.center.includes(color))
          .map(color => rest.filter(tile => tile === color).length));
        return prior + (consumedNewGroup ? 0 : 10 * newGroup);
      };
      const move = legal.sort((a, b) => score(b) - score(a))[0] ?? game.legalMoves[0];
      const group = page.locator(`${live} button[data-source="${move.source}"][data-color="${move.color}"]:enabled`).first();
      if (n === 0) {
        await page.keyboard.press(String(move.source));
        await page.locator(`${live} button[data-source="${move.source}"]:focus`).waitFor();
        await page.keyboard.press('Enter');
        await page.keyboard.press('5');
        await page.locator('.own button[data-row="5"]:focus').waitFor();
        // Start Enter at the bottom so returning focus to the factories must
        // scroll during the commit. An ongoing wheel gesture cancels live motion.
        const scrolled = await page.evaluate(() => {
          window.scrollTo({ top: document.scrollingElement.scrollHeight, behavior: 'instant' });
          return scrollY > 0 && scrollY + innerHeight >= document.scrollingElement.scrollHeight - 2;
        });
        assert.ok(scrolled, 'the focused pattern row starts at the bottom of the page');
        assert.equal(await page.locator('.own button[data-row="5"]:enabled:focus').count(), 1);
      } else {
        await group.click();
      }
      const [saved] = await Promise.all([
        page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/moves')),
        n === 0 ? page.keyboard.press('Enter') : page.locator(`.own button[data-row="${move.row}"]:enabled`).click(),
      ]);
      assert.equal(saved.status(), 200);
      const { game: final, draftMotion } = await saved.json();
      assert.equal(saved.request().postDataJSON().revision, game.revision);
      if (n === 0) assert.equal(saved.request().postDataJSON().row, 5);
      const state = await settled(page, final);
      const inside = draftMotion?.intermediate[0];
      if (inside) {
        const own = checkPhase(state, game, inside);
        const bot = checkPhase(state, inside, final);
        assert.equal(state.firstPaint[final.revision], inside.revision);
        const handoff = inside.lastMove.source > 0 && final.lastMove.source === 0 &&
          game.factories[inside.lastMove.source - 1].some(color =>
            color !== inside.lastMove.color && color === final.lastMove.color);
        const pause = handoff ? 70 : 0;
        assert.equal(own.endDelay, pause, 'only a bot taking freshly landed tiles waits');
        assert.equal(bot.endDelay, 0, 'the bot flight has no hold after it lands');
        assert.ok(Math.abs(bot.start - own.start - 310 - pause) < 1, 'paired flights share a timeline with the targeted pause');
        immediate ||= !handoff;
        overlap ||= inside.center.some(color => game.center.includes(color) &&
          inside.center.filter(tile => tile === color).length > game.center.filter(tile => tile === color).length);
        consumedNewGroup ||= final.lastMove.source === 0 && !game.center.includes(final.lastMove.color);
        batches++;
      }
      assert.equal(state.placements.at(-1).trusted, true);
      assert.equal(state.placements.at(-1).detail, n === 0 ? 0 : 1);
      game = final;
    }
    assert.ok(batches && overlap, 'observed factory leftovers joining an existing center color');
    assert.ok(immediate, 'observed a reply without a center handoff pause');
    assert.ok(consumedNewGroup, 'observed a new center group immediately taken by the recorded bot reply');
    await interruptDuringFlight(page, 'settings change');
    await botFirst(page, false);
    await settings(page, 'Tile animations', true);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await botFirst(page, false);
    console.log(`PASS ${batches} paired drafts, pattern and floor landing slots, new center slots including a group immediately taken by the bot, existing center quantity, native keyboard, bot-first first paint, reload, opt-out and reduced motion`);
  } catch (error) {
    const focus = await page.evaluate(() => ({ control: document.activeElement?.getAttribute('aria-label') ||
      document.activeElement?.className, dialogOpen: !!document.querySelector('dialog[open]'), scrollY: window.scrollY,
      lastFlightScroll: window.draftPaints?.lastFlightScroll,
      phases: window.draftPaints?.phases.map(p => ({ revision: p.revision, frames: p.frames, startScroll: p.scrollY })) }));
    console.error('At failure', JSON.stringify({ focus, lastMoveRequest: requests.at(-1), moveRequests: requests.length }));
    throw error;
  } finally {
    await page.close();
  }
}

async function touchViewportCoverage(browser) {
  const page = await browser.newPage({
    viewport: { width: 1440, height: 1000 }, hasTouch: true, reducedMotion: 'no-preference',
  });
  try {
    await page.addInitScript(observePaints);
    await page.addInitScript(() => {
      // Playwright Firefox does not expose maxTouchPoints for hasTouch alone.
      if (!(navigator.maxTouchPoints > 0)) {
        Object.defineProperty(navigator, 'maxTouchPoints', { configurable: true, value: 1 });
      }
    });
    await interruptDuringFlight(page, 'viewport scroll');
  } finally {
    await page.close();
  }
}

async function compactSelectionCoverage(browser, width, height, compact) {
  const page = await browser.newPage({ viewport: { width, height }, reducedMotion: 'reduce' });
  try {
    await page.addInitScript(() => {
      localStorage.setItem('azul.draftHints.v1', 'off');
      localStorage.setItem('azul.keyboardShortcuts.v1', 'off');
    });
    await page.goto(origin.href);
    await page.getByRole('button', { name: 'Start game', exact: true }).click();
    const table = page.locator('.game-table');
    await table.waitFor();
    assert.equal(await table.getAttribute('data-hints'), 'off');

    const first = page.locator(`${live} .plate button[data-source]:enabled`).first();
    const measure = () => page.evaluate(() => [...document.querySelectorAll(
      '.history-recap, .supply:not([data-draft-stage]) .factory-rack, .own .board-caption, .own [data-draft-floor="0"] .ceramic'
    )].map(node => {
      const { x, y, width, height } = node.getBoundingClientRect();
      return [x + scrollX, y + scrollY, width, height];
    }));
    const initial = await measure();
    assert.equal(initial.length, 4);
    await first.click();
    const change = page.getByRole('button', { name: 'Change tiles', exact: true });
    await change.waitFor();
    const changeLocation = await change.evaluate(node => node.closest('.board-caption') !== null);
    assert.equal(changeLocation, compact);
    await page.getByRole('button', { name: 'Place on floor', exact: true }).waitFor();
    if (compact) {
      const selected = await measure();
      selected.forEach((box, i) => box.forEach((value, j) =>
        assert.ok(Math.abs(value - initial[i][j]) < 1, `layout changed (${i}/${j}): ${initial[i]} -> ${box}`)));
      assert.equal(await page.getByText('Wall', { exact: true }).filter({ visible: true }).count(), 1);
    }
    await change.click();
    assert.equal(await change.count(), 0);
    await first.waitFor();
  } finally {
    await page.close();
  }
}

for (const engine of process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']) {
  const browser = await engines[engine].launch(engine === 'chromium' && process.env.CHROMIUM_EXECUTABLE ?
    { executablePath: process.env.CHROMIUM_EXECUTABLE } : {});
  try { console.log(engine, browser.version()); await coverage(browser);
    await touchViewportCoverage(browser);
    await compactSelectionCoverage(browser, 375, 812, true);
    await compactSelectionCoverage(browser, 390, 844, true);
    await compactSelectionCoverage(browser, 1280, 800, false); }
  finally { await browser.close(); }
}
