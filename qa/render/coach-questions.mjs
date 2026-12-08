import assert from 'node:assert/strict';
import {checkPreviewBoard} from './coach-board-preview.mjs';

// Invoked by the signed, loopback Go harness. The only provider is an
// in-process fact selector, with three attempts available in its real budget.
export async function checkCoachQuestions(page, startCoachingGame, token) {
  const questions = [];
  page.on('request', request => {
    if (new URL(request.url()).pathname.endsWith('/coach/questions')) questions.push(request);
  });
  const room = await startCoachingGame(page);
  const game = room.game;
  const roomPath = '/api/rooms/' + room.id;
  const coachPath = '/api/labs/rooms/' + room.id + '/coach';
  const questionPath = coachPath + '/questions';
  const roomState = async () => Promise.all([roomPath, roomPath + '/history'].map(async path => {
    const response = await page.request.get(path);
    assert.equal(response.status(), 200);
    return response.json();
  }));
  const start = await roomState();
  const ask = page.getByRole('button', {name: 'Ask about this move', exact: true});
  const prompt = page.getByRole('textbox', {name: 'Your question'});
  const send = page.getByRole('button', {name: 'Ask coach', exact: true});
  const answer = page.getByRole('region', {name: 'Coach answer'});
  const comparison = page.getByRole('region', {name: 'Coach’s comparison'});
  const choice = comparison.getByRole('combobox', {name: 'Preview move'});
  const practice = page.getByRole('button', {name: 'Practice with coach', exact: true});
  const waitForPost = path => page.waitForResponse(r =>
    new URL(r.url()).pathname === path && r.request().method() === 'POST');
  async function reveal() {
    const result = waitForPost(coachPath);
    await page.getByRole('button', {name: 'Reveal coach’s pick'}).click();
    const response = await result;
    assert.equal(response.status(), 200);
    const advice = await response.json();
    assert(typeof advice.chatToken === 'string' && advice.chatToken.length > 0, 'owner reveal did not issue a receipt');
    await comparison.waitFor();
    return advice;
  }
  async function submit(question, status) {
    await prompt.fill(question);
    const response = waitForPost(questionPath);
    await send.focus();
    await page.keyboard.press('Enter');
    const result = await response;
    assert.equal(result.status(), status);
    return result;
  }
  // Hold a genuine successful API response after dispatch, then let the user
  // change the UI before delivery. Both the branch and revision must still match.
  async function delayAnswer(question, expectedMove, expectedStatements, change) {
    const ready = Promise.withResolvers();
    const release = Promise.withResolvers();
    const delivered = Promise.withResolvers();
    await page.route(new URL(questionPath, page.url()).href, async route => {
      try {
        const response = await route.fetch();
        assert.equal(response.status(), 200);
        const payload = await response.json();
        assert.deepEqual(payload.choice, expectedMove);
        assert.equal(payload.statements.length, expectedStatements);
        ready.resolve();
        await release.promise;
        await route.fulfill({response});
        delivered.resolve();
      } catch (error) {
        ready.reject(error);
        delivered.resolve(error);
      }
    }, {times: 1});
    try {
      await prompt.fill(question);
      await send.click();
      await ready.promise;
      await page.getByRole('status').filter({hasText: /Asking about this move/}).waitFor();
      assert(await send.isDisabled());
      await change();
      release.resolve();
      const error = await delivered.promise;
      if (error) throw error;
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    } finally { release.resolve(); }
  }

  // The ordinary entry to the identical room hides private features, even
  // with a question-enabled server and this browser holding the human seat.
  const publicRequests = [];
  const recordPrivate = req => {
    if (new URL(req.url()).pathname.startsWith('/api/labs')) publicRequests.push(req);
  };
  page.on('request', recordPrivate);
  await page.goto('/room/' + room.slug);
  await page.locator('.game-table[data-turn="1"]').waitFor();
  assert.deepEqual(publicRequests.map(r => new URL(r.url()).pathname), []);
  assert.equal(await practice.count(), 0);
  assert.equal(await ask.count(), 0);
  page.off('request', recordPrivate);
  await page.goto('/room/' + room.slug + '?coach=1');
  await practice.click();
  assert.equal(await ask.count(), 0);
  await page.getByRole('button', {name: 'What would this bot play?'}).click();
  await page.locator('[data-live-bot-result]').waitFor();
  assert.equal(await ask.count(), 0, 'revealing only the opponent exposed the question form');

  const prediction = game.legalMoves.find(move => move.row === 0);
  await page.locator('[data-coach-prediction-source]').selectOption(prediction.source + ':' + prediction.color);
  await page.locator('[data-coach-prediction-row]').selectOption('0');
  const advice = await reveal();
  assert.deepEqual(advice.prediction.move, prediction);
  const alternative = advice.alternatives[0];
  assert(alternative);
  assert.notDeepEqual(alternative.move, prediction);
  assert.notDeepEqual(alternative.move, advice.pick.move);
  await choice.selectOption({label: 'Alternative 1'});
  const card = comparison.locator('[data-coach-branch="alternative"]');
  await card.getByRole('heading', {name: 'Alternative 1', exact: true}).waitFor();
  await card.getByRole('button', {name: 'Ask about this move', exact: true}).waitFor();
  const board = advice.previews.find(p => p.move.source === alternative.move.source &&
    p.move.color === alternative.move.color && p.move.row === alternative.move.row);
  assert(board, 'the selected alternative must have a server board');
  await checkPreviewBoard(comparison, game.players[0], alternative, board);
  await ask.focus();
  await page.keyboard.press('Enter');
  await page.keyboard.press('Tab');
  assert(await prompt.evaluate(el => document.activeElement === el), 'question field should follow its disclosure');
  assert.equal(await prompt.getAttribute('maxlength'), '320');
  await page.getByText(/OpenAI receives your question and the visible facts/).waitFor();
  await prompt.fill('  ');
  assert(await send.isDisabled());
  assert.equal(questions.length, 0, 'revealing advice or opening the form implicitly dispatched a question');

  // Invalid input must fail before the dispatch ledger is charged.
  await submit('Contact tester@example.test', 400);
  await page.getByRole('status').filter({hasText: /leave out names and links/i}).waitFor();
  await comparison.waitFor();

  const question = 'How many points would I score?';
  const success = await submit('  ' + question + '  ', 200);
  const req = success.request();
  const body = req.postDataJSON();
  assert.deepEqual(Object.keys(body).sort(), ['chatToken', 'choice', 'matchId', 'prediction', 'question', 'revision']);
  assert(body.chatToken === advice.chatToken, 'question did not use the current reveal receipt');
  assert.equal(body.matchId, game.matchId);
  assert.equal(body.revision, game.revision);
  assert.deepEqual(body.prediction, prediction);
  assert.deepEqual(body.choice, alternative.move);
  assert.equal(body.question, question);
  assert(await req.headerValue('authorization') === 'Bearer ' + token, 'question omitted the private Labs session');
  assert(/(?:^|; )azul_guest_local=/.test(await req.headerValue('cookie') || ''), 'question omitted the guest seat');
  const result = await success.json();
  assert.deepEqual(Object.keys(result).sort(), ['choice', 'matchId', 'revision', 'statements']);
  assert.equal(result.matchId, game.matchId);
  assert.equal(result.revision, game.revision);
  assert.deepEqual(result.choice, alternative.move);
  assert.equal(result.statements.length, 1);
  const fact = result.statements[0];
  assert(fact.startsWith('Alternative 1 '), 'answer was attributed to a different move');
  assert(fact.includes('score at ' + alternative.scoreBefore));
  assert(fact.includes(alternative.ifScoredNow.wall + ' wall points'));
  assert(fact.includes('floor would cost ' + alternative.ifScoredNow.penalty));
  const projected = alternative.scoreBefore + alternative.ifScoredNow.wall - alternative.ifScoredNow.penalty;
  assert(fact.includes('Your score would then be ' + projected + '.'));
  assert.equal(await card.locator('dt').filter({hasText: 'If scored now'}).evaluate(dt => dt.nextElementSibling.textContent),
    String(projected), 'answer and board disagree on the alternative’s projected score');
  await answer.getByText(fact, {exact: true}).waitFor();
  assert((await answer.innerText()).includes(question));
  assert(await answer.evaluate(el => el.scrollWidth <= el.clientWidth + 1 && document.documentElement.scrollWidth === innerWidth),
    'the answer overflowed the mobile layout');
  assert.deepEqual(await roomState(), start, 'asking a question changed the game or its replay');

  await delayAnswer('What could the bot take next?', alternative.move, 0, async () => {
    await choice.selectOption({label: 'Coach’s pick'});
    await comparison.getByRole('heading', {name: 'Coach’s pick', exact: true}).waitFor();
    assert.equal(await prompt.count(), 0, 'switching branches kept the old question form');
    await ask.click();
  });
  assert.equal(await answer.count(), 0, 'an answer arrived on a different branch of the same revision');
  assert.equal(await prompt.inputValue(), '');
  assert.equal(questions.length, 3, 'switching branches dispatched another question');
  assert.deepEqual(await roomState(), start, 'switching branches mutated the room');
  await delayAnswer('Why this line?', advice.pick.move, 1, async () => {
    const move = game.legalMoves.find(move => move.row > 0);
    const played = await page.request.post(roomPath + '/moves', {data: {...move, revision: game.revision}});
    assert.equal(played.status(), 200);
    const next = await played.json();
    await page.locator(`[data-game-revision="${next.game.revision}"]`).waitFor();
  });
  assert.equal(await answer.count(), 0, 'a prior answer appeared in the next turn');
  const undone = waitForPost('/api/rooms/' + room.slug + '/undo');
  await page.getByRole('button', {name: 'Undo', exact: true}).click();
  assert.equal((await undone).status(), 200);
  const [restored, history] = await roomState();
  assert(restored.game.revision > game.revision);
  assert.deepEqual(restored.game.players, game.players);
  assert.deepEqual(history.events, start[1].events);
  await page.locator(`[data-game-revision="${restored.game.revision}"]`).waitFor();
  await practice.click();
  await reveal();
  await ask.click();
  assert.equal(await answer.count(), 0, 'Undo revived a previous answer');
  assert.equal(await prompt.inputValue(), '');
  assert.equal(questions.length, 4);

  await submit('Why this line?', 429);
  await page.getByRole('status').filter({hasText: /usage limit has been reached/i}).waitFor();
  await comparison.getByRole('heading', {name: 'Coach’s pick', exact: true}).waitFor();
  assert.equal(await answer.count(), 0);
  assert.equal(await comparison.getByRole('region', {name: 'Your board preview'}).count(), 1);
  assert.equal(questions.length, 5);
  console.log('375px: signed keyboard question returned the selected alternative’s score. Branch and turn changes dropped delayed answers. Undo restored the game, and the mini board remained usable after the budget returned 429.');
}
