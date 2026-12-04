# My Games account claim

The claim service lives in `internal/database/my_games_claim.go`. It maps a verified provider issuer and subject to an Azul-generated account ID. The account ID owns each imported match, and one account can own a match only once. If two confirmed imports contain different seats of the same match, the first import keeps its seat.

`CountGuestHistoryForClaim` returns the number of completed games available from the current browser. The confirmation binds that count to the browser credential and the account verified by the server. A changed count, cookie or account requires a fresh confirmation. A successful claim copies the match links, stores a receipt, and consumes the guest credential in one transaction. The same account can retrieve the receipt on a retry while it still holds that credential. A different account cannot use it again.

The transfer covers games completed by the time the claim locks the guest record. A game still in progress can continue through its room-seat session. Its later completion does not append to the consumed history credential or follow the claim to an account. Guest history belongs to the browser profile until it is claimed. A player using a shared profile may want to confirm the displayed games before transferring them.

## Start the development review build

From an existing AzulWithFriends checkout, create a separate review worktree.

```sh
git fetch origin codex/azu-10-clerk-dev-test
git worktree add --detach ../azul-my-games-dev FETCH_HEAD
cd ../azul-my-games-dev
```

Start Docker and use the existing AzulWithFriends **Development** instance. Under **API keys**, use the development publishable key, its HTTPS Frontend API URL and the public JWT verification key. Save the public key as a PEM file outside the checkout. Use the account credentials only in the Clerk sign-in form. [Clerk JWT verification](https://clerk.com/docs/guides/sessions/manual-jwt-verification)

```sh
export AZUL_MY_GAMES_ACCOUNTS_ENABLED=true
export CLERK_PUBLISHABLE_KEY='pk_test_REPLACE_WITH_YOUR_DEVELOPMENT_PUBLISHABLE_KEY'
export CLERK_ISSUER='https://REPLACE_WITH_YOUR_DEVELOPMENT_FRONTEND_API_HOST'
export CLERK_JWT_KEY="$(cat /path/to/clerk-development-public.pem)"
docker compose -f compose.my-games-dev.yaml up --build -d
```

Open [http://localhost:4188](http://localhost:4188) in a fresh browser profile so the review cookies stay separate from the Labs profile. The review server stays up in the background and has its own database volume. Its HTTP port is available on your computer and its database is confined to the Compose network. For the previously tested Labs origin, set `AZUL_MY_GAMES_PORT=8080` before starting only when that port is free. Use the same `localhost` URL and port in each browser profile.

Open **My Games** to check that the account controls are visible. If the page shows only browser history, run `docker compose -f compose.my-games-dev.yaml logs app` and check the public configuration. When finished, `docker compose -f compose.my-games-dev.yaml down` stops the review server and preserves its database.

## Configure Clerk for My Games

The account option appears in **My Games** when the Go server has a complete account configuration. Build the frontend and run migrations with the schema owner connection. Migration 016 creates the account tables and migration 017 grants the application role access to account history and claims. Use the existing application role when running the server.

Set these values on a local review server using public configuration from the same Clerk instance.

| Variable | Value |
| --- | --- |
| `AZUL_MY_GAMES_ACCOUNTS_ENABLED` | `true` to enable the account routes |
| `AZUL_MY_GAMES_ORIGIN` | Exact browser origin, including the port and with no trailing slash |
| `CLERK_PUBLISHABLE_KEY` | Publishable key for that Clerk instance |
| `CLERK_ISSUER` | Exact HTTPS Frontend API origin of that Clerk instance |
| `CLERK_JWT_KEY` | The instance's RSA public verification key in PEM format |

An unset flag or invalid provider configuration leaves guest My Games available. A live publishable key requires an HTTPS browser origin. Use the configured origin throughout sign-in. The server verifies the Clerk bearer token signature, issuer, authorized origin, lifetime and session claims on every account request. The public key needs to be replaced and the server restarted if Clerk rotates it. An already-issued token remains usable until its short expiry. [Clerk JWT verification](https://clerk.com/docs/guides/sessions/manual-jwt-verification)

## Import and read account history

1. In a fresh browser profile, start and finish a disposable game against a computer from the lobby before signing in. Open **My Games** and verify the match appears in **Browser games**. Then choose **Create account** or **Sign in** in that same profile.
2. Review the number of games saved in this browser and explicitly confirm adding them to the account. If the count changes, review it again before confirming. Finish any games whose results you want to include before importing.
3. Sign in as the same user from a separate browser profile. **Account games** shows the imported match. Open its **Replay** and keep the URL for the next check.
4. In another profile, sign in with a different available development account. Check that its account history omits the imported match and that the copied replay URL reports that the replay is unavailable for that account.

The import covers completed matches already shown under **Browser games** in the original profile. Earlier matches for which My Games never stored browser ownership are absent from that list, even if an old room link still works. Guest history in a different browser profile needs its own import.

The browser keeps the consumed history credential for same-account retry. Starting a new guest game or requesting a rematch prepares a fresh browser credential. A human rematch uses each player's credential from their own offer or acceptance. New games continue to use the guest flow and can be imported explicitly after completion. Sign-out clears the account view while the room-seat cookie continues to serve its separate purpose.

## Verify locally

Use a disposable PostgreSQL database in `TEST_DATABASE_URL`, a built frontend, and Playwright Chromium.

```sh
go test -race ./internal/database -run 'TestGuestHistoryClaim|TestAccountMyGames'
npm --prefix web run build
npm --prefix qa/render ci
AZUL_MY_GAMES_ACCOUNT_BROWSER_TEST=1 go test ./internal/httpapp -run '^TestMyGamesAccountsInBrowser$' -count=1 -v
```

The browser check uses simulated Clerk sessions with test signing keys, the production React adapter, Go authorization and PostgreSQL. Hosted Clerk sign-in and account history on physical devices require a separate verification run.
