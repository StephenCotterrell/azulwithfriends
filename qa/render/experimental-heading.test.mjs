import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { webkit } from 'playwright';

test('the Experimental heading fits phones and can wrap at enlarged text sizes', async () => {
  const browser = await webkit.launch();
  try {
    const page = await browser.newPage();
    for (const name of ['styles.css', 'theme.css', 'entry.css']) {
      const path = fileURLToPath(new URL('../../web/src/' + name, import.meta.url));
      await page.route('http://127.0.0.1/' + name, route => route.fulfill({ path, contentType: 'text/css' }));
    }
    await page.setContent(`<meta name="viewport" content="width=device-width,initial-scale=1">
      <link rel="stylesheet" href="http://127.0.0.1/styles.css">
      <link rel="stylesheet" href="http://127.0.0.1/entry.css">
      <main class="entry-home experimental-home"><h1>Experimental <em>boards</em></h1></main>`);

    const heading = page.locator('h1');
    for (const width of [320, 375, 390]) {
      await page.setViewportSize({ width, height: 667 });
      for (const scale of [1, 2]) {
        const word = await heading.evaluate((node, scale) => {
          node.style.fontSize = '';
          if (scale === 2) node.style.fontSize = (parseFloat(getComputedStyle(node).fontSize) * scale) + 'px';
          const range = document.createRange();
          range.setStart(node.firstChild, 0);
          range.setEnd(node.firstChild, 'Experimental'.length);
          const rects = [...range.getClientRects()];
          const box = node.getBoundingClientRect();
          return { lines: rects.length, fits: rects.every(r => r.left >= box.left - 1 && r.right <= box.right + 1) };
        }, scale);
        assert.ok(word.fits, 'All letters must fit at ' + width + 'px and ' + scale + '× text');
        if (scale === 1) assert.equal(word.lines, 1, 'Default title split at ' + width + 'px');
        else assert.ok(word.lines > 1, 'Enlarged title should wrap at ' + width + 'px');
      }
    }
  } finally {
    await browser.close();
  }
});
