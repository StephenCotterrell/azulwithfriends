# My Games account claim

Signing in from **My Games** automatically adds the eligible history saved in that browser to the signed-in account. The claim service in `internal/database/my_games_claim.go` maps the verified provider issuer and subject to an Azul-generated account ID. One account can own a match only once. If two imports contain different seats of the same match, the first import keeps its seat.

`CountGuestHistoryForClaim` returns the number of completed games available from the current browser. The claim proof binds that count to the browser credential and the account verified by the server. The client refreshes the proof if the count or browser credential changes. A successful claim copies the match links, stores a receipt, and consumes the guest credential in one transaction. Exact retries return the same receipt to the same verified account. A linked match stays with its account when another user signs in on that browser.

The reported count covers completed games at the time of the claim. Seats already assigned to this browser for unfinished matches also follow the destination account when those matches finish. A browser with only unfinished games keeps its guest history credential, and the completed games become eligible the next time My Games checks while signed in.

## Start the development review build

From an existing AzulWithFriends checkout, create a separate review worktree.

```sh
git fetch origin codex/azu-10-my-games-history-first
git worktree add --detach ../azul-my-games-history-first FETCH_HEAD
cd ../azul-my-games-history-first
```

Start Docker and use the existing AzulWithFriends **Development** instance. Under **API keys**, use the development publishable key, its HTTPS Frontend API URL and the public JWT verification key. Save the public key as a PEM file outside the checkout. Use the account credentials only in the Clerk sign-in form. [Clerk JWT verification](https://clerk.com/docs/guides/sessions/manual-jwt-verification)

```sh
export AZUL_MY_GAMES_ACCOUNTS_ENABLED=true
export CLERK_PUBLISHABLE_KEY='pk_test_REPLACE_WITH_YOUR_DEVELOPMENT_PUBLISHABLE_KEY'
export CLERK_ISSUER='https://REPLACE_WITH_YOUR_DEVELOPMENT_FRONTEND_API_HOST'
export CLERK_JWT_KEY="$(cat /path/to/clerk-development-public.pem)"
export AZUL_MY_GAMES_PORT=4189
docker compose -p azul-my-games-auto-link -f compose.my-games-dev.yaml up --build -d
```

Open [http://localhost:4189](http://localhost:4189) in a fresh browser profile so the review cookies stay separate from the existing review and Labs profiles. This Compose project uses a separate image and database volume. Use the same `localhost` URL and port in each browser profile during the test.

Open **My Games** and look below the browser history for **Sign in** and **Create account**. If the prompt is missing, run `docker compose -p azul-my-games-auto-link -f compose.my-games-dev.yaml logs app` and check the public configuration. When finished, `docker compose -p azul-my-games-auto-link -f compose.my-games-dev.yaml down` stops the review server and preserves its database.

### Refresh an existing review on port 4189

Use the new worktree and the same Clerk configuration and Compose project as the existing review. Running `docker compose -p azul-my-games-auto-link -f compose.my-games-dev.yaml up --build -d` again rebuilds the app while reusing its named history volume. Keep using the same browser profile and `http://localhost:4189` to see your existing browser games.

## Configure Clerk for My Games

The account option appears in **My Games** when the Go server has a complete account configuration. Build the frontend and run migrations with the schema owner connection. Migration 016 creates the account tables, 017 grants account access to the application role, and 018 records unfinished match ownership during automatic linking. Migration 019 grants access to the new seat column for application roles that still use column-specific grants. Use the existing application role when running the server.

Set these values on a local review server using public configuration from the same Clerk instance.

| Variable | Value |
| --- | --- |
| `AZUL_MY_GAMES_ACCOUNTS_ENABLED` | `true` to enable the account routes |
| `AZUL_MY_GAMES_ORIGIN` | Exact browser origin, including the port and with no trailing slash |
| `CLERK_PUBLISHABLE_KEY` | Publishable key for that Clerk instance |
| `CLERK_ISSUER` | Exact HTTPS Frontend API origin of that Clerk instance |
| `CLERK_JWT_KEY` | The instance's RSA public verification key in PEM format |

An unset flag or invalid provider configuration leaves guest My Games available. A live publishable key requires an HTTPS browser origin. Use the configured origin throughout sign-in. The server verifies the Clerk bearer token signature, issuer, authorized origin, lifetime and session claims on every account request. The public key needs to be replaced and the server restarted if Clerk rotates it. An already-issued token remains usable until its short expiry. [Clerk JWT verification](https://clerk.com/docs/guides/sessions/manual-jwt-verification)

### Stage the production rollout

Keep `DATABASE_URL` on the pooled application role and `DATABASE_URL_UNPOOLED` on the direct schema-owner connection to the same production database. Railway runs `/app/server migrate` before starting the new service revision. Migrations run in one transaction with a two-second wait per lock acquisition and an eight-second application deadline. If a busy transaction blocks the migration, the pre-deploy command fails and its pending changes roll back. Retry in a quieter window after checking for the blocker.

Start with `AZUL_MY_GAMES_ACCOUNTS_ENABLED=false` or unset and leave `ALLOW_INSECURE_COOKIES` unset. Check that the new revision starts as the application role, that existing room links still resume, and that new guest solo and multiplayer matches can finish, rematch, and open their replays. Check that My Games has no account prompt. Let the previous writer revision drain before enabling accounts.

For the account rollout, verify the Production Clerk domain and certificates first. Set `AZUL_MY_GAMES_ORIGIN=https://azulwithfriends.com`, use the Production `pk_live_…` as `CLERK_PUBLISHABLE_KEY`, and use that same instance's exact HTTPS Frontend API origin and RSA public verification PEM as `CLERK_ISSUER` and `CLERK_JWT_KEY`. Serve or redirect account traffic to the canonical origin. After enabling the flag, use a disposable match to verify sign-in, automatic linking, and a replay in a second browser profile. [Clerk production deployment](https://clerk.com/docs/guides/development/deployment/production) · [Railway pre-deploy command](https://docs.railway.com/deployments/pre-deploy-command)

For an account rollout rollback, set the flag to `false` on the same migration-aware revision. Leave the migrations and account data in place. The current writer can still finish matches already assigned to an account. Keep it active while any of those matches remain in flight.

## Import and read account history

1. In a fresh browser profile, open **My Games** from the lobby. The empty history offers a link to play. Finish a disposable game against a computer and return to **My Games** to see its result and replay. To save those games to an account, choose **Create account** or **Sign in** in the same profile from the prompt below the history.
2. Sign-in adds this browser's completed games automatically. My Games switches to account history and shows how many games were added. If you already had another match in progress, finish it and check that it also appears under the same account.
3. Sign in as the same user from a separate browser profile. My Games shows the linked match. Open its **Replay** and keep the URL for the next check.
4. In another profile, sign in with a different available development account. Check that its account history omits the imported match and that the copied replay URL reports that the replay is unavailable for that account.

The import covers completed matches already shown in My Games while signed out in the original profile. Earlier matches for which My Games never stored browser ownership are absent from that list, even if an old room link still works. Guest history in a different browser profile links when you sign in there.

The browser keeps the consumed history credential for same-account retry until new play needs a fresh one. Newly started games and rematches continue to use the guest flow and are eligible for automatic linking when My Games checks while signed in. Sign-out clears the account view while the room-seat cookie continues to serve its separate purpose.

## Free Coach practice for accounts

With practice enabled, **My Games** offers a signed-in player **Start practice game**. This opens a Classic game against Beginner with **Coach mode** on. Draft normally to see a tentative placement. **Why this move?** shows another engine-verified lesson when one is available. **Try again** discards the preview. **Keep move** commits the draft and lets Beginner play. **Undo** is available once per round under the usual bot-game rules. Switching Coach off allows normal drafts in the same practice game.

**Resume practice** reopens the latest unfinished practice on its original browser. The link and all game actions require the signed-in creator and that browser’s separate practice seat cookie. When the match finishes, its scores and ordinary replay are saved directly to the creator’s My Games account and can be read from another signed-in browser. Closing an unfinished practice ends it.

The server computes each free lesson with the game engine. A separately enabled invitation allows up to two verified accounts to ask a paid follow-up. Private Labs keeps its own invitation check. [Paid practice questions and operator checklist](practice-questions.md)

### Rollout and rollback

1. Use an application revision containing the account practice routes with `AZUL_ACCOUNT_PRACTICE_ENABLED` unset or `false`. Let older application instances drain before starting practice games.
2. Confirm that My Games sign-in already works on its configured origin. Enable `AZUL_ACCOUNT_PRACTICE_ENABLED=true` on that revision and restart the service. The practice flag requires the existing My Games Clerk configuration. This slice uses the existing database schema.
3. Sign in, open **My Games**, and start a practice. Stage a draft, try again, then keep it. Return to **My Games** and resume. In a different account, open the same practice URL and confirm that the board stays private.
4. To pause the beta, set the practice flag to `false` on the same revision and restart. Active practice rooms become inaccessible until the flag is enabled again. Completed results and ordinary replays stay in their owner's signed-in My Games history.

## Verify locally

Use a disposable PostgreSQL database in `TEST_DATABASE_URL`, a built frontend, and Playwright Chromium.

```sh
go test -race ./internal/database -run 'TestGuestHistoryClaim|TestAccountMyGames|TestMyGames|TestInFlight'
npm --prefix web run build
npm --prefix qa/render ci
AZUL_MY_GAMES_ACCOUNT_BROWSER_TEST=1 go test ./internal/httpapp -run '^TestMyGamesAccountsInBrowser$' -count=1 -v
```

The browser check uses simulated Clerk sessions with test signing keys, the production React adapter, Go authorization and PostgreSQL. Hosted Clerk sign-in and account history on physical devices require a separate verification run.
