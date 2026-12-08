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

## How it works

The React app loads Clerk when opening Labs or a private practice link. The SDK supplies a bearer token for each private API request. Go verifies its RS256 signature, issuer, token lifetime, session and authorized browser origin before matching the signed user ID against the server’s allowlist. Protected room endpoints under `/api/labs/rooms/` also require the existing guest seat cookie. Live requests must name the current match and revision. Replay explanations require a complete Classic solo history and a recorded human draft. My Games and Labs use the same Clerk verifier and Clerk instance configuration. The account history and Labs flags are independent. Coaching needs no account history import or database migration. [Clerk React quickstart](https://clerk.com/docs/react/getting-started/quickstart) · [Clerk session claims](https://clerk.com/docs/guides/sessions/session-tokens)

## Owner-only production activation

The production pilot has its own switch and ships disabled. The local development switch and My Games accounts cannot enable the pilot. `GET /api/labs/config` responds with `{"enabled":false}` and `GET /api/labs` returns 404. Guest play, My Games, and ordinary replays have no Labs entry point.

1. After separate approval, verify Stephen's immutable `user_…` subject in the same production Clerk instance used by My Games. Use the existing production `CLERK_PUBLISHABLE_KEY`, `CLERK_ISSUER`, `CLERK_JWT_KEY`, and secure guest cookies. Keep the subject and any credentials out of tickets and chat.
2. Set `AZUL_LABS_ORIGIN=https://azulwithfriends.com`, set `AZUL_LABS_USER_IDS` to Stephen's single verified subject, and enable `AZUL_PRIVATE_COACH_ENABLED=true`. Restart the application instances with those settings. An empty allowlist admits nobody. More than one distinct production subject disables Labs.
3. Open `https://azulwithfriends.com/labs` directly. A signed-out request to `/api/labs` returns 401 and a verified uninvited account gets 403. On Stephen's account, choose **Start coaching game**, compare a tentative move with both suggestions and verify the revision stays the same until he drafts. Check **Explain this move** on his completed human draft. An unrelated guest seat, a listed room, multiplayer and other bot levels receive no coaching. Check that an ordinary guest sees no promotion and can still play and review a game.

To turn the pilot off, unset `AZUL_PRIVATE_COACH_ENABLED` or set it to `false`, restart the application instances, and recheck the disabled config and 404 on the private API.

## Ask about a revealed move

Questions are a separate, default-off feature. In an eligible practice game, reveal the coach’s pick and use **Preview move** to choose the pick, your prediction or an alternative. Read the miniature board and score, then open **Ask about this move** to ask a question such as “How many points would I score?” Switching previews clears the question and its answer. You can ask about another preview from the same reveal. Advancing the game or letting the reveal expire requires a fresh reveal.

Before dispatch, Go checks the invited account, guest seat, match, revision and that the selected move was offered in that reveal. Submitting sends OpenAI the normalized question and engine facts for the selected preview. The server accepts up to 320 characters of game vocabulary and rejects unrecognized words before reserving an attempt. The input omits account and room identifiers, hidden tiles, the full board and earlier questions. Facts occupy at most 4 KiB. The complete provider request is limited to 8 KiB, the output to 128 tokens and the provider timeout to 10 seconds. The request uses the default service tier with `store: false` and makes one attempt.

The model selects up to three fact IDs. Go validates them and displays the original engine statements, including whether scoring is immediate or hypothetical. An empty selection tells the player that the visible comparison cannot answer the question. Invalid output, a provider outage or an exhausted budget leaves the comparison available.

### Before enabling paid requests

1. Verify the intended API organization and dedicated coaching project. If using a ChatGPT subscription benefit, check eligibility, the linked API organization, the posted credit grant, remaining balance and expiry. Purchased credits can fund requests after promotional credits run out. [API credits for ChatGPT subscribers](https://developers.openai.com/api/docs/guides/chatgpt-api-credits)
2. Agree on an acceptable dollar amount and check the pinned model’s current rates. In **Project Settings → Limits → Spend → Edit spend limit**, select **Enforce a hard limit** and save. Review the organization limit and set a limit on the dedicated key as well. Alerts allow requests to continue. Even an enforced limit can overshoot while usage propagates. [OpenAI spend limits](https://developers.openai.com/api/docs/guides/spend-limits) · [GPT-5.4 mini pricing](https://developers.openai.com/api/docs/models/gpt-5.4-mini)
3. Check the organization’s purchased balance, payment settings and auto-recharge state. Leave auto-recharge off for a fixed-credit pilot. A recharge limit governs automatic purchases. Prepaid enforcement can lag and leave a negative balance. Keep questions disabled until the owner accepts these settings. [Prepaid API billing](https://help.openai.com/en/articles/8264644-setting-up-and-managing-prepaid-api-billing)

### Prepare the server

Questions require enabled private Labs with exactly one invited account. Set these **Go server runtime** variables only after the preflight. Keep the credential in a sealed service secret.

| Setting | Value |
| --- | --- |
| `AZUL_COACH_QUESTIONS_ENABLED` | Unset or `false` to keep questions off. Only the exact value `true` enables setup. |
| `OPENAI_API_KEY` | Dedicated restricted project key with permission for Responses. Keep it out of Vite variables, browser code, source control and logs. |
| `AZUL_COACH_QUESTIONS_MODEL` | `gpt-5.4-mini-2026-03-17` is the only accepted model. |
| `AZUL_COACH_QUESTIONS_BUDGET_FILE` | Absolute path to one existing private budget file on persistent storage. |

The single invited user and all running instances share **10 lifetime attempts, one in flight**. Use a trusted directory on a volume shared across releases with working file locks and `fsync`. A single replica can use its persistent volume. Multiple replicas must lock the same file. If that guarantee is unavailable, leave questions off. Each instance remembers its eight most recent reveals for 15 minutes. Use a single instance or route the owner’s requests to the same instance. After an instance restarts, reveal the move again.

An operator can initialize the budget once, as the service user, in an existing private directory on that volume. This example refuses to overwrite an existing regular file and creates the required mode `0600`. Substitute the mounted path.

```sh
(
  umask 077
  set -C
  printf 'azul-coach-budget-v1\n' > /mounted/private/coach-questions.budget
)
```

The app appends and syncs a reservation before dispatch. A dispatched question counts even if the provider rejects it or the player switches previews before the answer arrives. A crash, timeout or uncertain transport outcome leaves the last reservation outstanding and blocks more questions. Keep the ledger intact, disable questions and reconcile that attempt against provider usage before considering recovery. Reuse this same file across restarts and deployments. Recreating it in a startup script, restoring an old copy or baking a fresh copy into each image would reset the cap. To disable questions, unset their flag or set it to `false` and restart.

## Run the offline browser check

Build the frontend and set `TEST_DATABASE_URL` to a disposable local PostgreSQL database, as under [Verify a change](../README.md#verify-a-change). Install Chromium for Playwright or set `CHROMIUM_EXECUTABLE` to an existing Chromium binary.

```sh
npm --prefix qa/render ci
AZUL_LABS_BROWSER_TEST=1 go test -v ./internal/httpapp -run '^TestPrivateLabsInBrowser$' -count=1
```

The check starts loopback servers with Labs disabled, with deterministic coaching, and with questions enabled. It generates test Clerk sessions, blocks off-origin browser traffic and uses an in-process fake model with a temporary budget. No API key is needed. The browser plays a guest turn, compares live moves, undoes a draft, and reviews a finished game in two narrow viewports. At 375 px it asks about an alternative by keyboard and checks the answer against that preview. It switches choices and advances the game while answers are delayed, then checks that Undo and budget exhaustion leave the miniature board usable. To include the iPhone touch check, install Playwright WebKit and set `AZUL_LABS_WEBKIT_PREVIEW=1`. Use the account walkthrough above to check a hosted Clerk sign-in.
