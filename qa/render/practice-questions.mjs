// All dispatches go to TestMyGamesAccountsInBrowser's injected selector.
import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { panel, pathname, payload, position, start } from './account-practice.mjs';
import { checkYellow, stageDraft, tryAgain } from './staged-coach.mjs';

const yellow = {source: 5, color: 'yellow', row: 1};
const prompt = 'How would this affect my score?';
const ask = page => panel(page).getByRole('button', {name: 'Ask about this move', exact: true});
const send = page => panel(page).getByRole('button', {name: 'Ask with AI', exact: true});
const answer = page => panel(page).locator('[data-stage-question-answer]');
const why = page => panel(page).getByRole('button', {name: 'Why this move?', exact: true});
const until = (page, path) => page.waitForResponse(r => pathname(r) === path && r.request().method() === 'POST');

async function activate(button, touch) {
  if (touch) await button.tap();
  else await button.press('Enter');
}

async function openGame({page, name, touch, openMyGames, bearer}) {
  await page.setViewportSize({width: touch ? 390 : 1280, height: touch ? 844 : 900});
  await openMyGames(page);
  const created = until(page, '/api/practice/solo-games');
  await activate(start(page), touch);
  const response = await created;
  assert.equal(response.status(), 201);
  const {id} = response.request().postDataJSON();
  await page.waitForURL(url => url.pathname.startsWith('/practice/room/'));
  const slug = new URL(page.url()).pathname.split('/').at(-1);
  const headers = bearer(name);
  const before = await position(page, slug, headers);
  assert.equal(before.room.id, id);
  assert.equal(before.room.yourSeat, 1);
  assert.deepEqual(before.history.events.map(e => e.kind), ['opening']);
  const path = '/api/practice/rooms/' + id + '/coach/stage';
  const questionPath = path + '/question';
  const posts = [];
  page.on('request', r => { if (pathname(r) === questionPath && r.method() === 'POST') posts.push(r); });
  return {page, name, touch, headers, before, slug, path, questionPath, posts};
}

async function questionForm(player, game) {
  const {page, path, touch, posts} = player;
  await page.bringToFront();
  const count = posts.length;
  const review = await stageDraft(page, path, game, yellow, !touch, false);
  checkYellow(review.advice);
  assert.equal(review.advice.questionsAvailable, true);
  assert.equal(await ask(page).count(), 0, 'asking was available before the free explanation');
  await activate(why(page), touch);
  await activate(ask(page), touch);
  const field = panel(page).getByRole('textbox', {name: 'Your question'});
  assert(await field.evaluate(el => document.activeElement === el));
  await field.fill(prompt);
  assert.equal(posts.length, count, 'stage, free lesson or opening/typing dispatched a paid request');
  return {...review, field, body: {matchId: game.matchId, revision: game.revision, move: yellow, receipt: review.advice.receipt, question: prompt}};
}

async function deniedAttempts(player, other, unauthenticated, freeHeaders, body) {
  for (const [visitor, headers, statuses] of [
    [unauthenticated, {}, [401]],
    [player.page, freeHeaders, [404]],  // own browser seat, unentitled account
    [player.page, other.headers, [403, 404]],  // own browser seat, other entitled account
    [other.page, player.headers, [403, 404]],  // entitled owner, different practice seat
  ]) {
    const denied = await visitor.request.post(player.questionPath, {headers, data: body});
    assert(statuses.includes(denied.status()), `unexpected authorization status ${denied.status()}`);
    assert(!Object.hasOwn(await denied.json(), 'statements'));
  }
}

async function keep(player) {
  const {page, path, touch} = player;
  const committed = until(page, path + '/keep');
  await activate(panel(page).getByRole('button', {name: 'Keep move', exact: true}), touch);
  const result = await payload(await committed);
  await page.locator(`.game-table[data-game-revision="${result.game.revision}"]`).waitFor();
  return result.game;
}

async function successfulQuestion(player, other, unauthorized, freeHeaders) {
  const {page, touch, headers, slug, questionPath, posts, before} = player;
  const {advice, scroll, body, field} = await questionForm(player, before.room.game);
  await deniedAttempts(player, other, unauthorized, freeHeaders, body);
  if (!touch) {
    await field.fill('Contact person@example.invalid');
    const invalid = until(page, questionPath);
    await activate(send(page), touch);
    assert.equal((await invalid).status(), 400);
    await panel(page).locator('[data-stage-question-status]').filter({hasText: /leave out names and links/i}).waitFor();
    assert(await field.isEditable());
    await field.fill(prompt);
  }
  const replied = until(page, questionPath);
  await activate(send(page), touch);
  const response = await replied;
  assert.deepEqual(response.request().postDataJSON(), body);
  assert.equal(await response.request().headerValue('authorization'), headers.Authorization);
  const fact = advice.facts.find(f => f.id === 'played.score');
  assert.deepEqual(await payload(response), {matchId: body.matchId, revision: body.revision, move: yellow, statements: [fact.text]});
  await answer(page).waitFor();
  assert.deepEqual(await answer(page).locator('p').allTextContents(), [fact.text]);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), touch ? 390 : 1280);
  const directory = process.env.AZUL_PAID_PRACTICE_SCREENSHOTS;
  if (directory) {
    await mkdir(directory, {recursive: true});
    const originalScroll = await page.evaluate(() => {
      const y = window.scrollY;
      window.scrollTo({top: 0, behavior: 'instant'});
      return y;
    });
    try {
      await page.screenshot({path: join(directory, `practice-question-${touch ? 390 : 1280}.png`), fullPage: true});
    } finally { await page.evaluate(y => window.scrollTo({top: y, behavior: 'instant'}), originalScroll); }
  }
  assert.deepEqual(await position(page, slug, headers), before, 'an answer changed the room or history');
  const duplicate = await page.request.post(questionPath, {headers, data: body});
  assert.equal(duplicate.status(), 409);
  await send(page).focus();
  await page.keyboard.press('Enter');
  assert.equal(posts.length, touch ? 1 : 2, 'a completed answer triggered another request');
  await tryAgain(page, yellow, !touch, scroll);
  const fresh = await stageDraft(page, player.path, before.room.game, yellow, !touch, false);
  assert.notEqual(fresh.advice.questionsAvailable, true, 'restaging the same revision offered a repeat charge');
  await activate(why(page), touch);
  assert.equal(await ask(page).count(), 0);
  await keep(player);

  // Undo remains a free ordinary practice operation after the paid turn.
  const undo = page.waitForResponse(r => pathname(r).endsWith('/undo') && r.request().method() === 'POST');
  await activate(page.getByRole('button', {name: 'Undo', exact: true}), touch);
  const restored = (await payload(await undo)).game;
  await page.locator(`.game-table[data-game-revision="${restored.revision}"]`).waitFor();
  for (const key of ['factories', 'players', 'center', 'round', 'turn']) assert.deepEqual(restored[key], before.room.game[key]);
  assert.deepEqual((await position(page, slug, headers)).history.events, before.history.events);
  assert.equal(posts.length, touch ? 1 : 2);
  return restored;
}

async function failedQuestion(player, restored) {
  const {page, touch, questionPath} = player;
  await questionForm(player, restored);
  const reply = until(page, questionPath);
  await activate(send(page), touch);
  assert.equal((await reply).status(), 503);
  await panel(page).locator('[data-stage-question-status]').filter({hasText: /unavailable/i}).waitFor();
  assert.equal(await answer(page).count(), 0);
  assert.equal(await send(page).getAttribute('aria-disabled'), 'true');
  assert(await panel(page).getByRole('button', {name: 'Try again', exact: true}).isEnabled());
  assert(await panel(page).locator('[data-stage-explanation]').isVisible());
  await keep(player);
}

async function delayedQuestion(player, restored) {
  const {page, touch, questionPath} = player;
  const review = await questionForm(player, restored);
  const ready = Promise.withResolvers(), release = Promise.withResolvers(), delivered = Promise.withResolvers();
  await page.route(url => url.pathname === questionPath, async route => {
    try {
      const response = await route.fetch();
      const data = await payload(response);
      assert.deepEqual(data.statements, [review.advice.facts.find(f => f.id === 'played.score').text]);
      ready.resolve();
      await release.promise;
      await route.fulfill({response});
      delivered.resolve();
    } catch (error) { ready.reject(error); delivered.resolve(error); }
  }, {times: 1});
  try {
    await activate(send(page), touch);
    await ready.promise;
    assert(await panel(page).getByRole('button', {name: 'Keep move', exact: true}).isEnabled());
    await tryAgain(page, yellow, !touch, review.scroll);
    const alternate = {...yellow, row: 2};
    await stageDraft(page, player.path, restored, alternate, !touch, false);
    release.resolve();
    const error = await delivered.promise;
    if (error) throw error;
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    assert.equal(await answer(page).count(), 0, 'previous paid answer appeared on another move');
    await keep(player);
    const recorded = await position(page, player.slug, player.headers);
    assert.equal(recorded.history.events.find(e => e.kind === 'draft' && e.table.lastMove.seat === 1).table.lastMove.row, 2);
  } finally { release.resolve(); }
}

export async function checkPracticeQuestions({openProfile, openMyGames, bearer}) {
  const profiles = [];
  try {
    for (const options of [{initial: 'paidA'}, {initial: 'paidB', touch: true}, {}]) profiles.push(await openProfile(options));
    const [a, b, guest] = await Promise.all(profiles.map(p => p.context.newPage()));
    const first = await openGame({page: a, name: 'paidA', touch: false, openMyGames, bearer});
    const second = await openGame({page: b, name: 'paidB', touch: true, openMyGames, bearer});
    assert.notEqual(first.slug, second.slug);
    const restoredA = await successfulQuestion(first, second, guest, bearer('owner'));
    const restoredB = await successfulQuestion(second, first, guest, bearer('other'));
    await failedQuestion(first, restoredA);
    await delayedQuestion(second, restoredB);
    assert.equal(first.posts.length + second.posts.length, 5, 'four deliberate selector attempts plus one locally rejected question');
    for (const profile of profiles) assert.deepEqual(profile.offOrigin, []);
    console.log('Two eligible verified accounts asked from their own staged reviews. Four explicit fake selections covered both paid successes, a provider failure, and a late answer. Guest, ordinary account, wrong owner and wrong seat could not dispatch. Try again, Keep and free Undo preserved gameplay on desktop and 390px.');
  } finally { await Promise.all(profiles.map(p => p.context.close())); }
}
