package database_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func TestUnlimitedBotUndoRestoresPrivateStateAndReplay(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	host := guestSession()
	opening, _, err := database.CreateSoloGame(ctx, pool, "2b01ad93-d799-4145-bc28-7d6d58592768", game.BotBeginner, host, 6, database.UndoUnlimited)
	if err != nil || opening.Game.UndoMode != database.UndoUnlimited || opening.Game.CanUndo {
		t.Fatalf("unexpected undo state at opening: %+v, %v", opening.Game, err)
	}
	privateState := func() string {
		t.Helper()
		var state string
		if err := pool.QueryRow(ctx, "SELECT game_state::text FROM rooms WHERE id = $1", opening.ID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	history := func() database.MatchHistory {
		t.Helper()
		history, err := database.GetHistory(ctx, pool, opening.Slug, host.NewHash)
		if err != nil {
			t.Fatal(err)
		}
		return history
	}
	openingState, openingHistory := privateState(), history()
	afterFirst, err := database.PlayMove(ctx, pool, opening.Slug, host.NewHash, opening.Game.Revision, opening.Game.LegalMoves[0])
	if err != nil || !afterFirst.Game.CanUndo {
		t.Fatalf("first turn should add an undo checkpoint: %v", err)
	}
	firstState, firstHistory := privateState(), history()
	afterSecond, err := database.PlayMove(ctx, pool, opening.Slug, host.NewHash, afterFirst.Game.Revision, afterFirst.Game.LegalMoves[0])
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := database.GetRoom(ctx, pool, opening.Slug, host.NewHash)
	afterSecond.DraftMotion = nil
	if err != nil || !reflect.DeepEqual(reloaded, afterSecond) {
		t.Fatalf("reloading should retain the undo checkpoint: %v", err)
	}
	if _, err := database.UndoMove(ctx, pool, opening.Slug, guestSession().NewHash, reloaded.Game.Revision); !errors.Is(err, database.ErrNoSeat) {
		t.Fatalf("unseated browser could undo: %v", err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := database.UndoMove(ctx, pool, opening.Slug, host.NewHash, reloaded.Game.Revision)
			results <- err
		}()
	}
	firstErr, secondErr := <-results, <-results
	if !(firstErr == nil && errors.Is(secondErr, database.ErrStaleUndo) || secondErr == nil && errors.Is(firstErr, database.ErrStaleUndo)) {
		t.Fatalf("exactly one concurrent undo should apply: %v, %v", firstErr, secondErr)
	}
	undone, err := database.GetRoom(ctx, pool, opening.Slug, host.NewHash)
	if err != nil || undone.Game.Revision <= reloaded.Game.Revision || !undone.Game.CanUndo || privateState() != firstState ||
		!reflect.DeepEqual(undone.Game.View, afterFirst.Game.View) {
		t.Fatalf("undo should restore the full position before the second turn: %v", err)
	}
	if got := history(); got.Revision != undone.Game.Revision || !got.Complete || !reflect.DeepEqual(got.Events, firstHistory.Events) {
		t.Fatal("undo should keep the replay of the first turn and remove both abandoned drafts")
	}
	if _, err := database.PlayMove(ctx, pool, opening.Slug, host.NewHash, reloaded.Game.Revision, undone.Game.LegalMoves[0]); !errors.Is(err, database.ErrStaleMove) {
		t.Fatalf("pre-undo draft revision remained valid: %v", err)
	}
	undone, err = database.UndoMove(ctx, pool, opening.Slug, host.NewHash, undone.Game.Revision)
	if err != nil || undone.Game.CanUndo || privateState() != openingState {
		t.Fatalf("second undo should restore the exact opening turn: %v", err)
	}
	if got := history(); got.Revision != undone.Game.Revision || !got.Complete || !reflect.DeepEqual(got.Events, openingHistory.Events) {
		t.Fatal("repeated undo should preserve the original opening, including a bot's first draft")
	}
}

func TestOnceBotUndoResetsAtRoundBoundaryAndKeepsPolicyForRematch(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	host := guestSession()
	waiting, _, err := database.CreateRoom(ctx, pool, host, database.RoomOptions{Variant: game.ClassicSize})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.SetRoomBot(ctx, pool, waiting.Slug, host.NewHash, true, game.BotBeginner); err != nil {
		t.Fatal(err)
	}
	room, err := database.StartGame(ctx, pool, waiting.Slug, host.NewHash, database.UndoOnce)
	if err != nil {
		t.Fatal(err)
	}
	locked, err := database.StartGame(ctx, pool, waiting.Slug, host.NewHash, database.UndoUnlimited)
	if err != nil || locked.Game.UndoMode != database.UndoOnce {
		t.Fatalf("repeating start changed the undo policy: %v", err)
	}
	draft := func() {
		t.Helper()
		room, err = database.PlayMove(ctx, pool, waiting.Slug, host.NewHash, room.Game.Revision, room.Game.LegalMoves[0])
		if err != nil {
			t.Fatal(err)
		}
	}
	draft()
	room, err = database.UndoMove(ctx, pool, waiting.Slug, host.NewHash, room.Game.Revision)
	if err != nil || room.Game.CanUndo || room.DraftMotion != nil {
		t.Fatalf("first undo should consume the round's allowance: %v", err)
	}
	draft()
	if _, err := database.UndoMove(ctx, pool, waiting.Slug, host.NewHash, room.Game.Revision); !errors.Is(err, database.ErrUndoUnavailable) {
		t.Fatalf("new draft in the same round restored the spent allowance: %v", err)
	}
	for range 20 {
		if room.Game.Round != 1 {
			break
		}
		draft()
	}
	if room.Game.Round != 2 || room.Game.CanUndo {
		t.Fatal("scoring should clear every checkpoint from the previous round")
	}
	before := room.Game.View
	draft()
	if !room.Game.CanUndo {
		t.Fatal("a new round should have a fresh allowance")
	}
	room, err = database.UndoMove(ctx, pool, waiting.Slug, host.NewHash, room.Game.Revision)
	if err != nil || !reflect.DeepEqual(room.Game.View, before) {
		t.Fatalf("undo should preserve the prior round's score and the current round's opening: %v", err)
	}

	// Arrange one legal draft that completes a wall row, then finish normally.
	var state game.State
	if err := pool.QueryRow(ctx, "SELECT game_state FROM rooms WHERE id = $1", room.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	clear(state.Factories)
	state.Center = []string{"blue"}
	state.Players[0].Lines[0] = game.Line{}
	for column := range state.Players[0].Wall[0] {
		state.Players[0].Wall[0][column] = column != 0
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE rooms SET game_state = $2::jsonb WHERE id = $1", room.ID, string(encoded)); err != nil {
		t.Fatal(err)
	}
	finished, err := database.PlayMove(ctx, pool, room.Slug, host.NewHash, room.Game.Revision, game.Move{Source: 0, Color: "blue", Row: 1})
	if err != nil || !finished.Game.Finished || finished.Game.CanUndo || finished.DraftMotion != nil {
		t.Fatalf("undo must be unavailable after the final score: %v", err)
	}
	if _, err := database.UndoMove(ctx, pool, room.Slug, host.NewHash, finished.Game.Revision); !errors.Is(err, database.ErrUndoUnavailable) {
		t.Fatalf("finished game accepted undo: %v", err)
	}
	rematched, err := database.RematchGame(ctx, pool, room.Slug, host.NewHash, finished.Game.Revision, nil)
	if err != nil || rematched.Game.UndoMode != database.UndoOnce || rematched.Game.CanUndo || rematched.Game.Round != 1 || rematched.DraftMotion != nil {
		t.Fatalf("rematch should retain the policy with no prior checkpoint: %v", err)
	}
}
