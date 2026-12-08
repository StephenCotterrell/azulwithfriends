// Finished-game browser scenarios invoked by the private Labs integration harness.
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { checkFinalScoreTip } from './final-score-tip.mjs';

if (import.meta.main) {
  throw new Error("Run this private scenario via AZUL_LABS_BROWSER_TEST=1 go test -v ./internal/httpapp -run '^TestPrivateLabsInBrowser$' -count=1");
}

const explainPath = '**/api/labs/rooms/*/history/explain?*';
const historyPath = '**/api/rooms/*/history';
const screenshotDir = process.env.AZUL_COACH_SCREENSHOTS;

async function readJSON(response, status = 200) {
  if (response.status() !== status) assert.fail(`${response.url()}: HTTP ${response.status()} ${await response.text()}`);
  return response.json();
}

// Follow a fixed legal policy on the server's actual shuffle: prefer the shortest
// available pattern line. Select review steps from the recorded match, so this
// check remains reproducible across deals without adding a test seed to the API.
async function finishGame(page, room, roomURL, includePlacementLesson = false) {
  const path = '/api/rooms/' + room.id;
  room = await readJSON(await page.request.get(path));
  let savedLesson = false;
  for (let turn = 0; !room.game.finished; turn++) {
    assert(turn < 200, 'the test game failed to finish in 200 human drafts');
    assert.equal(room.game.turn, 1);
    const moves = room.game.legalMoves;
    let move = moves.reduce((best, candidate) =>
      candidate.row > 0 && (best.row === 0 || candidate.row < best.row) ? candidate : best);
    // Real deals are shuffled. Record one legal placement with a demonstrably
    // better destination, so the optional tip has a reason to exist on any deal.
    if (includePlacementLesson && !savedLesson && room.game.factories.filter(factory => factory.length).length >= 2) {
      const placement = moves.find(candidate => candidate.row > 0);
      const floor = placement && moves.find(candidate => !candidate.row && candidate.source === placement.source && candidate.color === placement.color);
      if (floor) {
        move = floor;
        savedLesson = true;
      }
    }
    room = await readJSON(await page.request.post(`${path}/moves`, {data: {...move, revision: room.game.revision}}));
  }
  assert(!includePlacementLesson || savedLesson, 'finished without recording a comparison for the requested lesson');
  const history = await readJSON(await page.request.get(`${path}/history`));
  assert.equal(history.complete, true);
  assert.equal(history.events.at(-1).kind, 'final');
  const human = history.events.flatMap((event, index) => event.kind === 'draft' && event.table.lastMove.seat === 1 ? [index] : []);
  assert(human.length >= 3);
  return {path, roomURL, history, human};
}

const explainButton = page => page.getByRole('button', {name: 'Explain this move', exact: true});
const explanation = page => page.getByRole('region', {name: 'Move explanation', exact: true});

async function openReplay(page, match) {
  await page.goto(match.roomURL);
  await page.getByRole('heading', {name: /Final scores/}).waitFor();
  assert.equal(await page.locator('[data-live-coach]').count(), 0, 'final scores exposed a live draft prediction');
  await page.getByRole('button', {name: 'Replay match'}).click();
  await page.locator('[data-history-board][data-history-index="0"]').waitFor();
}

async function seek(page, index) {
  const range = page.getByRole('slider', {name: 'Choose a recorded step'});
  let current = Number(await range.inputValue());
  const last = Number(await range.getAttribute('max'));
  if (index < Math.abs(index - current)) {
    await range.press('Home');
    current = 0;
  } else if (last - index < Math.abs(index - current)) {
    await range.press('End');
    current = last;
  }
  for (; current !== index; current += Math.sign(index - current)) {
    await range.press(current < index ? 'ArrowRight' : 'ArrowLeft');
  }
  await page.locator(`[data-history-board][data-history-index="${index}"]`).waitFor();
}

async function absent(page) {
  const frame = page.locator('[data-history-board]');
  const step = `${await frame.getAttribute('data-history-kind')} #${await frame.getAttribute('data-history-index')}`;
  const controls = await page.locator('[data-explain-move]').evaluateAll(nodes => nodes.map(node => ({
    text: node.textContent, frame: node.closest('[data-history-board]')?.dataset.historyIndex,
    caption: node.closest('[data-history-board]')?.querySelector('.history-draft-caption')?.textContent,
  })));
  assert.deepEqual(controls, [], `${step} showed an ineligible coaching control`);
  assert.equal(await explanation(page).count(), 0, `${step} retained an explanation`);
}

async function explain(page, match, index, button = explainButton(page)) {
  const response = page.waitForResponse(r => {
    const url = new URL(r.url());
    return url.pathname.endsWith('/history/explain') && url.searchParams.get('event') === String(index);
  });
  await button.click();
  const result = await response;
  assert.equal(result.request().method(), 'GET');
  assert.equal(new URL(result.url()).searchParams.get('matchId'), match.history.matchId);
  const data = await readJSON(result);
  assert.deepEqual(data.actual.move, pickMove(match.history.events[index].table.lastMove));
  await explanation(page).getByRole('heading', {name: 'Your move', exact: true}).waitFor();
  return data;
}

function pickMove({source, color, row}) { return {source, color, row}; }

async function checkLayout(page, width) {
  const geometry = await page.locator('dialog[open]').evaluate(dialog => {
    const scroll = dialog.querySelector('.history-board-scroll');
    const area = dialog.querySelector('[data-move-explanation]');
    const controls = dialog.querySelector('.history-transport');
    const bounds = element => {
      const {left, right} = element.getBoundingClientRect();
      return [left, right];
    };
    return {pageWidth: document.documentElement.scrollWidth, scrollWidth: scroll.scrollWidth,
      clientWidth: scroll.clientWidth, parts: [dialog, area, controls, ...area.querySelectorAll('[data-coach-branch]')].map(bounds)};
  });
  assert.equal(geometry.pageWidth, width, 'the page scrolls horizontally');
  assert(geometry.scrollWidth <= geometry.clientWidth + 1, 'the replay scrolls horizontally');
  for (const [left, right] of geometry.parts) assert(left >= -1 && right <= width + 1, `clipped element at ${left}..${right} on ${width}px`);
}

async function saveClip(page, name) {
  if (!screenshotDir) return;
  await mkdir(screenshotDir, {recursive: true});
  await page.screenshot({path: join(screenshotDir, `${name}.png`)});
}

async function testLatencyAndRetry(page, match) {
  const first = match.human[0];
  const priorMove = pickMove(match.history.events[first].table.lastMove);
  const second = match.human.find(index => {
    const move = match.history.events[index].table.lastMove;
    return move.row !== priorMove.row || move.color !== priorMove.color || move.source !== priorMove.source;
  });
  assert.notEqual(second, undefined, 'need two distinguishable turns to rule out a stale result');
  const third = match.human.find(index => index !== first && index !== second);
  await seek(page, first);
  const received = Promise.withResolvers();
  const release = Promise.withResolvers();
  const finished = Promise.withResolvers();
  await page.route(explainPath, async route => {
    try {
      const response = await route.fetch();
      assert.equal(response.status(), 200);
      received.resolve();
      await release.promise;
      await route.fulfill({response});
    } catch (error) {
      received.reject(error);
      throw error;
    } finally { finished.resolve(); }
  }, {times: 1});
  try {
    await explainButton(page).click();
    await received.promise;
    await seek(page, second);
    const current = await explain(page, match, second);
    await checkFigures(page, current);
    release.resolve();
    await finished.promise;
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await checkFigures(page, current);
  } finally { release.resolve(); }

  await seek(page, third);
  await page.route(explainPath, route => route.abort('failed'), {times: 1});
  await explainButton(page).click();
  const retry = page.getByRole('button', {name: 'Retry explanation'});
  await retry.waitFor();
  assert.equal(await page.locator('[data-coach-branch]').count(), 0, 'failed request retained earlier figures');
  const retried = await explain(page, match, third, retry);
  await checkFigures(page, retried);
}

async function testMatch(page, match, width) {
  await openReplay(page, match);
  await absent(page);
  const index = match.human[0];
  for (let step = 0; step < index; step++) await page.getByRole('button', {name: 'Next', exact: true}).click();
  const data = await explain(page, match, index);
  assert.equal(data.alternatives.length, 2, 'opening turn should have at least two alternatives');
  await checkFigures(page, data);
  await checkLayout(page, width);
  await saveClip(page, `replay-coach-${width}`);
  console.log(`${width}px: real room replay event ${index}; score ${data.actual.scoreBefore} → ${data.actual.scoreAfter}, two legal alternatives`);

  if (width === 320) {
    const jump = page.getByRole('combobox', {name: 'Jump to', exact: true});
    await jump.focus();
    await jump.selectOption({label: 'Final scores'});
    await page.locator('[data-history-kind="final"]').waitFor();
    await absent(page);
    await jump.selectOption({label: 'Round 1 scoring'});
    await page.locator('[data-history-kind="scoring"]').waitFor();
    assert(await jump.evaluate(element => element === document.activeElement), 'changing replay jumps lost keyboard focus');
    await absent(page);
    for (const kind of ['bot', 'refill']) {
      const step = match.history.events.findIndex(e => kind === 'bot' ? e.kind === 'draft' && e.table.lastMove.seat === 2 : e.kind === kind);
      assert(step >= 0, `expected a ${kind} frame`);
      await seek(page, step);
      await absent(page);
    }
    const endings = match.human.filter(index => match.history.events[index + 1]?.kind === 'scoring');
    const finalDraft = endings.find(index => match.history.events[index + 2]?.kind === 'final');
    for (const roundEnding of new Set([endings[0], finalDraft].filter(index => index !== undefined))) {
      await seek(page, roundEnding);
      const settled = await explain(page, match, roundEnding);
      assert(settled.actual.roundEnded);
      await checkFigures(page, settled);
      console.log(`Human round-ending draft at event ${roundEnding}: awarded score ${settled.actual.scoreBefore} → ${settled.actual.scoreAfter}`);
    }
    await testLatencyAndRetry(page, match);
    assert.deepEqual(await readJSON(await page.request.get(`${match.path}/history`)), match.history, 'explaining a draft changed its replay');
    console.log('Opening, bot, scoring, refill and final frames hidden; delayed and failed requests recover without changing the replay');
  }
  await page.getByRole('button', {name: 'Final scores', exact: true}).click();
}

async function testIneligibleGames(page, match) {
  await page.route(historyPath, route => {
    const events = [...match.history.events];
    events[0] = {...events[0], kind: 'baseline'};
    return route.fulfill({json: {...match.history, complete: false, events}});
  });
  await openReplay(page, match);
  await absent(page);
  await seek(page, match.human[1]);
  await absent(page);
  await page.unroute(historyPath);
  const created = await readJSON(await page.request.post('/api/solo-games', {
    data: {id: randomUUID(), level: 'beginner', variant: 4},
  }), 201);
  const variant = await finishGame(page, created, `/experimental/room/${created.slug}`);
  await openReplay(page, variant);
  await seek(page, variant.human[0]);
  await absent(page);
  console.log('Incomplete recording and completed experimental match offered no coaching');
}

async function checkFigures(page, data) {
  const cards = explanation(page).locator('[data-coach-branch]');
  const branches = [data.actual, ...data.alternatives];
  assert.equal(await cards.count(), branches.length);
  if (!data.actual.roundEnded) {
    assert((await explanation(page).innerText()).includes(`Your score stayed at ${data.actual.scoreAfter}`));
  }
  const points = b => b.roundEnded ? b.scoreAfter - b.scoreBefore : b.ifScoredNow.wall - b.ifScoredNow.penalty;
  const units = value => `${value} ${Math.abs(value) === 1 ? 'point' : 'points'}`;
  for (const [i, branch] of branches.entries()) {
    const card = cards.nth(i);
    assert.equal(await card.getAttribute('data-coach-branch'), i === 0 ? 'actual' : 'alternative');
    await card.getByRole('heading', {name: i === 0 ? 'Your move' : `Alternative ${i}`, exact: true}).waitFor();
    const text = (await card.innerText()).replace(/\s+/g, ' ');
    const {source, color, row} = branch.move;
    const from = source ? `factory ${source}` : 'center';
    const to = row ? `line ${row}` : 'floor';
    assert(text.includes(`${branch.taken} ${color} from ${from} → ${to}`), text);
    const score = branch.roundEnded ? branch.awarded : branch.ifScoredNow;
    const floor = score.penalty ? `−${score.penalty} floor` : 'no floor penalty';
    assert(text.includes(`+${score.wall} wall · ${floor}`), text);
    const total = branch.roundEnded ? `${branch.gameEnded ? 'Final' : 'Round-end'} score ${branch.scoreAfter} from ${branch.scoreBefore}` :
      `If scored now · ${units(points(branch))}`;
    assert(text.includes(total), text);
    for (const [kind, bonus] of Object.entries(branch.awardedBonus)) {
      if (bonus) assert(text.includes(`+${bonus} ${kind === 'colors' ? 'color sets' : kind}`), text);
    }
    if (i > 0) {
      const diff = points(branch) - points(data.actual);
      const difference = diff === 0 ? (branch.roundEnded ? 'Tied with your move' : 'Tied if scored now') :
        `${units(Math.abs(diff))} ${diff > 0 ? 'more' : 'less'}${branch.roundEnded ? '' : ' if scored now'}`;
      assert(text.includes(difference), text);
    }
  }
}

export async function checkReplayCoach(page, room, identities) {
  const privateURL = '/room/' + room.slug + '?coach=1';
  const match = await finishGame(page, room, privateURL, true);
  await page.setViewportSize({width: 320, height: 640});
  await testMatch(page, match, 320);
  await page.setViewportSize({width: 375, height: 812});
  await testMatch(page, match, 375);

  // The same seated player and complete replay must have no coach on the guest URL.
  const guestTipReads = [];
  const recordTip = request => {
    if (new URL(request.url()).pathname.endsWith('/final-score-tip')) guestTipReads.push(request.url());
  };
  page.on('request', recordTip);
  await openReplay(page, {...match, roomURL: '/room/' + room.slug});
  await seek(page, match.human[0]);
  await absent(page);
  assert.equal(await page.evaluate(() => !!window.Clerk), false);
  const saved = '/my-games/' + encodeURIComponent(match.history.matchId) + '/replay';
  await page.goto(saved + '?coach=1');
  await page.getByRole('heading', {name: 'Match replay', exact: true}).waitFor();
  await seek(page, match.human[0]);
  await absent(page);
  assert.equal(await page.evaluate(() => !!window.Clerk), false, 'a saved guest replay loaded Labs');
  assert.equal(await page.getByRole('region', {name: 'Coach tip'}).count(), 0);
  assert.deepEqual(guestTipReads, [], 'ordinary guest room or saved replay probed for private coaching');
  page.off('request', recordTip);
  await testIneligibleGames(page, match);
  await checkFinalScoreTip(page, room, match, identities);
  return match.human[0];
}
