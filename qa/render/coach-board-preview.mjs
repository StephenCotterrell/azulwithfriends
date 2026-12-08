import assert from 'node:assert/strict';
import {mkdir, writeFile} from 'node:fs/promises';
import {join} from 'node:path';

export async function checkPreviewBoard(report, player, branch, preview) {
  const board = report.getByRole('region', {name: 'Your board preview', exact: true});
  assert.equal(await board.count(), 1, 'the selected move needs exactly one read-only board');
  const rendered = await board.evaluate(root => {
    const colors = ['blue', 'yellow', 'red', 'black', 'white', 'first'];
    const inspect = slot => ({
      color: colors.find(c => slot.classList.contains(c)) ?? '',
      arrived: slot.hasAttribute('data-preview-arrival'),
      filled: !slot.classList.contains('ghost'),
      pending: slot.classList.contains('pending'),
    });
    const tiles = el => [...el.querySelectorAll('.ceramic')].map(inspect);
    return {
      lines: [...root.querySelectorAll('[data-preview-line]')].map(tiles),
      wall: [...root.querySelectorAll('[data-preview-wall-row]')].map(tiles),
      floor: tiles(root.querySelector('[data-preview-floor]')),
      controls: root.querySelectorAll('button, select, input, a[href], textarea, [tabindex="0"]').length,
      discarded: root.querySelector('[data-preview-discard]')?.textContent,
      marker: root.querySelector('[data-preview-marker]')?.textContent,
    };
  });
  assert.equal(rendered.controls, 0, 'a preview tile could receive a draft');
  assert.equal(Boolean(rendered.discarded), branch.discarded > 0);
  if (branch.discarded) assert(rendered.discarded.includes(String(branch.discarded)) && rendered.discarded.includes(branch.move.color));
  assert.equal(Boolean(rendered.marker), branch.tookMarker);
  if (branch.tookMarker) assert(rendered.marker.includes(branch.markerToFloor ? 'to the floor' : 'full floor'));
  assert.deepEqual(preview.wall, player.wall, 'a placement preview must show the wall before scoring');
  assert.equal(rendered.lines.length, 5);
  assert.equal(rendered.wall.length, 5);
  const palette = ['blue', 'yellow', 'red', 'black', 'white'];
  for (const [index, line] of preview.lines.entries()) {
    const row = index + 1;
    const arrived = preview.move.row === row ? branch.placed : 0;
    assert.equal(line.count, player.lines[index].count + arrived);
    assert.equal(rendered.lines[index].length, row);
    for (const [slot, tile] of rendered.lines[index].entries()) {
      const occupied = slot >= row - line.count;
      assert.equal(tile.color, occupied ? line.color : '', 'pattern tile did not match the selected branch');
      assert.equal(tile.arrived, occupied && slot < row - player.lines[index].count, 'incorrect new tile outline');
    }
    assert.equal(rendered.wall[index].length, 5);
    for (const [column, tile] of rendered.wall[index].entries()) {
      assert.equal(tile.color, palette[(column - index + 5) % 5]);
      assert.equal(tile.filled, preview.wall[index][column], 'projected wall tile became a scored tile');
      assert.equal(tile.pending, !tile.filled && line.count === row && tile.color === line.color);
    }
  }
  assert.equal(rendered.floor.length, 7);
  assert.equal(preview.floor.length, player.floor.length + branch.toFloor + Number(branch.markerToFloor));
  for (const [index, tile] of rendered.floor.entries()) {
    assert.equal(tile.color, preview.floor[index] ?? '', 'floor contents did not match the server');
    assert.equal(tile.arrived, index >= player.floor.length && index < preview.floor.length);
  }
}

// Use the same round-two board and response for desktop and mobile and for
// both themes. Geometry runs in CI; images are written only on explicit opt-in.
export async function previewScreens(page, advice) {
  const original = page.viewportSize();
  const output = process.env.AZUL_COACH_PREVIEW_SCREENSHOTS;
  if (output) await mkdir(output, {recursive: true});
  const report = page.locator('[data-live-coach-report]');
  const selector = report.getByRole('combobox', {name: 'Preview move'});
  const board = report.getByRole('region', {name: 'Your board preview'});
  const screens = [];
  const primary = advice.pick.placed > 0 ? 'Coach’s pick' : 'Your prediction';
  await selector.selectOption({label: primary});
  for (const [width, height] of [[320, 640], [390, 844], [1280, 900]]) {
    await page.setViewportSize({width, height});
    for (const theme of ['light', 'dark']) {
      await page.emulateMedia({colorScheme: theme, reducedMotion: 'reduce'});
      const geometry = await board.evaluate(async root => {
        const body = root.closest('.live-coach-body');
        body.scrollTop = 0;
        await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
        const rect = root.getBoundingClientRect(), viewport = body.getBoundingClientRect();
        return {width: innerWidth, bodyWidth: document.documentElement.scrollWidth, left: rect.left, right: rect.right,
          top: rect.top, bottom: rect.bottom, bodyTop: viewport.top, bodyBottom: viewport.bottom,
          scoreBottom: root.closest('[data-coach-branch]').querySelector('dl').getBoundingClientRect().bottom,
          overflow: root.scrollWidth - root.clientWidth, background: getComputedStyle(body.closest('dialog')).backgroundColor};
      });
      assert.equal(geometry.width, geometry.bodyWidth, 'preview widened the page');
      assert(geometry.left >= -1 && geometry.right <= width + 1 && geometry.overflow <= 1, JSON.stringify(geometry));
      assert(geometry.top >= geometry.bodyTop - 1 && geometry.bottom <= geometry.bodyBottom + 1,
        'board does not fit vertically in the mobile sheet: ' + JSON.stringify(geometry));
      assert(geometry.scoreBottom <= geometry.bodyBottom + 1, 'the default preview hid the score below the fold: ' + JSON.stringify(geometry));
      const filename = `board-preview-${width}-${theme}.png`;
      if (output) await page.screenshot({path: join(output, filename)});
      screens.push({filename, width, height, theme, branch: primary, ...geometry});
    }
    assert.notEqual(screens.at(-1).background, screens.at(-2).background, 'light and dark screenshots used the same theme');
  }
  if (output) {
    const alternate = primary === 'Your prediction' ? 'Coach’s pick' : 'Your prediction';
    if (await selector.getByRole('option', {name: alternate, exact: true}).count()) {
      await page.setViewportSize({width: 390, height: 844});
      await selector.selectOption({label: alternate});
      await page.screenshot({path: join(output, 'board-preview-390-other-branch.png')});
    }
    const {move, taken, placed, toFloor, scoreBefore, ifScoredNow} = advice.pick;
    await writeFile(join(output, 'preview-evidence.json'), JSON.stringify({round: advice.round,
      coach: {move, taken, placed, toFloor, scoreBefore, ifScoredNow}, prediction: advice.prediction, screens}, null, 2) + '\n');
  }
  await page.emulateMedia({colorScheme: null, reducedMotion: null});
  await page.setViewportSize(original);
  console.log('Verified one read-only board, the three viewport widths and both themes on the same round-two reveal.');
}
