package httpapp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func liveCoachBody(t *testing.T, pos *database.RoomGame, prediction *game.Move) string {
	t.Helper()
	request := struct {
		MatchID    string     `json:"matchId"`
		Revision   int        `json:"revision"`
		Prediction *game.Move `json:"prediction,omitempty"`
	}{pos.MatchID, pos.Revision, prediction}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func checkLiveCoachStatus(t *testing.T, handler http.Handler, path string, cookie *http.Cookie, body string, want int) {
	t.Helper()
	if got := sendRequest(handler, "POST", labsCoachRoomPath(path)+"/coach", body, cookie); got.Code != want {
		t.Fatalf("coach request %s returned %d, want %d: %s", body, got.Code, want, got.Body)
	}
}

type liveCoachReply struct {
	Move          game.Move `json:"move"`
	Taken         int       `json:"taken"`
	Placed        int       `json:"placed"`
	CompletedLine bool      `json:"completedLine"`
}

type liveCoachResponse struct {
	MatchID           string              `json:"matchId"`
	Revision          int                 `json:"revision"`
	Round             int                 `json:"round"`
	Pick              game.DraftBranch    `json:"pick"`
	Prediction        *game.DraftBranch   `json:"prediction"`
	Alternatives      []game.DraftBranch  `json:"alternatives"`
	Previews          []game.DraftPreview `json:"previews"`
	ReplyToPick       *liveCoachReply     `json:"replyToPick"`
	ReplyToPrediction *liveCoachReply     `json:"replyToPrediction"`
}

func getLiveCoach(t *testing.T, handler http.Handler, path string, cookie *http.Cookie, body string) liveCoachResponse {
	t.Helper()
	got := sendRequest(handler, "POST", labsCoachRoomPath(path)+"/coach", body, cookie)
	if got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("coach returned %d (cache control %q): %s", got.Code, got.Header().Get("Cache-Control"), got.Body)
	}
	var hint liveCoachResponse
	decoder := json.NewDecoder(got.Body)
	decoder.DisallowUnknownFields() // Include only the public coaching facts.
	if err := decoder.Decode(&hint); err != nil {
		t.Fatal(err)
	}
	return hint
}

func checkLiveReply(t *testing.T, opening game.Table, branch game.DraftBranch, reply *liveCoachReply) {
	t.Helper()
	s := game.State{Table: opening}
	s.Table = s.PublicTable()
	if err := s.Apply(1, branch.Move); err != nil {
		t.Fatal(err)
	}
	if reply == nil || !slices.Contains(s.View().LegalMoves, reply.Move) {
		t.Fatalf("expected a legal visible reply to %+v, got %+v", branch.Move, reply)
	}
	row := reply.Move.Row
	previous := 0
	if row > 0 {
		previous = s.Players[1].Lines[row-1].Count
	}
	events, err := s.ApplyRecorded(2, reply.Move)
	if err != nil {
		t.Fatal(err)
	}
	after := events[0].Table
	placed := 0
	if row > 0 {
		placed = after.Players[1].Lines[row-1].Count - previous
	}
	if reply.Taken != after.LastMove.Count || reply.Placed != placed || reply.CompletedLine != (row > 0 && previous+placed == row) {
		t.Fatalf("reply feedback disagrees with recorded placement: %+v", reply)
	}
}

func TestLiveCoachReadsTheCurrentHumanPosition(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := newCoachTestHandler(t, pool)
	created := sendRequest(handler, "POST", "/api/solo-games",
		`{"id":"690072aa-47bf-488b-9fb2-c770a788cf9c","level":"beginner","undoMode":"once"}`, nil)
	room := readGameRoom(t, created)
	host := created.Result().Cookies()[0]
	path, opening := "/api/rooms/"+room.Slug, room.Game
	history := getHistory(t, handler, path, host, opening)
	storedState := func() string {
		t.Helper()
		var state string
		if err := pool.QueryRow(t.Context(), "SELECT game_state::text FROM rooms WHERE id=$1", room.ID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	originalState := storedState()
	wantPick, ok := (game.State{Table: opening.Table}).BotMoveAtLevel(game.BotCompetitive)
	other := slices.IndexFunc(opening.LegalMoves, func(m game.Move) bool { return m != wantPick })
	if !ok || other < 0 {
		t.Fatal("expected a coach pick and other legal choices in the opening")
	}
	for _, prediction := range []*game.Move{nil, &wantPick, &opening.LegalMoves[other]} {
		hint := getLiveCoach(t, handler, path, host, liveCoachBody(t, opening, prediction))
		if hint.MatchID != opening.MatchID || hint.Revision != opening.Revision || hint.Round != opening.Round || hint.Pick.Move != wantPick {
			t.Fatalf("coach returned a pick for the wrong turn: %+v", hint)
		}
		if (hint.Prediction == nil) != (prediction == nil) || (prediction != nil && hint.Prediction.Move != *prediction) {
			t.Fatalf("coach changed the requested prediction: got %+v, want %v", hint.Prediction, prediction)
		}
		checkLiveReply(t, opening.Table, hint.Pick, hint.ReplyToPick)
		branches := append([]game.DraftBranch{hint.Pick}, hint.Alternatives...)
		if prediction != nil && *prediction != wantPick {
			checkLiveReply(t, opening.Table, *hint.Prediction, hint.ReplyToPrediction)
			branches = append(branches, *hint.Prediction)
		} else if hint.ReplyToPrediction != nil || (prediction != nil && *hint.Prediction != hint.Pick) {
			t.Fatal("direct or matching pick generated a second or different consequence")
		}
		if len(branches) != 3 {
			t.Fatalf("expected a pick and two distinct comparisons on an open board, got %d", len(branches))
		}
		seen := make(map[game.Move]bool)
		for _, branch := range branches {
			if seen[branch.Move] || !slices.Contains(opening.LegalMoves, branch.Move) {
				t.Fatalf("duplicate or illegal live comparison %+v", branch.Move)
			}
			seen[branch.Move] = true
			want, err := game.AnalyzeClassicDraft(opening.Table, branch.Move)
			if err != nil || branch != want.Actual {
				t.Fatalf("live move %+v has incorrect score impacts: %v", branch.Move, err)
			}
		}
	}

	body := liveCoachBody(t, opening, nil)
	checkLiveCoachStatus(t, handler, path, nil, body, http.StatusForbidden)
	outsider := sendRequest(handler, "POST", "/api/session/guest", "{}", nil).Result().Cookies()[0]
	checkLiveCoachStatus(t, handler, path, outsider, body, http.StatusForbidden)
	illegal := game.Move{Source: 100, Row: 1, Color: "blue"}
	checkLiveCoachStatus(t, handler, path, host, liveCoachBody(t, opening, &illegal), http.StatusConflict)
	checkLiveCoachStatus(t, handler, path, host, fmt.Sprintf(`{"matchId":"stale","revision":%d}`, opening.Revision), http.StatusConflict)
	checkLiveCoachStatus(t, handler, path, host, fmt.Sprintf(`{"matchId":%q,"revision":%d,"prediction":{"color":"red"}}`,
		opening.MatchID, opening.Revision), http.StatusBadRequest)
	after := readGameRoom(t, sendRequest(handler, "GET", path, "", host)).Game
	if originalState != storedState() || !reflect.DeepEqual(opening, after) || !reflect.DeepEqual(history, getHistory(t, handler, path, host, after)) {
		t.Fatal("requesting advice changed the board, private supply, undo controls or replay")
	}
	played := readGameRoom(t, sendRequest(handler, "POST", path+"/moves", moveBody(t, opening.Revision, wantPick), host)).Game
	checkLiveCoachStatus(t, handler, path, host, body, http.StatusConflict)
	if !played.CanUndo {
		t.Fatal("expected a saved undo checkpoint after the opening draft")
	}
	beforeReveal := storedRoomAndHistory(t, pool, room.ID)
	checkBotPickStatus(t, handler, path, liveCoachBody(t, played, nil), host, http.StatusOK)
	if beforeReveal != storedRoomAndHistory(t, pool, room.ID) {
		t.Fatal("the bot reveal changed the saved game, undo checkpoint or replay")
	}
	undone := readGameRoom(t, sendRequest(handler, "POST", path+"/undo", fmt.Sprintf(`{"revision":%d}`, played.Revision), host)).Game
	if undone.Revision <= played.Revision || !reflect.DeepEqual(opening.Table, undone.Table) {
		t.Fatal("undo did not restore the initial board at a new revision")
	}
	checkLiveCoachStatus(t, handler, path, host, body, http.StatusConflict)
	checkLiveCoachStatus(t, handler, path, host, liveCoachBody(t, undone, nil), http.StatusOK)
	// Normally the bot finishes in the same transaction. A non-human head
	// must never be treated as the seated visitor's decision.
	if _, err := pool.Exec(t.Context(), `UPDATE rooms SET game_state=jsonb_set(game_state,'{turn}','2') WHERE id=$1`, room.ID); err != nil {
		t.Fatal(err)
	}
	checkLiveCoachStatus(t, handler, path, host, liveCoachBody(t, undone, nil), http.StatusConflict)
}
