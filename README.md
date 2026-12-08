# Azul with Friends

A two-player browser adaptation of Azul built with Go, React, TypeScript and PostgreSQL. Under **Play the computer**, select **Start game** to start a fresh private game. **Beginner** is selected on your first visit. Select the bot name to change difficulty. Your browser remembers the bot from your last successful start for each board size. Select **Invite a friend** for a private game, or use **Open a public game** in the lobby to list an open seat. Opening an invitation claims the open seat. Guests can also join directly from the lobby. Once both players are seated, the host selects **Start game**. You can play as a guest without signing in or choosing a display name. [Play Azul with Friends](https://azulwithfriends.com)

Private games between friends start untimed by default. To play on time, select **Use a chess clock** when creating the room. Each player starts with 10 minutes and earns 5 seconds per accepted draft. The host can choose 1–120 minutes and an increment of 0–60 seconds. Both players see these rules before starting. Running out of time loses the game even if you lead on points. A rematch starts both clocks afresh with the same rules.

The game uses the standard colored wall. The server randomly selects the first player. On your turn, select a color from one factory or the center, then choose a highlighted pattern line or the floor. The bot takes its turns automatically. Beneath the turn indicator, the last draft shows who moved, which tiles they took, and where they placed them. Both boards score automatically after each round. Completing a wall row triggers final scoring at the end of that round. [Publisher’s rulebook](https://cdn.svc.asmodee.net/production-nextmove/uploads/sites/4/2024/06/EN-Azul-Rules-Next-Move-web.pdf)

Choose **Learn to play** in the Classic lobby, or open `/learn` directly. Compare two places for the same yellow tiles, then choose **Practice with Beginner** to see how a computer opponent can take the tiles you leave in the center. Both lessons run in the browser. Choose **Play against Beginner** in the opening lesson or **Play a full game** after practice to start a fresh private Classic game against Beginner as a guest. The local setup below supports the entire path through the first computer reply.

After a bot match ends, choose **Rematch** on the final scores to start a fresh game in the same room with the same bot personality. Open **My Games** from the homepage to resume a recent game, or choose **View all games** for the full history.

Before starting a bot game, choose **Off** (the default), **Once per round**, or **Unlimited** under **Undo**. The setting applies to every round and carries into bot rematches. **Undo** restores the board to before your latest draft, including any bot reply. It can only rewind moves made in the current unscored round.

Open **More → Draft hints** to switch the pick and placement prompts on or off in this browser. Selected tiles, legal destinations, and overflow stay visible. If room updates are interrupted, **Retry now** reconnects immediately.

During a bot match or from its final scores, open **More**, choose **Leave game…**, then confirm **Leave and close room**. This removes the saved game, closes the invitation, and returns you to the lobby.

Your opponent’s live miniature board shows their pattern lines, wall, floor and score while you play. It stays beside the table on desktop and at the top of the screen as you scroll on mobile. When wall bonuses have been earned, the score in parentheses adds bonuses for completed rows, columns and color sets on the current wall. Pattern lines and floor penalties are scored at the end of the round. Final scores show both full-size boards.

Azul follows your device’s appearance until you choose a theme. Click the moon in the lobby or room header to switch to dark mode, or the sun to switch to light mode. Your browser remembers your choice, including when you switch during a game.

Rooms have a four-word name and an invitation at `https://azulwithfriends.com/room/<name>`. Link-only rooms are the default. The host can list or unlist an open seat. A public listing lasts one hour and disappears when the second player joins. The invitation continues to work after unlisting or expiry.

A private cookie remembers each player's seat on the original host in that browser for up to 30 days. Earlier UUID invitations still open the same room. If you started a game on the Railway hostname, use its original link to resume your seat there.

**My Games** uses a separate private browser cookie that lasts up to one year. It saves completed human and bot matches from newly assigned seats, with win, loss and tie totals, filters and private replays. The same browser can revisit a saved match after a rematch or after closing a bot room. Anyone using the same browser profile can see its games. Clearing the history cookie, letting it expire or switching browsers can cut off access. Start a new room after losing the cookie to save future games. Earlier matches without recorded ownership cannot be recovered.

When account sign-in is configured, sign in from **My Games** to automatically add this browser's completed matches to your account. Those matches and their private replays follow your account to another browser. [My Games account setup and verification](docs/my-games-account-claim.md)

Go validates each draft against the current turn and board revision, then commits it to PostgreSQL under a room lock. The saved position includes the bag and shuffle state so a restart can resume mid-round. The browser receives the visible boards, offers, and legal moves.

In a waiting room, the host can choose a difficulty and add a computer to the open seat. **First-timer** looks for a line it can finish. **Beginner** tries to place larger groups. **Intermediate** evaluates its own projected score and unfinished lines. **Competitive** also considers the opponent’s strongest immediate reply and plays like the original bot. **Tactical**, **Advanced**, and **Master** search progressively further through the visible drafts, with Master able to play out the rest of a round when its search budget allows. All seven use the public table. The personalities and setup flow are adapted from [Dom Wilson’s Tiles](https://domwil.co.uk/games/tiles/). The deeper searches use the iterative deepening and alpha-beta pruning described in [his AI write-up](https://domwil.co.uk/posts/azul-ai/).

Install Azul from Safari to play from the iPhone Home Screen. Seated guests can opt in to turn alerts when the server enables Web Push. [Installation, turn alerts and staging checklist](docs/turn-alerts.md)

## Experimental boards

Classic uses five colors. To try a different size, open **Experimental boards** from the lobby, or visit `/experimental`. Choose a size, then invite a friend or play the computer. Beginner is the default. On 6 × 6 and 7 × 7 you can also choose **Intermediate**, which weighs projected points and unfinished lines. A solo rematch keeps your chosen opponent. An invitation, saved game, replay and rematch all use the original room’s size. Experimental rooms are link-only.

| Board | Colors | Tiles in bag at setup | Factories | Tiles in a full deal |
| --- | --- | ---: | ---: | ---: |
| 4 × 4 | Blue, yellow, red, black | 80 | 4 | 16 |
| 6 × 6 | Classic’s five plus green | 120 | 6 | 24 |
| 7 × 7 | Classic’s five plus green and purple | 140 | 7 | 28 |

Each color starts with 20 tiles. Each factory receives up to four, with discarded tiles returned to the bag and shuffled when needed. On an N-color board, pattern lines hold one through N tiles. Each successive wall row shifts the colors one place to the right. The usual adjacency scoring, first-player marker, and seven floor penalties apply. The round in which either player completes a horizontal wall row ends the game. Each full row earns 2 bonus points, each full column 7 and all N wall tiles of one color 10. Ties go to the player with more complete horizontal rows, then to a shared win.

## Run locally

Use Go 1.26 or later, Node 24 or later, and a local PostgreSQL server. These commands assume your OS user can create and connect to a local database. Run them from the repository root.

```sh
createdb azul_dev
export DATABASE_URL=postgresql:///azul_dev
export DATABASE_URL_UNPOOLED="$DATABASE_URL"
go run ./cmd/server migrate
npm --prefix web ci
npm --prefix web run build
ALLOW_INSECURE_COOKIES=true go run ./cmd/server
```

Open `http://localhost:8080`. For frontend development, leave Go running and run `npm --prefix web run dev` in a second terminal. Vite forwards `/api` requests to Go. Set `ALLOW_INSECURE_COOKIES=true` only for local HTTP development.

The Classic lobby and room links support guest play with the default settings.

## Play with private coaching

**Play offline in a terminal.** From the repository root with Go 1.26 or later installed, run:

```sh
go run ./cmd/coach play
```

You play Classic against Beginner on your own computer. Enter a tentative draft, type `reveal` to see the coach’s pick, then `commit` when you want to play your selection. You can also reveal before picking. The terminal game runs without a database, account or API key. Each launch starts a new match.

**Play in the browser.** Set up private Labs with the existing Clerk development application, sign in at `http://localhost:8080/labs` and choose **Start coaching game** for a game against Beginner with one undo per round. Bookmark the resulting room URL to resume practice in the same browser. [Local setup and access checks](docs/private-labs.md)

On your turn, open **Coach** beside **Undo**. Choose a tile group and destination to predict a draft, or go straight to **Reveal coach’s pick**. Return to the board to play. Each round gives you one Undo for your most recent draft and the bot’s reply. It becomes available after your first draft of the round and expires when the round scores.

The coach uses the Competitive bot's search on the visible board. It considers your draft and up to one opponent reply, even when you're playing against Beginner. Its score breakdown covers your draft alone. If the draft empties the table, round scoring follows immediately. If tiles remain, “if scored now” shows what the filled lines and current floor would be worth. Later choices can change the result.

Choose **What would this bot play?** to see what your current opponent’s difficulty would choose **from your seat**. You can reveal either suggestion first. Revealing both lets you see whether the two policies chose the same move.

At the end of the private Beginner game, choose **Replay match** on the final scores. Step forward to one of your drafts, then choose **Explain this move** to compare it with up to two legal alternatives from that position. Explanations use the same local Go game engine and require a complete replay.

## Analyze a saved draft

With Go 1.26 or later, review a recorded draft by the human in seat 1. The command works offline.

```sh
go run ./cmd/coach
go run ./cmd/coach cmd/coach/testdata/earlier-turn.json
go run ./cmd/coach cmd/coach/testdata/final-scoring.json
```

The default example starts at 9 points. Putting five white tiles on line 4 earns 14 wall points and costs 2 on the floor, finishing the round at 21. Line 5 fits all five, earns the same wall points and costs 1 on the floor, finishing at 22. Sending the tiles straight to the floor finishes at 10. All three example boards come from reproducible synthetic games played from the initial deal against Beginner.

The coach compares the played move with up to two other legal moves. Its horizon is **one human draft, including any round scoring or final bonuses it triggers**. An earlier draft can change the board while awarding zero points. For that case the report also scores a copy of the current board as if the round closed immediately. The next player's choice, the eventual round total and the match outcome can still change. Row, column and color bonus projections become awarded points only when a round actually ends the match.

For your own position, pass a JSON file with the public pre-draft `table` and the move in `actual`, using [the default fixture](cmd/coach/testdata/round-end.json) as an example. Source 0 means center and row 0 means floor. To use a Classic solo room's saved history JSON, select the zero-based event index of a seat-one `draft`. A replay stores the board **after** each event, so use the table from the preceding event and the move from the selected event. For example, with `jq` installed and `i` set to the desired draft index:

```sh
jq -e --argjson i "$i" '
  select($i > 0 and .events[$i].kind == "draft" and .events[$i].table.lastMove.seat == 1)
  | {table: .events[$i - 1].table, actual: .events[$i].table.lastMove}
' history.json | go run ./cmd/coach -
```

## Styling new components

Use the CSS variables in [the shared palette](web/src/theme.css) for surfaces, text, borders and interactive states. Components inherit the active color scheme, so a panel uses the same rule in either theme.

```css
.score-card {
  background: var(--surface);
  color: var(--text);
  border: 1px solid var(--border);
}
```

If a component needs a new color role, name it for its purpose and define its light and dark values together with `light-dark()` in the palette. [The table palette](web/src/table-theme.css) holds colors specific to game materials and board states, with [shared ceramic styles](web/src/ceramic.css) and [tile motifs](web/src/Ceramic.tsx) used by both the board and the lobby. Check new components in both themes, including keyboard focus, selection and disabled states where applicable.

## Verify a change

```sh
createdb azul_test
TEST_DATABASE_URL=postgresql:///azul_test go test -race ./...
go vet ./...
npm --prefix web run build
```

Use a dedicated test database. The PostgreSQL integration test creates a temporary schema. The CI workflow also builds the production Docker image, runs its migration command and checks its HTTP endpoints.

For screenshots of the production frontend across phone, tablet and desktop sizes, run the [responsive render audit](qa/render/README.md). It uses synthetic games and can also be started manually in GitHub Actions.

## Deploy

The production service is defined in `.railway/railway.ts`. After linking the Railway CLI to the existing project, run `npm ci` at the repository root and `railway config plan --environment production` to review configuration changes. Apply the reviewed configuration with `railway config apply --environment production`. GitHub pushes to `master` deploy application code.

Railway builds the Go binary and frontend together from the Dockerfile. Its pre-deploy step runs `/app/server migrate`. The server checks the schema at startup. The `/healthz` route checks the running process without waking the database on each probe.

| Setting | Purpose |
| --- | --- |
| `DATABASE_URL` | Pooled Neon connection for application queries, using the application role |
| `DATABASE_URL_UNPOOLED` | Direct Neon connection for the role that owns the schema and runs migrations |
| `PORT` | Listen port, default `8080` |
| `WEB_DIST_DIR` | Compiled frontend directory, default `web/dist` |

Store credentials in Railway service variables. Use the development Neon branch for remote development and the production branch for the deployed app. Keep production cookies secure. To check a release, create a room, join from a private window, start a game, draft in each window, and reload both. Confirm that each returns to its own seat with the same board and scores.
