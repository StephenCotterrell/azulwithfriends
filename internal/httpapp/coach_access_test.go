package httpapp

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func labsCoachRoomPath(room string) string {
	return "/api/labs" + strings.TrimPrefix(room, "/api")
}

// Attach a signed fixture token to the outgoing test request. Verification
// and the room seat lookup both run in the actual application.
func withCoachBearer(handler http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+token)
		handler.ServeHTTP(w, r)
	})
}

func newCoachTestHandler(t *testing.T, pool *pgxpool.Pool) http.Handler {
	t.Helper()
	key := newLabsTestKey(t)
	labs, err := NewLabs(labsTestConfig(t, key))
	if err != nil {
		t.Fatal(err)
	}
	handler := WithWorkersAndLabs(pool, t.TempDir(), true, nil, nil, labs)
	return withCoachBearer(handler, signLabsTestToken(t, key, nil))
}

func TestCoachingRequiresPrivateBeginnerRoom(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := newCoachTestHandler(t, pool)
	for _, tc := range []struct {
		name   string
		listed bool
		level  string
		want   int
	}{
		{"listed Beginner", true, "beginner", http.StatusConflict},
		{"private Beginner", false, "beginner", http.StatusOK},
		{"Noob", false, "noob", http.StatusConflict},
		{"Intermediate", false, "intermediate", http.StatusConflict},
		{"Competitive", false, "competitive", http.StatusConflict},
		{"Tactical", false, "tactical", http.StatusConflict},
		{"Advanced", false, "advanced", http.StatusConflict},
		{"Master", false, "master", http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			created := sendRequest(handler, "POST", "/api/rooms", fmt.Sprintf(`{"listed":%t}`, tc.listed), nil)
			room := readGameRoom(t, created)
			host := created.Result().Cookies()[0]
			path := "/api/rooms/" + room.Slug
			room = readGameRoom(t, sendRequest(handler, "POST", path+"/bot", fmt.Sprintf(`{"enabled":true,"level":%q}`, tc.level), host))
			if room.Listed {
				t.Fatal("a full room still advertises an open lobby seat")
			}
			started := readGameRoom(t, sendRequest(handler, "POST", path+"/start", "{}", host)).Game
			if started.PrivateSolo == tc.listed {
				t.Fatalf("started privateSolo=%v", started.PrivateSolo)
			}
			body := liveCoachBody(t, started, nil)
			checkLiveCoachStatus(t, handler, path, host, body, tc.want)
			checkBotPickStatus(t, handler, path, body, host, tc.want)
			firstHuman := len(getHistory(t, handler, path, host, started).Events)
			final := finishBotGame(t, handler, path, host, started)
			if final.PrivateSolo != started.PrivateSolo {
				t.Fatal("listing eligibility changed during normal play")
			}
			// Plain replay and gameplay stay available in either room.
			history := getHistory(t, handler, path, host, final)
			if !history.Complete || history.Events[firstHuman].Kind != "draft" || history.Events[firstHuman].Table.LastMove.Seat != 1 {
				t.Fatal("expected a complete recording containing the first human draft")
			}
			checkExplainStatus(t, handler, explainPath(path, final.MatchID, firstHuman), host, tc.want)
		})
	}
}

func TestCoachingRequiresLabsAndRoomSeat(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	key := newLabsTestKey(t)
	labs, err := NewLabs(labsTestConfig(t, key))
	if err != nil {
		t.Fatal(err)
	}
	dist := t.TempDir()
	disabled := New(pool, dist, true)
	enabled := WithWorkersAndLabs(pool, dist, true, nil, nil, labs)
	token := signLabsTestToken(t, key, nil)
	allowed := withCoachBearer(enabled, token)
	uninvited := withCoachBearer(enabled, signLabsTestToken(t, key, jwt.MapClaims{"sub": "user_AnotherGuest"}))
	created := sendRequest(enabled, "POST", "/api/solo-games", `{"id":"36dbc85d-1e45-4e0a-97c1-72068c26c4a3","level":"beginner"}`, nil)
	room := readGameRoom(t, created)
	host := created.Result().Cookies()[0]
	outsider := sendRequest(enabled, "POST", "/api/session/guest", "{}", nil).Result().Cookies()[0]
	path := "/api/rooms/" + room.Slug
	body := liveCoachBody(t, room.Game, nil)
	before := storedRoomAndHistory(t, pool, room.ID)
	for _, endpoint := range []struct{ method, path, body string }{
		{"POST", labsCoachRoomPath(path) + "/coach", body},
		{"POST", labsCoachRoomPath(path) + "/bot-pick", body},
		{"GET", explainPath(path, room.Game.MatchID, 1), ""},
	} {
		for _, tc := range []struct {
			name    string
			handler http.Handler
			guest   *http.Cookie
			want    int
		}{
			{"Labs disabled", withCoachBearer(disabled, token), host, http.StatusNotFound},
			{"guest without Clerk", enabled, host, http.StatusUnauthorized},
			{"invalid token", withCoachBearer(enabled, "invalid-token"), host, http.StatusUnauthorized},
			{"signed-in but uninvited", uninvited, host, http.StatusForbidden},
			{"allowlisted without seat", allowed, nil, http.StatusForbidden},
			{"allowlisted with a different guest cookie", allowed, outsider, http.StatusForbidden},
		} {
			got := sendRequest(tc.handler, endpoint.method, endpoint.path, endpoint.body, tc.guest)
			if got.Code != tc.want {
				t.Fatalf("%s, %s: got %d, want %d: %s", endpoint.path, tc.name, got.Code, tc.want, got.Body)
			}
		}
		legacy := strings.Replace(endpoint.path, "/api/labs/", "/api/", 1)
		got := sendRequest(allowed, endpoint.method, legacy, endpoint.body, host)
		if got.Code != http.StatusNotFound && got.Code != http.StatusMethodNotAllowed {
			t.Fatalf("legacy %s %s still routed with both credentials: %d", endpoint.method, legacy, got.Code)
		}
	}
	if before != storedRoomAndHistory(t, pool, room.ID) {
		t.Fatal("rejected coaching request changed the room or its replay")
	}
}
