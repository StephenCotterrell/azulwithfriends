import assert from 'node:assert/strict';
import { fixtureSlug } from './mock-api.mjs';
import { prepareBeginnerExchange } from './tutorial.mjs';

export async function verifyTutorialHandoff(page, fixtures, api) {
  const guestPath = '/api/session/guest';
  const historyBrowserPath = '/api/my-games/browser';
  const soloPath = '/api/solo-games';
  const startWrites = [guestPath, historyBrowserPath, soloPath];
  const classicKey = 'azul.solo-attempt.v1';
  const unrelated = {id: 'a1210000-0000-4000-8000-000000000002', level: 'master'};
  await page.evaluate(([key, attempt]) => sessionStorage.setItem(key, JSON.stringify(attempt)), [classicKey, unrelated]);

  const writes = [];
  page.on('request', request => {
    const path = new URL(request.url()).pathname;
    if (path.startsWith('/api/') && request.method() !== 'GET') {
      writes.push({path, body: request.postDataJSON()});
    }
  });
  await prepareBeginnerExchange(page, 'done');
  assert.deepEqual(writes, [], 'The lesson must finish before it creates a guest or game');

  // Hold the first response until both clicks have reached the page. The mock
  // applies that request, then drops the reply before announcing a new room.
  const gate = Promise.withResolvers();
  api.dropNextSoloReply(gate.promise);
  try {
    await Promise.all([
      page.waitForRequest(request => new URL(request.url()).pathname === soloPath),
      page.getByRole('button', {name: 'Play a full game', exact: true}).dblclick(),
    ]);
    assert(await page.getByRole('button', {name: 'Starting game…', exact: true}).isDisabled());
    assert.deepEqual(writes.map(write => write.path), startWrites, 'Double activation must send one start');
  } finally {
    gate.resolve();
  }

  const attempt = writes.at(-1).body;
  assert.match(attempt.id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i);
  assert.notEqual(attempt.id, unrelated.id);
  assert.deepEqual(attempt, {id: attempt.id, level: 'beginner'});
  const retry = page.getByRole('button', {name: 'Retry full game', exact: true});
  await retry.waitFor();
  assert.equal(new URL(page.url()).pathname, '/learn');
  await page.getByRole('alert').waitFor();
  await retry.click();

  await page.waitForURL(url => url.pathname === '/room/' + fixtureSlug(5));
  const opening = fixtures.soloOpenings.beginner.game;
  await page.locator(`.game-table[data-game-revision="${opening.revision}"][data-turn="${opening.turn}"]`).waitFor();
  await page.getByRole('heading', {name: 'Azul Bot (Beginner)', exact: true}).waitFor();
  await page.getByText('Your turn', {exact: true}).waitFor();
  assert.deepEqual(writes.map(write => write.path), [...startWrites, ...startWrites]);
  assert.deepEqual(writes.at(-1).body, attempt, 'Retry must recover the same Classic Beginner game');
  assert.deepEqual(await page.evaluate(key => JSON.parse(sessionStorage.getItem(key)), classicKey), unrelated);
}
