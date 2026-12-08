import assert from 'node:assert/strict';

// Invoked by the signed, loopback Go harness. The only provider is an
// in-process fact selector, with two attempts available in its real budget.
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
  assert.deepEqual(Object.keys(body).sort(), ['chatToken', 'matchId', 'prediction', 'question', 'revision']);
  assert(body.chatToken === advice.chatToken, 'question did not use the current reveal receipt');
  assert.equal(body.matchId, game.matchId);
  assert.equal(body.revision, game.revision);
  assert.deepEqual(body.prediction, prediction);
  assert.equal(body.question, question);
  assert(await req.headerValue('authorization') === 'Bearer ' + token, 'question omitted the private Labs session');
  assert(/(?:^|; )azul_guest_local=/.test(await req.headerValue('cookie') || ''), 'question omitted the guest seat');
  const result = await success.json();
  assert.deepEqual(Object.keys(result).sort(), ['matchId', 'revision', 'statements']);
  assert.equal(result.matchId, game.matchId);
  assert.equal(result.revision, game.revision);
  assert.equal(result.statements.length, 1);
  const fact = result.statements[0];
  const pick = advice.pick;
  assert(fact.includes('score at ' + pick.scoreBefore));
  assert(fact.includes(pick.ifScoredNow.wall + ' wall points'));
  assert(fact.includes('floor would cost ' + pick.ifScoredNow.penalty));
  await answer.getByText(fact, {exact: true}).waitFor();
  assert((await answer.innerText()).includes(question));
  assert(await answer.evaluate(el => el.scrollWidth <= el.clientWidth + 1 && document.documentElement.scrollWidth === innerWidth),
    'the answer overflowed the mobile layout');
  assert.deepEqual(await roomState(), start, 'asking a question changed the game or its replay');

  // Hold a successful production HTTP response after the fake provider has
  // answered. The same seat advances in another tab before delivery.
  const ready = Promise.withResolvers();
  const release = Promise.withResolvers();
  const delivered = Promise.withResolvers();
  const origin = new URL(page.url()).origin;
  await page.route(origin + questionPath, async route => {
    try {
      const response = await route.fetch();
      assert.equal(response.status(), 200);
      assert.deepEqual((await response.json()).statements, []);
      ready.resolve();
      await release.promise;
      await route.fulfill({response});
      delivered.resolve();
    } catch (err) {
      ready.reject(err);
      delivered.resolve(err);
    }
  }, {times: 1});
  try {
    await prompt.fill('What could the bot take next?');
    await send.click();
    await ready.promise;
    await page.getByRole('status').filter({hasText: /Asking about this move/}).waitFor();
    assert(await send.isDisabled());
    const move = game.legalMoves.find(move => move.row > 0);
    const played = await page.request.post(roomPath + '/moves', {data: {...move, revision: game.revision}});
    assert.equal(played.status(), 200);
    const next = await played.json();
    await page.locator(`[data-game-revision="${next.game.revision}"]`).waitFor();
    release.resolve();
    const deliveryError = await delivered.promise;
    if (deliveryError) throw deliveryError;
    await practice.click();
    await reveal();
    await ask.click();
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await answer.count(), 0, 'a prior answer appeared in the next turn');
    assert.equal(await prompt.inputValue(), '');
    assert.equal(questions.length, 3, 'questions were retried or dispatched without a submit');
  } finally { release.resolve(); }

  await submit('Why this line?', 429);
  await page.getByRole('status').filter({hasText: /usage limit has been reached/i}).waitFor();
  await comparison.getByRole('heading', {name: 'Coach’s pick', exact: true}).waitFor();
  assert.equal(await answer.count(), 0);
  assert.equal(questions.length, 4);
  console.log('375px: a signed seat asked by keyboard, verified a scored engine fact, and kept the comparison after the real cap returned 429. A delayed answer was discarded after the turn changed.');
}
