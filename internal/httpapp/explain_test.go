package httpapp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func explainPath(roomPath, matchID string, event int) string {
	return fmt.Sprintf("%s/history/explain?matchId=%s&event=%d", labsCoachRoomPath(roomPath), url.QueryEscape(matchID), event)
}

func checkExplainStatus(t *testing.T, handler http.Handler, path string, cookie *http.Cookie, want int) {
	t.Helper()
	if got := sendRequest(handler, http.MethodGet, path, "", cookie); got.Code != want {
		t.Fatalf("GET %s returned %d, want %d: %s", path, got.Code, want, got.Body)
	}
}

func TestExplainReplayDraft(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := newCoachTestHandler(t, pool)
	browser := sendRequest(handler, "POST", "/api/my-games/browser", "{}", nil)
	if browser.Code != http.StatusCreated {
		t.Fatalf("creating browser history credential: %d", browser.Code)
	}
	historyCookie := browser.Result().Cookies()[0]
	start := sendRequest(handler, "POST", "/api/solo-games", `{"id":"d2c19168-0151-4240-a19a-5251c939e350","level":"beginner"}`, historyCookie)
	room := readGameRoom(t, start)
	host := start.Result().Cookies()[0]
	path := "/api/rooms/" + room.Slug
	// The opening may already contain a bot draft. The human's next move is
	// appended at the following flat event index, regardless of the revision.
	first := len(getHistory(t, handler, path, host, room.Game).Events)
	move := shortRowMove(room.Game.LegalMoves)
	played := readGameRoom(t, sendRequest(handler, "POST", path+"/moves", moveBody(t, room.Game.Revision, move), host)).Game
	query := explainPath(path, room.Game.MatchID, first)
	checkExplainStatus(t, handler, query, host, http.StatusConflict)
	final := finishBotGame(t, handler, path, host, played)
	checkLiveCoachStatus(t, handler, path, host, liveCoachBody(t, final, nil), http.StatusConflict)
	history := getHistory(t, handler, path, host, final)
	lastHuman, bot := -1, -1
	for i, e := range history.Events {
		if e.Kind == "draft" {
			if e.Table.LastMove.Seat == 1 {
				lastHuman = i
			} else {
				bot = i
			}
		}
	}
	if lastHuman <= first || bot < 1 || history.Events[first].Table.LastMove.Move != move {
		t.Fatal("fixture lacks the expected human and bot drafts")
	}
	for _, i := range []int{first, lastHuman} {
		got := sendRequest(handler, "GET", explainPath(path, history.MatchID, i), "", host)
		if got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("explain event %d: %d, cache control %q: %s", i, got.Code, got.Header().Get("Cache-Control"), got.Body)
		}
		var report game.DraftAnalysis
		decoder := json.NewDecoder(got.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&report); err != nil {
			t.Fatal(err)
		}
		draft := history.Events[i].Table.LastMove
		want, err := game.AnalyzeClassicDraft(history.Events[i-1].Table, draft.Move)
		if err != nil || !reflect.DeepEqual(report, want) || report.Actual.Taken != draft.Count {
			t.Fatalf("event %d did not explain the recorded move and its legal alternatives: %v", i, err)
		}
		end := i
		for end+1 < len(history.Events) && (history.Events[end+1].Kind == "scoring" || history.Events[end+1].Kind == "final") {
			end++
		}
		if report.Actual.ScoreAfter != history.Events[end].Table.Players[0].Score {
			t.Fatalf("event %d reported %d points at the horizon, recorded %d", i, report.Actual.ScoreAfter, history.Events[end].Table.Players[0].Score)
		}
	}
	outsider := sendRequest(handler, "POST", "/api/session/guest", "{}", nil).Result().Cookies()[0]
	for _, cookie := range []*http.Cookie{nil, outsider, historyCookie} {
		checkExplainStatus(t, handler, query, cookie, http.StatusForbidden)
	}
	for _, i := range []int{0, bot, len(history.Events) - 1, len(history.Events)} {
		checkExplainStatus(t, handler, explainPath(path, history.MatchID, i), host, http.StatusConflict)
	}
	for _, params := range []string{"", "event=1", "matchId=x", "matchId=x&event=-1", "matchId=x&event=five",
		"matchId=x&event=1&event=2", "event=1&matchId=x&matchId=y"} {
		checkExplainStatus(t, handler, labsCoachRoomPath(path)+"/history/explain?"+params, host, http.StatusBadRequest)
	}

	// Incorrect recorded metadata must not yield an explanation just because
	// its source, color and destination happen to be legal on the prior board.
	if _, err := pool.Exec(t.Context(), `UPDATE room_history SET events =
		jsonb_set(events, '{0,table,lastMove,count}', '99') WHERE room_id=$1 AND revision=$2`, room.ID, played.Revision); err != nil {
		t.Fatal(err)
	}
	checkExplainStatus(t, handler, query, host, http.StatusConflict)
	// A match resumed under a newer writer can have only a baseline for
	// its opening. The final decision remains intact but history is partial.
	if _, err := pool.Exec(t.Context(), `UPDATE room_history SET events =
		jsonb_set(events, '{0,kind}', '"baseline"') WHERE room_id=$1 AND revision=$2`, room.ID, room.Game.Revision); err != nil {
		t.Fatal(err)
	}
	checkExplainStatus(t, handler, explainPath(path, history.MatchID, lastHuman), host, http.StatusConflict)

	fresh := readGameRoom(t, sendRequest(handler, "POST", path+"/rematch", fmt.Sprintf(`{"revision":%d}`, final.Revision), host)).Game
	freshFirst := len(getHistory(t, handler, path, host, fresh).Events)
	finishBotGame(t, handler, path, host, fresh)
	checkExplainStatus(t, handler, explainPath(path, fresh.MatchID, freshFirst), host, http.StatusOK)
	checkExplainStatus(t, handler, explainPath(path, history.MatchID, freshFirst), host, http.StatusConflict)
	// The original match remains readable in My Games after the rematch.
	// Owning a saved replay grants neither a room seat nor a coaching endpoint.
	archive := "/api/my-games/" + history.MatchID + "/replay"
	checkExplainStatus(t, handler, archive, historyCookie, http.StatusOK)
	checkExplainStatus(t, handler, archive+"/explain", historyCookie, http.StatusNotFound)
	checkExplainStatus(t, handler, "/api/my-games/account/"+history.MatchID+"/replay/explain", host, http.StatusNotFound)
}

func TestExplainAndLiveCoachRequireClassicSolo(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := newCoachTestHandler(t, pool)
	for _, mode := range []string{"Classic multiplayer", "experimental solo"} {
		t.Run(mode, func(t *testing.T) {
			path, body := "/api/rooms", "{}"
			if mode == "experimental solo" {
				path, body = "/api/solo-games", `{"id":"30ee1723-ace3-4692-8744-50f31717f41f","variant":4,"level":"beginner"}`
			}
			created := sendRequest(handler, "POST", path, body, nil)
			room := readGameRoom(t, created)
			host := created.Result().Cookies()[0]
			path = "/api/rooms/" + room.Slug
			pos := room.Game
			if mode == "Classic multiplayer" {
				joined := sendRequest(handler, "POST", path+"/join", "{}", nil)
				readGameRoom(t, joined)
				seats := [2]*http.Cookie{host, joined.Result().Cookies()[0]}
				pos = readGameRoom(t, sendRequest(handler, "POST", path+"/start", "{}", host)).Game
				for _, seat := range seats {
					checkLiveCoachStatus(t, handler, path, seat, liveCoachBody(t, pos, nil), http.StatusConflict)
				}
				for !pos.Finished {
					if pos.Revision > 600 {
						t.Fatal("multiplayer game stalled")
					}
					move := moveBody(t, pos.Revision, shortRowMove(pos.LegalMoves))
					pos = readGameRoom(t, sendRequest(handler, "POST", path+"/moves", move, seats[pos.Turn-1])).Game
				}
			} else {
				checkLiveCoachStatus(t, handler, path, host, liveCoachBody(t, pos, nil), http.StatusConflict)
				pos = finishBotGame(t, handler, path, host, pos)
			}
			history := getHistory(t, handler, path, host, pos)
			for i, e := range history.Events {
				if e.Kind == "draft" && e.Table.LastMove.Seat == 1 {
					checkExplainStatus(t, handler, explainPath(path, history.MatchID, i), host, http.StatusConflict)
					return
				}
			}
			t.Fatal("expected a completed match with a seat-one draft")
		})
	}
}

func TestExplainRejectsInconsistentRoundScore(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := newCoachTestHandler(t, pool)
	created := sendRequest(handler, "POST", "/api/solo-games", `{"id":"c26534cc-0fca-4339-a5d0-9e21d13ffd82","level":"beginner"}`, nil)
	room := readGameRoom(t, created)
	host := created.Result().Cookies()[0]
	path := "/api/rooms/" + room.Slug

	// Start this test recording at the CLI fixture's last human decision.
	// The normal HTTP move writes its draft, scoring and final checkpoints.
	data, err := os.ReadFile("../../cmd/coach/testdata/final-scoring.json")
	if err != nil {
		t.Fatal(err)
	}
	var decision struct {
		Actual game.Move
	}
	if err := json.Unmarshal(data, &decision); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `WITH fixture AS (
		UPDATE rooms SET game_state=($2::jsonb->'table') || '{"firstSeat":1}'
		WHERE id=$1 RETURNING id, game_revision
	) UPDATE room_history SET events=jsonb_build_array(jsonb_build_object('kind','opening','table',$2::jsonb->'table'))
	FROM fixture WHERE room_id=fixture.id AND revision=fixture.game_revision`, room.ID, string(data)); err != nil {
		t.Fatal(err)
	}
	t.Run("live coach stops at the final draft", func(t *testing.T) {
		hint := getLiveCoach(t, handler, path, host, liveCoachBody(t, room.Game, &decision.Actual))
		if hint.ReplyToPick != nil || hint.ReplyToPrediction != nil || hint.Prediction == nil ||
			!hint.Prediction.GameEnded || hint.Prediction.ScoreAfter != 65 {
			t.Fatalf("expected the known 65-point finish with no further reply, got %+v", hint)
		}
	})
	final := readGameRoom(t, sendRequest(handler, "POST", path+"/moves", moveBody(t, room.Game.Revision, decision.Actual), host)).Game
	if !final.Finished || final.Players[0].Score != 65 {
		t.Fatalf("expected the recorded 65-point finish, got %+v", final.Table)
	}
	query := explainPath(path, final.MatchID, 1)
	checkExplainStatus(t, handler, query, host, http.StatusOK)
	// Change the pre-bonus total only. The draft, the final checkpoint and
	// the live head still agree on the move and the finished 65-point score.
	if _, err := pool.Exec(t.Context(), `UPDATE room_history SET events =
		jsonb_set(events, '{1,table,players,0,score}', '99') WHERE room_id=$1 AND revision=$2`, room.ID, final.Revision); err != nil {
		t.Fatal(err)
	}
	checkExplainStatus(t, handler, query, host, http.StatusConflict)
}
