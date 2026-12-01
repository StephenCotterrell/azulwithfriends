# Try private Labs locally

The Classic lobby offers a **Labs** link when Labs is enabled. Opening `/labs` starts an optional Clerk sign-in. The Go server returns the private shell only for an explicitly allowed development user. Rooms, invitations and guest play keep using the existing guest cookie.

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

## Verify your account

1. Open the Classic lobby at your chosen origin and follow **Labs**. Use the sign-in control with your own development account. With the allowlist empty, the private request should return HTTP 403 after a successful sign-in.
2. In the same Clerk development application, open **Users**, select that account, and copy its immutable **User ID**. Stop the local Go server, update its allowlist and restart it in the same terminal.

```sh
export AZUL_LABS_USER_IDS='user_REPLACE_WITH_YOUR_DEVELOPMENT_USER_ID'
ALLOW_INSECURE_COOKIES=true go run ./cmd/server
```

3. Reload `/labs`. The private shell should open. In browser developer tools, check that `GET /api/labs` returns HTTP 200. A second signed-in development account outside the list should get 403. A request without a valid session gets 401. An incognito window can still start a guest game from the lobby.

The allowlist accepts comma-separated Clerk user IDs. Removing an ID and restarting Go denies that user’s next request. Session revocation at Clerk takes effect for a previously issued token when the short-lived token expires. To disable Labs entirely, unset `AZUL_LABS_ENABLED` and restart. If Clerk rotates the development instance’s signing key, replace the local PEM and restart Go.

## How it works

The React app loads Clerk on the Labs route. It asks the official SDK for a session token and sends it as a bearer token to the same-origin Go API. Go verifies the RS256 signature with the configured public key and checks the issuer, token lifetime, session and browser origin before matching the signed user ID. Account and allowlist information stay on the server side of the authorization decision. The private response contains the shell title. [Clerk React quickstart](https://clerk.com/docs/react/getting-started/quickstart) · [Clerk session claims](https://clerk.com/docs/guides/sessions/session-tokens)

## Run the offline browser check

Build the frontend and set `TEST_DATABASE_URL` to a disposable local PostgreSQL database, as under [Verify a change](../README.md#verify-a-change). Install Chromium for Playwright or set `CHROMIUM_EXECUTABLE` to an existing Chromium binary.

```sh
npm --prefix qa/render ci
AZUL_LABS_BROWSER_TEST=1 go test -v ./internal/httpapp -run '^TestPrivateLabsInBrowser$' -count=1
```

The check starts two local servers, generates a temporary test signing key and blocks off-origin browser requests. It plays a guest turn and exercises sign-in, denial, admission and sign-out with a simulated Clerk browser session. The production React adapter, Go authorization and PostgreSQL are real. Use the account walkthrough above to check a hosted Clerk sign-in.
