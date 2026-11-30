package httpapp

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
)

func TestUndoRequestsValidateSettingsAndRevision(t *testing.T) {
	handler := New(nil, t.TempDir(), true)
	const solo = "/api/solo-games"
	const start = "/api/rooms/quiet-blue-tile-table/start"
	for _, invalid := range []string{`"sometimes"`, `""`, `null`, `true`, `4`, `{}`, `[]`} {
		soloBody := `{"id":"c31b16ac-f8fa-40c5-a82f-5a9ceebdadf1","undoMode":` + invalid + `}`
		if got := sendRequest(handler, "POST", solo, soloBody, nil); got.Code != http.StatusBadRequest {
			t.Errorf("solo undo mode %s: %d %s", invalid, got.Code, got.Body)
		}
		if got := sendRequest(handler, "POST", start, `{"undoMode":`+invalid+`}`, nil); got.Code != http.StatusBadRequest {
			t.Errorf("start undo mode %s: %d %s", invalid, got.Code, got.Body)
		}
	}
	for _, invalid := range []string{`{}`, `{"revision":0}`, `{"revision":"1"}`, `{"revision":1,"undoMode":"unlimited"}`} {
		if got := sendRequest(handler, "POST", "/api/rooms/quiet-blue-tile-table/undo", invalid, nil); got.Code != http.StatusBadRequest {
			t.Errorf("undo body %s: %d %s", invalid, got.Code, got.Body)
		}
	}
}

func TestBotUndoThroughHTTP(t *testing.T) {
	dsn := dbtest.IsolatedDSN(t)
	pool := openTestDB(t, dsn)
	dist := t.TempDir()
	handler := New(pool, dist, true)
	created := sendRequest(handler, "POST", "/api/solo-games",
		`{"id":"c31b16ac-f8fa-40c5-a82f-5a9ceebdadf1","level":"beginner","variant":4,"undoMode":"once"}`, nil)
	room := readGameRoom(t, created)
	host := created.Result().Cookies()[0]
	roomPath := "/api/rooms/" + room.Slug
	opening := room.Game
	if room.Variant != 4 || opening.BotUndo == nil || opening.UndoMode != database.UndoOnce || opening.CanUndo {
		t.Fatalf("unexpected undo settings at the opening: %+v", opening)
	}
	if got := readGameRoom(t, sendRequest(handler, "POST", roomPath+"/start", `{"undoMode":"unlimited"}`, host)); !reflect.DeepEqual(got.Game, opening) {
		t.Fatal("a repeated start changed the locked setting")
	}
	move := shortRowMove(opening.LegalMoves)
	played := readGameRoom(t, sendRequest(handler, "POST", roomPath+"/moves", moveBody(t, opening.Revision, move), host)).Game
	if !played.CanUndo || played.LastMove == nil || played.LastMove.Seat != 2 || played.Round != opening.Round {
		t.Fatal("the host's draft and bot reply did not enable undo")
	}

	pool.Close()
	handler = New(openTestDB(t, dsn), dist, true)
	undoBody := fmt.Sprintf(`{"revision":%d}`, played.Revision)
	undoPath := roomPath + "/undo"
	visitor := sendRequest(handler, "POST", "/api/session/guest", "{}", nil).Result().Cookies()[0]
	if got := sendRequest(handler, "POST", undoPath, undoBody, visitor); got.Code != http.StatusForbidden {
		t.Fatalf("visitor's undo returned %d: %s", got.Code, got.Body)
	}
	restored := readGameRoom(t, sendRequest(handler, "POST", undoPath, undoBody, host)).Game
	if restored.Revision <= played.Revision || restored.CanUndo || restored.UndoMode != database.UndoOnce ||
		restored.MatchID != opening.MatchID || !reflect.DeepEqual(restored.View, opening.View) {
		t.Fatal("undo did not restore the opening with a new revision and a spent allowance")
	}
	if got := sendRequest(handler, "POST", undoPath, undoBody, host); got.Code != http.StatusConflict || got.Body.String() == "" {
		t.Fatalf("stale undo returned %d: %s", got.Code, got.Body)
	}
	played = readGameRoom(t, sendRequest(handler, "POST", roomPath+"/moves", moveBody(t, restored.Revision, move), host)).Game
	if played.CanUndo {
		t.Fatal("another draft in the same round reset the allowance")
	}
	if got := sendRequest(handler, "POST", undoPath, fmt.Sprintf(`{"revision":%d}`, played.Revision), host); got.Code != http.StatusConflict {
		t.Fatalf("second undo returned %d: %s", got.Code, got.Body)
	}
}
