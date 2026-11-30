import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { chromium, webkit } from 'playwright';
import { serveDist } from './static-server.mjs';

for (const [name, engine] of [['Chromium', chromium], ['WebKit', webkit]]) {
  test(`Classic home groups desktop options without changing the mobile stack (${name})`, async () => {
    const server = await serveDist(fileURLToPath(new URL('../../web/dist/', import.meta.url)));
    try {
      const executablePath = engine === chromium ? process.env.AZUL_CHROMIUM_EXECUTABLE : undefined;
      const browser = await engine.launch({executablePath});
      try {
        const page = await browser.newPage({colorScheme: 'dark'});
        let rooms = [];
        let lobbyReply;
        await page.route('**/api/**', async route => {
          await lobbyReply;
          await route.fulfill({json: { rooms, resumeGame: 'amber-blue-game-table' }});
        });
        const playOptions = ['.entry-create', '.entry-solo', '.entry-learn'];
        const optionPositions = () => Promise.all(playOptions.map(selector => page.locator(selector).boundingBox()));
        for (const [width, height] of [[320, 568], [375, 629], [390, 844], [1023, 768], [1024, 768], [1280, 720], [2048, 1029]]) {
          await page.setViewportSize({width, height});
          let releaseLobby;
          lobbyReply = new Promise(done => { releaseLobby = done; });
          let beforeResume;
          try {
            await page.goto(server.baseURL);
            await page.locator('.entry-create').waitFor();
            beforeResume = await optionPositions();
          } finally {
            releaseLobby();
          }
          const locators = ['.entry-resume:visible', ...playOptions, '.lobby', '.experimental-entry', '.home-screen-app'];
          await page.locator(locators[0]).waitFor();
          const [resume, create, solo, learn, lobby, labs, install] = await Promise.all(locators.map(selector => page.locator(selector).boundingBox()));
          assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `No horizontal overflow at ${width}`);
          assert.ok(resume.y < create.y && create.y < solo.y && lobby.y < labs.y && labs.y < install.y);
          if (width >= 1024) {
            assert.ok(lobby.x >= create.x + create.width && Math.abs(lobby.y - resume.y) < 2);
            assert.ok(learn.x >= solo.x + solo.width && Math.abs(solo.y - learn.y) < 2);
            assert.ok(install.y + install.height <= height, `Setup link fits at ${width}×${height}`);
            assert.ok(await page.evaluate(() => document.documentElement.scrollHeight <= innerHeight), `No page scroll at ${width}×${height}`);
          } else {
            assert.ok(solo.y < learn.y && learn.y + learn.height < lobby.y);
            assert.ok(Math.abs(lobby.x + lobby.width - resume.x - resume.width) < 2);
            assert.ok(resume.y + resume.height <= height, `Resume is visible at ${width}×${height}`);
            assert.deepEqual([create, solo, learn], beforeResume, `A late Resume link does not move play options at ${width}`);
          }
          if (process.env.AZUL_HOME_SCREENSHOT && width === 1280 && engine === webkit) {
            await page.screenshot({path: process.env.AZUL_HOME_SCREENSHOT});
          }
        }
        rooms = Array.from({length: 10}, (_, i) => ({slug: `open-room-test-${i}`, hostName: 'Test player'}));
        await page.setViewportSize({width: 1280, height: 720});
        await page.goto(server.baseURL);
        await page.locator('.lobby-list li').last().waitFor({state: 'attached'});
        assert.ok(await page.locator('.lobby-list').evaluate(node => node.scrollHeight > node.clientHeight), 'Busy room list scrolls independently');
        await page.locator('.lobby-list button').last().focus();
        assert.ok(await page.locator('.lobby-list').evaluate(node => node.scrollTop > 0), 'Keyboard focus reaches the last room');
        await page.goto(server.baseURL + '/experimental');
        assert.equal(await page.locator('main').evaluate(node => getComputedStyle(node).display), 'block');
      } finally {
        await browser.close();
      }
    } finally {
      await server.close();
    }
  });
}
