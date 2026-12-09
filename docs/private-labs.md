# Private coaching in Labs

The owner opens `/labs` directly and signs in with Clerk. From there, **Start coaching game** opens a private Classic match against Beginner. The server checks the signed Clerk identity and the room’s guest seat on every coaching request. Guest rooms and invitations still open normally. For a local game without Clerk, use the [terminal coach](../README.md#play-with-private-coaching).

## Connect the existing development application

1. Install the frontend dependencies, build the frontend and migrate the local database as described under [Run locally](../README.md#run-locally).
2. On your own computer, open the existing **AzulWithFriends** application in the Clerk Dashboard and select **Development**. Under **API keys**, find its publishable key, Frontend API URL and JWKS public key. Save the public key as a local PEM file. The app needs the public verification key only. [Clerk key and verification guide](https://clerk.com/docs/guides/sessions/manual-jwt-verification)
3. In the terminal that will run the Go server, set the following environment variables. Replace the quoted examples with values from that same development instance. Leave the user list empty for the first sign-in if you have not yet looked up your account.

```sh
export AZUL_LABS_ENABLED=true
export CLERK_PUBLISHABLE_KEY='pk_test_…'
export CLERK_ISSUER='https://YOUR-DEVELOPMENT-FRONTEND-API-HOST'
export CLERK_JWT_KEY="$(cat /path/to/dev-jwks-public.pem)"
export AZUL_LABS_ORIGIN='http://localhost:8080'
export AZUL_LABS_USER_IDS=''
ALLOW_INSECURE_COOKIES=true go run ./cmd/server
```

Development keys are accepted only on a loopback game origin, such as `http://localhost:4190`. Set `AZUL_LABS_ORIGIN` to the exact address in the browser, including the port, without a trailing slash. For the Vite development server use its actual origin, usually `http://localhost:5173`. Use that same hostname throughout sign-in. `CLERK_ISSUER` is the development instance’s HTTPS Frontend API origin. Go reads these values at startup and gives the frontend its publishable key at runtime.

If you already have the My Games development server running, you can reuse that same local Clerk development application's publishable key, issuer and public verification key. Run this branch in a separate worktree and point it at its own local database. To use a second port, set both `PORT=8081` and `AZUL_LABS_ORIGIN=http://localhost:8081` and open `http://localhost:8081/labs`. The allowlist still needs your development user ID.

## Verify your account

1. Open `/labs` directly at your chosen origin. Use the sign-in control with your own development account. With the allowlist empty, the private request should return HTTP 403 after a successful sign-in.
2. In the same Clerk development application, open **Users**, select that account, and copy its immutable **User ID**. Stop the local Go server, update its allowlist and restart it in the same terminal.

```sh
export AZUL_LABS_USER_IDS='user_REPLACE_WITH_YOUR_DEVELOPMENT_USER_ID'
ALLOW_INSECURE_COOKIES=true go run ./cmd/server
```

3. Reload `/labs` and select **Start coaching game**. On your turn in Classic against Beginner, open **Coach** beside **Undo**. Choose a tile group and destination, then select **Reveal coach’s pick**. Under **Preview move**, switch between the pick, your prediction and the available alternatives. The miniature board outlines newly placed tiles and shows the floor before scoring. The score beside **Current score** shows either a hypothetical total if the round scored now or the actual scoring outcome that draft would trigger. **What would this bot play?** shows what Beginner would choose from your seat. Return to the board and draft normally. You can undo that draft and its bot reply once per round, before scoring. The next round starts with a fresh allowance after your first draft. Save the room URL ending in `?coach=1` to resume. In a finished game, open **Replay match**, step to one of your drafts and select **Explain this move**.
4. An unlisted signed-in development user should get HTTP 403 from the private API. A request without a valid session should get 401. Open an ordinary guest game in a new browser profile to verify it still plays without coaching. Opening the private room in a different guest profile also requires ownership of its seat.

The allowlist accepts comma-separated Clerk user IDs. Removing an ID and restarting Go denies that user’s next request. Session revocation at Clerk takes effect for a previously issued token when the short-lived token expires. To disable Labs entirely, unset `AZUL_LABS_ENABLED` and restart. If Clerk rotates the development instance’s signing key, replace the local PEM and restart Go.

## Review a draft before playing it

Start a fresh coaching game in Labs. On your turn, switch on **Coach mode**, then select tiles and a destination normally. Your board and the remaining supply show the tentative placement before wall scoring. Coach explains one consequence of the draft and, when the engine finds one, a legal alternative. The saved board and replay still show the position before your draft.

**Try again** restores the position and keeps your round’s Undo available. **Keep move** submits the reviewed draft once. The computer then takes its normal turn. The original comparison coach is still available before you stage a move.

When the engine finds an additional lesson, choose **Why this move?** to see it for free alongside the comparison. The engine prefers a floor consequence, then a wall placement or scoring detail. If two yellow tiles fit on line 2 and only one fits on line 1, the lesson can show how the spill changes the floor deduction if the round scored now. Opening a lesson leaves the draft tentative.

### Try one OpenAI explanation locally

On a manually armed loopback development server, the invited owner can choose **Explain with AI** to have the model pick one of several engine-verified lessons. With a single eligible lesson or no armed request, **Why this move?** uses the local engine choice. Go supplies the legal moves, calculates the scores and writes each candidate lesson. An invalid or unavailable model selection leaves the base comparison and both move controls usable.

1. Use the development Labs setup above with one invited Clerk user, a disposable local PostgreSQL database, and a built frontend. Set `PORT=8080`, `AZUL_LABS_ORIGIN=http://127.0.0.1:8080` and `ALLOW_INSECURE_COOKIES=true` in the server’s environment. Give `DATABASE_URL` an explicit local address. For a disposable `azul_dev` database on Linux’s standard PostgreSQL socket, use `export DATABASE_URL='postgresql:///azul_dev?host=/var/run/postgresql'`. A numeric loopback address also works. The database needs the repository’s existing schema.
2. Before spending, check the dedicated project’s enforced hard limit, the organization’s remaining credit, and its auto-recharge setting. An alert alone allows requests to continue. Provider-side limit enforcement can lag. The app independently limits this command to one attempt. [OpenAI spend limits](https://developers.openai.com/api/docs/guides/spend-limits) · [Model and pricing](https://developers.openai.com/api/docs/models/gpt-5.4-mini)
3. Build the server first. In your own interactive terminal, supply the dedicated key to that process with 1Password. Replace the example secret reference with your own reference. [1Password CLI guide](https://developer.1password.com/docs/cli/secrets-environment-variables)

   ```sh
   go build -o ./bin/azul-server ./cmd/server
   OPENAI_API_KEY='op://VAULT/ITEM/FIELD' op run -- ./bin/azul-server coach-smoke
   ```

4. Confirm the fresh challenge printed in the terminal, visit `http://127.0.0.1:8080/labs`, stage a draft and select **Explain with AI**. The server reserves the attempt before contacting the pinned model, `gpt-5.4-mini-2026-03-17`. A cancellation, timeout or error after dispatch uses that attempt. You can keep or redo the move while the request is pending.

The request contains only the candidate lessons about the visible position. The model can return one of their IDs. The server checks that ID against the current draft before displaying the corresponding engine-authored sentence. The server caps the request at 8 KiB and output at 128 tokens, sets the Responses API’s `store` option to `false` and sends no tools. Another paid attempt requires a new interactive confirmation. Ordinary launches and unattended restarts do not arm the provider.

## Revisit a placement after the game

Start a fresh game from **Start coaching game** in Labs and play it to completion. On **Final scores**, Coach can show one of your drafts beside another legal destination for the same tiles. The comparison uses the board as it stood when you played. It distinguishes points awarded on the turn from what your lines and floor would score if the round ended there.

Choose **See this turn** to open your archived board before the draft. Advance one step to see the move you made. You can revisit the same result from **My Games**. A match with incomplete history or no provable placement improvement keeps its usual Final scores view.

The server records eligibility for that individual Labs start in the opening event and copies it into the archived replay JSON at completion. Older recordings, ordinary solo starts and subsequent ordinary rematches do not inherit it. The server checks the invited Clerk identity and ownership of the saved seat, then runs the game engine locally. A saved browser result uses the existing short-lived sign-in for this check. If it has expired, the scores and replay still open. Reopen Labs to sign in, or open the linked result from your signed-in My Games.

## How it works

The React app loads Clerk when opening Labs or a private practice link. Live coaching requests get a bearer token from the SDK. The Final scores tip sends the existing first-party session token to the same Go verifier without starting Clerk or refreshing the session. Go verifies its RS256 signature, issuer, token lifetime, session and authorized browser origin before matching the signed user ID against the server’s allowlist. Protected room endpoints under `/api/labs/rooms/` also require the existing guest seat cookie. Live requests must name the current match and revision. Replay explanations require a complete Classic solo history and a recorded human draft. My Games and Labs use the same Clerk verifier and Clerk instance configuration. The account history and Labs flags are independent. Coaching needs no account history import or database migration. [Clerk React quickstart](https://clerk.com/docs/react/getting-started/quickstart) · [Clerk session claims](https://clerk.com/docs/guides/sessions/session-tokens)

## Owner-only production activation

The production pilot has its own switch and ships disabled. The local development switch and My Games accounts cannot enable the pilot. `GET /api/labs/config` responds with `{"enabled":false}` and `GET /api/labs` returns 404. Guest play, My Games, and ordinary replays have no Labs entry point.

1. After separate approval, verify Stephen's immutable `user_…` subject in the same production Clerk instance used by My Games. Use the existing production `CLERK_PUBLISHABLE_KEY`, `CLERK_ISSUER`, `CLERK_JWT_KEY`, and secure guest cookies. Keep the subject and any credentials out of tickets and chat.
2. Set `AZUL_LABS_ORIGIN=https://azulwithfriends.com`, set `AZUL_LABS_USER_IDS` to Stephen's single verified subject, and enable `AZUL_PRIVATE_COACH_ENABLED=true`. Restart the application instances with those settings. An empty allowlist admits nobody. More than one distinct production subject disables Labs.
3. Open `https://azulwithfriends.com/labs` directly. A signed-out request to `/api/labs` returns 401 and a verified uninvited account gets 403. On Stephen's account, choose **Start coaching game**, compare a tentative move with both suggestions and verify the revision stays the same until he drafts. Check **Explain this move** on his completed human draft. An unrelated guest seat, a listed room, multiplayer and other bot levels receive no coaching. Check that an ordinary guest sees no promotion and can still play and review a game.

To turn the pilot off, unset `AZUL_PRIVATE_COACH_ENABLED` or set it to `false`, restart the application instances, and recheck the disabled config and 404 on the private API.

## Run the offline browser check

Build the frontend and set `TEST_DATABASE_URL` to a disposable local PostgreSQL database, as under [Verify a change](../README.md#verify-a-change). Install Chromium for Playwright or set `CHROMIUM_EXECUTABLE` to an existing Chromium binary.

```sh
npm --prefix qa/render ci
AZUL_LABS_BROWSER_TEST=1 go test -v ./internal/httpapp -run '^TestPrivateLabsInBrowser$' -count=1
```

The check starts local servers, generates a temporary signing key and blocks off-origin browser requests. In a fresh signed coaching game it stages a draft, compares the board and replay before and after **Try again**, then double-clicks **Keep move** and checks the recorded drafts. The desktop and 390px checks draft the same two yellow tiles from factory 5 and open **Why this move?** on the ordinary server. They verify the floor-cost comparison and zero explanation requests. A separate local fake exercises **Explain with AI**, including invalid and late replies. Other moves exercise a local-only lesson and a move with no additional lesson. The check also plays a guest turn, checks admitted and denied sessions, uses the original comparison coach and Undo, and reviews a finished game from its room and My Games. It checks the final tip’s replay position, focus return and layout on desktop and at 320px and 390px. The test supplies the Clerk browser session and exercises the production React adapter, Go authorization and PostgreSQL. Use the account walkthrough above to check a hosted Clerk sign-in.
