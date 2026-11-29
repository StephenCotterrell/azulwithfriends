package httpapp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
)

func TestHumanRematchThroughHTTP(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := New(pool, t.TempDir(), true)
	created := sendRequest(handler, "POST", "/api/rooms", "{}", nil)
	oldRoom := readGameRoom(t, created)
	oldURL := "/api/rooms/" + oldRoom.Slug
	host := created.Result().Cookies()[0]
	guest := sendRequest(handler, "POST", oldURL+"/join", "{}", nil).Result().Cookies()[0]
	players := [2]*http.Cookie{host, guest}
	stranger := sendRequest(handler, "POST", "/api/session", `{"displayName":"Other"}`, nil).Result().Cookies()[0]
	respond := func(cookie *http.Cookie, attempt int, response string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"attempt":%d,"response":%q}`, attempt, response)
		return sendRequest(handler, "POST", oldURL+"/rematch-offer", body, cookie)
	}
	assertStatus := func(result *httptest.ResponseRecorder, attempt, offeredBy int, status string) database.HumanRematch {
		t.Helper()
		room := readGameRoom(t, result)
		if proposal := room.HumanRematch; proposal != nil && proposal.Attempt == attempt && proposal.OfferedBy == offeredBy && proposal.Status == status {
			return *proposal
		}
		t.Fatalf("wanted attempt %d from seat %d with status %q, got %+v", attempt, offeredBy, status, room.HumanRematch)
		return database.HumanRematch{}
	}
	position := readGameRoom(t, sendRequest(handler, "POST", oldURL+"/start", "{}", host)).Game
	if reply := respond(host, 1, "offer"); reply.Code != http.StatusConflict {
		t.Fatalf("offer during live play returned %d", reply.Code)
	}
	for !position.Finished {
		if position.Revision > 600 || len(position.LegalMoves) == 0 {
			t.Fatal("test strategy stopped making progress")
		}
		move := shortRowMove(position.LegalMoves)
		position = readGameRoom(t, sendRequest(handler, "POST", oldURL+"/moves", moveBody(t, position.Revision, move), players[position.Turn-1])).Game
	}
	originalHistory := getHistory(t, handler, oldURL, host, position)
	for _, visitor := range []*http.Cookie{nil, stranger} {
		if reply := respond(visitor, 1, "offer"); reply.Code != http.StatusForbidden {
			t.Fatalf("visitor offer returned %d", reply.Code)
		}
	}
	if reply := respond(host, 1, "invalid"); reply.Code != http.StatusBadRequest {
		t.Fatalf("invalid response returned %d", reply.Code)
	}

	assertStatus(respond(host, 1, "offer"), 1, 1, "offered")
	assertStatus(respond(host, 1, "offer"), 1, 1, "offered")
	assertStatus(respond(host, 1, "accept"), 1, 1, "offered")
	assertStatus(respond(guest, 1, "cancel"), 1, 1, "offered")
	assertStatus(sendRequest(handler, "GET", oldURL, "", guest), 1, 1, "offered")
	assertStatus(respond(guest, 1, "decline"), 1, 1, "declined")
	assertStatus(respond(guest, 1, "accept"), 1, 1, "declined")
	assertStatus(respond(guest, 2, "offer"), 2, 2, "offered")
	assertStatus(respond(host, 1, "decline"), 2, 2, "offered")
	assertStatus(respond(guest, 2, "cancel"), 2, 2, "cancelled")
	assertStatus(respond(host, 2, "accept"), 2, 2, "cancelled")
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM rooms").Scan(&count); err != nil || count != 1 {
		t.Fatalf("closed proposals left %d rooms, error %v", count, err)
	}

	// Opposite seats may offer the same attempt before either browser sees it.
	replies := make(chan *httptest.ResponseRecorder, 2)
	for _, cookie := range players {
		go func() { replies <- respond(cookie, 3, "offer") }()
	}
	first, second := readGameRoom(t, <-replies), readGameRoom(t, <-replies)
	if first.HumanRematch == nil || second.HumanRematch == nil ||
		first.HumanRematch.OfferedBy != second.HumanRematch.OfferedBy {
		t.Fatalf("concurrent offers did not converge on one proposal: %+v, %+v", first.HumanRematch, second.HumanRematch)
	}
	offeredBy := first.HumanRematch.OfferedBy
	ready := assertStatus(sendRequest(handler, "GET", oldURL, "", host), 3, offeredBy, "ready")
	if ready.RoomSlug == "" || ready.RoomSlug == oldRoom.Slug {
		t.Fatalf("unexpected rematch room %+v", ready)
	}
	newURL := "/api/rooms/" + ready.RoomSlug
	retryingPlayer := players[2-offeredBy]
	for range 2 {
		go func() { replies <- respond(retryingPlayer, 3, "accept") }()
	}
	for range 2 {
		if again := assertStatus(<-replies, 3, offeredBy, "ready"); again != ready {
			t.Fatalf("retry changed the rematch: %+v", again)
		}
	}
	assertStatus(respond(players[offeredBy-1], 3, "cancel"), 3, offeredBy, "ready")
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM rooms").Scan(&count); err != nil || count != 2 {
		t.Fatalf("unanimous rematch left %d rooms, error %v", count, err)
	}
	for seat, cookie := range players {
		room := readGameRoom(t, sendRequest(handler, "GET", newURL, "", cookie))
		if room.Variant != 5 || oldRoom.Variant != 5 {
			t.Fatalf("classic rematch linked boards of sizes %d and %d", oldRoom.Variant, room.Variant)
		}
		if room.Listed || room.YourSeat != seat+1 || room.Game == nil || room.Game.Finished ||
			room.Game.Round != 1 || room.Game.Revision != 1 || room.Game.MatchID == position.MatchID || room.HumanRematch != nil {
			t.Fatalf("unexpected new match for seat %d: %+v", seat+1, room)
		}
		opening := getHistory(t, handler, newURL, cookie, room.Game)
		if !opening.Complete || len(opening.Events) != 1 || opening.Events[0].Kind != "opening" {
			t.Fatal("rematch did not start a fresh history")
		}
		if history := getHistory(t, handler, oldURL, cookie, position); !reflect.DeepEqual(history, originalHistory) {
			t.Fatal("rematch changed the original history")
		}
	}
	outsider := readGameRoom(t, sendRequest(handler, "GET", oldURL, "", stranger))
	if outsider.HumanRematch != nil || outsider.Game != nil {
		t.Fatal("visitor saw the proposal or finished game")
	}
	if reply := sendRequest(handler, "POST", newURL+"/join", "{}", stranger); reply.Code != http.StatusConflict {
		t.Fatalf("visitor claimed a rematch seat: %d", reply.Code)
	}
}
