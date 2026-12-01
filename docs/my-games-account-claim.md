# My Games account claim

The claim service lives in `internal/database/my_games_claim.go`. It maps a verified provider issuer and subject to an Azul-generated account ID. The account ID owns each imported match, and one account can own a match only once. If two confirmed imports contain different seats of the same match, the first import keeps its seat.

`CountGuestHistoryForClaim` returns the number of completed games available from the current browser. The confirmation binds that count to the browser credential and the account verified by the server. A changed count, cookie or account requires a fresh confirmation. A successful claim copies the match links, stores a receipt, and consumes the guest credential in one transaction. The same account can retrieve the receipt on a retry while it still holds that credential. A different account cannot use it again.

The transfer covers games completed by the time the claim locks the guest record. A game still in progress can continue through its room-seat session. Its later completion does not append to the consumed history credential or follow the claim to an account. Guest history belongs to the browser profile until it is claimed. A player using a shared profile may want to confirm the displayed games before transferring them.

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

1. Open **My Games**, open the account view and sign in.
2. Review the number of games saved in this browser and explicitly confirm adding them to the account. If the count changes, review it again before confirming. Finish any games whose results you want to include before importing.
3. Sign in as the same user from a separate browser profile. **Account games** shows the imported matches and opens their replays using the account identity. **Browser games** uses only that browser's guest credential.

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
