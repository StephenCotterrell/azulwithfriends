# Try private Labs locally

The Classic lobby offers a **Labs** link when Labs is enabled. Opening `/labs` starts an optional Clerk sign-in. Invited development users can start a Classic game against Beginner and ask for feedback on their own turns. The server checks the signed Clerk identity and the room’s guest seat on every coaching request. Guest rooms and invitations still open normally. For a local game without Clerk, use the [terminal coach](../README.md#play-with-private-coaching).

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

`AZUL_LABS_ORIGIN` is the exact address in the browser, including the port, without a trailing slash. For the Vite development server use its actual origin, usually `http://localhost:5173`. Use that same hostname throughout sign-in. `CLERK_ISSUER` is the development instance’s HTTPS Frontend API origin. Go reads these values at startup and gives the frontend its publishable key at runtime.

If you already have the My Games development server running, you can reuse that same local Clerk development application's publishable key, issuer and public verification key. Run this branch in a separate worktree and point it at its own local database. To use a second port, set both `PORT=8081` and `AZUL_LABS_ORIGIN=http://localhost:8081` and open `http://localhost:8081/labs`. The allowlist still needs your development user ID.

## Verify your account

1. Open the Classic lobby at your chosen origin and follow **Labs**. Use the sign-in control with your own development account. With the allowlist empty, the private request should return HTTP 403 after a successful sign-in.
2. In the same Clerk development application, open **Users**, select that account, and copy its immutable **User ID**. Stop the local Go server, update its allowlist and restart it in the same terminal.

```sh
export AZUL_LABS_USER_IDS='user_REPLACE_WITH_YOUR_DEVELOPMENT_USER_ID'
ALLOW_INSECURE_COOKIES=true go run ./cmd/server
```

3. Reload `/labs`. Select **Start coaching game** for a Classic match against Beginner with one undo per round. Open **Practice with coach** on your turn. Choose a tile group and destination, then select **Reveal coach’s pick**. The board should stay on the same turn until you make a normal draft. **What would this bot play?** shows what Beginner would choose from your seat. Use the room URL ending in `?coach=1` to return to private practice. In a finished game, open **Replay match**, step to one of your drafts and select **Explain this move**.
4. An unlisted signed-in development user should get HTTP 403 from the private API. A request without a valid session should get 401. Open an ordinary guest game in a new browser profile to verify it still plays without coaching. Opening the private room in a different guest profile also requires ownership of its seat.

The allowlist accepts comma-separated Clerk user IDs. Removing an ID and restarting Go denies that user’s next request. Session revocation at Clerk takes effect for a previously issued token when the short-lived token expires. To disable Labs entirely, unset `AZUL_LABS_ENABLED` and restart. If Clerk rotates the development instance’s signing key, replace the local PEM and restart Go.

## How it works

The React app loads Clerk when opening Labs or a private practice link. The SDK supplies a bearer token for each private API request. Go verifies its RS256 signature, issuer, token lifetime, session and authorized browser origin before matching the signed user ID against the server’s allowlist. Protected room endpoints under `/api/labs/rooms/` also require the existing guest seat cookie. Live requests must name the current match and revision. Replay explanations require a complete Classic solo history and a recorded human draft. The My Games branch uses the same Clerk verifier. Coaching needs no account history import or database migration. [Clerk React quickstart](https://clerk.com/docs/react/getting-started/quickstart) · [Clerk session claims](https://clerk.com/docs/guides/sessions/session-tokens)

## Before enabling hosted private coaching

This candidate accepts Clerk development keys for local verification. A hosted release needs reviewed support for the application's production Clerk instance, its matching verification key and exact HTTPS origin, and an explicit invite list of IDs from that instance. Verify the domain and Clerk session setup in the owner's environment. Exercise both an invited account with its room seat and an uninvited signed-in account on the intended origin before approving release. Keep Labs disabled until those checks pass.

## Run the offline browser check

Build the frontend and set `TEST_DATABASE_URL` to a disposable local PostgreSQL database, as under [Verify a change](../README.md#verify-a-change). Install Chromium for Playwright or set `CHROMIUM_EXECUTABLE` to an existing Chromium binary.

```sh
npm --prefix qa/render ci
AZUL_LABS_BROWSER_TEST=1 go test -v ./internal/httpapp -run '^TestPrivateLabsInBrowser$' -count=1
```

The check starts two local servers, generates a temporary test signing key and blocks off-origin browser requests. It plays a guest turn, checks admitted and denied sessions, reveals and compares live moves, plays and undoes a draft, and reviews a finished game in two narrow viewports. The test supplies the Clerk browser session. The production React adapter, Go authorization and PostgreSQL are real. Use the account walkthrough above to check a hosted Clerk sign-in.
