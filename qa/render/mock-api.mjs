// Each case owns one in-memory guest and room. The public board and its history
// come from the Go fixture generator. No application API request reaches a server.
const copy = value => structuredClone(value);
export const sizeWords = {4: 'four', 5: 'five', 6: 'six', 7: 'seven'};
export const fixtureSlug = size => `amber-${sizeWords[size]}-tile-table`;
export const fixtureID = size => `a2100000-0000-4000-8000-00000000000${size}`;
const botSeat = level => ({number: 2, displayName: 'Azul Bot', isBot: true, botLevel: level});
const unavailable = 'Temporarily unavailable. Try again.';
const samePick = (a, b) => a && b && a.source === b.source && a.color === b.color && a.row === b.row;

export async function installMockApi(page, baseURL, screen, data) {
  const origin = new URL(baseURL);
  if (!['127.0.0.1', 'localhost', '[::1]'].includes(origin.hostname)) throw Error('Render fixtures require a loopback origin');
  const size = screen.variant;
  const family = data.variants[size];
  if (data.version !== 1 || !family?.soloOpenings) throw Error(`Regenerate the render fixtures for size ${size}`);
  const spec = screen.fixture;
  let stage = spec.stage || 'waiting';
  let room = copy(family.rooms[stage]);
  if (!room) throw Error(`Missing render fixture rooms.${stage} for size ${size}`);
  const guest = copy(family.rooms.opening.seats[1]);
  if (spec.seats === 'full') room.seats.push(guest);
  if (spec.bot) room.seats[1] = botSeat(spec.bot);
  if (spec.yourSeat !== undefined) room.yourSeat = spec.yourSeat;
  if (spec.rematch) room.humanRematch = copy(spec.rematch);
  let displayName = room.seats.find(seat => seat.number === room.yourSeat)?.displayName || '';
  let interrupted = false;
  let dropSoloReply;
  let closed = false;
  const errors = [];
  const requireState = (condition, message) => { if (!condition) throw Error(message); };
  const archives = spec.myGames ? [5, 4, 7].map((boardSize, index) => {
    const {rooms, history} = data.variants[boardSize];
    const {game, seats} = rooms.final;
    const botLevel = boardSize === 4 ? 'beginner' : undefined;
    const names = [seats[0].displayName, botLevel ? 'Azul Bot' : seats[1].displayName];
    return {
      match: {
        matchId: game.matchId,
        completedAt: `2025-01-${15 - index}T10:00:00Z`,
        opponentName: names[1],
        opponentType: botLevel ? 'bot' : 'human',
        botLevel,
        boardSize,
        result: game.winners.length === 2 ? 'tie' : game.winners[0] === 1 ? 'win' : 'loss',
        replayAvailable: true,
      },
      replay: {history, names},
    };
  }) : [];
  const recentRooms = spec.recentGames ? [
    {slug: room.slug, variant: 5, opponentName: family.rooms.active.seats[1].displayName,
      matchId: `${room.id}:2`, state: 'active', activityAt: '2025-01-16T10:00:00Z'},
    {slug: fixtureSlug(6), variant: 6, state: 'waiting', activityAt: '2025-01-14T12:00:00Z'},
  ] : [];
  function loadStage(next) {
    const previous = room;
    stage = next;
    room = copy(family.rooms[stage]);
    requireState(room, `Missing successor ${stage} for size ${size}`);
    room.seats = previous.seats;
    room.listed = previous.listed;
    room.yourSeat = previous.yourSeat;
  }
  function startGame() {
    loadStage('opening');
    const opponent = room.seats[1];
    if (opponent.isBot) room.game = copy(family.soloOpenings[opponent.botLevel].game);
  }
  function history() {
    if (stage === 'opening' && room.seats[1]?.isBot) return family.soloOpenings[room.seats[1].botLevel].history;
    if (stage === 'afterFloor') return family.historyAfterFloor;
    const count = family.eventCounts[stage];
    requireState(room.game && count > 0, 'History requested for a room without a match');
    let events = family.history.events.slice(0, count);
    if (spec.history === 'partial') {
      // Simulate a pre-history room from a real draft position. Subsequent
      // events are its genuine successors from the same generated match.
      const offset = events.findIndex(e => e.kind === 'draft');
      requireState(offset >= 0 && offset < events.length - 1, 'Partial history needs recorded drafts');
      events = [{kind: 'baseline', table: events[offset].table}, ...events.slice(offset + 1)];
    }
    return {matchId: room.game.matchId, revision: room.game.revision, complete: spec.history !== 'partial', events};
  }
  const json = (status, body) => ({status, json: body});
  function dispatch(method, url, body) {
    const path = url.pathname;
    if (method === 'GET' && path === '/api/labs/config' && screen.id === 'labs-disabled') return json(200, {enabled: false});
    if (method === 'GET' && path === '/api/lobby') {
      if (spec.lobby === 'error') return json(503, {error: unavailable});
      const rooms = spec.lobby === 'populated' ? [
        {slug: room.slug, hostName: room.seats[0].displayName, isHost: false},
        {slug: 'cobalt-quiet-garden-table', hostName: displayName, isHost: true},
      ] : [];
      return json(200, {rooms, ...(spec.resume && {resumeGame: 'sable-round-mosaic-table'})});
    }
    if (method === 'GET' && path === '/api/experimental/resume') {
      if (spec.resume === 'error') return json(503, {error: unavailable});
      return json(200, spec.resume ? {resumeGame: room.slug, resumeVariant: size} : {});
    }
    if (method === 'GET' && path === '/api/me') return json(200, {player: displayName ? {displayName} : null});
    if (method === 'GET' && path === '/api/turn-alerts/config') return json(200, {publicKey: ''});
    if (method === 'GET' && path === '/api/my-games/account/config') return json(200, {enabled: false});
    if (method === 'GET' && path === '/api/my-games/recent-rooms') return json(200, {rooms: recentRooms});
    if (method === 'GET' && path === '/api/my-games') {
      return json(200, {matches: archives.map(({match}) => match)});
    }
    const archivedReplay = /^\/api\/my-games\/([^/]+)\/replay$/.exec(path);
    if (method === 'GET' && archivedReplay && spec.myGames) {
      const archive = archives.find(({match}) => encodeURIComponent(match.matchId) === archivedReplay[1]);
      return archive ? json(200, archive.replay) : json(404, {error: 'Replay unavailable.'});
    }
    if (method === 'POST' && path === '/api/my-games/browser') return json(200, {ready: true});
    if (method === 'POST' && path === '/api/session/guest') return json(200, {player: {displayName}});
    if (method === 'POST' && path === '/api/session') {
      requireState(typeof body.displayName === 'string' && body.displayName.trim(), 'Expected a display name');
      displayName = body.displayName.trim();
      const seat = room.seats.find(x => x.number === room.yourSeat);
      if (seat) seat.displayName = displayName;
      return json(200, {player: {displayName}});
    }
    if (method === 'POST' && (path === '/api/rooms' || path === '/api/solo-games')) {
      requireState((body.variant ?? 5) === size, 'Wrong board size submitted from entry');
      if (path === '/api/solo-games') {
        requireState(typeof body.id === 'string' && body.id && Object.hasOwn(family.soloOpenings, body.level), 'Invalid solo attempt or bot level');
        if (spec.failedSoloLevel) {
          requireState(body.level === spec.failedSoloLevel, 'Retry must retain the selected difficulty');
          return json(503, {error: unavailable});
        }
        room.seats[1] = botSeat(body.level);
        startGame();
      } else {
        requireState(typeof body.listed === 'boolean' && (!body.listed || size === 5), 'Invalid room visibility');
        room.listed = body.listed;
      }
      return json(201, room);
    }
    const match = /^\/api\/rooms\/([^/]+)(?:\/(.+))?$/.exec(path);
    requireState(match && [room.id,room.slug].includes(match[1]), 'Unrecognized API route or room');
    const action = match[2];
    if (method === 'GET' && !action) {
      if (closed || spec.missing) return json(404, {error: 'Room not found'});
      if (interrupted || spec.roomError) return json(503, {error: unavailable});
      return json(200, room);
    }
    if (method === 'GET' && action === 'history') {
      if (spec.history === 'error') return json(503, {error: unavailable});
      return json(200, history());
    }
    requireState(method === 'POST' && !closed, 'Unexpected method or closed room');
    switch (action) {
      case 'join':
        requireState(!room.game && room.seats.length === 1 && room.yourSeat === 0, 'Expected an open guest seat');
        room.seats.push(copy(guest));
        room.yourSeat = 2;
        break;
      case 'listing':
        requireState(size === 5 && !room.game && room.yourSeat === 1, 'Listing requires a Classic host');
        room.listed = body.listed;
        break;
      case 'start':
        requireState(!room.game && room.yourSeat === 1 && room.seats.length === 2, 'Expected two ready seats');
        startGame();
        break;
      case 'bot':
        requireState(!room.game && room.yourSeat === 1, 'Bot setup requires waiting host');
        requireState(!room.seats[1] || room.seats[1].isBot, 'Bot setup requires an open or bot seat');
        if (body.enabled) {
          const level = body.level || room.seats[1]?.botLevel || (size === 5 ? 'competitive' : 'beginner');
          requireState(Object.hasOwn(family.soloOpenings, level), 'Invalid bot level for this waiting room');
          room.seats[1] = botSeat(level);
        } else room.seats.length = 1;
        break;
      case 'moves': {
        requireState(stage === 'active' && body.revision === room.game.revision, 'Wrong board or move revision');
        const next = samePick(body, family.picks.active) ? 'afterActive' : samePick(body, family.picks.floor) ? 'afterFloor' : null;
        requireState(next, 'Only the recorded pattern and floor branches are supported');
        loadStage(next);
        break;
      }
      case 'rematch-offer': {
        requireState(room.game?.finished && !room.seats[1].isBot, 'Expected a finished human match');
        const old = room.humanRematch;
        if (body.response === 'offer' && body.attempt === (old?.attempt || 0) + 1) {
          room.humanRematch = {attempt: body.attempt, offeredBy: room.yourSeat, status: 'offered'};
        } else if (body.response === 'decline' && old?.status === 'offered' && body.attempt === old.attempt) {
          old.status = 'declined';
        } else if (body.response === 'cancel' && old?.status === 'offered' && body.attempt === old.attempt) {
          old.status = 'cancelled';
        } else throw Error('Unexpected rematch response');
        break;
      }
      case 'close':
        requireState(room.yourSeat === 1 && room.seats[1]?.isBot, 'Closing requires a host with a bot');
        closed = true;
        return json(200, {closed: true});
      default: throw Error('Unmodeled room action');
    }
    return json(200, room);
  }
  await page.context().route('**/*', async route => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    if (url.origin !== origin.origin || (!/^\/api(?:\/|$)/.test(url.pathname) && method !== 'GET')) {
      errors.push(`Blocked ${method} ${url.origin}${url.pathname}`);
      return route.abort('blockedbyclient');
    }
    if (!/^\/api(?:\/|$)/.test(url.pathname)) return route.fallback();
    let reply;
    try {
      reply = dispatch(method, url, request.postDataJSON() || {});
    } catch (error) {
      const message = `${screen.id}: ${method} ${url.pathname} — ${error.message}`;
      errors.push(message);
      reply = json(501, {error: message});
    }
    if (dropSoloReply && url.pathname === '/api/solo-games' && reply.status === 201) {
      const release = dropSoloReply;
      dropSoloReply = undefined;
      await release;
      return route.abort('failed');
    }
    return route.fulfill({...reply, headers: {'cache-control': 'no-store'}});
  });
  return {
    interruptRoomReads() { interrupted = true; },
    dropNextSoloReply(release) { dropSoloReply = release; },
    assertClean() { if (errors.length) throw Error(errors.join('\n')); },
  };
}
