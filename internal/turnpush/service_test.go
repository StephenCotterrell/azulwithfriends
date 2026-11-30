package turnpush_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/StephenCotterrell/azulwithfriends/internal/httpapp"
	"github.com/StephenCotterrell/azulwithfriends/internal/turnpush"
)

func makeKey(t *testing.T) *ecdh.PrivateKey {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// Decode the RFC 8291 single-record envelope with the browser's private key.
func decrypt(t *testing.T, key *ecdh.PrivateKey, auth, record []byte) []byte {
	t.Helper()
	if len(record) < 102 || record[20] != 65 {
		t.Fatal("invalid aes128gcm record")
	}
	sender, err := ecdh.P256().NewPublicKey(record[21:86])
	if err != nil {
		t.Fatal(err)
	}
	shared, err := key.ECDH(sender)
	if err != nil {
		t.Fatal(err)
	}
	derive := func(secret, salt []byte, info string, size int) []byte {
		data, err := hkdf.Key(sha256.New, secret, salt, info, size)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	info := "WebPush: info\x00" + string(key.PublicKey().Bytes()) + string(sender.Bytes())
	ikm := derive(shared, auth, info, 32)
	block, err := aes.NewCipher(derive(ikm, record[:16], "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gcm.Open(nil, derive(ikm, record[:16], "Content-Encoding: nonce\x00", 12), record[86:], nil)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.TrimSuffix(bytes.TrimRight(plain, "\x00"), []byte{2})
}

type localTransport struct {
	remote    *url.URL
	transport http.RoundTripper
}

func (l localTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != "web.push.apple.com" {
		panic("unexpected test push service")
	}
	// Preserve the VAPID audience; route every byte to the private test server.
	local := req.Clone(req.Context())
	local.URL.Host = l.remote.Host
	return l.transport.RoundTrip(local)
}

func TestHTTPHandoff(t *testing.T) {
	ctx := t.Context()
	pool, err := database.Open(ctx, dbtest.IsolatedDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding
	service, err := turnpush.New(pool, enc.EncodeToString(makeKey(t).Bytes()), "mailto:dev@example.test")
	if err != nil {
		t.Fatal(err)
	}
	app := httpapp.WithWorkers(pool, t.TempDir(), false, service, nil)
	call := func(method, path string, body any, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(data))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w
	}
	readRoom := func(w *httptest.ResponseRecorder) database.Room {
		var room database.Room
		if err := json.Unmarshal(w.Body.Bytes(), &room); err != nil {
			t.Fatal(err)
		}
		return room
	}
	created := call("POST", "/api/rooms", map[string]any{}, nil, 201)
	host := created.Result().Cookies()[0]
	room := readRoom(created)
	path := "/api/rooms/" + room.ID
	guest := call("POST", path+"/join", map[string]any{}, nil, 200).Result().Cookies()[0]
	room = readRoom(call("POST", path+"/start", map[string]any{}, host, 200))
	players := []*http.Cookie{nil, host, guest}
	actor, next := players[room.Game.Turn], players[3-room.Game.Turn]
	var sub turnpush.Subscription
	key := makeKey(t)
	auth := make([]byte, 16)
	rand.Read(auth)
	sub.Keys.P256dh, sub.Keys.Auth = enc.EncodeToString(key.PublicKey().Bytes()), enc.EncodeToString(auth)
	sub.Endpoint = "https://web.push.apple.com/controlled-test"
	call("POST", path+"/turn-alerts", sub, nil, 403)
	spectator := call("POST", "/api/session/guest", map[string]any{}, nil, 201).Result().Cookies()[0]
	call("POST", path+"/turn-alerts", sub, spectator, 403)
	forbidden := httptest.NewRequest("POST", path+"/turn-alerts", strings.NewReader("{}"))
	forbidden.AddCookie(next)
	forbidden.Header.Set("Origin", "https://unrelated.example")
	forbidden.Header.Set("Content-Type", "application/json")
	rejected := httptest.NewRecorder()
	app.ServeHTTP(rejected, forbidden)
	if rejected.Code != http.StatusForbidden {
		t.Fatalf("cross-origin opt-in: %d", rejected.Code)
	}
	call("POST", path+"/turn-alerts", sub, next, 200)
	statusBody := map[string]string{"endpoint": sub.Endpoint}
	call("POST", "/api/turn-alerts/unsubscribe", statusBody, spectator, 200)
	if w := call("POST", "/api/turn-alerts/status", statusBody, next, 200); !strings.Contains(w.Body.String(), "true") {
		t.Fatal("another guest removed subscription")
	}

	type delivery struct {
		header http.Header
		body   []byte
	}
	received := make(chan delivery, 10)
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		received <- delivery{r.Header.Clone(), body}
		w.WriteHeader(http.StatusGone)
	}))
	defer receiver.Close()
	target, _ := url.Parse(receiver.URL)
	transport := receiver.Client().Transport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: localTransport{target, transport}}
	drain := func() { turnpush.DrainForTest(ctx, service, client) }
	moveBody := func(room database.Room) any {
		return struct {
			Revision int `json:"revision"`
			game.Move
		}{room.Game.Revision, room.Game.LegalMoves[0]}
	}
	move := moveBody(room)
	call("POST", path+"/moves", move, next, 409)
	drain()
	if len(received) != 0 {
		t.Fatal("illegal move or start triggered delivery")
	}
	// Force the history write to fail after the board UPDATE. Nothing from
	// this rolled-back transaction may be visible to the delivery worker.
	if _, err := pool.Exec(ctx, "ALTER TABLE room_history ADD CONSTRAINT force_test_rollback CHECK (revision < 2)"); err != nil {
		t.Fatal(err)
	}
	call("POST", path+"/moves", move, actor, 503)
	drain()
	if len(received) != 0 || readRoom(call("GET", path, nil, next, 200)).Game.Revision != 1 {
		t.Fatal("failed transaction changed the board or sent a notification")
	}
	if _, err := pool.Exec(ctx, "ALTER TABLE room_history DROP CONSTRAINT force_test_rollback"); err != nil {
		t.Fatal(err)
	}
	room = readRoom(call("POST", path+"/moves", move, actor, 200))
	call("POST", path+"/moves", move, actor, 409)
	call("GET", path, nil, next, 200)
	drain()
	if len(received) != 1 {
		t.Fatalf("got %d deliveries for committed move and retry", len(received))
	}
	request := <-received
	if request.header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(request.header.Get("Authorization"), "vapid t=") {
		t.Fatal("missing encryption or VAPID")
	}
	var payload struct {
		Room    string
		Variant int
	}
	if err := json.Unmarshal(decrypt(t, key, auth, request.body), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Room != room.Slug || payload.Variant != room.Variant {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if w := call("POST", "/api/turn-alerts/status", statusBody, next, 200); !strings.Contains(w.Body.String(), "false") {
		t.Fatal("410 subscription survived")
	}
	call("POST", path+"/turn-alerts", sub, next, 200)
	call("POST", "/api/turn-alerts/unsubscribe", statusBody, next, 200)
	// The 410 happened after the first move committed. Both players can
	// continue and a later handoff to the unsubscribed guest stays quiet.
	for range 2 {
		room = readRoom(call("POST", path+"/moves", moveBody(room), players[room.Game.Turn], 200))
		drain()
	}
	if len(received) != 0 {
		t.Fatal("unsubscribed guest received an alert")
	}
	// Construct the last draft in a round with the first-player marker
	// already owned by the drafter, then play it through the HTTP endpoint.
	state := game.New()
	state.FirstSeat, state.Turn = 1, 1
	clear(state.Factories)
	state.Center, state.MarkerInCenter = []string{"blue"}, false
	fixture, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE rooms SET game_state = $1 WHERE id = $2", string(fixture), room.ID); err != nil {
		t.Fatal(err)
	}
	call("POST", path+"/turn-alerts", sub, host, 200)
	room = readRoom(call("GET", path, nil, host, 200))
	room = readRoom(call("POST", path+"/moves", moveBody(room), host, 200))
	if room.Game.Round != 2 || room.Game.Turn != 1 {
		t.Fatal("expected same-seat round rollover")
	}
	drain()
	if len(received) != 0 {
		t.Fatal("round rollover alerted the player who just drafted")
	}

}

func TestSupportedSubscriptions(t *testing.T) {
	enc := base64.RawURLEncoding
	var sub turnpush.Subscription
	sub.Keys.Auth = enc.EncodeToString(make([]byte, 16))
	sub.Keys.P256dh = enc.EncodeToString(makeKey(t).PublicKey().Bytes())
	for _, endpoint := range []string{"https://web.push.apple.com/device", "https://fcm.googleapis.com/fcm/send/device", "https://updates.push.services.mozilla.com/wpush/v2/device"} {
		sub.Endpoint = endpoint
		if !turnpush.ValidSubscription(sub) {
			t.Errorf("unexpected unsupported provider %s", endpoint)
		}
	}
	for _, endpoint := range []string{"http://web.push.apple.com/device", "https://127.0.0.1/device", "https://web.push.apple.com:444/device", "https://web.push.apple.com@localhost/device", "https://web.push.apple.com.example.test/device"} {
		sub.Endpoint = endpoint
		if turnpush.ValidSubscription(sub) {
			t.Errorf("unexpected accepted provider %s", endpoint)
		}
	}
	sub.Endpoint = "https://web.push.apple.com/device"
	sub.Keys.P256dh = "invalid"
	if turnpush.ValidSubscription(sub) {
		t.Fatal("accepted malformed receiver key")
	}
}
