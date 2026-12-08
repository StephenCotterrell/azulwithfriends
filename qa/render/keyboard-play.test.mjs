import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { chromium, firefox, webkit } from 'playwright';
import { fixtureSlug, installMockApi } from './mock-api.mjs';
import { recentGamesDialog, recentGamesTrigger } from './recent-games.mjs';
import { serveDist } from './static-server.mjs';

const repository = fileURLToPath(new URL('../../', import.meta.url));
const engines = { chromium, firefox, webkit };
const requestedEngines = (process.env.AZUL_KEYBOARD_ENGINES ?? Object.keys(engines).join(',')).split(',');
let fixtures, server;

before(async () => {
  const scratch = await mkdtemp(join(tmpdir(), 'azul-keyboard-test-'));
  try {
    const output = process.env.AZUL_RENDER_FIXTURES ?? join(scratch, 'fixtures.json');
    if (!process.env.AZUL_RENDER_FIXTURES) {
      execFileSync('go', ['test', './qa/render/fixtures', '-count=1', '-run', '^TestRenderFixtures$', '-args', '-output', output],
        { cwd: repository, stdio: 'inherit' });
    }
    fixtures = JSON.parse(await readFile(output, 'utf8'));
    server = await serveDist(join(repository, 'web/dist'));
  } finally {
    await rm(scratch, { recursive: true, force: true });
  }
});

after(async () => { await server?.close(); });

const button = (page, name) => page.getByRole('button', { name, exact: true });
const switchControl = page => page.getByRole('switch', { name: 'Keyboard shortcuts', exact: true });
const canonicalTile = (page, source, color) => {
  const colorSelector = color ? `[data-color="${color}"]` : '';
  return page.locator(`button[data-source="${source}"]${colorSelector}:not([tabindex="-1"])`).first();
};
const line = (page, row) => page.locator(`button[data-row="${row}"]`);
const isFocused = locator => locator.evaluate(node => document.activeElement === node);
const firstSupplyTile = page => page.locator('button[data-source]:enabled:not([tabindex="-1"])').first();
const roundHeading = page => page.locator('.game-heading h1');
const keyboardCue = (page, mode) => page.locator(`[data-keyboard-mode="${mode}"]`);

async function tabTo(page, locator, key = 'Tab') {
  for (let attempt = 0; attempt < 64; attempt++) {
    if (await isFocused(locator)) return;
    await page.keyboard.press(key);
  }
  assert.fail(`${key} never reached ${locator}`);
}

async function openSettings(page, key = 'Tab') {
  await tabTo(page, button(page, 'More'), key);
  await page.keyboard.press('Enter');
  const open = button(page, 'Room settings');
  await tabTo(page, open);
  await page.keyboard.press('Space');
  await switchControl(page).waitFor();
}

async function closeSettings(page, key = 'Escape', target = button(page, 'More'), tabKey = 'Shift+Tab') {
  if (key === 'Enter') await tabTo(page, button(page, 'Done'), tabKey);
  await page.keyboard.press(key);
  // Native close can restore More before the app's close handler runs. Wait for
  // that handler to unmount the dialog before checking or moving focus again.
  await page.locator('#table-actions').waitFor({ state: 'detached' });
  const targetElement = await target.elementHandle();
  try {
    await page.waitForFunction(element => element === document.activeElement, targetElement);
  } finally {
    await targetElement.dispose();
  }
}

async function enableShortcuts(page, key = 'Tab') {
  await openSettings(page, key);
  const control = switchControl(page);
  assert.equal(await control.getAttribute('aria-checked'), 'false');
  await tabTo(page, control);
  await page.keyboard.press('Space');
  assert.equal(await control.getAttribute('aria-checked'), 'true');
  const first = firstSupplyTile(page);
  await closeSettings(page, 'Enter', await first.count() ? first : button(page, 'More'));
}

const isMove = request => request.method() === 'POST' && request.url().endsWith('/moves');

async function inRoom(browser, { size, stage = 'active', viewport = { width: 1280, height: 720 }, resume = false, bot, arrangeFactories }, exercise) {
  const context = await browser.newContext({ viewport, serviceWorkers: 'block' });
  try {
    const page = await context.newPage();
    page.setDefaultTimeout(5000);
    const data = arrangeFactories ? structuredClone(fixtures) : fixtures;
    const family = data.variants[size];
    arrangeFactories?.(family.rooms[stage].game.factories);
    const api = await installMockApi(page, server.baseURL, { id: 'keyboard-play', variant: size, fixture: { stage, bot } }, data);
    await page.route(server.baseURL + '/api/turn-alerts/config', route => route.fulfill({ json: { publicKey: '' } }));
    const posts = [];
    page.on('request', request => { if (isMove(request)) posts.push(request.postDataJSON()); });
    const slug = fixtureSlug(size);
    if (resume) {
      await page.route(server.baseURL + '/api/my-games/recent-rooms', route => route.fulfill({json: {rooms: [{
        slug, variant: size, state: 'active', opponentName: 'Morgan Lee', activityAt: '2025-01-16T10:00:00Z',
      }]}}));
      await page.goto(server.baseURL);
      await tabTo(page, recentGamesTrigger(page));
      await page.keyboard.press('Enter');
      const link = recentGamesDialog(page).getByRole('link', {name: 'Resume', exact: true});
      await link.waitFor();
      await tabTo(page, link);
      await page.keyboard.press('Enter');
      await page.waitForURL(server.baseURL + '/room/' + slug);
    } else {
      await page.goto(server.baseURL + (size === 5 ? '/room/' : '/experimental/room/') + slug);
    }
    await page.locator('.game-table[data-game-revision]').waitFor();
    await exercise(page, family, posts);
    api.assertClean();
  } finally {
    await context.close();
  }
}

async function playDraft(page, family, posts, size) {
  const start = family.rooms.active.game;
  const { source, color, row } = family.picks.active;
  await enableShortcuts(page);
  const firstTile = firstSupplyTile(page);
  await tabTo(page, firstTile);
  await page.keyboard.press(String(size));
  assert.ok(await isFocused(canonicalTile(page, size)), 'The last factory has its printed number');
  const empty = start.factories.findIndex(tiles => tiles.length === 0) + 1;
  if (empty) {
    await page.keyboard.press(String(empty));
    assert.ok(await isFocused(canonicalTile(page, size)), 'Empty factories are skipped without renumbering');
  }
  await page.keyboard.press('0');
  const center = canonicalTile(page, 0);
  assert.ok(await isFocused(center), '0 focuses the center');
  await page.keyboard.press('Space');
  assert.equal(await center.getAttribute('aria-pressed'), 'true');
  await page.keyboard.press('Escape');
  assert.ok(await isFocused(center), 'Escape restores the selected center tile');
  assert.equal(await center.getAttribute('aria-pressed'), 'false');

  await page.keyboard.press(String(source));
  assert.ok(await isFocused(canonicalTile(page, source)), 'Factory shortcut focuses the first color');
  const tile = canonicalTile(page, source, color);
  await tabTo(page, tile);
  const keyboard = page.keyboard;
  // Chromium activates a native button for Shift+Enter as well as Enter.
  if (size === 5) await keyboard.down('Shift');
  await keyboard.down('Enter');
  await keyboard.down('Enter');
  await keyboard.up('Enter');
  if (size === 5) await keyboard.up('Shift');
  assert.equal(await tile.getAttribute('aria-pressed'), 'true');
  const placement = line(page, row);
  const before = await page.evaluate(() => document.activeElement?.getAttribute('data-row'));
  assert.ok(Number(before) > 0);
  await keyboard.press('0');
  assert.ok(await isFocused(line(page, before)), '0 cannot select the floor');
  await keyboard.press(String(row));
  assert.ok(await isFocused(placement), 'The numbered legal line receives focus');
  const blocked = Array.from({ length: size }, (_, index) => index + 1)
    .find(candidate => !start.legalMoves.some(move => move.source === source && move.color === color && move.row === candidate));
  if (blocked) {
    await keyboard.press(String(blocked));
    assert.ok(await isFocused(placement), 'An unavailable line leaves focus in place');
  }
  assert.deepEqual(posts, [], 'Choosing tiles and focusing a line never commits a move');
  const response = page.waitForResponse(result => isMove(result.request()));
  await keyboard.press('Space');
  assert.equal((await response).status(), 200);
  await page.locator(`[data-game-revision="${family.rooms.afterActive.game.revision}"]`).waitFor();
  assert.deepEqual(posts, [{ source, color, row, revision: start.revision }]);
  assert.equal(await page.locator('button[data-source]:enabled').count(), 0, 'The opponent now has the turn');
  assert.ok(await isFocused(roundHeading(page)), 'After placement, focus moves to the round heading');
  await keyboard.press('1');
  assert.ok(await isFocused(roundHeading(page)), 'Accelerators stay inactive on the opponent’s turn');
}

async function captureKeydown(page, press) {
  await page.evaluate(() => {
    document.addEventListener('keydown', ({ key, code, location, isTrusted }) => {
      window.lastKeyboardTestEvent = { key, code, location, isTrusted };
    }, { capture: true, once: true });
  });
  await press();
  return page.evaluate(() => window.lastKeyboardTestEvent);
}

async function checkEntryFocus(page, family, posts, engine) {
  const game = family.rooms.active.game;
  const [firstFactory, secondFactory] = game.factories
    .flatMap((tiles, index) => tiles.length ? [index + 1] : []);
  assert.ok(secondFactory, 'The Classic resume fixture offers at least two factories');
  const first = canonicalTile(page, firstFactory);
  const second = canonicalTile(page, secondFactory);
  const body = page.locator('body');
  const originalLabel = await first.getAttribute('aria-label');
  const keyboard = page.keyboard;
  const more = button(page, 'More');

  assert.ok(await isFocused(body), 'The resumed page starts with neutral focus');
  await keyboard.press(`Digit${secondFactory}`);
  assert.ok(await isFocused(body), 'Neutral shortcuts are off before opting in');
  assert.equal(await keyboardCue(page, 'source').isVisible(), false, 'The shortcut cue is hidden before opting in');

  await enableShortcuts(page);
  assert.ok(await isFocused(first), 'Done after opting in goes directly to the first live tile');
  const sourceCue = keyboardCue(page, 'source');
  assert.ok(await sourceCue.isVisible());
  assert.match(await sourceCue.innerText(), /Factories/i);
  await page.reload();
  await first.waitFor();
  assert.ok(await isFocused(body), 'Reload keeps a neutral starting focus');
  const topRow = await captureKeydown(page, () => keyboard.press(`Digit${secondFactory}`));
  assert.deepEqual(topRow, { key: String(secondFactory), code: `Digit${secondFactory}`, location: 0, isTrusted: true });
  assert.ok(await isFocused(second), 'The persisted shortcut jumps to a factory immediately after resuming');
  await keyboard.press(`Digit${firstFactory}`);
  assert.ok(await isFocused(first), 'Another digit changes factories without selecting a tile');
  await roundHeading(page).focus();
  await keyboard.press('Digit0');
  assert.ok(await isFocused(canonicalTile(page, 0)), '0 jumps to the center from the round heading');

  const numpad = await captureKeydown(page, () => keyboard.press(`Numpad${secondFactory}`));
  assert.equal(numpad.code, `Numpad${secondFactory}`);
  assert.equal(numpad.location, 3);
  assert.equal(numpad.isTrusted, true);
  if (numpad.key === String(secondFactory)) {
    assert.ok(await isFocused(second), 'A keypad digit has the same effect as the top row');
  } else {
    assert.ok(await isFocused(canonicalTile(page, 0)), 'The keypad navigation key leaves focus in place');
  }
  // Chromium's generic Numpad input may send a navigation key. CDP can send
  // the trusted numeric event a keypad emits with Num Lock on.
  if (engine === 'chromium') {
    const session = await page.context().newCDPSession(page);
    try {
      await roundHeading(page).focus();
      const event = await captureKeydown(page, async () => {
        const key = { key: String(secondFactory), code: `Numpad${secondFactory}`, location: 3,
          isKeypad: true, windowsVirtualKeyCode: 96 + secondFactory };
        await session.send('Input.dispatchKeyEvent', { ...key, type: 'keyDown' });
        await session.send('Input.dispatchKeyEvent', { ...key, type: 'keyUp' });
      });
      assert.deepEqual(event, { key: String(secondFactory), code: `Numpad${secondFactory}`, location: 3, isTrusted: true });
      assert.ok(await isFocused(second), 'Num Lock on uses the same shortcut from neutral focus');
    } finally {
      await session.detach();
    }
  }

  const { source, color } = family.picks.active;
  const tile = canonicalTile(page, source, color);
  await tile.click();
  assert.equal(await tile.getAttribute('aria-pressed'), 'true', 'Clicking a tile actually picks it');
  const placementCue = keyboardCue(page, 'placement');
  assert.ok(await placementCue.isVisible());
  assert.match(await placementCue.innerText(), /Pattern lines/i);
  const focusedRow = await page.locator(':focus').getAttribute('data-row');
  assert.ok(Number(focusedRow) > 0);
  const otherLine = game.legalMoves.find(move =>
    move.source === source && move.color === color && move.row > 0 && move.row !== Number(focusedRow));
  assert.ok(otherLine);
  await keyboard.press(`Digit${otherLine.row}`);
  assert.ok(await isFocused(line(page, otherLine.row)), 'A pointer pick gives digits the placement meaning');
  assert.deepEqual(posts, [], 'Navigating legal lines never places tiles');
  await keyboard.press('Escape');
  assert.ok(await isFocused(tile));
  assert.equal(await tile.getAttribute('aria-pressed'), 'false');
  assert.ok(await sourceCue.isVisible());
  await keyboard.press(`Digit${secondFactory}`);
  assert.ok(await isFocused(second), 'Escape returns digits to source navigation');

  await tile.click();
  await tabTo(page, tile, 'Shift+Tab');
  assert.ok(await sourceCue.isVisible(), 'Tabbing back to supply changes the cue with a draft still selected');
  assert.equal(await tile.getAttribute('aria-pressed'), 'true');
  await button(page, 'Change tiles').click();
  assert.ok(await isFocused(tile));
  await keyboard.press(`Digit${secondFactory}`);
  assert.ok(await isFocused(second), 'Change tiles also returns digits to source navigation');
  assert.deepEqual(posts, []);

  await openSettings(page, 'Shift+Tab');
  await closeSettings(page, 'Enter', more, 'Tab');
  await keyboard.press(`Digit${secondFactory}`);
  assert.ok(await isFocused(more), 'Keyboard shortcuts leave More alone');
  await openSettings(page);
  await tabTo(page, switchControl(page));
  await keyboard.press('Space');
  await closeSettings(page, 'Enter');
  await roundHeading(page).focus();
  await keyboard.press(`Digit${secondFactory}`);
  assert.ok(await isFocused(roundHeading(page)), 'Turning shortcuts off restores neutral heading behavior');
  assert.equal(await sourceCue.isVisible(), false);
  assert.equal(await first.getAttribute('aria-label'), originalLabel);

  await openSettings(page, 'Shift+Tab');
  await tabTo(page, switchControl(page));
  await keyboard.press('Space');
  await closeSettings(page);
  assert.deepEqual(posts, []);
}

async function checkSettingsAndHistory(page, posts) {
  const first = firstSupplyTile(page);
  const center = canonicalTile(page, 0);
  await tabTo(page, first);
  await page.keyboard.press('0');
  assert.ok(await isFocused(first), 'Number shortcuts start disabled');
  assert.equal(await center.getAttribute('aria-pressed'), 'false');

  // More precedes the table. Forward Tab can leave the page for browser chrome.
  await enableShortcuts(page, 'Shift+Tab');
  await page.reload();
  await openSettings(page);
  assert.equal(await switchControl(page).getAttribute('aria-checked'), 'true');
  await closeSettings(page);
  await tabTo(page, first);
  await first.dispatchEvent('keydown', { key: '0', isComposing: true, cancelable: true });
  assert.ok(await isFocused(first), 'An IME keydown leaves focus in place');
  await first.dispatchEvent('keydown', { key: 'ArrowRight', isComposing: true, cancelable: true });
  assert.ok(await isFocused(first), 'A composing directional key leaves focus in place');
  await first.dispatchEvent('keydown', { key: '0', ctrlKey: true, cancelable: true });
  assert.ok(await isFocused(first), 'Modified digits leave focus in place');
  await page.keyboard.press('0');
  assert.ok(await isFocused(center));
  await page.keyboard.press('Enter');
  assert.equal(await center.getAttribute('aria-pressed'), 'true');

  const history = button(page, 'History');
  await tabTo(page, history, 'Shift+Tab');
  await page.keyboard.press('Escape');
  assert.equal(await center.getAttribute('aria-pressed'), 'true', 'Escape outside the draft controls leaves the pick in place');
  await page.keyboard.press('Enter');
  const list = page.getByRole('dialog', { name: 'Move history' });
  const entry = list.locator('[data-history-index]').first();
  await tabTo(page, entry);
  await page.keyboard.press('1');
  assert.ok(await isFocused(entry), 'Number keys stay out of the history list');
  await page.keyboard.press('l');
  await page.keyboard.press('ArrowRight');
  assert.ok(await isFocused(entry), 'Directional shortcuts stay out of the history list');
  await page.keyboard.press('Enter');
  const snapshot = page.getByRole('dialog', { name: 'Board snapshot' });
  await snapshot.waitFor();
  const back = snapshot.locator('[data-history-back]');
  await page.keyboard.press('0');
  assert.ok(await isFocused(back), 'Number keys stay out of the snapshot');
  await page.keyboard.press('Escape');
  await list.waitFor();
  assert.ok(await isFocused(entry), 'The snapshot returns to its history entry');
  await page.keyboard.press('Escape');
  await list.waitFor({ state: 'hidden' });
  assert.ok(await isFocused(history), 'History returns to its trigger');
  assert.equal(await center.getAttribute('aria-pressed'), 'true');

  await openSettings(page, 'Shift+Tab');
  await tabTo(page, button(page, 'Display name'));
  await page.keyboard.press('Enter');
  const field = page.getByRole('textbox', { name: 'Your display name', exact: true });
  await field.fill('Azul ');
  await page.keyboard.type('123hjkl');
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.type('x');
  assert.equal(await field.inputValue(), 'Azul 123hjkxl');
  assert.ok(await isFocused(field), 'Typing leaves focus in the text field');
  await closeSettings(page);
  assert.equal(await center.getAttribute('aria-pressed'), 'true', 'Escape closes settings without changing the draft');

  await openSettings(page);
  const control = switchControl(page);
  await tabTo(page, control);
  await page.keyboard.press('Space');
  assert.equal(await control.getAttribute('aria-checked'), 'false');
  await closeSettings(page);
  await tabTo(page, first);
  await page.keyboard.press('0');
  assert.ok(await isFocused(first), 'Disabling takes effect immediately');
  await tabTo(page, button(page, 'Change tiles'), 'Shift+Tab');
  await page.keyboard.press('Space');
  assert.ok(await isFocused(center), 'The native Change tiles button works with shortcuts off');
  assert.equal(await center.getAttribute('aria-pressed'), 'false');
  assert.deepEqual(posts, []);
}

function putFactoryThreeWhiteOnTheLowerLeft(factories) {
  assert.deepEqual(factories[2], ['white', 'blue', 'blue', 'yellow']);
  // Changing slot order leaves the draftable color groups and saved moves intact.
  factories[2] = ['blue', 'yellow', 'white', 'blue'];
}

async function crossFactoryLane(page, left, right) {
  assert.ok(await isFocused(left));
  for (const [forward, back] of [['ArrowRight', 'ArrowLeft'], ['l', 'h']]) {
    await page.keyboard.press(forward);
    assert.ok(await isFocused(right), `${forward} crosses to the adjacent lower-row tile`);
    await page.keyboard.press(back);
    assert.ok(await isFocused(left), `${back} crosses back along the same row`);
  }
}

async function checkClassicDirections(page, family, posts) {
  const { source, color, row } = family.picks.active;
  const black = canonicalTile(page, 2, 'black');
  const red = canonicalTile(page, source, color);
  const yellow = canonicalTile(page, 2, 'yellow');
  const white = canonicalTile(page, 2, 'white');
  const center = canonicalTile(page, 0, 'black');
  const keyboard = page.keyboard;

  await tabTo(page, black);
  await keyboard.press('l');
  await keyboard.press('ArrowRight');
  assert.ok(await isFocused(black), 'Directional shortcuts start disabled');
  await enableShortcuts(page, 'Shift+Tab');
  assert.ok(await isFocused(black));

  await keyboard.press('Shift+ArrowRight');
  await keyboard.press('Control+ArrowRight');
  assert.ok(await isFocused(black), 'Modified directions leave focus in place');
  await keyboard.press('l');
  assert.ok(await isFocused(red), 'l finds the neighboring tile to the right');
  await keyboard.press('ArrowLeft');
  assert.ok(await isFocused(black));
  await keyboard.press('j');
  assert.ok(await isFocused(yellow), 'j finds the tile directly below');
  await keyboard.press('k');
  assert.ok(await isFocused(black));
  await keyboard.press('h');
  assert.ok(await isFocused(black), 'The empty factory to the left is skipped without wrapping');
  await keyboard.press('ArrowDown');
  assert.ok(await isFocused(yellow));
  await keyboard.press('ArrowRight');
  assert.ok(await isFocused(white));
  await crossFactoryLane(page, white, canonicalTile(page, 3, 'white'));

  await keyboard.press('Digit5');
  const upperRight = canonicalTile(page, 5, 'red');
  await tabTo(page, upperRight);
  for (const key of ['ArrowRight', 'l']) {
    await keyboard.press(key);
    assert.ok(await isFocused(upperRight), 'A horizontal key stays put when the center is on a different row');
  }
  await keyboard.press('Digit4');
  const lowerWhite = canonicalTile(page, 4, 'white');
  await tabTo(page, lowerWhite);
  await crossFactoryLane(page, lowerWhite, center);
  await keyboard.press('ArrowRight');
  assert.ok(await isFocused(center), 'A direction can cross from a factory into the center along a shared row');
  await keyboard.press('l');
  assert.ok(await isFocused(center), 'Moving past the rightmost tile does not wrap');
  assert.equal(await page.locator('button[data-source][aria-pressed="true"]').count(), 0);
  assert.deepEqual(posts, []);

  await keyboard.press('Digit2');
  await tabTo(page, white);
  await keyboard.press('Space');
  assert.equal(await white.getAttribute('aria-pressed'), 'true');
  assert.ok(await isFocused(line(page, 1)));
  await keyboard.press('j');
  assert.ok(await isFocused(line(page, 5)), 'Placement navigation skips unavailable lines 2–4');
  await keyboard.press('ArrowDown');
  assert.ok(await isFocused(line(page, 5)), 'Down does not focus the floor or wrap to line 1');
  await keyboard.press('k');
  assert.ok(await isFocused(line(page, 1)));
  await keyboard.press('ArrowDown');
  assert.ok(await isFocused(line(page, 5)));
  await keyboard.press('ArrowUp');
  assert.ok(await isFocused(line(page, 1)));
  await keyboard.press('Escape');
  assert.ok(await isFocused(white));
  assert.equal(await white.getAttribute('aria-pressed'), 'false');
  assert.deepEqual(posts, [], 'Directional navigation and cancel send no move');

  await keyboard.press('ArrowUp');
  assert.ok(await isFocused(red), 'Escape returns directional navigation to the drafting area');
  await keyboard.press('Enter');
  await keyboard.press('ArrowDown');
  assert.ok(await isFocused(line(page, 2)));
  await keyboard.press('k');
  assert.ok(await isFocused(line(page, row)));
  assert.deepEqual(posts, []);
  await keyboard.press('Space');
  await page.locator(`[data-game-revision="${family.rooms.afterActive.game.revision}"]`).waitFor();
  assert.deepEqual(posts, [{ source, color, row, revision: family.rooms.active.game.revision }]);
  await keyboard.press('ArrowRight');
  assert.ok(await isFocused(roundHeading(page)), 'Directional shortcuts stay inactive on the opponent’s turn');
}

async function checkPortraitFactoryLane(page, _family, posts) {
  await enableShortcuts(page);
  await page.keyboard.press('Digit3');
  const white = canonicalTile(page, 3, 'white');
  await tabTo(page, white);
  for (const key of ['ArrowLeft', 'h']) {
    await page.keyboard.press(key);
    assert.ok(await isFocused(white), 'Left at the portrait lower-row edge does not wrap up to the previous factory');
  }
  await crossFactoryLane(page, white, canonicalTile(page, 4, 'white'));
  assert.deepEqual(posts, []);
}

async function checkLandscapeFactoryEdge(page, _family, posts) {
  await enableShortcuts(page);
  await page.keyboard.press('Digit4');
  const white = canonicalTile(page, 4, 'white');
  await tabTo(page, white);
  for (const key of ['ArrowLeft', 'h']) {
    await page.keyboard.press(key);
    assert.ok(await isFocused(white), 'Left in short landscape does not jump diagonally to the center');
  }
  await page.keyboard.press('Digit0');
  assert.ok(await isFocused(canonicalTile(page, 0)), '0 still jumps to the first center color across rows');
  assert.equal(await page.locator('button[data-source][aria-pressed="true"]').count(), 0);
  assert.deepEqual(posts, []);
}

async function checkNarrowDirections(page, _family, posts) {
  await enableShortcuts(page);
  const keyboard = page.keyboard;
  const red = canonicalTile(page, 7, 'red');
  const blue = canonicalTile(page, 7, 'blue');
  const duplicate = page.locator('button[data-source="7"][data-color="green"][tabindex="-1"]');
  assert.ok(await duplicate.isVisible(), 'The angled rack includes a visible duplicate tile');
  await keyboard.press('Digit7');
  await keyboard.press('ArrowRight');
  assert.ok(await isFocused(red));
  await keyboard.press('ArrowDown');
  assert.ok(await isFocused(blue), 'Directional focus skips a duplicate tile directly below');

  await keyboard.press('Digit7');
  await keyboard.press('ArrowRight');
  await keyboard.press('ArrowRight');
  assert.ok(await isFocused(canonicalTile(page, 0, 'purple')),
    'The adjacent rendered center tile wins over the first center color in DOM order');
  assert.equal(await page.locator('button[data-source][aria-pressed="true"]').count(), 0);
  assert.deepEqual(posts, []);
}

async function checkFactoryBadges(page) {
  const layout = () => page.locator('.supply, .plate, .boards .own').evaluateAll(nodes => nodes.map(node => {
    const { x, y, width, height } = node.getBoundingClientRect();
    return [x + scrollX, y + scrollY, width, height];
  }));
  const before = await layout();
  await enableShortcuts(page);
  assert.deepEqual(await layout(), before, 'Showing factory keys keeps the rack and board in place');
  const badges = await page.locator('.plate[data-factory-key]').evaluateAll(plates => plates.map(plate => {
    const r = plate.getBoundingClientRect();
    const style = getComputedStyle(plate, '::after');
    // CSSOM resolves the generated label's used size, padding and translation.
    const px = property => parseFloat(style.getPropertyValue(property));
    const width = px('width') + (style.boxSizing === 'border-box' ? 0 :
      px('padding-left') + px('padding-right') + px('border-left-width') + px('border-right-width'));
    const shift = new DOMMatrixReadOnly(style.transform === 'none' ? undefined : style.transform);
    const left = r.left + plate.clientLeft + px('left') + shift.e;
    const top = r.top + plate.clientTop + px('top') + shift.f;
    const previous = plates.map(other => other.getBoundingClientRect()).filter(other =>
      other.bottom < r.top && left < other.right && other.left < left + width);
    const header = plate.closest('.supply').querySelector('.supply-bar').getBoundingClientRect();
    return { centered: Math.abs(left + width / 2 - (r.left + r.width / 2)) < 1,
      above: top < r.top, clear: previous.every(other => top >= other.bottom - .1) && top >= header.bottom - .1,
      decorative: style.pointerEvents === 'none' };
  }));
  assert.equal(badges.length, 7);
  for (const badge of badges) assert.deepEqual(badge, { centered: true, above: true, clear: true, decorative: true });
  await page.keyboard.press('7');
  await page.keyboard.press('Enter');
  assert.ok(await page.locator('.own [data-row]:enabled:focus').count());
  assert.deepEqual(await layout(), before, 'Switching to placement help keeps the same geometry');
}

async function checkFloorOnly(page, family, posts) {
  const game = family.rooms.pressure.game;
  const floorOnly = game.legalMoves.find(move => move.source === 4 && move.color === 'white');
  assert.ok(floorOnly, 'The pressure fixture includes Factory 4 white tiles');
  assert.deepEqual(game.legalMoves.filter(move => move.source === floorOnly.source && move.color === floorOnly.color), [floorOnly]);
  assert.equal(floorOnly.row, 0);
  await enableShortcuts(page);
  const tile = canonicalTile(page, floorOnly.source, floorOnly.color);
  const floor = button(page, 'Place on floor');
  await tile.click();
  assert.ok(await isFocused(floor), 'A pointer pick still focuses the existing floor button');
  await page.keyboard.press('Escape');
  assert.ok(await isFocused(tile));
  const keyboard = page.keyboard;
  await keyboard.down('Enter');
  await keyboard.down('Enter');
  await keyboard.up('Enter');
  assert.equal(await floor.count(), 1);
  const focusCopy = await page.locator(':focus').evaluate(node => {
    const descriptions = (node.getAttribute('aria-describedby') || '').split(' ').map(id => document.getElementById(id)?.textContent);
    return [node.textContent, ...descriptions].join(' ');
  });
  assert.match(focusCopy, /Only the floor is available/i);
  assert.equal(await isFocused(floor), false);
  await keyboard.press('Enter');
  await keyboard.press('0');
  await keyboard.press('j');
  await keyboard.press('ArrowDown');
  assert.equal(await isFocused(floor), false);
  assert.deepEqual(posts, [], 'Neither Enter on the prompt nor 0 spends tiles');
  await keyboard.press('Escape');
  assert.ok(await isFocused(tile), 'Escape from the floor-only prompt restores the tile');
  assert.equal(await tile.getAttribute('aria-pressed'), 'false');

  await keyboard.press('Space');
  await keyboard.press('Tab');
  assert.ok(await isFocused(floor), 'One Tab from the prompt reaches the floor button');
  // The mock only commits recorded fixture branches. Intercept this one
  // pressure-position draft and check the exact revision and action sent.
  await page.route(server.baseURL + '/api/rooms/*/moves', route => route.fulfill({
    status: 409, json: { error: 'Board changed during test.' },
  }));
  const response = page.waitForResponse(result => isMove(result.request()));
  await keyboard.press('Space');
  assert.equal((await response).status(), 409);
  assert.deepEqual(posts, [{ ...floorOnly, revision: game.revision }]);
}

async function placeOnFloor(page, family, posts) {
  const game = family.rooms.active.game;
  const move = family.picks.floor;
  await tabTo(page, canonicalTile(page, move.source, move.color));
  await page.keyboard.press('Enter');
  await tabTo(page, button(page, 'Place on floor'));
  assert.deepEqual(posts, []);
  await page.keyboard.press('Enter');
  await page.locator(`[data-game-revision="${family.rooms.afterFloor.game.revision}"]`).waitFor();
  assert.deepEqual(posts, [{ ...move, revision: game.revision }]);
}

async function checkNewRevision(page, family, posts) {
  await enableShortcuts(page);
  const tile = canonicalTile(page, family.picks.active.source, family.picks.active.color);
  await tabTo(page, tile);
  await page.keyboard.press('Enter');
  assert.equal(await tile.getAttribute('aria-pressed'), 'true');

  const finished = family.rooms.final;
  await page.route(server.baseURL + '/api/rooms/*', route => route.fulfill({ json: finished }), { times: 1 });
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  const heading = page.getByRole('heading', { name: 'Final scores' });
  await heading.waitFor();
  assert.ok(await isFocused(heading), 'Final scores receive focus when a focused placement disappears');
  await page.keyboard.press('1');
  await page.keyboard.press('Enter');
  assert.deepEqual(posts, [], 'The expired selection cannot be placed');
}

async function checkReplay(page, posts) {
  await enableShortcuts(page);
  await tabTo(page, button(page, 'Replay match'));
  await page.keyboard.press('Enter');
  const replay = page.getByRole('dialog', { name: 'Match replay' });
  const slider = replay.getByRole('slider');
  await tabTo(page, slider);
  await page.keyboard.press('End');
  const final = await slider.inputValue();
  assert.ok(Number(final) > 0);
  await page.keyboard.press('2');
  await page.keyboard.press('h');
  assert.ok(await isFocused(slider));
  assert.equal(await slider.inputValue(), final);
  await page.keyboard.press('ArrowLeft');
  assert.equal(Number(await slider.inputValue()), Number(final) - 1, 'Replay still responds to native range input keys');
  const jump = replay.getByRole('combobox', { name: 'Jump to', exact: true });
  await page.keyboard.press('Tab');
  assert.ok(await isFocused(jump), 'Jump follows the slider in the replay tab order');
  await jump.selectOption({ label: 'Round 2 start' });
  const round = replay.locator('[data-history-kind="refill"]');
  await round.getByText(/starts round 2/).waitFor();
  assert.equal(await jump.inputValue(), await slider.inputValue());
  await jump.selectOption({ label: 'Round 2 scoring' });
  await replay.getByRole('heading', { name: 'Round 2 scored', exact: true }).waitFor();
  assert.equal(await jump.inputValue(), await slider.inputValue());
  assert.ok(await isFocused(jump), 'Jumping preserves focus on the replay control');
  await page.keyboard.press('Escape');
  await replay.waitFor({ state: 'hidden' });
  assert.ok(await isFocused(button(page, 'Replay match')));
  assert.deepEqual(posts, []);
}

for (const engine of requestedEngines) {
  assert.ok(Object.hasOwn(engines, engine), `Unknown keyboard test browser: ${engine}`);
  test(`${engine} live keyboard controls`, async t => {
    const executablePath = engine === 'chromium' ? process.env.CHROMIUM_EXECUTABLE : undefined;
    const browser = await engines[engine].launch({ executablePath });
    try {
      for (const size of [4, 5, 6, 7]) {
        await t.test(`${size} × ${size} keyboard turn`, () => inRoom(browser, {
          size,
          resume: size === 5,
          viewport: size === 7 ? { width: 390, height: 844 } : undefined,
        }, (page, family, posts) => playDraft(page, family, posts, size)));
      }
      await t.test('Classic Resume starts shortcuts at neutral focus and switches context after a pointer pick', () =>
        inRoom(browser, { size: 5, resume: true }, (page, family, posts) => checkEntryFocus(page, family, posts, engine)));
      await t.test('Classic Resume supports spatial drafting and skips unavailable placement lines', () =>
        inRoom(browser, { size: 5, resume: true, arrangeFactories: putFactoryThreeWhiteOnTheLowerLeft }, checkClassicDirections));
      await t.test('Classic portrait factory navigation stays in its visual row', () =>
        inRoom(browser, {
          size: 5, viewport: { width: 390, height: 844 }, arrangeFactories: putFactoryThreeWhiteOnTheLowerLeft,
        }, checkPortraitFactoryLane));
      await t.test('Classic Competitive short landscape does not jump diagonally to the center', () =>
        inRoom(browser, { size: 5, stage: 'pressure', bot: 'competitive', viewport: { width: 667, height: 375 } },
          checkLandscapeFactoryEdge));
      await t.test('7 × 7 directional shortcuts follow the narrow rack and reach the center', () =>
        inRoom(browser, { size: 7, viewport: { width: 390, height: 844 } }, checkNarrowDirections));
      await t.test('7 × 7 factory badges clear the row above on a short phone', () =>
        inRoom(browser, { size: 7, bot: 'beginner', viewport: { width: 375, height: 667 } }, checkFactoryBadges));
      await t.test('settings, text entry and history own their keyboard events', () => inRoom(browser, { size: 5 },
        (page, _family, posts) => checkSettingsAndHistory(page, posts)));
      await t.test('floor-only placement requires deliberately activating the floor button', () => inRoom(browser, {
        size: 5, stage: 'pressure', viewport: { width: 320, height: 568 },
      }, checkFloorOnly));
      await t.test('native activation commits a floor draft with shortcuts off', () => inRoom(browser, { size: 6 }, placeOnFloor));
      await t.test('a remote finish clears the selection and restores gameplay focus', () => inRoom(browser, { size: 5 }, checkNewRevision));
      await t.test('replay preserves the range controls and can jump to rounds and scores', () => inRoom(browser, { size: 7, stage: 'final' },
        (page, _family, posts) => checkReplay(page, posts)));
    } finally {
      await browser.close();
    }
  });
}
