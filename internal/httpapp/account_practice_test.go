package httpapp

import (
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/golang-jwt/jwt/v5"
)

func practiceTestAuth(t *testing.T) (*ClerkAuth, *Labs, *rsa.PrivateKey) {
	t.Helper()
	cfg, key := clerkVerifierFixture(t, labsTestIssuer, labsTestOrigin, "pk_test_")
	accounts, err := NewClerkAuth(cfg)
	if err != nil {
		t.Fatal(err)
	}
	labs, err := NewLabs(labsTestConfig(t, key))
	if err != nil {
		t.Fatal(err)
	}
	return accounts, labs, key
}

func practiceCheck(t *testing.T, h http.Handler, method, path, body string, cookie *http.Cookie, want ...int) *httptest.ResponseRecorder {
	t.Helper()
	r := sendRequest(h, method, path, body, cookie)
	if !slices.Contains(want, r.Code) {
		t.Fatalf("%s %s: %d, want %v: %s", method, path, r.Code, want, r.Body)
	}
	return r
}

func practiceJSON(t *testing.T, value any) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAccountPracticeGate(t *testing.T) {
	accounts, labs, key := practiceTestAuth(t)
	dist := t.TempDir()
	const create = "/api/practice/solo-games"
	const room = "/api/practice/rooms/blue-glass-tile-table"
	const input = `{"id":"71000000-0000-4000-8000-000000000001"}`
	for _, tt := range []struct {
		name    string
		site    http.Handler
		enabled bool
	}{
		{"existing account setup", WithAccountsAndLabs(nil, dist, true, nil, nil, accounts, labs), false},
		{"switch off", WithAccountPractice(nil, dist, true, nil, nil, accounts, labs, false), false},
		{"no account verifier", WithAccountPractice(nil, dist, true, nil, nil, nil, labs, true), false},
		{"accounts without Labs", WithAccountPractice(nil, dist, true, nil, nil, accounts, nil, true), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkConfig := func(h http.Handler, want bool) {
				t.Helper()
				r := practiceCheck(t, h, "GET", "/api/my-games/account/config", "", nil, 200)
				var v map[string]any
				if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
					t.Fatal(err)
				}
				flag, present := v["practiceEnabled"]
				if present != want || (want && flag != true) {
					t.Fatalf("unexpected account configuration %s", r.Body)
				}
			}
			checkConfig(tt.site, tt.enabled)
			// A valid token names the other host as neither issuer nor authorized party.
			alias := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Host = "alias.example.invalid"
				tt.site.ServeHTTP(w, r)
			})
			checkConfig(alias, false)
			signed := withCoachBearer(tt.site, signLabsTestToken(t, key, nil))
			if !tt.enabled {
				practiceCheck(t, signed, "POST", "/api/practice/seat", "{}", nil, 404)
				practiceCheck(t, signed, "POST", create, input, nil, 404)
				practiceCheck(t, signed, "GET", room, "", nil, 404)
				return
			}
			practiceCheck(t, withCoachBearer(alias, signLabsTestToken(t, key, nil)), "POST", create, input, nil, 404)
			for _, token := range []string{"", "invalid", signLabsTestToken(t, key, jwt.MapClaims{"azp": "https://elsewhere.invalid"}), signLabsTestToken(t, newLabsTestKey(t), nil)} {
				h := withCoachBearer(tt.site, token)
				practiceCheck(t, h, "POST", "/api/practice/seat", "{}", nil, 401)
				practiceCheck(t, h, "POST", create, input, nil, 401)
				practiceCheck(t, h, "GET", room, "", nil, 401)
			}
		})
	}
}

type practiceTestGame struct {
	room database.Room
	seat *http.Cookie
}

func startTestPractice(t *testing.T, h http.Handler, id string, browser *http.Cookie) practiceTestGame {
	t.Helper()
	start := practiceCheck(t, h, "POST", "/api/practice/solo-games", fmt.Sprintf(`{"id":%q}`, id), browser, 201)
	if got := start.Result().Cookies(); len(got) != 1 {
		t.Fatalf("practice created %d cookies", len(got))
	}
	seat := start.Result().Cookies()[0]
	if seat.Name != "__Host-azul_practice_seat" || !seat.HttpOnly || !seat.Secure || seat.Path != "/" {
		t.Fatal("practice setup did not issue the isolated secure seat cookie")
	}
	room := readGameRoom(t, start)
	if room.ID != id || room.Variant != game.ClassicSize || room.YourSeat != 1 || room.Listed || room.ClockRules != nil || len(room.Seats) != 2 ||
		!room.Seats[1].IsBot || room.Seats[1].BotLevel != game.BotBeginner || room.Game == nil || !room.Game.PrivateSolo || len(room.Game.LegalMoves) == 0 {
		t.Fatalf("unexpected practice setup for room %s", id)
	}
	return practiceTestGame{room, seat}
}

func TestAccountPracticeOwnerSeatAndMutations(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	accounts, labs, key := practiceTestAuth(t)
	provider := &stagedSelectorFixture{selectFacts: func() ([]string, error) {
		t.Fatal("account practice dispatched to the Labs explainer")
		return nil, nil
	}}
	if err := labs.EnableStagedExplanations(provider); err != nil {
		t.Fatal(err)
	}
	site := WithAccountPractice(pool, t.TempDir(), true, nil, nil, accounts, labs, true)
	owner := withCoachBearer(site, signLabsTestToken(t, key, nil))
	guest := practiceCheck(t, site, "POST", "/api/session/guest", "{}", nil, 200, 201).Result().Cookies()[0]
	prepared := practiceCheck(t, owner, "POST", "/api/practice/seat", "{}", guest, 200)
	seats := prepared.Result().Cookies()
	if len(seats) != 1 || seats[0].Name != "__Host-azul_practice_seat" || !seats[0].HttpOnly || !seats[0].Secure || seats[0].Value == guest.Value {
		t.Fatal("practice seat preparation replaced or reused the ordinary guest credential")
	}
	if retry := practiceCheck(t, owner, "POST", "/api/practice/seat", "{}", seats[0], 200); len(retry.Result().Cookies()) != 0 {
		t.Fatal("retry rotated the prepared practice seat")
	}
	const practiceStart = `{"id":"71000000-0000-4000-8000-000000000009"}`
	for range 2 {
		created := practiceCheck(t, owner, "POST", "/api/practice/solo-games", practiceStart, seats[0], 201)
		if len(created.Result().Cookies()) != 0 || readGameRoom(t, created).YourSeat != 1 {
			t.Fatal("practice creation retry did not reuse the prepared seat")
		}
	}
	other := withCoachBearer(site, signLabsTestToken(t, key, jwt.MapClaims{"sub": "user_OtherPractice", "sid": "sess_SecondPractice"}))
	history := practiceCheck(t, site, "POST", "/api/my-games/browser", "{}", nil, 201).Result().Cookies()[0]
	a := startTestPractice(t, owner, "71000000-0000-4000-8000-000000000002", history)
	b := startTestPractice(t, other, "71000000-0000-4000-8000-000000000003", nil)
	// Even presenting the valid practice seat value under the ordinary
	// cookie name must not turn these rooms into normal guest/Labs rooms.
	ordinarySeat := *a.seat
	ordinarySeat.Name = "__Host-azul_guest"
	fakePracticeSeat := *guest
	fakePracticeSeat.Name = a.seat.Name
	if me := practiceCheck(t, site, "GET", "/api/me", "", &ordinarySeat, 200); strings.TrimSpace(me.Body.String()) != `{"player":null}` {
		t.Fatal("relabeling the practice seat revealed an ordinary guest identity")
	}
	withBoth := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { r.AddCookie(guest); owner.ServeHTTP(w, r) })
	const practice = "/api/practice/rooms/"
	base := practice + a.room.Slug
	ordinary := "/api/rooms/" + a.room.Slug
	labsRoom := labsCoachRoomPath(ordinary)
	opening := a.room.Game
	turn := coachTurn{opening.MatchID, opening.Revision}
	m := shortRowMove(opening.LegalMoves)
	flatMove := func(turn coachTurn, move game.Move) string {
		return practiceJSON(t, struct {
			coachTurn
			game.Move
		}{turn, move})
	}
	stageBody := func(receipt string) string {
		return practiceJSON(t, struct {
			coachTurn
			Move    game.Move `json:"move"`
			Receipt string    `json:"receipt,omitempty"`
		}{turn, m, receipt})
	}
	revision := func(n int) string { return fmt.Sprintf(`{"revision":%d}`, n) }
	snapshot := storedRoomAndHistory(t, pool, a.room.ID)
	otherSnapshot := storedRoomAndHistory(t, pool, b.room.ID)
	createBody := fmt.Sprintf(`{"id":%q}`, a.room.ID)
	retry := practiceCheck(t, owner, "POST", "/api/practice/solo-games", createBody, a.seat, 201)
	if len(retry.Result().Cookies()) != 0 || readGameRoom(t, retry).Game.MatchID != turn.MatchID {
		t.Fatal("retry replaced the practice seat or match")
	}
	practiceCheck(t, other, "POST", "/api/practice/solo-games", createBody, a.seat, 404, 409)
	practiceCheck(t, owner, "POST", "/api/solo-games", fmt.Sprintf(`{"id":%q,"level":"beginner","undoMode":"once"}`, a.room.ID), &ordinarySeat, 404, 409)
	readGameRoom(t, practiceCheck(t, owner, "GET", practice+a.room.ID, "", a.seat, 200))
	readGameRoom(t, practiceCheck(t, withBoth, "GET", base, "", a.seat, 200))
	practiceCheck(t, owner, "GET", base, "", &fakePracticeSeat, 403, 404)
	if real := practiceCheck(t, site, "GET", "/api/me", "", guest, 200); real.Body.String() != practiceCheck(t, withBoth, "GET", "/api/me", "", a.seat, 200).Body.String() || strings.TrimSpace(real.Body.String()) == `{"player":null}` {
		t.Fatal("adding the practice seat changed the ordinary guest profile")
	}
	readGameRoom(t, practiceCheck(t, other, "GET", practice+b.room.Slug, "", b.seat, 200))
	practiceCheck(t, owner, "GET", base+"/history", "", a.seat, 200)
	practiceCheck(t, other, "GET", "/api/labs", "", b.seat, 403) // The second account was never invited to Labs.
	checkResume := func(h http.Handler, seat *http.Cookie, want string) {
		t.Helper()
		r := practiceCheck(t, h, "GET", "/api/my-games/account", "", seat, 200)
		var v struct{ PracticeRoom string }
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil || v.PracticeRoom != want {
			t.Fatalf("practice resume %q, want %q: %v", v.PracticeRoom, want, err)
		}
	}
	checkResume(owner, a.seat, a.room.Slug)
	checkResume(other, b.seat, b.room.Slug)
	checkResume(other, a.seat, "")
	checkResume(owner, nil, "")
	for _, path := range []string{"/api/lobby", "/api/my-games/recent-rooms"} {
		r := practiceCheck(t, site, "GET", path, "", &ordinarySeat, 200)
		if strings.Contains(r.Body.String(), a.room.Slug) || strings.Contains(r.Body.String(), a.room.ID) {
			t.Fatalf("guest lookup %s exposed account practice", path)
		}
	}
	stage := base + "/coach/stage"
	capability := fmt.Sprintf("%s?matchId=%s&revision=%d", stage, turn.MatchID, turn.Revision)
	practiceCheck(t, owner, "GET", capability, "", a.seat, 200)
	review := practiceCheck(t, owner, "POST", stage, stageBody(""), a.seat, 200)
	var report struct {
		game.StagedDraftAnalysis
		Receipt              string
		ExplanationAvailable bool
	}
	if err := json.Unmarshal(review.Body.Bytes(), &report); err != nil || report.Receipt == "" || report.ExplanationAvailable || report.Played.Branch.Move != m || len(report.Facts) == 0 {
		t.Fatalf("practice did not return the deterministic review: %v", err)
	}
	for _, secret := range []string{"accountPracticeOwner", "privateCoachOwnerV1", labsTestUser, `"bag"`, `"seed"`} {
		if strings.Contains(review.Body.String(), secret) {
			t.Fatalf("practice stage exposed %s", secret)
		}
	}
	requests := []struct{ method, path, body string }{
		{"GET", base, ""}, {"GET", base + "/history", ""}, {"GET", capability, ""}, {"POST", stage, stageBody("")},
		{"POST", stage + "/keep", stageBody(report.Receipt)}, {"POST", base + "/moves", flatMove(turn, m)},
		{"POST", base + "/undo", practiceJSON(t, turn)}, {"POST", base + "/close", practiceJSON(t, turn)},
	}
	for _, req := range requests {
		practiceCheck(t, site, req.method, req.path, req.body, a.seat, 401)
		practiceCheck(t, other, req.method, req.path, req.body, a.seat, 404)
		practiceCheck(t, owner, req.method, req.path, req.body, nil, 403, 404)
		practiceCheck(t, owner, req.method, req.path, req.body, b.seat, 403, 404)
		practiceCheck(t, owner, req.method, req.path, req.body, &ordinarySeat, 403, 404)
	}
	// These are valid, current ordinary actions, including an idempotent Start
	// and Join. None may disclose or mutate a practice table.
	for _, req := range []struct{ method, path, body string }{
		{"GET", ordinary, ""}, {"GET", "/api/rooms/" + a.room.ID, ""}, {"GET", ordinary + "/history", ""},
		{"POST", ordinary + "/join", "{}"}, {"POST", ordinary + "/start", "{}"}, {"POST", ordinary + "/close", "{}"},
		{"POST", ordinary + "/listing", `{"listed":true}`}, {"POST", ordinary + "/bot", `{"enabled":true,"level":"beginner"}`},
		{"POST", ordinary + "/moves", moveBody(t, turn.Revision, m)},
		{"POST", labsRoom + "/coach", practiceJSON(t, turn)}, {"POST", labsRoom + "/bot-pick", practiceJSON(t, turn)},
		{"POST", labsRoom + "/coach/stage", stageBody("")}, {"POST", labsRoom + "/coach/stage/explain", stageBody(report.Receipt)},
	} {
		practiceCheck(t, owner, req.method, req.path, req.body, &ordinarySeat, 403, 404)
	}
	practiceCheck(t, owner, "POST", stage+"/explain", stageBody(report.Receipt), a.seat, 404, 405)
	if provider.calls != 0 || storedRoomAndHistory(t, pool, a.room.ID) != snapshot || storedRoomAndHistory(t, pool, b.room.ID) != otherSnapshot {
		t.Fatal("stage/read/denied requests changed game state or used a provider")
	}
	kept := readGameRoom(t, practiceCheck(t, owner, "POST", stage+"/keep", stageBody(report.Receipt), a.seat, 200))
	if kept.Game.Revision <= turn.Revision || !kept.Game.CanUndo {
		t.Fatal("verified Keep failed to advance once and create an Undo")
	}
	practiceCheck(t, owner, "POST", stage+"/keep", stageBody(report.Receipt), a.seat, 409)
	latest := coachTurn{turn.MatchID, kept.Game.Revision}
	snapshot = storedRoomAndHistory(t, pool, a.room.ID)
	practiceCheck(t, owner, "POST", ordinary+"/undo", revision(latest.Revision), &ordinarySeat, 403, 404)
	practiceCheck(t, other, "POST", base+"/undo", practiceJSON(t, latest), a.seat, 404)
	practiceCheck(t, owner, "POST", base+"/undo", practiceJSON(t, turn), a.seat, 409)
	if storedRoomAndHistory(t, pool, a.room.ID) != snapshot {
		t.Fatal("unauthorized or stale undo changed game")
	}
	restored := readGameRoom(t, practiceCheck(t, owner, "POST", base+"/undo", practiceJSON(t, latest), a.seat, 200))
	if restored.Game.Revision <= latest.Revision || !reflect.DeepEqual(restored.Game.View, opening.View) {
		t.Fatal("authorized Undo failed to restore the opening")
	}

	position := restored.Game
	for !position.Finished {
		if position.Revision > 600 || len(position.LegalMoves) == 0 {
			t.Fatal("practice game stalled")
		}
		current := coachTurn{position.MatchID, position.Revision}
		played := practiceCheck(t, owner, "POST", base+"/moves", flatMove(current, shortRowMove(position.LegalMoves)), a.seat, 200)
		position = readGameRoom(t, played).Game
	}
	checkResume(owner, a.seat, "")
	final := storedRoomAndHistory(t, pool, a.room.ID)
	practiceCheck(t, owner, "POST", ordinary+"/rematch", revision(position.Revision), &ordinarySeat, 403, 404)
	practiceCheck(t, owner, "GET", explainPath(ordinary, position.MatchID, 1), "", &ordinarySeat, 403, 404)
	practiceCheck(t, owner, "POST", base+"/rematch", practiceJSON(t, coachTurn{position.MatchID, position.Revision}), a.seat, 404, 405)
	if storedRoomAndHistory(t, pool, a.room.ID) != final {
		t.Fatal("rematch converted the finished practice game")
	}
	for _, suffix := range []string{"/results", "/replay"} {
		archive := "/api/my-games/account/" + position.MatchID + suffix
		r := practiceCheck(t, owner, "GET", archive, "", nil, 200)
		if strings.Contains(r.Body.String(), "accountPracticeOwner") || strings.Contains(r.Body.String(), "privateCoachOwnerV1") {
			t.Fatal("archived practice proof was exposed")
		}
		practiceCheck(t, other, "GET", archive, "", a.seat, 404)
		practiceCheck(t, site, "GET", "/api/my-games/"+position.MatchID+suffix, "", history, 404)
	}
	claim := practiceCheck(t, other, "GET", "/api/my-games/account/claim", "", history, 200)
	if strings.TrimSpace(claim.Body.String()) != `{"count":0}` {
		t.Fatal("a different account could claim the finished practice game from browser history")
	}
	if storedRoomAndHistory(t, pool, b.room.ID) != otherSnapshot {
		t.Fatal("one account's moves affected another account's game")
	}
	practiceCheck(t, other, "POST", practice+b.room.Slug+"/close", practiceJSON(t, coachTurn{b.room.Game.MatchID, b.room.Game.Revision}), b.seat, 200)
	checkResume(other, b.seat, "")
}

func TestAccountPracticeLeavesOtherRoomsIndependent(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	accounts, labs, key := practiceTestAuth(t)
	site := WithAccountPractice(pool, t.TempDir(), true, nil, nil, accounts, labs, true)
	owner := withCoachBearer(site, signLabsTestToken(t, key, nil))
	for _, tc := range []struct{ name, path, body string }{
		{"ordinary Classic Beginner", "/api/solo-games", `{"id":"71000000-0000-4000-8000-000000000004","level":"beginner","undoMode":"once"}`},
		{"experimental solo", "/api/solo-games", `{"id":"71000000-0000-4000-8000-000000000005","level":"beginner","variant":4}`},
		{"human room", "/api/rooms", "{}"},
		{"invited Labs game", "/api/labs/solo-games", `{"id":"71000000-0000-4000-8000-000000000006"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			created := practiceCheck(t, owner, "POST", tc.path, tc.body, nil, 201)
			guest := created.Result().Cookies()[0]
			room := readGameRoom(t, created)
			normal := "/api/rooms/" + room.Slug
			currentSeat := guest
			if room.Game == nil {
				joined := practiceCheck(t, site, "POST", normal+"/join", "{}", nil, 200)
				room = readGameRoom(t, practiceCheck(t, site, "POST", normal+"/start", "{}", guest, 200))
				if room.Game.Turn == 2 {
					currentSeat = joined.Result().Cookies()[0]
				}
			}
			turn := room.Game
			borrowed := *guest
			borrowed.Name = "__Host-azul_practice_seat"
			// Possession of the ordinary room seat and a valid account still
			// cannot manufacture the separate practice ownership marker.
			path := "/api/practice/rooms/" + room.Slug
			before := storedRoomAndHistory(t, pool, room.ID)
			practiceCheck(t, owner, "GET", path, "", &borrowed, 403, 404)
			capability := fmt.Sprintf("/coach/stage?matchId=%s&revision=%d", turn.MatchID, turn.Revision)
			practiceCheck(t, owner, "GET", path+capability, "", &borrowed, 403, 404)
			practiceCheck(t, owner, "POST", path+"/close", practiceJSON(t, coachTurn{turn.MatchID, turn.Revision}), &borrowed, 403, 404)
			if storedRoomAndHistory(t, pool, room.ID) != before {
				t.Fatal("practice changed an unrelated room")
			}
			if tc.path == "/api/labs/solo-games" {
				practiceCheck(t, owner, "GET", labsCoachRoomPath(normal)+capability, "", guest, 200)
			}
			current := readGameRoom(t, practiceCheck(t, site, "GET", normal, "", guest, 200))
			if current.Game.MatchID != turn.MatchID {
				t.Fatal("ordinary room read returned another match")
			}
			if len(turn.LegalMoves) > 0 {
				next := readGameRoom(t, practiceCheck(t, site, "POST", normal+"/moves", moveBody(t, turn.Revision, shortRowMove(turn.LegalMoves)), currentSeat, 200))
				if next.Game.Revision <= turn.Revision {
					t.Fatal("ordinary move failed to advance game")
				}
			}
		})
	}
}
