package httpapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestVariantCreationRejectsInvalidSettingsBeforeWriting(t *testing.T) {
	handler := New(nil, t.TempDir(), true)
	const id = "27d42c85-7899-481f-83e0-34c5caddf918"
	for _, value := range []string{"0", "3", "5", "8", "4.5", `"6"`, "null", "true", "{}", "[]"} {
		for path, body := range map[string]string{
			"/api/rooms":      `{"variant":` + value + `}`,
			"/api/solo-games": `{"id":"` + id + `","variant":` + value + `}`,
		} {
			response := sendRequest(handler, "POST", path, body, nil)
			if response.Code != http.StatusBadRequest || len(response.Result().Cookies()) != 0 {
				t.Fatalf("%s accepted variant %s: %d", path, value, response.Code)
			}
		}
	}
	for path, body := range map[string]string{
		"/api/rooms":                               `{"variant":4,"listed":true}`,
		"/api/rooms/quiet-blue-tile-table/start":   `{"variant":7}`,
		"/api/rooms/quiet-blue-tile-table/join":    `{"variant":6}`,
		"/api/rooms/quiet-blue-tile-table/rematch": `{"revision":15,"variant":4}`,
	} {
		if r := sendRequest(handler, "POST", path, body, nil); r.Code != http.StatusBadRequest {
			t.Fatalf("%s accepted settings %s: %d", path, body, r.Code)
		}
	}
	for _, size := range []int{4, 6, 7} {
		rejected := []game.BotLevel{game.BotNoob, game.BotCompetitive, game.BotTactical, game.BotAdvanced, game.BotMaster}
		if size == 4 {
			rejected = append(rejected, game.BotIntermediate)
		}
		for _, level := range rejected {
			body := fmt.Sprintf(`{"id":%q,"variant":%d,"level":%q}`, id, size, level)
			r := sendRequest(handler, "POST", "/api/solo-games", body, nil)
			if r.Code != http.StatusBadRequest || len(r.Result().Cookies()) != 0 {
				t.Fatalf("size %d accepted %s: %d", size, level, r.Code)
			}
		}
	}
}

func assertBoardSize(t *testing.T, room database.Room, size int) {
	t.Helper()
	if room.Variant != size || room.Listed || room.Game == nil || room.Game.Variant != size || len(room.Game.Factories) != size {
		t.Fatalf("unexpected room/board dimensions: room size %d, expected %d, game %+v", room.Variant, size, room.Game)
	}
	for _, p := range room.Game.Players {
		if len(p.Lines) != size || len(p.Wall) != size {
			t.Fatalf("invalid rows in size %d", size)
		}
		for _, row := range p.Wall {
			if len(row) != size {
				t.Fatalf("wall row has %d columns, expected %d", len(row), size)
			}
		}
	}
}

func TestPrivateVariantInvitesAndRematches(t *testing.T) {
	for _, size := range []int{4, 6, 7} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			pool := openTestDB(t, dbtest.IsolatedDSN(t))
			handler := New(pool, t.TempDir(), true)
			created := sendRequest(handler, "POST", "/api/rooms", fmt.Sprintf(`{"variant":%d}`, size), nil)
			room := readGameRoom(t, created)
			host := created.Result().Cookies()[0]
			path := "/api/rooms/" + room.Slug
			if room.Variant != size || room.Listed || created.Header().Get("Location") != "/experimental/room/"+room.Slug {
				t.Fatalf("unexpected invite: %+v", room)
			}
			if readGameRoom(t, sendRequest(handler, "GET", path, "", nil)).Variant != size {
				t.Fatal("preview lost size")
			}
			if _, err := pool.Exec(t.Context(), "UPDATE rooms SET variant = 5 WHERE id = $1", room.ID); err == nil {
				t.Fatal("a waiting room changed the size its invitation promised")
			}
			for suffix, body := range map[string]string{
				"/listing": `{"listed":true}`,
				"/bot":     `{"enabled":true,"level":"competitive"}`,
				"/join":    `{"fromLobby":true}`,
			} {
				if r := sendRequest(handler, "POST", path+suffix, body, host); r.Code != http.StatusConflict {
					t.Fatalf("%s: %d", suffix, r.Code)
				}
			}
			bot := readGameRoom(t, sendRequest(handler, "POST", path+"/bot", `{"enabled":true}`, host))
			if bot.Seats[1].BotLevel != game.BotBeginner {
				t.Fatal("waiting-room bot is not Beginner")
			}
			harder := sendRequest(handler, "POST", path+"/bot", `{"enabled":true,"level":"intermediate"}`, host)
			if size == 4 {
				if harder.Code != http.StatusConflict {
					t.Fatalf("four-color waiting room accepted Intermediate: %d", harder.Code)
				}
			} else {
				if readGameRoom(t, harder).Seats[1].BotLevel != game.BotIntermediate {
					t.Fatal("waiting-room bot did not switch to Intermediate")
				}
				repeated := sendRequest(handler, "POST", path+"/bot", `{"enabled":true}`, host)
				if readGameRoom(t, repeated).Seats[1].BotLevel != game.BotIntermediate {
					t.Fatal("repeat add without a level changed the selected bot")
				}
			}
			readGameRoom(t, sendRequest(handler, "POST", path+"/bot", `{"enabled":false}`, host))
			joined := sendRequest(handler, "POST", path+"/join", "{}", nil)
			if readGameRoom(t, joined).YourSeat != 2 {
				t.Fatal("invite did not claim second seat")
			}
			guests := [2]*http.Cookie{host, joined.Result().Cookies()[0]}
			started := readGameRoom(t, sendRequest(handler, "POST", path+"/start", "{}", host))
			assertBoardSize(t, started, size)
			position := started.Game
			for !position.Finished {
				if position.Revision > 700 || len(position.LegalMoves) == 0 {
					t.Fatal("variant game stalled")
				}
				actor := guests[position.Turn-1]
				position = readGameRoom(t, sendRequest(handler, "POST", path+"/moves", moveBody(t, position.Revision, shortRowMove(position.LegalMoves)), actor)).Game
			}
			history := getHistory(t, handler, path, guests[1], position)
			for _, e := range history.Events {
				if e.Table.Variant != size || len(e.Table.Factories) != size {
					t.Fatal("history changed size")
				}
			}
			readGameRoom(t, sendRequest(handler, "POST", path+"/rematch-offer", `{"attempt":1,"response":"offer"}`, host))
			t.Run("legacy rematch writer rolls back", func(t *testing.T) {
				checkLegacyRematchRollback(t, pool, room.ID, "room_rematch_variant")
			})
			ready := readGameRoom(t, sendRequest(handler, "POST", path+"/rematch-offer", `{"attempt":1,"response":"accept"}`, guests[1]))
			next := readGameRoom(t, sendRequest(handler, "GET", "/api/rooms/"+ready.HumanRematch.RoomSlug, "", guests[1]))
			assertBoardSize(t, next, size)
			if next.YourSeat != 2 || next.Game.Round != 1 || next.ID == room.ID {
				t.Fatal("rematch did not restore the pair into a new game")
			}
		})
	}
}

// Replay a legacy writer creating a default Classic, untimed room for a pending
// offer. A later retry through the current HTTP handler must still succeed.
func checkLegacyRematchRollback(t *testing.T, pool *pgxpool.Pool, sourceID, wantConstraint string) {
	t.Helper()
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var targetID string
	if err := tx.QueryRow(ctx, "INSERT INTO rooms DEFAULT VALUES RETURNING id::text").Scan(&targetID); err != nil {
		t.Fatal(err)
	}
	seats, err := tx.Exec(ctx, `
		INSERT INTO room_seats (room_id, number, player_id)
		SELECT $1, number, player_id FROM room_seats WHERE room_id = $2 AND NOT is_bot`, targetID, sourceID)
	if err != nil || seats.RowsAffected() != 2 {
		t.Fatalf("legacy copy of both human seats: %v", err)
	}
	_, err = tx.Exec(ctx, "UPDATE room_rematches SET status = 'ready', new_room_id = $2 WHERE room_id = $1", sourceID, targetID)
	var violation *pgconn.PgError
	if !errors.As(err, &violation) || violation.Code != "23514" || violation.ConstraintName != wantConstraint {
		t.Fatalf("wanted a mismatched-rematch violation, got %v", err)
	}
	if err := tx.Commit(ctx); !errors.Is(err, pgx.ErrTxCommitRollback) {
		t.Fatalf("legacy rematch did not roll back on commit: %v", err)
	}
	var orphan, offerIntact bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM rooms WHERE id = $2) OR EXISTS (SELECT 1 FROM room_seats WHERE room_id = $2),
		       EXISTS (SELECT 1 FROM room_rematches WHERE room_id = $1 AND status = 'offered' AND new_room_id IS NULL)`,
		sourceID, targetID).Scan(&orphan, &offerIntact); err != nil || orphan || !offerIntact {
		t.Fatalf("legacy retry left an orphan or changed the offer: orphan=%v, offer intact=%v, error=%v", orphan, offerIntact, err)
	}
}

func TestExperimentalSoloDifficultyOptions(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := New(pool, t.TempDir(), true)
	for _, size := range []int{4, 6, 7} {
		levels := []game.BotLevel{"", game.BotBeginner}
		if size != 4 {
			levels = append(levels, game.BotIntermediate)
		}
		for index, level := range levels {
			id := fmt.Sprintf("d06873e1-f6c4-47af-8554-%012d", size*10+index)
			request := map[string]any{"id": id, "variant": size}
			want := level
			if level == "" {
				want = game.BotBeginner
			} else {
				request["level"] = level
			}
			body, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			r := sendRequest(handler, "POST", "/api/solo-games", string(body), nil)
			room := readGameRoom(t, r)
			host := r.Result().Cookies()[0]
			reloaded := readGameRoom(t, sendRequest(handler, "GET", "/api/rooms/"+room.Slug, "", host))
			if reloaded.Game == nil || reloaded.Game.Variant != size || !reloaded.Seats[1].IsBot || reloaded.Seats[1].BotLevel != want {
				t.Fatalf("size %d, level %q reloaded with seats %+v", size, level, reloaded.Seats)
			}
		}
	}
}

func TestExperimentalSoloRetriesResumeAndRematch(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := New(pool, t.TempDir(), true)
	const create = "/api/solo-games"
	const id = "8f886bb6-cfd6-4102-9af7-c8ad11a44b9c"
	classicReply := sendRequest(handler, "POST", create, `{"id":"eb06cb19-b9cb-4180-a879-c0acd7fd71e1","level":"beginner"}`, nil)
	classic := readGameRoom(t, classicReply)
	host := classicReply.Result().Cookies()[0]
	body := `{"id":"` + id + `","variant":7,"level":"intermediate"}`
	reply := sendRequest(handler, "POST", create, body, host)
	seven := readGameRoom(t, reply)
	assertBoardSize(t, seven, 7)
	if seven.Seats[1].BotLevel != game.BotIntermediate || reply.Header().Get("Location") != "/experimental/room/"+seven.Slug {
		t.Fatal("wrong experimental solo settings")
	}
	for _, retry := range []string{`{"id":"` + id + `"}`, `{"id":"` + id + `","variant":6}`} {
		if r := sendRequest(handler, "POST", create, retry, host); r.Code != http.StatusConflict {
			t.Fatalf("cross-variant retry %s returned %d", retry, r.Code)
		}
	}
	// The committed seat wins if a retry carries a different valid selection.
	retry := sendRequest(handler, "POST", create, `{"id":"`+id+`","variant":7,"level":"beginner"}`, host)
	if r := readGameRoom(t, retry); r.ID != seven.ID || r.Game.MatchID != seven.Game.MatchID || r.Seats[1].BotLevel != game.BotIntermediate {
		t.Fatal("same-variant retry lost the match or changed its opponent")
	}

	applied := sendRequest(handler, "GET", "/api/lobby", "", host)
	var lobby struct {
		Rooms      []database.LobbyRoom
		ResumeGame string
	}
	if err := json.Unmarshal(applied.Body.Bytes(), &lobby); err != nil || lobby.ResumeGame != classic.Slug || len(lobby.Rooms) != 0 {
		t.Fatalf("experimental game leaked into Classic lobby: %s", applied.Body)
	}
	var exp database.ResumableGame
	resume := sendRequest(handler, "GET", "/api/experimental/resume", "", host)
	if err := json.Unmarshal(resume.Body.Bytes(), &exp); err != nil || exp.Slug != seven.Slug || exp.Variant != 7 {
		t.Fatalf("experimental resume: %s", resume.Body)
	}
	if anon := sendRequest(handler, "GET", "/api/experimental/resume", "", nil); anon.Body.String() != "{}\n" {
		t.Fatalf("anonymous resume leaked an invite: %s", anon.Body)
	}

	path := "/api/rooms/" + seven.Slug
	final := finishBotGame(t, handler, path, host, seven.Game)
	if got := sendRequest(handler, "GET", "/api/experimental/resume", "", host); got.Body.String() != "{}\n" {
		t.Fatalf("unexpected resume after finish: %s", got.Body)
	}
	rematch := readGameRoom(t, sendRequest(handler, "POST", path+"/rematch", fmt.Sprintf(`{"revision":%d}`, final.Revision), host))
	assertBoardSize(t, rematch, 7)
	if rematch.ID != seven.ID || rematch.Game.MatchID == final.MatchID || rematch.Game.Round != 1 || rematch.Seats[1].BotLevel != game.BotIntermediate {
		t.Fatal("bot rematch failed")
	}
	if history := getHistory(t, handler, path, host, rematch.Game); history.Events[0].Table.Variant != 7 {
		t.Fatal("bot rematch lost size in its opening history")
	}

	// A mixed-version writer that drops the format would make an experimental board unreadable.
	for _, sql := range []string{`UPDATE rooms SET game_state=game_state - 'variant' WHERE id=$1`, `UPDATE rooms SET listed_at=now() WHERE id=$1`} {
		if _, err := pool.Exec(t.Context(), sql, seven.ID); err == nil {
			t.Fatal("storage accepted an inconsistent experimental room")
		}
	}
}
