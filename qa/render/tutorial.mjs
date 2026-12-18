import assert from 'node:assert/strict';

const button = (page, name) => page.getByRole('button', {name, exact: true});
const visible = (page, selector) => page.locator(selector).first().waitFor({state: 'visible'});

function boardSteps(page, attribute) {
  let boardTop;
  return async step => {
    await visible(page, `[${attribute}="${step}"]`);
    const {width, height} = page.viewportSize();
    if (width > 375 || width >= height) return;
    const top = await page.locator('.player-board.own').evaluate(node => node.getBoundingClientRect().top + scrollY);
    boardTop ??= top;
    assert(Math.abs(top - boardTop) <= 1, `Board moved by ${top - boardTop}px at ${step}`);
  };
}

async function offlineLesson(page, play) {
  const calls = [];
  const observe = request => {
    if (new URL(request.url()).pathname.startsWith('/api/') && new URL(page.url()).pathname === '/learn') {
      calls.push(request.method() + ' ' + request.url());
    }
  };
  page.on('request', observe);
  try {
    await play();
    assert.deepEqual(calls, [], 'The lesson must stay offline until the player starts a full game');
  } finally {
    page.off('request', observe);
  }
}

// Enter through the Classic lobby so a missing link or broken route fails the audit.
export function prepareTutorial(page, stage) {
  return offlineLesson(page, () => openLesson(page, stage));
}

async function openLesson(page, stage) {
  const ready = boardSteps(page, 'data-lesson-step');
  const place = row => page.locator(`button[data-row="${row}"]:enabled`).click();
  await page.getByRole('link', {name: /Learn to play/i}).click();
  await page.waitForURL(url => url.pathname === '/learn');
  await ready('factory');
  assert.equal(await page.getByRole('link', {name: 'Back to lobby', exact: true}).getAttribute('href'), '/');
  await button(page, 'Play against Beginner').waitFor();
  if (stage !== 'factory') {
    await button(page, 'Take 3 blue from Factory 1').first().click();
    await ready('blues');
    await place(3);
    await ready('center');
    await button(page, 'Take 2 yellow from Center').click();
    await ready('choose');
    await page.locator('button[data-row="1"][aria-label*="1 tile to floor"]:enabled').waitFor();
    await page.locator('button[data-row="2"]:enabled').waitFor();
  }
  if (stage === 'placed' || stage === 'scored') {
    await place(1);
    await ready('placed');
    await page.locator('.floor').getByText('Floor space 2, yellow, minus 1').waitFor({state: 'attached'});
  }
  if (stage === 'scored') {
    const score = async (expected, alternateLine) => {
      await button(page, 'Score the round').press('Enter');
      await ready('scored');
      const summary = page.getByRole('region', {name: `You earned ${expected} points.`, exact: true});
      const heading = summary.getByRole('heading');
      assert(await heading.evaluate(node => node === document.activeElement), 'Keyboard scoring focuses the result');
      assert.equal(await page.getByRole('region', {name: 'Drafting area'}).count(), 0);
      assert.equal(await page.locator('.points strong').innerText(), String(expected));
      await summary.getByRole('button', {name: `Try line ${alternateLine}`, exact: true}).waitFor();
      await summary.getByRole('button', {name: 'Practice with Beginner', exact: true}).waitFor();
    };
    await score(0, 2);
    await button(page, 'Try line 2').press('Enter');
    await ready('choose');
    assert(await page.locator('button[data-row="2"]:enabled').evaluate(node => node === document.activeElement), 'Comparing by keyboard focuses the new line');
    await place(2);
    await score(2, 1);
    await button(page, 'Replay lesson').waitFor();
  }
}

export function prepareBeginnerExchange(page, stage) {
  return offlineLesson(page, async () => {
    await openLesson(page, 'scored');
    await button(page, 'Practice with Beginner').click();
    await practiceUntil(page, stage);
  });
}

async function practiceUntil(page, stage) {
  const exchange = page.locator('main[data-exchange-step]');
  const target = exchange.locator('[data-tutorial-target]:enabled');
  const group = (source, color) => exchange.locator(`button[data-source="${source}"][data-color="${color}"]:enabled`).first();
  const line = row => exchange.locator(`button[data-row="${row}"]:enabled`);
  const ready = boardSteps(page, 'data-exchange-step');

  await ready('guide-pick');
  await group(1, 'red').and(target).waitFor();
  assert.equal(await target.count(), 1, 'One representative tile should cue the whole red group');
  await group(1, 'red').click();
  await ready('guide-place');
  await line(2).and(target).click();
  await ready('opponent');
  const watch = button(page, 'Watch Beginner’s move');
  await watch.and(target).waitFor();
  assert.equal(await target.count(), 1, 'Only the button that advances the opponent turn should be cued');
  if (stage === 'opponent') return;

  await watch.click();
  await ready('free-pick');
  assert.equal(await target.count(), 0, 'Independent drafts must have no guided target');
  await group(0, 'yellow').waitFor();
  await group(0, 'white').waitFor();
  assert.equal(await exchange.locator('button[data-source="0"][data-color="blue"]').count(), 0, 'Beginner should have taken all the blue tiles');
  await exchange.getByRole('img', {name: "Beginner's line 3, 3 of 3 blue", exact: true}).waitFor();
  await exchange.getByRole('img', {name: "Beginner's floor: first-player marker", exact: true}).waitFor();
  if (stage === 'free-pick') return;

  await group(0, 'yellow').click();
  await ready('free-place');
  assert.equal(await target.count(), 0, 'Independent placements must have no guided target');
  await line(1).waitFor();
  await line(0).waitFor();
  if (stage === 'free-place') return;

  const score = async (yourPoints, opponentPoints) => {
    await line(1).click();
    await ready('last-turn');
    await button(page, 'See round scores').click();
    await ready('done');
    assert.equal(await exchange.locator('.player-board.own .points strong').first().innerText(), yourPoints);
    assert.equal(await exchange.locator('.practice-points').innerText(), opponentPoints);
    await button(page, 'Play a full game').waitFor();
  };
  await score('1', '3 pts');
  if (stage === 'white-result') {
    // Retry the final decision, not the scripted exchange. The board, eligible
    // tiles, and Beginner's score should return to the same pre-draft position.
    await button(page, 'Try another draft').press('Enter');
    await ready('free-pick');
    assert(await group(0, 'yellow').evaluate(node => node === document.activeElement), 'Keyboard retry focuses the restored choice');
    assert.equal(await exchange.locator('.practice-points').innerText(), '0 pts');
    await group(0, 'white').click();
    await ready('free-place');
    await score('2', '5 pts');
  }
}
