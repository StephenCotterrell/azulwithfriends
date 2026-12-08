// Private browser scenarios invoked by labs.mjs with an admitted synthetic session.
import assert from 'node:assert/strict';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { checkPreviewBoard, previewScreens } from './coach-board-preview.mjs';

if (import.meta.main) {
  throw new Error("Run this private scenario via AZUL_LABS_BROWSER_TEST=1 go test -v ./internal/httpapp -run '^TestPrivateLabsInBrowser$' -count=1");
}

const practice = page => page.getByRole('button', {name: 'Practice with coach', exact: true});
const dialog = page => page.getByRole('dialog', {name: 'Practice with coach', exact: true});
const undo = page => page.getByRole('button', {name: 'Undo', exact: true});
const report = page => page.locator('[data-live-coach-report]');
const botResult = page => page.locator('[data-live-bot-result]');
const sameMove = (a, b) => a.source === b.source && a.color === b.color && a.row === b.row;

async function json(response, expected = 200) {
  if (response.status() !== expected) assert.fail(`${response.url()}: HTTP ${response.status()} ${await response.text()}`);
  return response.json();
}

async function snapshot(page, path) {
  const [room, history] = await Promise.all([path, `${path}/history`].map(async url => json(await page.request.get(url))));
  return {room, history};
}

async function selectPrediction(page, move) {
  await page.locator('[data-coach-prediction-source]').selectOption(`${move.source}:${move.color}`);
  const rows = page.locator('[data-coach-prediction-row]');
  assert.equal(await rows.inputValue(), '', 'a tile group preselected a destination');
  await rows.selectOption(String(move.row));
}

export async function checkIPhonePreview(page, room) {
  assert.equal(page.viewportSize().width, 390);
  const path = '/api/rooms/' + room.id;
  const before = await snapshot(page, path);
  await practice(page).tap();
  const response = page.waitForResponse(r => new URL(r.url()).pathname === '/api/labs/rooms/' + room.id + '/coach'
    && r.request().method() === 'POST');
  await dialog(page).getByRole('button', {name: 'Reveal coach’s pick'}).tap();
  const advice = await json(await response);
  assert.equal(advice.matchId, before.room.game.matchId);
  assert.equal(advice.revision, before.room.game.revision);
  const choice = report(page).getByRole('combobox', {name: 'Preview move'});
  const alt = advice.alternatives[0];
  assert(alt && !sameMove(advice.pick.move, alt.move), 'expected a second legal choice in the opening position');
  for (const [label, branch] of [['Coach’s pick', advice.pick], ['Alternative 1', alt]]) {
    if (branch === alt) {
      await choice.tap();
      await choice.selectOption({label});
    }
    await report(page).getByRole('heading', {name: label, exact: true}).waitFor();
    const preview = advice.previews.find(p => sameMove(p.move, branch.move));
    assert(preview, 'selected move had no engine preview');
    await checkPreviewBoard(report(page), before.room.game.players[0], branch, preview);
  }
  await dialog(page).getByRole('button', {name: 'Back to game', exact: true}).tap();
  await dialog(page).waitFor({state: 'hidden'});
  assert.deepEqual(await snapshot(page, path), before, 'touch preview changed the game or its replay');
  console.log('WebKit iPhone 13: signed 390px touch entry, reveal and alternate board preserved the room and replay.');
}

async function revealConfiguredBot(page, game, level) {
  const response = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/bot-pick') && r.request().method() === 'POST');
  await page.getByRole('button', {name: 'What would this bot play?', exact: true}).click();
  const returned = await response;
  assert.deepEqual(returned.request().postDataJSON(), {matchId: game.matchId, revision: game.revision});
  const bot = await json(returned);
  assert.equal(bot.difficulty, level);
  assert.equal(bot.matchId, game.matchId);
  assert.equal(bot.revision, game.revision);
  assert(game.legalMoves.some(move => sameMove(move, bot.move)));
  await botResult(page).waitFor();
  const text = (await botResult(page).innerText()).toLowerCase();
  assert(text.includes(level), text);
  const {source, color, row} = bot.move;
  const supply = source ? game.factories[source - 1] : game.center;
  const count = supply.filter(tile => tile === color).length;
  const from = source ? `factory ${source}` : 'center';
  const to = row ? `line ${row}` : 'floor';
  assert(text.includes(`would take ${count} ${color} from ${from} → ${to}`), text);
  return bot.move;
}

async function checkAgreement(page, coach, bot) {
  const expected = sameMove(coach, bot) ? 'matches' : 'differs from';
  const agreement = page.locator('[data-live-coach-agreement]');
  await agreement.waitFor();
  assert.equal(await agreement.innerText(), `This move ${expected} the coach’s pick.`);
  return expected;
}

async function reveal(page, game, prediction) {
  const response = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/coach') && r.request().method() === 'POST');
  await page.locator('[data-coach-reveal]').click();
  const received = await response;
  assert.deepEqual(received.request().postDataJSON(), {matchId: game.matchId, revision: game.revision, ...(prediction && {prediction})});
  const data = await json(received);
  assert.equal(data.matchId, game.matchId);
  assert.equal(data.revision, game.revision);
  assert.equal(data.round, game.round);
  await report(page).waitFor();
  const branches = [{label: 'Coach’s pick', kind: 'pick', branch: data.pick, reply: data.replyToPick}];
  if (prediction && !sameMove(prediction, data.pick.move)) {
    assert.deepEqual(data.prediction.move, prediction);
    branches.push({label: 'Your prediction', kind: 'prediction', branch: data.prediction, reply: data.replyToPrediction});
  } else if (prediction) assert.match(await report(page).innerText(), /prediction matches/i);
  for (const [i, alt] of data.alternatives.entries()) {
    branches.push({label: `Alternative ${i + 1}`, kind: 'alternative', branch: alt});
  }
  const choice = report(page).getByRole('combobox', {name: 'Preview move', exact: true});
  if (branches.length > 1) {
    assert.deepEqual(await choice.locator('option').allTextContents(), branches.map(b => b.label));
    assert.equal(await choice.evaluate(el => el.selectedIndex), 0, 'a reveal must open on the coach’s pick');
    await choice.focus();
  }
  assert.equal(data.previews.length, branches.length);
  const card = report(page).locator('[data-coach-branch]');
  for (const [i, {label, kind, branch, reply}] of branches.entries()) {
    if (i > 0) await choice.press('ArrowDown');
    assert.equal(await card.count(), 1, 'show one selected move at a time');
    assert.equal(await card.getAttribute('data-coach-branch'), kind);
    await card.getByRole('heading', {name: label, exact: true}).waitFor();
    await checkBranch(card, branch);
    await checkReply(card, reply);
    const preview = data.previews.find(p => sameMove(p.move, branch.move));
    assert(preview, 'selected branch is missing its server board');
    await checkPreviewBoard(report(page), game.players[0], branch, preview);
  }
  if (branches.length > 1) {
    await choice.press('Home');
    assert.equal(await card.getAttribute('data-coach-branch'), 'pick');
    assert(await choice.evaluate(el => document.activeElement === el), 'branch selection moved keyboard focus');
  }
  return data;
}

async function checkBranch(card, branch) {
  const text = (await card.innerText()).replace(/\s+/g, ' ');
  const {source, color, row} = branch.move;
  const from = source ? `factory ${source}` : 'center';
  const to = row ? `line ${row}` : 'floor';
  assert(text.includes(`${branch.taken} ${color} from ${from} → ${to}`), text);
  const points = branch.roundEnded ? branch.awarded : branch.ifScoredNow;
  assert(text.includes(`+${points.wall} wall · ${points.penalty ? `−${points.penalty} floor` : 'no floor penalty'}`), text);
  const scores = await card.locator('dl').evaluate(list =>
    Object.fromEntries([...list.querySelectorAll('dt')].map(dt => [dt.textContent.trim(), dt.nextElementSibling.textContent.trim()])));
  assert.equal(scores['Current score'], String(branch.scoreBefore));
  const horizon = branch.roundEnded ? (branch.gameEnded ? 'Final score' : 'Round-end score') : 'If scored now';
  assert.equal(scores[horizon], String(branch.roundEnded ? branch.scoreAfter : branch.scoreBefore + points.wall - points.penalty));
}

async function checkReply(card, reply) {
  const label = card.getByText('Possible bot reply', {exact: true});
  if (!reply) return assert.equal(await label.count(), 0);
  await label.waitFor();
  const {source, row, color} = reply.move;
  const from = source ? `factory ${source}` : 'center';
  const to = row ? `line ${row}` : 'floor';
  const text = (await card.innerText()).replace(/\s+/g, ' ');
  assert(text.includes(`Possible bot reply · ${reply.taken} ${color} from ${from} → ${to}`), text);
}

async function openCoach(page) {
  const trigger = practice(page);
  await trigger.focus();
  await page.keyboard.press('Enter');
  const panel = dialog(page);
  await panel.waitFor();
  assert(await panel.evaluate(element => element.matches(':modal')), 'the board should be inert while the coach is open');
  const heading = panel.getByRole('heading', {name: 'Practice with coach', exact: true});
  assert(await heading.evaluate(element => element === document.activeElement), 'opening should focus the coach heading');
  await page.keyboard.press('Tab');
  assert(await panel.evaluate(element => element.contains(document.activeElement)), 'Tab moved focus to the background board');
}

async function closeCoach(page, action = 'Back to game', keyboard = false) {
  const resuming = action === 'Back to draft';
  const expected = resuming ? '.own button[data-row]:enabled, .own [data-floor-only]' : '[data-live-coach] button[aria-haspopup="dialog"]';
  if (action === 'Escape') {
    await page.keyboard.press('Escape');
  } else {
    const back = dialog(page).getByRole('button', {name: action, exact: true});
    // The native close event is queued. Observe focus at the end of the actual
    // button activation so a late transfer cannot make the regression pass.
    const activation = resuming && await back.evaluateHandle((button, selector) => {
      const observation = {focused: false};
      window.addEventListener('click', event => {
        if (event.composedPath().includes(button)) observation.focused = document.activeElement?.matches(selector) === true;
      }, {once: true});
      return observation;
    }, expected);
    if (keyboard) {
      await back.focus();
      await page.keyboard.press('Enter');
    } else await back.click();
    if (activation) {
      const {focused} = await activation.jsonValue();
      await activation.dispose();
      assert(focused, 'Back to draft must focus a legal destination during activation');
    }
  }
  // A role locator no longer matches the moment a native dialog is hidden.
  // Wait for React to remove the sheet, then check the next painted frame too.
  await page.locator('dialog.live-coach-sheet').waitFor({state: 'detached'});
  const focus = await page.evaluate(async selector => {
    const first = document.activeElement;
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    return {matched: first?.matches(selector), stable: document.activeElement === first};
  }, expected);
  assert.deepEqual(focus, {matched: true, stable: true}, `${action} did not retain focus on its return target`);
}

async function boardGeometry(page) {
  return page.locator('.supply:not([aria-hidden="true"]) .plate, .supply:not([aria-hidden="true"]) .table-center, .boards .own')
    .evaluateAll(elements => elements.map(element => {
      const rect = element.getBoundingClientRect();
      return [rect.x + scrollX, rect.y + scrollY, rect.width, rect.height];
    }));
}

async function checkBoardGeometry(page, before, stage) {
  const current = await boardGeometry(page);
  assert.equal(current.length, 7, 'expected five factories, the center and the human board');
  assert(current.every((rect, index) => rect.every((value, field) => Math.abs(value - before[index][field]) <= 1)),
    `The board moved ${stage}: before=${JSON.stringify(before)} after=${JSON.stringify(current)}`);
}

async function desktopComparison(page, game, guess) {
  const previous = page.viewportSize();
  await page.setViewportSize({width: 1280, height: 900});
  await page.evaluate(() => window.scrollTo(0, 0));
  const geometry = await boardGeometry(page);
  await openCoach(page);
  await checkBoardGeometry(page, geometry, 'when Coach opened on desktop');
  await selectPrediction(page, guess);
  await reveal(page, game, guess);
  await checkBoardGeometry(page, geometry, 'when comparison appeared on desktop');
  const clearance = await dialog(page).evaluate(sheet => {
    const panel = sheet.getBoundingClientRect();
    const board = document.querySelector('.boards .own').getBoundingClientRect();
    return {sheetLeft: panel.left, boardRight: board.right, gap: panel.left - board.right};
  });
  assert(clearance.gap >= 0, 'the desktop comparison covered the human board: ' + JSON.stringify(clearance));
  if (process.env.AZUL_COACH_SCREENSHOTS) {
    await report(page).evaluate(result => {
      const scroller = result.closest('.live-coach-body');
      scroller.scrollTop += result.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
    });
    const output = process.env.AZUL_COACH_SCREENSHOTS;
    await writeFile(join(output, 'comparison-1280.json'), JSON.stringify(clearance, null, 2) + '\n');
    await page.screenshot({path: join(output, 'comparison-1280.png')});
  }
  await closeCoach(page);
  await checkBoardGeometry(page, geometry, 'after closing the desktop comparison');
  console.log(`1280px: the scored comparison cleared the human board by ${clearance.gap.toFixed(1)}px.`);
  await page.setViewportSize(previous);
}

async function measurePlacement(page, width) {
  await page.evaluate(() => window.scrollTo(0, 0));
  const position = await practice(page).evaluate(trigger => {
    const rect = element => {
      const {x, y, width, height} = element.getBoundingClientRect();
      return {x, y, width, height};
    };
    return {viewport: {width: innerWidth, height: innerHeight}, coach: rect(trigger),
      undo: rect(document.querySelector('.undo-draft')), supply: rect(document.querySelector('.supply'))};
  });
  const {coach, supply, viewport} = position;
  assert(coach.y >= 0 && coach.y + coach.height <= supply.y && coach.y + coach.height <= viewport.height,
    'the Coach trigger should be visible before the supply: ' + JSON.stringify(position));
  assert(coach.width >= 44 && coach.height >= 44, 'Coach should retain its mobile tap target');
  assert(await practice(page).evaluate(element => Boolean(element.closest('.game-heading'))));
  const output = process.env.AZUL_COACH_SCREENSHOTS;
  if (output) {
    await mkdir(output, {recursive: true});
    await writeFile(join(output, `placement-${width}.json`), JSON.stringify(position, null, 2) + '\n');
    await page.screenshot({path: join(output, `table-${width}.png`)});
  }
  console.log(`${width}px: Coach at y=${Math.round(coach.y)}, before supply at y=${Math.round(supply.y)}.`);
}

async function checkUndoState(page, reason) {
  const control = undo(page);
  assert.equal(await control.isDisabled(), Boolean(reason));
  const description = await control.getAttribute('aria-describedby');
  assert(description, 'Undo needs an accessible explanation of the current allowance');
  const rendered = await page.locator('[id="' + description + '"]').innerText();
  assert.match(rendered, reason || /undo a draft and reply once per round/i);
}

async function checkRestored(before, after, page, path) {
  const restored = await snapshot(page, path);
  assert(after.revision > before.room.game.revision);
  for (const key of ['round', 'turn', 'factories', 'center', 'markerInCenter', 'players', 'lastMove', 'matchId']) {
    assert.deepEqual(restored.room.game[key], before.room.game[key], `Undo failed to restore ${key}`);
  }
  assert.deepEqual(restored.history.events, before.history.events, 'Undo retained part of the human or automatic bot draft');
  await checkUndoState(page, /undo used.*next round/i);
}

async function checkNewRoundUndo(page, path) {
  let {game} = await json(await page.request.get(path));
  const round = game.round;
  // Advance this exact signed preset until the next round's first human turn.
  for (let turn = 0; game.round === round; turn++) {
    assert(turn < 25, 'the first round did not end');
    assert.equal(game.canUndo, false, 'the spent undo became available before scoring');
    const move = game.legalMoves.find(move => move.row > 0) ?? game.legalMoves[0];
    ({game} = await json(await page.request.post(path + '/moves', {data: {...move, revision: game.revision}})));
  }
  await page.reload();
  await page.locator(`.game-table[data-game-revision="${game.revision}"]`).waitFor();
  await checkUndoState(page, /one undo per round after you draft/i);
  assert.equal(game.canUndo, false);
  const opening = await snapshot(page, path);
  assert(opening.history.events.some(event => event.kind === 'scoring'));
  const move = game.legalMoves.find(move => move.row > 0);
  await page.locator(`.tile-group[data-source="${move.source}"][data-color="${move.color}"]`).first().click();
  const saved = page.waitForResponse(r => r.url().endsWith('/moves') && r.request().method() === 'POST');
  await page.locator(`.own button[data-row="${move.row}"]`).click();
  const after = await json(await saved);
  await page.locator(`[data-game-revision="${after.game.revision}"]`).waitFor();
  await checkUndoState(page);
  const undone = page.waitForResponse(r => r.url().endsWith('/undo') && r.request().method() === 'POST');
  await undo(page).click();
  const restored = await json(await undone);
  await page.locator(`[data-game-revision="${restored.game.revision}"]`).waitFor();
  await checkRestored(opening, restored.game, page, path);
  const next = restored.game;
  const beforePreview = await snapshot(page, path);
  const lineMoves = next.legalMoves.filter(move => move.row > 0);
  // Prefer a pair from line four for the same kind of example shown in the
  // player report. All positions, tile counts and scores come from this game.
  const count = m => (m.source ? next.factories[m.source - 1] : next.center).filter(t => t === m.color).length;
  const roomy = lineMoves.filter(m => m.row - next.players[0].lines[m.row - 1].count >= 2 && count(m) >= 2);
  const guess = roomy.find(m => m.row === 4 && m.color === 'black') ??
    roomy.find(m => m.row === 4) ?? roomy[0] ?? lineMoves[0];
  await openCoach(page);
  await selectPrediction(page, guess);
  const advice = await reveal(page, next, guess);
  await previewScreens(page, advice);
  await closeCoach(page, 'Escape');
  assert.deepEqual(await snapshot(page, path), beforePreview, 'inspecting branches changed the room or history');
  console.log('Undo stopped at scoring and restored the first human draft and bot reply from round ' + game.round + '.');
}

async function captureDialog(page, width) {
  const fits = await dialog(page).evaluate(element => {
    const {left, right, top, bottom} = element.getBoundingClientRect();
    return left >= 0 && right <= innerWidth && top >= 0 && bottom <= innerHeight &&
      element.scrollWidth <= element.clientWidth + 1;
  });
  assert(fits, 'the coach dialog clipped its controls or overflowed the viewport');
  if (process.env.AZUL_COACH_SCREENSHOTS) {
    await page.screenshot({path: join(process.env.AZUL_COACH_SCREENSHOTS, `coach-${width}.png`)});
  }
}

async function capture(page, width) {
  const card = report(page);
  const bounds = await card.evaluate(element => {
    const {left, right} = element.getBoundingClientRect();
    return {left, right, docWidth: document.documentElement.scrollWidth, overflow: element.scrollWidth - element.clientWidth};
  });
  assert.equal(bounds.docWidth, width, 'expanded coach widened the mobile page');
  assert(bounds.left >= -1 && bounds.right <= width + 1 && bounds.overflow <= 1, JSON.stringify(bounds));
  if (process.env.AZUL_COACH_SCREENSHOTS) {
    await mkdir(process.env.AZUL_COACH_SCREENSHOTS, {recursive: true});
    await card.evaluate(element => element.scrollIntoView({block: 'start'}));
    await page.screenshot({path: join(process.env.AZUL_COACH_SCREENSHOTS, `live-coach-${width}.png`)});
    await botResult(page).evaluate(element => element.scrollIntoView({block: 'center'}));
    await page.screenshot({path: join(process.env.AZUL_COACH_SCREENSHOTS, `live-opponent-${width}.png`)});
  }
}

async function undoDuringReveal(page, game) {
  const received = Promise.withResolvers();
  const release = Promise.withResolvers();
  const delivered = Promise.withResolvers();
  await page.route('**/api/labs/rooms/*/coach', async route => {
    try {
      const response = await route.fetch();
      const advice = await json(response);
      assert.equal(advice.revision, game.revision);
      received.resolve();
      await release.promise;
      await route.fulfill({response});
    } catch (error) {
      received.reject(error);
      throw error;
    } finally { delivered.resolve(); }
  }, {times: 1});
  try {
    await page.locator('[data-coach-reveal]').click();
    await received.promise;
    await closeCoach(page, 'Escape');
    const undone = page.waitForResponse(r => r.url().endsWith('/undo') && r.request().method() === 'POST');
    await page.getByRole('button', {name: 'Undo', exact: true}).click();
    const restored = await json(await undone);
    await page.locator(`[data-game-revision="${restored.game.revision}"]`).waitFor();
    release.resolve();
    await delivered.promise;
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    return restored.game;
  } finally { release.resolve(); }
}

export async function checkLiveCoach(page, startCoachingGame, width) {
  let calls = 0, botCalls = 0, moves = 0;
  page.on('request', request => {
    const path = new URL(request.url()).pathname;
    if (path.endsWith('/coach')) calls++;
    if (path.endsWith('/bot-pick')) botCalls++;
    if (path.endsWith('/moves')) moves++;
  });
  const level = 'beginner';
  const room = await startCoachingGame(page);
  const path = '/api/rooms/' + room.id;
  await practice(page).waitFor();
  assert.equal(await report(page).count(), 0);
  const initial = await snapshot(page, path);
  const game = initial.room.game;
  assert.equal(game.undoMode, 'once', 'Labs must enable one Undo per round by default');
  assert.equal(game.canUndo, false);
  await checkUndoState(page, /one undo per round after you draft/i);
  const originalViewport = page.viewportSize();
  if (width === 320) {
    for (const size of [{width: 667, height: 375}, {width: 1280, height: 900}]) {
      await page.setViewportSize(size);
      await measurePlacement(page, size.width);
      await openCoach(page);
      await captureDialog(page, size.width);
      await closeCoach(page, 'Escape');
    }
    await page.setViewportSize(originalViewport);
  }
  await measurePlacement(page, width);
  await openCoach(page);
  await captureDialog(page, width);

  assert.equal(await report(page).count(), 0);
  assert.equal(calls, 0, 'starting a match or opening practice requested a hint implicitly');
  assert.equal(botCalls, 0, 'the opponent was queried without an explicit reveal');
  const bot = await revealConfiguredBot(page, game, level);
  assert.equal(calls, 0, 'asking about the configured opponent revealed the coach');
  assert.equal(moves, 0, 'the opponent reveal submitted a draft');
  assert.equal(await report(page).count(), 0);
  assert.equal(await page.locator('[data-live-coach-agreement]').count(), 0);
  assert.deepEqual(await snapshot(page, path), initial, 'the opponent reveal changed the room or history');
  const direct = await reveal(page, game);
  assert.equal(direct.chatToken, undefined, 'the default deterministic coach issued a question receipt');
  assert.equal(await page.getByRole('button', {name: 'Ask about this move'}).count(), 0);
  assert.equal(calls, 1);
  assert.equal(botCalls, 1, 'revealing the coach also requested the opponent');
  const agreement = await checkAgreement(page, direct.pick.move, bot);
  assert(game.legalMoves.some(move => sameMove(move, direct.pick.move)), 'revealed pick is not legal');
  assert.equal(direct.prediction, undefined);
  assert.deepEqual(await snapshot(page, path), initial, 'direct reveal changed the game or recorded history');

  await closeCoach(page);
  if (width === 320) {
    await page.getByRole('button', {name: 'More', exact: true}).click();
    await page.getByRole('button', {name: 'Room settings', exact: true}).click();
    await page.getByRole('link', {name: 'Play without coaching'}).click();
    await page.locator('.game-table[data-turn="1"]').waitFor();
    assert.equal(await page.locator('[data-live-coach]').count(), 0, 'regular solo room exposed private coaching');
    assert.equal(await page.evaluate(() => !!window.Clerk), false);
    await page.goto('/room/' + room.slug + '?coach=1');
  }
  await page.reload();
  await practice(page).waitFor();
  assert.equal(await dialog(page).count(), 0);

  // Keep a different tile group selected on the real board while choosing a
  // full independent guess inside the coach. A normal placement should still work.
  const guess = game.legalMoves.find(move => move.row === 0 && !sameMove(move, direct.pick.move));
  const played = game.legalMoves.find(move => move.row > 0 && (move.source !== guess.source || move.color !== guess.color));
  assert(guess && played);
  const realTile = page.locator(`.tile-group[data-source="${played.source}"][data-color="${played.color}"]`).first();
  await realTile.click();
  const geometry = await boardGeometry(page);
  await openCoach(page);
  await checkBoardGeometry(page, geometry, 'while opening with a selected tile');
  await closeCoach(page, 'Escape');
  assert.equal(await realTile.getAttribute('aria-pressed'), 'true');
  await openCoach(page);
  await selectPrediction(page, guess);
  assert.equal(calls, 1, 'choosing a prediction revealed the coach pick');
  const compared = await reveal(page, game, guess);
  assert.deepEqual(compared.pick.move, direct.pick.move);
  assert.equal(botCalls, 1, 'submitting a prediction also requested the opponent');
  assert.equal(await botResult(page).count(), 0, 'reopening practice retained a prior opponent answer');
  const secondBot = await revealConfiguredBot(page, game, level);
  assert.deepEqual(secondBot, bot);
  await checkAgreement(page, compared.pick.move, secondBot);
  assert.equal(moves, 0);
  assert.equal(await realTile.getAttribute('aria-pressed'), 'true', 'practice overwrote a real board selection');
  assert.deepEqual(await snapshot(page, path), initial, 'comparing a prediction changed the room or history');
  await checkBoardGeometry(page, geometry, 'after comparing the selected draft');
  await capture(page, width);
  await closeCoach(page, 'Back to draft', width === 320);
  assert.equal(moves, 0, 'activating Back to draft must not submit the selected tiles');
  await checkBoardGeometry(page, geometry, 'when resuming the selected draft');
  assert.equal(await realTile.getAttribute('aria-pressed'), 'true', 'closing comparison cleared the pending real draft');

  const saved = page.waitForResponse(r => r.url().endsWith('/moves') && r.request().method() === 'POST');
  const destination = page.locator(`.own button[data-row="${played.row}"]`);
  if (width === 320) {
    assert(await destination.evaluate(element => element === document.activeElement), 'resuming should focus the first legal line');
    await page.keyboard.press('Enter');
  } else await destination.click();
  const after = await json(await saved);
  await page.locator(`[data-game-revision="${after.game.revision}"]`).waitFor();
  assert(after.game.revision > game.revision);
  assert.equal(await report(page).count(), 0, 'old report survived playing a draft');
  assert.equal(await botResult(page).count(), 0, 'opponent pick survived playing a draft');
  assert(after.game.canUndo);
  await checkUndoState(page);
  const playedPair = await snapshot(page, path);
  assert.deepEqual(playedPair.history.events.slice(initial.history.events.length).filter(e => e.kind === 'draft')
    .map(e => e.table.lastMove.seat), [1, 2], 'expected the human draft and Beginner reply');
  await openCoach(page);
  await revealConfiguredBot(page, after.game, level);
  const restored = await undoDuringReveal(page, after.game);
  assert(restored.revision > after.game.revision);
  assert.equal(await report(page).count(), 0, 'old report survived undo');
  assert.equal(await page.locator('[data-coach-board-preview]').count(), 0, 'a delayed response restored the previous board preview');
  assert.equal(await botResult(page).count(), 0, 'old opponent pick survived undo');
  await checkRestored(initial, restored, page, path);
  await openCoach(page);
  await selectPrediction(page, direct.pick.move);
  await reveal(page, restored, direct.pick.move);
  console.log(`${width}px: ${level} ${agreement} the coach. Independent reveals, predictions, normal move and undo verified against the local API`);

  await closeCoach(page);
  if (width === 320) {
    await desktopComparison(page, restored, guess);
    await checkNewRoundUndo(page, path);
    // The server commits automatic bot drafts before returning control. Hold
    // a bot-turn public frame in this browser to check its transitional UI.
    await page.route('**/api/rooms/*', async route => {
      const response = await route.fetch();
      const room = await response.json();
      room.game.turn = 2;
      room.game.legalMoves = [];
      await route.fulfill({response, json: room});
    });
    await page.reload();
    await page.locator('.game-table[data-turn="2"]').waitFor();
    assert.equal(await page.locator('[data-live-coach]').count(), 0, 'bot turn exposed human practice');
    await page.unroute('**/api/rooms/*');
  } else {
    // A second tab with the same seat may play while this one is in the coach.
    await openCoach(page);
    await reveal(page, restored);
    const next = await json(await page.request.post(path + '/moves', {
      data: {...restored.legalMoves.find(move => move.row > 0), revision: restored.revision},
    }));
    await page.locator(`[data-game-revision="${next.game.revision}"]`).waitFor();
    await dialog(page).waitFor({state: 'hidden'});
    assert.equal(await report(page).count(), 0, 'advice survived a draft made by the same seat in another tab');
  }
  return room;
}
