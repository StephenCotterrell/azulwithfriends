# Render fixtures

From the repository root, run the generator with Go 1.26. Give it an absolute path in your render output directory.

```sh
go test ./qa/render/fixtures -run '^TestRenderFixtures$' -count=1 -args -output /tmp/azul-render/fixtures.json
```

Each entry in `variants` is a complete synthetic match keyed by its board size (`"4"`, `"5"`, `"6"`, or `"7"`). Schema version is `1`. The generator seeds the normal game constructor using Go’s test-only random source. Two deterministic bots drive the seats through the same legal draft and history recording code used by the server. Alex Rivera and Morgan Lee are fictional names for the two seats. The exported rooms and history use the server’s public response types.

| Key | Contents |
| --- | --- |
| `rooms.waiting` | Host alone with an open second seat. |
| `rooms.opening` | Both human seats occupied, before the first draft. |
| `soloOpenings` | The host’s first playable board and its recorded history for every supported difficulty. A bot that wins the first turn drafts from the seeded deal before the host sees the room. |
| `rooms.active` | The host can draft. The center marker and last factory both remain available. |
| `rooms.afterActive` | The actual next revision after committing `picks.active`. |
| `rooms.afterFloor` | An alternate next revision after sending the same group from the active board to the floor with `picks.floor`. Its full replay is `historyAfterFloor`. |
| `rooms.opponent` | The guest can draft while the host watches. |
| `rooms.pressure` | The host can take `picks.pressure` from the center. The marker and excess colored tiles go to the floor. |
| `rooms.final` | The finished game with totals, bonuses, and winners. |
| `history` | The complete match with chronological opening, draft, scoring, refill, and final events. |
| `landmarks` | Zero-based event indices for `pastDraft`, `scoring`, and `final`. The first two are from round two. |
| `explanation` | Classic only. The Go coach's result for the human center draft at `landmarks.explainedDraft`. |
| `liveAdvice` | Classic only. The public-board coach's direct reveal for `rooms.active`. |
| `picks.beginnerPreview` | Classic only. Beginner’s move from the human seat on the same active board. |

For the floor branch, serve `historyAfterFloor` directly. For the main match, serve the history prefix for the room on screen. The event count differs from the game revision because a round-ending draft records several events.

```js
const fixture = data.variants["7"];
const room = fixture.rooms.active;
const history = {
  ...fixture.history,
  revision: room.game.revision,
  events: fixture.history.events.slice(0, fixture.eventCounts.active),
};
```

The browser mocks can adapt the seat names, guest permissions, bot labels, and rematch offer to their scenario. Keep wall contents, legal moves, revisions, and history from the same fixture stage. The generator checks every stage against its recorded table. Running the command twice with the same Go version and engine produces identical JSON.
