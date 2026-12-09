# Screens in the render matrix

The lobby includes the open player menu, its display-name editor, and its Home Screen app disclosure. The runner crosses every selected screen with every selected device, including portrait and landscape profiles where listed. Run `./qa/render/check.sh --list` for the exact cell IDs. The representative dark-theme screen is `match-dark`; all other screens use light mode. The browser starts each cell with fresh guest storage.

## Routes into a game

| Player entry | Screens and actions |
| --- | --- |
| `/` | Beginner starts directly on a fresh browser. The opponent picker covers all seven difficulties, keyboard dismissal, focus return, and the last choice selected. The Classic Undo disclosure checks the unclipped keyboard outline with options open and closed, mode selection, focus restoration, and separate Escape steps for its options and the opponent picker. The preference case browses without saving, starts and remembers a bot, and retries an interrupted start. The homepage also covers friend invite setup with and without a clock, display-name editing, and the public lobby entry, including joining, hosting and a read failure. |
| `/labs` | The default configuration displays the disabled state and a link back to the game. |
| `/learn` | Enter from the Classic lobby. The `learn-` cases cover the opening factory pick, the floor and wall scores for both patterns, a guided exchange with Beginner, and the independent draft and score. Full-game cases start Classic Beginner both from the opening shortcut and after practice, including a lost response and retry after double activation. |
| `/experimental` | Size picker, selected 7 × 7 rules, unfinished 7 × 7 game, and the difficulty-specific retry after an interrupted 6 × 6 Intermediate start. The preference case remembers a successful choice for its own size and falls back to Beginner for unavailable choices. Each board size has a private-create and solo-start case. |
| `/my-games` and `/my-games/:matchId/replay` | The Classic homepage menu covers a new browser, interrupted reads with retry, and the most recent active, waiting, and completed games. It checks keyboard and backdrop dismissal, focus restoration and read-only requests. The full history opens through View all games. Its replay case filters for 7 × 7 and opens a recorded match. |
| `/room/:slug` and `/experimental/room/:slug` | Private invite, visitor joining, host waiting, both seats ready, guest waiting, room full, bot setup, host start, manual invitation copy, unavailable room, interrupted connection, and the match/review screens below. |
| `/r/:id` | An old UUID invite opens the room and replaces the address with its canonical slug URL. Trailing-slash spellings share the same production route and layout. |

## Four sizes through play and review

The following 12 suffixes each have a `classic-`, `4x4-`, `6x6-`, and `7x7-` case. Classic is 5 × 5. For example, `7x7-factory-pick` is the seven-color board after selecting the last factory. Cases in a row below are separate screenshots.

| Suffix | Player action or visible state |
| --- | --- |
| `private-room`, `solo` | Create a link-only room through the entry controls, or reach an opening board against the selected bot. Classic and 4 × 4 start against Beginner. The 6 × 6 and 7 × 7 cases start once with the Beginner default, return to the entry page and start again with Intermediate. Each opening board must show the requested opponent. Both large private-room cases add Intermediate and remove it to return to the invite. The 6 × 6 case first changes the seated bot to Beginner. The separate 7 × 7 ready-room case changes a seated Beginner to Intermediate. |
| `your-turn`, `opponent-turn` | View a two-person game during a midgame round from the host's browser. These are separate real turn positions, including scores and the opponent's board. |
| `factory-pick`, `overflow` | Select an actual tile in the last factory and inspect the supply. In another position, select a center group that claims the marker, fills a legal pattern line and spills colored tiles. The overflow capture brings the destination into view. |
| `pattern-move`, `floor-move` | Submit the same source and color to a pattern line or the floor. The fixture returns the actual successor for that branch. Each case waits for the new revision before capture. |
| `history`, `snapshot` | Open the live history sheet. Inspect an earlier draft and choose the other player's recorded board. |
| `final`, `replay` | View final scores and the round chart. In the replay case, open the match, seek to the end and step back to the final round's scoring event. |

The `guest-solo-turn` case selects a legal tile group during an ordinary Classic game against Beginner. The `guest-solo-replay` case opens a completed game and inspects the host's recorded draft. Both check that private coaching controls are absent. The mock API reports unexpected coaching requests as failures.

Other screens exercise the table menu, help, editable room settings, solo leave confirmation, interrupted reads with moves paused, and dark mode. Review cases include empty history, partial history from a genuine baseline, failed history reads with a retry button, the opening replay with factory supply expanded, and the score chart's accessible data table. Finished-game cases include a solo result, a human sending an offer, the recipient's incoming dialog, and the declined state.

## Extent of the check

The multiplayer PR workflow also plays a timed private game through the lobby and Home Screen invitation flow on two mobile viewports. Its `mobile-chess-clock` artifact includes the configured rules, running clocks and timeout result. The test uses the built frontend, a local Go server and disposable PostgreSQL. [Chess clock browser test](chess-clock.mjs)

- Each cell uses an isolated browser context, a loopback static build and synthetic API responses. The fixture generator records legal matches with the current Go engine. Browser actions use the production controls. The router supports only the transitions required for the listed scenarios and reports unsupported requests as failures. New API calls or new interactive states need an explicit fixture and readiness assertion.
- This is a maintained rendering sample of reachable game positions. Board occupancy, display names, scores, winners, bot personalities, rematch responses and history lengths have many possible values. The matrix captures distinct layouts and the selected transitions. It does not enumerate every possible match, tie-break, name length, or transient loading/saving frame.
- Tests of concurrent clients, database persistence, matchmaking, and polling over a live network belong to the backend and browser integration suites. The render fixtures never create matches outside the browser context. All game visits are top-level. An embedded invite preview uses the same room layout with an Open room link and skips automatic seat claiming; iframe-host behavior is outside the device matrix. Successful clipboard writes, OS-level sharing UI, browser chrome, on-screen keyboards, screen reader output and live push/poll timing require separate checks. The manual invite fallback verifies that the URL becomes visible, focused and selected when clipboard access fails.
- Device dimensions and emulated settings are documented in [DEVICES.md](DEVICES.md). The matrix uses a single theme for each screen and a designated dark case. OS font scaling, zoom, additional languages, physical touch ergonomics and on-device performance need independent coverage.

See [screens.mjs](screens.mjs) for the maintained IDs and interactions, [mock-api.mjs](mock-api.mjs) for the per-cell API behavior and [fixtures/README.md](fixtures/README.md) for reproducible fixture data.
