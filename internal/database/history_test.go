package database_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func TestTimeoutPreservesScoreAndOriginalHistoryAfterRematch(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	seats := [2]database.RoomSession{guestSession(), guestSession()}
	rules := database.ClockRules{InitialMinutes: 3, IncrementSeconds: 2}
	room, _, err := database.CreateRoom(ctx, pool, seats[0], database.RoomOptions{Variant: 5, ClockRules: &rules})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.JoinRoom(ctx, pool, room.ID, seats[1], false); err != nil {
		t.Fatal(err)
	}
	room, err = database.StartGame(ctx, pool, room.ID, seats[0].NewHash, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	// The last factory tile scores one point for the opening player, who
	// also starts round two. The timeout must preserve that 1–0 lead.
	if _, err := pool.Exec(ctx, `
		WITH opening AS (
			UPDATE rooms SET game_state = jsonb_set(game_state, '{factories}', '[["blue"], [], [], [], []]')
			WHERE id = $1 RETURNING id, game_state->'factories' AS factories
		)
		UPDATE room_history SET events = jsonb_set(events, '{0,table,factories}', opening.factories)
		FROM opening WHERE room_id = opening.id AND revision = 1`, room.ID); err != nil {
		t.Fatal(err)
	}
	leader := room.Game.Turn
	room, err = database.PlayMove(ctx, pool, room.ID, seats[leader-1].NewHash, room.Game.Revision, game.Move{Source: 1, Color: "blue", Row: 1})
	if err != nil {
		t.Fatal(err)
	}
	before := room.Game
	if before.Turn != leader || before.Players[leader-1].Score != 1 || before.Players[2-leader].Score != 0 {
		t.Fatalf("unexpected scores or turn after scoring: %+v", before.Table)
	}
	recorded := func(slug string, seat int) database.MatchHistory {
		t.Helper()
		h, err := database.GetHistory(ctx, pool, slug, seats[seat-1].NewHash)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	prior := recorded(room.Slug, leader)
	if _, err := pool.Exec(ctx, "UPDATE rooms SET clock_deadline = clock_timestamp() - interval '1 second' WHERE id = $1", room.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := database.ExpireDueClocks(ctx, pool, 1); err != nil || n != 1 {
		t.Fatalf("expired %d rooms: %v", n, err)
	}
	winner := 3 - leader
	history := recorded(room.Slug, winner)
	if !history.Complete || history.Revision != before.Revision+1 || len(history.Events) != len(prior.Events)+1 ||
		!reflect.DeepEqual(history.Events[:len(prior.Events)], prior.Events) {
		t.Fatal("timeout should append exactly one event to the original replay")
	}
	last := history.Events[len(history.Events)-1]
	if last.Kind != "timeout" || last.Table.TimedOutSeat != leader || !last.Table.Finished || last.Table.Turn != 0 ||
		!reflect.DeepEqual(last.Table.Winners, []int{winner}) || !reflect.DeepEqual(last.Table.Players, before.Players) {
		t.Fatalf("unexpected terminal replay frame: %+v", last)
	}
	resume, err := database.FindResumableGame(ctx, pool, seats[leader-1].NewHash, room.Slug, false)
	if err != nil || resume.Slug != "" {
		t.Fatalf("timed-out game in resume list: %+v, %v", resume, err)
	}
	if _, err := database.RespondToRematch(ctx, pool, room.Slug, seats[leader-1].NewHash, 1, database.OfferRematch, nil); err != nil {
		t.Fatal(err)
	}
	finished, err := database.RespondToRematch(ctx, pool, room.Slug, seats[winner-1].NewHash, 1, database.AcceptRematch, nil)
	if err != nil {
		t.Fatal(err)
	}
	if finished.HumanRematch == nil || finished.HumanRematch.Status != "ready" || !reflect.DeepEqual(finished.Game.Table, last.Table) {
		t.Fatal("accepting a rematch lost the original timeout result")
	}
	if !reflect.DeepEqual(recorded(room.Slug, leader), history) {
		t.Fatal("accepting a rematch changed the original replay")
	}
	fresh := recorded(finished.HumanRematch.RoomSlug, winner)
	if fresh.MatchID == history.MatchID || !fresh.Complete || fresh.Revision != 1 || len(fresh.Events) != 1 ||
		fresh.Events[0].Kind != "opening" || fresh.Events[0].Table.TimedOutSeat != 0 || len(fresh.Events[0].Table.Winners) != 0 {
		t.Fatal("the rematch must start its own replay without the prior outcome")
	}
}

func TestHistoryAcrossWriterVersions(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	seats := [2]database.RoomSession{guestSession(), guestSession()}
	room, _, err := database.CreateRoom(ctx, pool, seats[0], database.RoomOptions{Variant: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.JoinRoom(ctx, pool, room.ID, seats[1], false); err != nil {
		t.Fatal(err)
	}
	room, err = database.StartGame(ctx, pool, room.ID, seats[0].NewHash, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	var oldWriter game.State
	if err := pool.QueryRow(ctx, "SELECT game_state FROM rooms WHERE id = $1", room.ID).Scan(&oldWriter); err != nil {
		t.Fatal(err)
	}
	if err := oldWriter.Apply(oldWriter.Turn, room.Game.LegalMoves[0]); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(oldWriter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE rooms SET game_revision = 2, game_state = $2::jsonb - 'variant' WHERE id = $1", room.ID, string(encoded)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE room_history SET events = events #- '{0,table,variant}' WHERE room_id = $1 AND revision = 1", room.ID); err != nil {
		t.Fatal(err)
	}
	gap, err := database.GetHistory(ctx, pool, room.ID, seats[1].NewHash)
	if err != nil {
		t.Fatal(err)
	}
	if gap.Revision != 2 || gap.Complete || len(gap.Events) != 2 || gap.Events[0].Kind != "opening" || gap.Events[0].Table.Variant != 5 ||
		gap.Events[1].Kind != "baseline" || !reflect.DeepEqual(gap.Events[1].Table, oldWriter.PublicTable()) {
		t.Fatal("the old writer's move should appear as a gap with its actual committed board")
	}

	// Fail the new writer's history insert after it updates the board. Neither
	// change can survive, and the same valid draft must succeed on retry.
	if _, err := pool.Exec(ctx, "ALTER TABLE room_history ADD CONSTRAINT test_block_history CHECK (revision < 3)"); err != nil {
		t.Fatal(err)
	}
	hash := seats[oldWriter.Turn-1].NewHash
	move := oldWriter.View().LegalMoves[0]
	if _, err := database.PlayMove(ctx, pool, room.ID, hash, 2, move); err == nil {
		t.Fatal("expected history write to fail")
	}
	still, err := database.GetHistory(ctx, pool, room.ID, hash)
	if err != nil || !reflect.DeepEqual(still, gap) {
		t.Fatalf("history failure advanced the game: %v", err)
	}
	if _, err := pool.Exec(ctx, "ALTER TABLE room_history DROP CONSTRAINT test_block_history"); err != nil {
		t.Fatal(err)
	}
	room, err = database.PlayMove(ctx, pool, room.ID, hash, 2, move)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := database.GetHistory(ctx, pool, room.Slug, hash)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.MatchID != gap.MatchID || resumed.Complete || resumed.Revision != 3 || len(resumed.Events) != 3 ||
		!reflect.DeepEqual(resumed.Events[:2], gap.Events) || resumed.Events[2].Kind != "draft" ||
		!reflect.DeepEqual(resumed.Events[2].Table, room.Game.Table) {
		t.Fatal("recording failed to resume after the gap")
	}
}
