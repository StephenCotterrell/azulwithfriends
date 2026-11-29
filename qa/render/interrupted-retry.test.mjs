import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import { webkit } from 'playwright';

test("Retry and History keep separate touch targets in a short landscape match", async () => {
  // Use the production CSS directly so this regression also runs before the app build.
  const files = ['theme.css', 'styles.css', 'table.css', 'match-controls.css', 'match-review.css'];
  const sheets = await Promise.all(files.map(file => readFile(new URL('../../web/src/' + file, import.meta.url), 'utf8')));
  const css = sheets.join('\n').replace(/^@import[^;]+;/gm, '');
  const browser = await webkit.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 667, height: 375 }, isMobile: true, hasTouch: true, offline: true });
    await page.setContent(`<meta name="viewport" content="width=device-width, initial-scale=1"><style>${css}</style>
      <main class="room-page playing">
        <header class="room-header"><a href="/">Azul <em>with friends</em></a></header>
        <aside class="update-notice"><span></span><div><strong>Updates interrupted</strong>
          <p>Moves paused. Retrying automatically.</p></div><button class="secondary retry-now">Retry now</button></aside>
        <div class="game-table">
          <div class="game-heading"><h1>Round 1</h1></div>
          <div class="history-recap"><p class="compact-recap">Last draft</p><button class="text-button history-entry">History</button></div>
        </div>
      </main>`);
    await page.evaluate(() => document.addEventListener('click', event => {
      document.body.dataset.tapped = event.target.closest('button')?.textContent || '';
    }));
    const retry = await page.locator('.retry-now').boundingBox();
    const history = await page.locator('.history-entry').boundingBox();
    assert(retry.height >= 44 && history.height >= 44);
    // The former overlapping strip was at the lower-right edge of Retry.
    await page.touchscreen.tap(retry.x + retry.width - 8, retry.y + retry.height - 5);
    assert.equal(await page.locator('body').getAttribute('data-tapped'), 'Retry now');
    await page.touchscreen.tap(history.x + history.width / 2, history.y + history.height - 5);
    assert.equal(await page.locator('body').getAttribute('data-tapped'), 'History');
  } finally {
    await browser.close();
  }
});
