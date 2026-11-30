package httpapp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestInvalidClockSettings(t *testing.T) {
	handler := New(nil, t.TempDir(), true)
	for _, fields := range []string{
		`"clockRules":null`, `"clockRules":true`, `"clockRules":[]`,
		`"clockRules":{"initialMinutes":null}`, `"clockRules":{"incrementSeconds":"5"}`,
		`"clockRules":{"initialMinutes":0}`, `"clockRules":{"initialMinutes":121}`,
		`"clockRules":{"initialMinutes":1.25}`, `"clockRules":{"incrementSeconds":-1}`,
		`"clockRules":{"incrementSeconds":61}`, `"clockRules":{"seconds":5}`,
		`"listed":true,"clockRules":{}`,
	} {
		r := sendRequest(handler, "POST", "/api/rooms", "{"+fields+"}", nil)
		if r.Code != http.StatusBadRequest || len(r.Result().Cookies()) != 0 {
			t.Fatalf("unexpected response for %s: %d %s", fields, r.Code, r.Body)
		}
	}
	r := sendRequest(handler, "POST", "/api/solo-games", `{"id":"d06873e1-f6c4-47af-8554-000000000001","clockRules":{}}`, nil)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("solo accepted a clock: %d %s", r.Code, r.Body)
	}
}

func TestPrivateClockInvitations(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := New(pool, t.TempDir(), true)
	for _, tc := range []struct {
		body string
		want database.ClockRules
	}{
		{`{"clockRules":{}}`, database.ClockRules{InitialMinutes: 10, IncrementSeconds: 5}},
		{`{"clockRules":{"incrementSeconds":0}}`, database.ClockRules{InitialMinutes: 10, IncrementSeconds: 0}},
		{`{"variant":4,"clockRules":{"initialMinutes":1}}`, database.ClockRules{InitialMinutes: 1, IncrementSeconds: 5}},
		{`{"clockRules":{"initialMinutes":120,"incrementSeconds":60}}`, database.ClockRules{InitialMinutes: 120, IncrementSeconds: 60}},
	} {
		created := sendRequest(handler, "POST", "/api/rooms", tc.body, nil)
		room := readGameRoom(t, created)
		host := created.Result().Cookies()[0]
		api := "/api/rooms/" + room.Slug
		check := func(r database.Room) {
			t.Helper()
			if r.ClockRules == nil || *r.ClockRules != tc.want || r.Listed || r.Game != nil {
				t.Fatalf("wrong rules before start: %+v", r)
			}
		}
		check(room)
		check(readGameRoom(t, sendRequest(handler, "GET", api, "", nil)))
		for route, body := range map[string]string{
			"/listing": `{"listed":true}`,
			"/bot":     `{"enabled":true}`,
			"/join":    `{"fromLobby":true}`,
		} {
			if r := sendRequest(handler, "POST", api+route, body, host); r.Code != http.StatusConflict {
				t.Fatalf("%s accepted a timed invitation: %d %s", route, r.Code, r.Body)
			}
		}
		// Pre-clock servers inserted this seat directly after locking the room.
		_, err := pool.Exec(t.Context(), "INSERT INTO room_seats(room_id, number, is_bot, bot_level) VALUES ($1, 2, true, 'competitive')", room.ID)
		var violation *pgconn.PgError
		if !errors.As(err, &violation) || violation.Code != "23514" || violation.ConstraintName != "room_clock_human_seats" {
			t.Fatalf("expected timed bot-seat constraint, got %v", err)
		}
		joined := readGameRoom(t, sendRequest(handler, "POST", api+"/join", "{}", nil))
		check(joined)
		if joined.YourSeat != 2 || joined.Seats[1].IsBot {
			t.Fatalf("the invitation did not seat the second human: %+v", joined)
		}
	}
}

func TestTimedRematchGetsFreshClocks(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := New(pool, t.TempDir(), true)
	created := sendRequest(handler, "POST", "/api/rooms", `{"clockRules":{"initialMinutes":3,"incrementSeconds":0}}`, nil)
	room := readGameRoom(t, created)
	api := "/api/rooms/" + room.Slug
	host := created.Result().Cookies()[0]
	joined := sendRequest(handler, "POST", api+"/join", "{}", nil)
	readGameRoom(t, joined)
	guest := joined.Result().Cookies()[0]
	start := readGameRoom(t, sendRequest(handler, "POST", api+"/start", "{}", host)).Game
	if start == nil || start.Clock == nil || start.Clock.Deadline == nil {
		t.Fatalf("game started without a timed opening: %+v", start)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE rooms SET game_revision = game_revision + 1 WHERE id = $1", room.ID); err == nil {
		t.Fatal("an older writer advanced the board without the clock")
	}
	if _, err := pool.Exec(t.Context(), "UPDATE rooms SET clock_deadline = clock_timestamp() - interval '1 second' WHERE id = $1", room.ID); err != nil {
		t.Fatal(err)
	}
	players := [2]*http.Cookie{host, guest}
	// A draft arriving after the deadline resolves the old match.
	move := moveBody(t, start.Revision, start.LegalMoves[0])
	sendRequest(handler, "POST", api+"/moves", move, players[start.Turn-1])
	old := readGameRoom(t, sendRequest(handler, "GET", api, "", guest))
	if !old.Game.Finished || old.Game.Clock == nil || old.Game.Clock.Deadline != nil {
		t.Fatalf("expired game not finished: %+v", old.Game)
	}
	readGameRoom(t, sendRequest(handler, "POST", api+"/rematch-offer", `{"attempt":1,"response":"offer"}`, host))
	checkLegacyRematchRollback(t, pool, room.ID, "room_rematch_clock_rules")
	accept := func() database.Room {
		return readGameRoom(t, sendRequest(handler, "POST", api+"/rematch-offer", `{"attempt":1,"response":"accept"}`, guest))
	}
	ready := accept()
	if ready.HumanRematch == nil || ready.HumanRematch.Status != "ready" {
		t.Fatalf("rematch not ready: %+v", ready.HumanRematch)
	}
	next := readGameRoom(t, sendRequest(handler, "GET", "/api/rooms/"+ready.HumanRematch.RoomSlug, "", guest))
	if next.Slug == old.Slug || next.YourSeat != 2 || next.ClockRules == nil || *next.ClockRules != *room.ClockRules ||
		next.Game == nil || next.Game.MatchID == start.MatchID || next.Game.Finished || next.Game.Revision != 1 {
		t.Fatalf("rematch lost settings, seats, or fresh board: %+v", next)
	}
	clock := next.Game.Clock
	if clock == nil || clock.Deadline == nil || clock.RemainingMS != [2]int64{180000, 180000} {
		t.Fatalf("rematch carried over expired clock: %+v", clock)
	}
	if remaining := clock.Deadline.Sub(clock.ServerNow); remaining <= 0 || remaining > 3*time.Minute {
		t.Fatalf("unexpected rematch time left: %s", remaining)
	}
	again := accept()
	if again.HumanRematch == nil || again.HumanRematch.RoomSlug != next.Slug || again.Game.Clock.Deadline != nil {
		t.Fatalf("accept retry changed the finished game or rematch target: %+v", again)
	}
}

func TestSeatedRefreshSettlesOverdueClock(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	// The handler has no clock worker. Only the seated GET can settle this game.
	handler := New(pool, t.TempDir(), true)
	created := sendRequest(handler, "POST", "/api/rooms", `{"clockRules":{}}`, nil)
	room := readGameRoom(t, created)
	api := "/api/rooms/" + room.Slug
	host := created.Result().Cookies()[0]
	joined := sendRequest(handler, "POST", api+"/join", "{}", nil)
	readGameRoom(t, joined)
	guest := joined.Result().Cookies()[0]
	opening := readGameRoom(t, sendRequest(handler, "POST", api+"/start", "{}", host)).Game
	if _, err := pool.Exec(t.Context(), "UPDATE rooms SET clock_deadline = clock_timestamp() - interval '1 second' WHERE id=$1", room.ID); err != nil {
		t.Fatal(err)
	}

	stranger := sendRequest(handler, "POST", "/api/session/guest", "{}", nil).Result().Cookies()[0]
	for _, visitor := range []*http.Cookie{nil, stranger} {
		preview := readGameRoom(t, sendRequest(handler, "GET", api, "", visitor))
		if preview.Game != nil || preview.YourSeat != 0 {
			t.Fatal("invitation preview exposed an active game")
		}
	}
	var revision int
	if err := pool.QueryRow(t.Context(), "SELECT game_revision FROM rooms WHERE id=$1", room.ID).Scan(&revision); err != nil || revision != opening.Revision {
		t.Fatalf("unseated preview settled overdue game: revision %d, error %v", revision, err)
	}

	replies := make(chan *httptest.ResponseRecorder, 2)
	for _, player := range []*http.Cookie{host, guest} {
		go func() { replies <- sendRequest(handler, "GET", api, "", player) }()
	}
	var finished *database.RoomGame
	for range 2 {
		finished = readGameRoom(t, <-replies).Game
		if finished == nil || !finished.Finished || finished.Revision != opening.Revision+1 || finished.TimedOutSeat != opening.Turn || finished.Clock == nil || finished.Clock.Deadline != nil {
			t.Fatalf("seated reader received stale or duplicate result: %+v", finished)
		}
	}
	history := getHistory(t, handler, api, host, finished)
	if len(history.Events) != 2 || history.Events[1].Kind != "timeout" {
		t.Fatal("concurrent reads must record exactly one timeout after opening")
	}
}
