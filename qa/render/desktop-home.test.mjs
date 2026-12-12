import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { chromium, webkit } from 'playwright';
import { serveDist } from './static-server.mjs';

test('Classic home leads with a bot on narrow and wide screens', async () => {
  const server = await serveDist(fileURLToPath(new URL('../../web/dist/', import.meta.url)));
  try {
    for (const engine of [chromium, webkit]) {
      const browser = await engine.launch();
      try {
        const page = await browser.newPage({colorScheme: 'dark'});
        let rooms = [];
        await page.route('**/api/**', route => route.fulfill({json: {
          rooms, resumeGame: 'amber-blue-game-table',
        }}));
        for (const [width, height] of [[320, 568], [375, 667], [390, 844], [1023, 768], [1024, 768], [1280, 720], [2048, 1029]]) {
          await page.setViewportSize({width, height});
          await page.goto(server.baseURL);
          const card = page.locator('.bot-play-card');
          await card.waitFor();
          const [solo, invite, learn, rules, experimental, lobby] = await Promise.all([
            card,
            page.getByRole('button', {name:/^Invite a friend/}),
            card.getByRole('link', {name:'Learn to play', exact:true}),
            card.getByRole('button', {name:'Game rules', exact:true}),
            page.getByRole('link', {name:'Experimental boards', exact:true}),
            page.locator('.public-lobby > summary'),
          ].map(locator => locator.boundingBox()));
          assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `No horizontal overflow at ${width}`);
          assert.ok(learn.y + learn.height <= solo.y + solo.height && solo.y < invite.y && invite.y < experimental.y);
          assert.ok(learn.x + learn.width <= rules.x && Math.abs(learn.y - rules.y) < 1);
          await card.getByRole('button', {name:'Start game'}).press('Tab');
          assert.equal(await page.locator(':focus').getAttribute('href'), '/learn');
          await page.keyboard.press('Tab');
          assert.equal(await page.locator(':focus').innerText(), 'Game rules');
          assert.equal(await page.locator('.entry-community .home-screen-app').count(), 0, 'Classic install belongs in Player menu');
          assert.equal(await page.getByText('Home Screen app', {exact: true}).isVisible(), false, 'Install action starts inside the closed menu');
          assert.equal(await page.locator('.entry-resume').count(), 0, 'Classic resume belongs in My Games');
          assert.equal(await page.locator('.lobby').isVisible(), false, 'Public room list starts collapsed');
          if (width >= 1024) {
            assert.ok(lobby.x > experimental.x && Math.abs(lobby.y - experimental.y) < 8);
            assert.ok(lobby.y + lobby.height <= height, `Public lobby fits at ${width}×${height}`);
            assert.ok(await page.evaluate(() => document.documentElement.scrollHeight <= innerHeight), `No page scroll at ${width}×${height}`);
          } else if (width <= 390) {
            assert.ok(learn.y < lobby.y && experimental.y < lobby.y, 'Quiet links precede public play on phones');
          }
          if (process.env.AZUL_HOME_SCREENSHOT && width === 1280 && engine === webkit) {
            await page.screenshot({path: process.env.AZUL_HOME_SCREENSHOT});
          }
        }
        rooms = Array.from({length: 10}, (_, i) => ({slug: `open-room-test-${i}`, hostName: 'Test player'}));
        await page.setViewportSize({width: 1280, height: 720});
        await page.goto(server.baseURL);
        await page.locator('.public-lobby > summary').click();
        await page.locator('.lobby-list li').last().waitFor({state: 'attached'});
        assert.ok(await page.locator('.lobby-list').evaluate(node => node.scrollHeight > node.clientHeight), 'Busy room list scrolls independently');
        await page.locator('.lobby-list button').last().focus();
        assert.ok(await page.locator('.lobby-list').evaluate(node => node.scrollTop > 0), 'Keyboard focus reaches the last room');
        await page.goto(server.baseURL + '/experimental');
        assert.equal(await page.locator('main').evaluate(node => getComputedStyle(node).display), 'block');
        assert.ok(await page.locator('.entry-community .home-screen-app > summary').isVisible(), 'Experimental still shows its install action');
      } finally {
        await browser.close();
      }
    }
  } finally {
    await server.close();
  }
});
