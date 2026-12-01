# Responsive render audit

This suite renders the same frontend build the server serves to players. It exercises real app entry points and controls against synthetic rooms on a loopback server. Each selected screen runs on every selected device in a fresh browser context. The fixture generator uses the Go game engine to produce legal games and replay histories. The audit requires no database, guest identity, or production credentials.

## Run locally

Use Go 1.26 or newer and Node 24 or newer. From the repository root, install the locked dependencies and browser engines once. Playwright's `--with-deps` option can require administrator access to install system packages on Linux.

```sh
npm ci --prefix web
npm ci --prefix qa/render
(cd qa/render && npx playwright install --with-deps chromium firefox webkit)
```

Run the full matrix, list its cells, or reproduce one cell. The runner prints its output path and returns a failing exit code for failed checks. Choose a fresh or empty directory when supplying `--out`.

```sh
./qa/render/check.sh
./qa/render/check.sh --list
./qa/render/check.sh --cell SCREEN_ID@DEVICE_ID --out ./qa/render/out/repro
```

Use `--screen`, `--device`, or `--browser` to select a subset; use `--jobs` to set concurrency. The wrapper rebuilds the frontend and regenerates the fixture file on every capture run. Use `./qa/render/check.sh --help` for the remaining options.

Build the frontend with `npm --prefix web run build` and run `node --test qa/render/*.test.mjs` for the regression suite. To run only the live keyboard checks, use `node --test qa/render/keyboard-play.test.mjs`. This test generates synthetic rooms and opens them on loopback in Chromium, Firefox and WebKit. Set `AZUL_KEYBOARD_ENGINES` to a comma-separated list to select browsers.

## Check coaching against a local game

Start the Go server with the built frontend and a migrated, disposable PostgreSQL database. These Chromium checks create local guest games. Set `AZUL_TEST_ORIGIN` if the server uses a port other than 8080. Set `CHROMIUM_EXECUTABLE` to use an installed Chromium binary and `AZUL_COACH_SCREENSHOTS` to save mobile screenshots.

```sh
node qa/render/replay-coach.mjs
node qa/render/live-coach.mjs
```

The replay check finishes a solo game through the API, opens its final scores, and compares the visible explanation with the Go response at 320px and 375px. It also checks delayed responses, connection loss, incomplete history and an experimental board. The live check starts a game from the lobby, chooses a prediction and independently reveals the coach’s and configured opponent’s picks. It verifies that the room and replay are unchanged, then plays and undoes a normal draft.

## Run in GitHub Actions

Open **Actions → Responsive render audit → Run workflow**. Select a ref containing the suite. Leave the cell input empty for the complete matrix or paste one `screen@device` pair from `--list`. GitHub enables the dispatch control after the workflow reaches the default branch.

To run a full audit of a specific commit before that control is available, a maintainer can deliberately push a unique tag under `qa/render-audit/`. The tag is recorded with the run. Ordinary branch pushes and pull requests do not start the screenshot workflow.

Download `render-audit-<run ID>-<attempt>` from the workflow summary. Artifacts are retained for 14 days. The upload step runs after a failed capture. Early startup failures retain the available dispatch and installation logs. The workflow has read-only repository permissions and runs independently of the pull-request CI.

## Review a run

Extract the artifact and open `screens/index.html` in a browser. For a local run, open `index.html` in its output directory. Select a screen and device to inspect its PNG, individual check results, fixture identity and rerun command. The standalone `overview.html` provides a smaller visual sample. Keep the directory structure when sharing the complete report.

The runner saves a per-cell JSON record and captures a PNG on failure whenever the browser can render one. A missing screenshot, startup error and incomplete cell are visible in the index. To reconstruct an index from interrupted output, run:

```sh
node qa/render/report.mjs PATH_TO_RUN_DIRECTORY
```

## Maintain coverage

- [Screen coverage](SCREENS.md) maps routes, game states and exclusions to the [maintained screen manifest](screens.mjs). Add a case here when adding an entry point, dialog, game state or materially different layout. Verify the state appears before taking its screenshot.
- [devices.mjs](devices.mjs) and [DEVICES.md](DEVICES.md) map hardware names to browser profiles, orientations and content viewports. Add a profile when a new size class appears.
- [Fixture generator](fixtures/README.md) documents stable synthetic games and the history used for replay and results. [mock-api.mjs](mock-api.mjs) serves fixture responses and supports local interactions.
- [geometry.mjs](geometry.mjs) checks the rendered geometry. Review warnings and screenshots alongside failures, especially on seven-color boards. Small decorative tiles and opponent miniatures serve different purposes from drafting controls.

The screenshot matrix is a point-in-time inspection of the listed screens. Separate integration tests cover PostgreSQL, multi-client behavior and network recovery. Physical finger accuracy, VoiceOver, native browser chrome, OS text settings and real-device performance need hardware checks. See the device notes for the exact screen and orientation assumptions.
