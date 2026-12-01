# My Games account claim

The claim service lives in `internal/database/my_games_claim.go`. It maps a verified provider issuer and subject to an Azul-generated account ID. The account ID owns each imported match, and one account can own a match only once. If two confirmed imports contain different seats of the same match, the first import keeps its seat.

`CountGuestHistoryForClaim` returns the number of completed games available from the current browser. `ClaimGuestHistory` takes that count, the hash of the browser's history credential, and the account identity verified by the server. If the count changed, the caller must show the new count and obtain confirmation again. A successful claim copies the match links, stores a receipt, and consumes the guest credential in one transaction. The same account can retrieve the receipt on a retry while it still holds that credential. A different account cannot use it again.

The transfer covers games completed by the time the claim locks the guest record. A game still in progress can continue through its room-seat session. Its later completion does not append to the consumed history credential or follow the claim to an account. Guest history belongs to the browser profile until it is claimed. A player using a shared profile may want to confirm the displayed games before transferring them.

## Provider integration

- Add account routes separately behind an explicit feature setting. Verify the provider session on the server and resolve the identity from its verified issuer and subject. Require that verification on account history, replay, preview and confirmation requests.
- Show the current browser's game count before confirmation. Check the confirmation POST's origin to prevent cross-site request forgery. Derive the browser credential from its HttpOnly cookie and authorize account history and replay with the stored match links.
- Bind newly assigned seats for authenticated players to their verified Azul account ID and archive those matches to the account. Keep ownership fixed for matches already in progress and let the guest choose whether to import completed history.
- After successful transfer, clear or rotate the consumed guest cookie. Clear account history state and establish a fresh guest credential for future play after signing out. The room-seat session has its own lifecycle.
- Migration 016 creates the account data structures. Enabling the provider integration requires `SELECT`, `INSERT` and `UPDATE (subject)` on `history_accounts`, `SELECT` and `INSERT` on `my_game_account_links` and `history_guest_claims`, and `UPDATE (claimed_at)` on `history_guests` for the application role. Use that role for account requests and leave the schema owner connection to migrations.
- Exercise sign-in, explicit claim, a lost-response retry, sign-out and account-only replay in two isolated browser profiles before releasing cross-device history.

Run the claim service tests with a disposable PostgreSQL database using `TEST_DATABASE_URL` and `go test -race ./internal/database -run TestGuestHistoryClaim`.
