package httpapp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Include private supply and shuffle seed, undo checkpoints, clocks, revision
// and recorded events so a reveal cannot consume state invisibly to the UI.
func storedRoomAndHistory(t *testing.T, pool *pgxpool.Pool, roomID string) string {
	t.Helper()
	var snapshot string
	if err := pool.QueryRow(t.Context(), `SELECT jsonb_build_array(to_jsonb(r),
		(SELECT jsonb_agg(to_jsonb(h) ORDER BY revision) FROM room_history h WHERE h.room_id = r.id))::text
		FROM rooms r WHERE r.id=$1`, roomID).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func checkBotPickStatus(t *testing.T, handler http.Handler, path, body string, cookie *http.Cookie, want int) {
	t.Helper()
	if got := sendRequest(handler, "POST", labsCoachRoomPath(path)+"/bot-pick", body, cookie); got.Code != want {
		t.Fatalf("bot-pick returned %d, want %d: %s", got.Code, want, got.Body)
	}
}

func TestBotPickUsesConfiguredOpponentFromHumanSeat(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := newCoachTestHandler(t, pool)
	data, err := os.ReadFile("../../cmd/coach/testdata/earlier-turn.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Table game.Table }
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	position := game.State{Table: fixture.Table}
	legal := position.View().LegalMoves
	picks := make(map[game.BotLevel]game.Move)
	levels := []game.BotLevel{game.BotNoob, game.BotBeginner, game.BotIntermediate, game.BotCompetitive,
		game.BotTactical, game.BotAdvanced, game.BotMaster}
	for i, level := range levels {
		body := fmt.Sprintf(`{"id":"1f94cacb-e3bc-4a22-ae83-%012d","level":%q,"undoMode":"once"}`, i+1, level)
		created := sendRequest(handler, "POST", "/api/solo-games", body, nil)
		room := readGameRoom(t, created)
		host := created.Result().Cookies()[0]
		path := "/api/rooms/" + room.Slug
		// Start each recording from the same reachable human decision. Leave
		// the private supply of each independently dealt game intact.
		if _, err := pool.Exec(t.Context(), `WITH head AS (
			UPDATE rooms SET game_state=game_state || ($2::jsonb->'table') WHERE id=$1 RETURNING id,game_revision
		) UPDATE room_history SET events=jsonb_build_array(jsonb_build_object('kind','opening','table',$2::jsonb->'table'))
		FROM head WHERE room_id=head.id AND revision=head.game_revision`, room.ID, string(data)); err != nil {
			t.Fatal(err)
		}
		request := liveCoachBody(t, room.Game, nil)
		want, ok := position.BotMoveAtLevel(level)
		if !ok {
			t.Fatalf("no %s move in the saved position", level)
		}
		before := storedRoomAndHistory(t, pool, room.ID)
		repeats := 1
		if level == game.BotNoob {
			repeats = 2
		}
		for range repeats {
			got := sendRequest(handler, "POST", labsCoachRoomPath(path)+"/bot-pick", request, host)
			if got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s reveal returned %d: %s", level, got.Code, got.Body)
			}
			var pick struct {
				MatchID    string        `json:"matchId"`
				Revision   int           `json:"revision"`
				Difficulty game.BotLevel `json:"difficulty"`
				Move       game.Move     `json:"move"`
			}
			dec := json.NewDecoder(got.Body)
			dec.DisallowUnknownFields()
			if err := dec.Decode(&pick); err != nil {
				t.Fatal(err)
			}
			if pick.MatchID != room.Game.MatchID || pick.Revision != room.Game.Revision || pick.Difficulty != level ||
				pick.Move != want || !slices.Contains(legal, pick.Move) {
				t.Fatalf("%s reveal %+v, want its legal seat-one move %+v", level, pick, want)
			}
			picks[level] = pick.Move
		}
		if before != storedRoomAndHistory(t, pool, room.ID) {
			t.Fatalf("revealing the %s move changed the room or its replay", level)
		}
		if i == 0 {
			visitor := sendRequest(handler, "POST", "/api/session/guest", "{}", nil).Result().Cookies()[0]
			for _, cookie := range []*http.Cookie{nil, visitor} {
				checkBotPickStatus(t, handler, path, request, cookie, http.StatusForbidden)
			}
			checkBotPickStatus(t, handler, path, "{}", host, http.StatusBadRequest)
			checkBotPickStatus(t, handler, path, fmt.Sprintf(`{"matchId":%q,"revision":%d}`, room.Game.MatchID, room.Game.Revision+1), host, http.StatusConflict)
			if _, err := pool.Exec(t.Context(), `UPDATE rooms SET game_state=jsonb_set(game_state,'{turn}','2') WHERE id=$1`, room.ID); err != nil {
				t.Fatal(err)
			}
			checkBotPickStatus(t, handler, path, request, host, http.StatusConflict)
		}
	}
	// Noob completes the first line; Beginner fits two tiles on the third.
	if picks[game.BotNoob] != (game.Move{Source: 0, Color: "yellow", Row: 1}) ||
		picks[game.BotBeginner] != (game.Move{Source: 2, Color: "white", Row: 3}) {
		t.Fatalf("did not preserve the opposing priorities on this saved turn: %+v", picks)
	}
}

func TestBotPickUnavailableInClockedHumanRoom(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := newCoachTestHandler(t, pool)
	created := sendRequest(handler, "POST", "/api/rooms", `{"clockRules":{"initialMinutes":3}}`, nil)
	room := readGameRoom(t, created)
	path, host := "/api/rooms/"+room.Slug, created.Result().Cookies()[0]
	joined := sendRequest(handler, "POST", path+"/join", "{}", nil)
	readGameRoom(t, joined)
	started := readGameRoom(t, sendRequest(handler, "POST", path+"/start", "{}", host)).Game
	if started.Clock == nil || started.Clock.Deadline == nil {
		t.Fatal("expected a running chess clock")
	}
	before := storedRoomAndHistory(t, pool, room.ID)
	for _, cookie := range []*http.Cookie{host, joined.Result().Cookies()[0]} {
		checkBotPickStatus(t, handler, path, liveCoachBody(t, started, nil), cookie, http.StatusConflict)
	}
	if before != storedRoomAndHistory(t, pool, room.ID) {
		t.Fatal("attempted multiplayer reveal changed a clock or the recording")
	}
}
