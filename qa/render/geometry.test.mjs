import assert from 'node:assert/strict';
import test from 'node:test';
import { webkit } from 'playwright';
import { auditGeometry } from './geometry.mjs';

test('the last-draft recap remains outside the final results card', async () => {
  const browser = await webkit.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 667, height: 375 }, offline: true });
    await page.setContent(`<style>
      .finished-table { display: grid; grid-template-columns: 2fr 3fr; }
      .results { grid-area: 1 / 1; }
      .compact-recap { grid-area: 1 / 2; margin: 0; }
    </style><main class="finished-table"><section class="results"><h2>You win!</h2></section>
      <p class="compact-recap">Last draft: 3 purple</p></main>`);
    assert.deepEqual((await auditGeometry(page)).findings, []);
    await page.locator('.compact-recap').evaluate(recap => { recap.style.gridColumn = '1 / -1'; });
    const { findings } = await auditGeometry(page);
    assert.deepEqual(findings.map(finding => finding.check), ['results-recap-overlap']);
  } finally {
    await browser.close();
  }
});

test('a wrapped link exposes each painted fragment to hit and overlap checks', async () => {
  const browser = await webkit.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 375, height: 667 }, offline: true });
    await page.setContent(`<style>p { width: 32ch; font: 16px/1.6 monospace; }</style>
      <p>Check the invitation or <a id="wrapped" href="#create">create a new room</a> <a href="#other">another link</a>.</p>`);
    const pieces = await page.locator('#wrapped').evaluate(link =>
      Array.from(link.getClientRects(), rect => ({ left: rect.left, top: rect.top, width: rect.width, height: rect.height })));
    assert.equal(pieces.length, 2);
    assert.deepEqual((await auditGeometry(page)).findings, []);

    // Cover just the second line. The first fragment remains entirely clickable.
    await page.evaluate(rect => {
      const cover = document.createElement('button');
      cover.textContent = 'Other';
      Object.assign(cover.style, { position: 'absolute', margin: '0', padding: '0', border: '0' });
      for (const [key, value] of Object.entries(rect)) cover.style[key] = value + 'px';
      document.body.append(cover);
    }, pieces[1]);
    const { findings } = await auditGeometry(page);
    const covered = findings.filter(f => f.check === 'control-covered');
    assert.equal(covered.length, 1);
    assert.match(covered[0].element, /^#wrapped/);
    assert.equal(covered[0].details.fragment, 2);
    assert.equal(covered[0].details.clearSamples, 0);
    assert(findings.some(f => f.check === 'control-overlap'));
  } finally {
    await browser.close();
  }
});
