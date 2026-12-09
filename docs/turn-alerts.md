# Home Screen games and turn alerts

On iPhone, open the lobby in Safari, tap **Share → Add to Home Screen** and keep **Open as Web App** enabled if that option appears. Launch Azul from its icon before creating a room or joining your friend. The icon always opens the lobby.

For a private invitation, copy the link without opening it in Safari. In the installed app, open the blue tile menu and choose **Home Screen app**. Paste the same-origin link and tap **Check invitation**. If the app recognizes your seat, tap **Resume your seat**. Otherwise, tap **Join open seat** only when you intend to take the other seat. Opening an ordinary shared invitation still claims the open seat. If you already joined in Safari or on another hostname and the app has no seat, continue that game there. A display name and an invitation cannot recover an anonymous seat.

On iOS 16.4 or later, start a two-human game, open **More → Room settings → Enable turn alerts**, and allow notifications. This enables reminders for this guest’s human games on this installation. If two installations share the same guest cookie, the most recent opt-in receives the alerts. A tap on an alert opens the matching classic or experimental room using the existing guest cookie. If the cookie has expired, the app offers a return to the lobby. To stop alerts, select **Turn off turn alerts** in Room settings or under **Home Screen app** in the lobby’s tile menu. If permission was denied, it can be changed in iPhone notification settings. [WebKit’s Home Screen push guide](https://webkit.org/blog/13878/web-push-for-web-apps-on-ios-and-ipados/)

## Server configuration and rollout

| Server variable | Value |
| --- | --- |
| `WEB_PUSH_ENABLED` | Set to `true` to offer subscriptions and run the delivery worker. Defaults to off. |
| `WEB_PUSH_VAPID_PRIVATE_KEY` | Stable, unpadded base64url P-256 private scalar. Store in the service’s secret manager. Go derives the public key for the browser. |
| `WEB_PUSH_CONTACT` | Monitored VAPID contact email, for example `mailto:ops@example.org`. |

1. Apply migration 012 with the existing migration command. It creates one subscription per anonymous session. Check the application role has SELECT, INSERT, UPDATE and DELETE on `turn_subscriptions`. Keep the endpoint, encryption keys and session hashes private. Serve the app and its worker over HTTPS (localhost works for automated checks).
2. Ship the manifest and app with the feature flag off. For an isolated staging origin, generate its own VAPID key in a trusted environment. For a disposable shell, the following sets a test key without printing it. Keep the same key across staging restarts. Enable the flag and contact only in staging. Allow outbound HTTPS to the browser push services used there.
3. Complete the physical-device checklist below with test guests. Enable production only after separately reviewing the result and configuring a distinct persistent key. To suspend delivery, unset the flag and restart the service. Players can still unsubscribe. For a planned VAPID rotation, turn off existing registrations and have players opt in again with the new public key.

```sh
export WEB_PUSH_VAPID_PRIVATE_KEY="$(node -e "const {privateKey}=require('node:crypto').generateKeyPairSync('ec',{namedCurve:'P-256'});process.stdout.write(privateKey.export({format:'jwk'}).d)")"
export WEB_PUSH_CONTACT=mailto:qa@example.org
export WEB_PUSH_ENABLED=true
```

The server enqueues one best-effort reminder after a committed draft passes to the other human. A bounded in-memory worker checks the current room revision, recipient’s seat, subscription and session expiry before sending an encrypted two-minute notification. It discards stale revisions and removes provider subscriptions that return 404 or 410. Interrupted processes, a full queue or provider outages can drop a reminder. The board remains authoritative. The worker has no public delivery route. Registration checks the seated guest and same-origin JSON request, and delivery accepts HTTPS Apple, Google and Mozilla push service hosts with redirects disabled.

## Verify before rollout

Run the repository’s PostgreSQL-backed Go tests with `TEST_DATABASE_URL` pointing at a disposable local database. `TestHTTPHandoff` drives real guest and move handlers, sends to a controlled TLS receiver and decrypts the payload. For the browser smoke, build the frontend, migrate a dedicated empty database and start the local Go server with a test key and insecure cookies as described in the README. Install the QA dependencies and Chromium, then run the following from the repository root.

```sh
npm ci --prefix qa/render
AZUL_TEST_ORIGIN=http://127.0.0.1:8080 node qa/render/turn-alerts.mjs
```

Set `CHROMIUM_EXECUTABLE` when using a system Chromium. The smoke uses separate browser storage, the real Go API, simulated OS permission and push APIs, and the actual worker handlers. It creates disposable rooms.

### Physical iPhone checklist

- On a test HTTPS origin, install from the lobby, launch from the icon and confirm standalone display and no permission prompt. Check an existing Safari room from the icon. Resume only if the app recognizes the seat. Otherwise confirm the room still has its original occupants.
- From the icon, create a fresh private game or deliberately take the invited seat. Join from a second test browser, start, then explicitly enable alerts on the phone. With the phone locked, have the other guest pass play to the phone. Confirm one lock-screen notification. Tap, unlock and check the room name, seat, board revision and playable turn.
- Switch to another app, hand off again and tap the banner. Repeat with the app closed and an experimental room. Refresh or retry the original move and verify one notification. When the same player opens the next round, verify silence.
- Turn alerts off, then hand off again and verify silence. Repeat with permission denied and confirm the game remains playable. Check the phone’s Focus settings if notifications are withheld.
