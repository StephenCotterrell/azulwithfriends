import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';
import { prepareScreen, screens } from './screens.mjs';
import { serveDist } from './static-server.mjs';

const desktop = {width: 1280, height: 720};
const shortPhone = {width: 375, height: 629};
const repo = fileURLToPath(new URL('../../', import.meta.url));
let server, browser, temporary, fixtures;

before(async () => {
  let fixturePath = process.env.AZUL_RENDER_FIXTURES;
  if (!fixturePath) {
    temporary = await mkdtemp(join(tmpdir(), 'azul-responsive-fixtures-'));
    fixturePath = join(temporary, 'fixtures.json');
    execFileSync('go', ['test', './qa/render/fixtures', '-count=1', '-run', '^TestRenderFixtures$',
      '-args', '-output', fixturePath], {cwd: repo, stdio: 'inherit'});
  }
  fixtures = JSON.parse(await readFile(fixturePath, 'utf8'));
  server = await serveDist(process.env.AZUL_RENDER_DIST || join(repo, 'web/dist'));
  const executablePath = process.env.AZUL_CHROMIUM_EXECUTABLE;
  browser = await chromium.launch(executablePath ? {executablePath} : {});
});

after(async () => {
  await browser?.close();
  await server?.close();
  if (temporary) await rm(temporary, {recursive: true, force: true});
});

async function inRoom(id, viewport, exercise, {fixture, prepare} = {}) {
  const profile = screens.find(screen => screen.id === id);
  assert.ok(profile, id);
  const context = await browser.newContext({
    viewport, reducedMotion: 'reduce', serviceWorkers: 'block',
    isMobile: viewport.width < 640, hasTouch: viewport.width < 640,
  });
  try {
    const page = await context.newPage();
    const guard = await prepareScreen(page, {
      ...profile, fixture: {...profile.fixture, ...fixture}, prepare: prepare ?? profile.prepare,
    }, server.baseURL, fixtures);
    await page.evaluate(() => document.fonts.ready);
    await exercise(page, fixtures.variants[profile.variant]);
    await guard.assertClean();
  } finally {
    await context.close();
  }
}

const boardID = size => size === 5 ? 'classic' : `${size}x${size}`;
const sourceButton = (page, {source, color}) =>
  page.locator(`.tile-group[data-source="${source}"][data-color="${color}"]`).first();
const floorButton = page => page.getByRole('button', {name: 'Place on floor', exact: true});

async function onScreen(locator, viewport, label) {
  const bounds = await locator.boundingBox();
  assert.ok(bounds, `${label} is rendered`);
  assert.ok(
    bounds.x >= -1 && bounds.x + bounds.width <= viewport.width + 1 &&
      bounds.y >= -1 && bounds.y + bounds.height <= viewport.height + 1,
    `${label} is fully in the ${viewport.width}×${viewport.height} viewport (${JSON.stringify(bounds)})`,
  );
}

test('Short desktop exposes the full drafting board after selecting a factory tile', async () => {
  for (const size of [5, 6, 7]) {
    await inRoom(`${boardID(size)}-your-turn`, desktop, async (page, family) => {
      await sourceButton(page, family.picks.active).click();
      await onScreen(floorButton(page), desktop, `${size} colors floor action`);
      await onScreen(page.locator('.player-board.own'), desktop, `${size} colors player board`);
      assert.equal(await page.evaluate(() => scrollY), 0);
    });
  }
});

test('Short desktop exposes final boards, replay and rematch', async () => {
  for (const id of ['classic-final', '6x6-final', '7x7-final', 'bot-result']) {
    await inRoom(id, desktop, async page => {
      await onScreen(page.getByRole('button', {name: 'Replay match'}), desktop, `${id} replay`);
      await onScreen(page.getByRole('button', {name: id === 'bot-result' ? 'Rematch' : 'Offer rematch', exact: true}), desktop, `${id} rematch`);
      const boards = page.locator('.boards .player-board');
      assert.equal(await boards.count(), 2);
      for (const board of await boards.all()) await onScreen(board, desktop, `${id} final board`);
    });
  }
});

test('Short solo draft keeps the board in place and the floor reachable on 6×6 and 7×7', async () => {
  for (const size of [6, 7]) {
    await inRoom(`${boardID(size)}-your-turn`, shortPhone, async (page, family) => {
      const board = page.locator('.player-board.own');
      const before = await board.boundingBox();
      await sourceButton(page, family.picks.active).tap();
      const after = await board.boundingBox();
      assert.ok(Math.abs(after.y - before.y) <= 2, `${size} colors keeps the board steady on selection`);
      await onScreen(floorButton(page), shortPhone, `${size} colors solo floor action`);
    }, {fixture: {bot: 'beginner'}});
  }
});

test('A floor-only touch draft has one visible floor action and accepts keyboard placement', async () => {
  const viewport = {width: 320, height: 568};
  await inRoom('classic-your-turn', viewport, async (page, family) => {
    const pick = {source: 4, color: 'white', row: 0};
    const game = family.rooms.pressure.game;
    assert.deepEqual(game.legalMoves.filter(move => move.source === pick.source && move.color === pick.color), [pick]);
    await sourceButton(page, pick).tap();
    const floor = floorButton(page);
    assert.equal(await floor.count(), 1);
    await onScreen(floor, viewport, 'floor-only action');
    assert.equal(await floor.evaluate(button => button === document.activeElement), true);
    // This probe checks which move the control submits. The fixture matrix
    // already follows the committed response for a different legal floor draft.
    await page.route('**/api/rooms/**/moves', route => route.abort());
    const [request] = await Promise.all([
      page.waitForRequest(req => req.url().endsWith('/moves') && req.method() === 'POST'),
      page.keyboard.press('Enter'),
    ]);
    assert.deepEqual(request.postDataJSON(), {...pick, revision: game.revision});
  }, {
    fixture: {stage: 'pressure'},
    prepare: (page, family) => page.locator(`[data-game-revision="${family.rooms.pressure.game.revision}"]`).waitFor(),
  });
});

test('Remaining 7×7 center tiles stay put as new groups fill the available slots', async () => {
  await inRoom('7x7-your-turn', {width: 390, height: 844}, async (page, family) => {
    const board = page.locator('.player-board.own');
    const before = await board.boundingBox();
    const colors = [...new Set(family.rooms.active.game.center)];
    const center = colors.map(color => sourceButton(page, {source: 0, color}));
    const positions = await Promise.all(center.map(button => button.boundingBox()));
    const pick = family.picks.active;
    await sourceButton(page, pick).tap();
    await board.locator(`button[data-row="${pick.row}"]`).tap();
    await page.locator(`[data-game-revision="${family.rooms.afterActive.game.revision}"]`).waitFor();
    assert.ok(Math.abs((await board.boundingBox()).y - before.y) <= 2, 'The board stays put while the center fits beside the rack');
    for (const [index, button] of center.entries()) {
      const {x, y} = await button.boundingBox();
      assert.ok(Math.abs(x - positions[index].x) <= 2 && Math.abs(y - positions[index].y) <= 2, `${colors[index]} stays in its center slot`);
    }
  });
});
