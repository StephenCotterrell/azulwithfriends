package database_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var myGamesFinalDraft = game.Move{Source: 1, Color: "blue", Row: 1}

func assertArchivedBotLevel(t *testing.T, result database.MyGameResults, want game.BotLevel) {
	t.Helper()
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	_, present := fields["botLevel"]
	if result.BotLevel != want || present != (want != "") {
		t.Fatalf("archived botLevel = %q (JSON field present: %t), want %q", result.BotLevel, present, want)
	}
}

func historySession(t *testing.T, db *pgxpool.Pool) database.RoomSession {
	t.Helper()
	session := guestSession()
	session.HistoryHash = guestSession().NewHash
	if _, err := database.EnsureHistoryGuest(t.Context(), db, session.HistoryHash, time.Now().Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	return session
}

func assertMyGameIDs(t *testing.T, db *pgxpool.Pool, hash []byte, ids ...string) []database.MyGame {
	t.Helper()
	matches, err := database.ListMyGames(t.Context(), db, hash)
	if err != nil || matches == nil || len(matches) != len(ids) {
		t.Fatalf("history = %+v, %v, want match IDs %v", matches, err, ids)
	}
	for i, match := range matches {
		if match.MatchID != ids[i] {
			t.Fatalf("history match %d = %q, want %q", i, match.MatchID, ids[i])
		}
	}
	return matches
}

func seedMyGamesFinalDraft(t *testing.T, db *pgxpool.Pool, room database.Room, secondScore int, secondRow bool) {
	t.Helper()
	state, err := game.NewWithVariant(room.Variant)
	if err != nil {
		t.Fatal(err)
	}
	state.Turn = 1
	state.MarkerInCenter = false
	clear(state.Factories)
	state.Factories[0] = []string{"blue"}
	for column := 1; column < room.Variant; column++ {
		state.Players[0].Wall[0][column] = true
	}
	state.Players[1].Score = secondScore
	for column := range room.Variant {
		state.Players[1].Wall[0][column] = secondRow
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), "UPDATE rooms SET game_state = $2::jsonb WHERE id = $1", room.ID, string(encoded)); err != nil {
		t.Fatal(err)
	}
}

func TestMyGamesArchiveSurvivesBotRematchCloseAndSeatSessionChange(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	host := historySession(t, pool)
	stranger := historySession(t, pool)
	room, _, err := database.CreateSoloGame(ctx, pool, "bb4927c3-0b0d-4d58-a8a0-9c4630e55cfa", game.BotBeginner, host, 4, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	assertMyGameIDs(t, pool, host.HistoryHash)
	seedMyGamesFinalDraft(t, pool, room, 0, false)

	type draftResult struct {
		room database.Room
		err  error
	}
	results := make(chan draftResult, 2)
	for range 2 {
		go func() {
			finished, err := database.PlayMove(ctx, pool, room.Slug, host.NewHash, room.Game.Revision, myGamesFinalDraft)
			results <- draftResult{finished, err}
		}()
	}
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, database.ErrStaleMove) || !first.room.Game.Finished {
		t.Fatalf("concurrent final draft: first %v, second %v", first.err, second.err)
	}
	matchID := first.room.Game.MatchID
	old := assertMyGameIDs(t, pool, host.HistoryHash, matchID)[0]
	if old.OpponentType != "bot" || old.OpponentName != "Azul Bot" || old.BotLevel != game.BotBeginner || old.BoardSize != 4 || old.Result != "win" || !old.ReplayAvailable || old.CompletedAt.IsZero() {
		t.Fatalf("wrong archived metadata: %+v", old)
	}
	liveReplay, err := database.GetHistory(ctx, pool, room.Slug, host.NewHash)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := database.GetMyGameReplay(ctx, pool, host.HistoryHash, matchID)
	if err != nil || !reflect.DeepEqual(archived.History, liveReplay) || archived.Names != [2]string{"Player 1", "Azul Bot"} {
		t.Fatalf("archive differs from live replay: %v", err)
	}
	saved, err := database.GetMyGameResults(ctx, pool, host.HistoryHash, matchID)
	if err != nil || saved.YourSeat != 1 || saved.Winner != 1 || saved.History == nil ||
		!reflect.DeepEqual(*saved.History, archived.History) || saved.Names != archived.Names || !saved.CompletedAt.Equal(old.CompletedAt) {
		t.Fatalf("wrong stored result: %+v, %v", saved, err)
	}
	for _, hash := range [][]byte{nil, stranger.HistoryHash, host.NewHash} {
		assertMyGameIDs(t, pool, hash)
		if _, err := database.GetMyGameReplay(ctx, pool, hash, matchID); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("unauthorized replay lookup returned %v", err)
		}
		if _, err := database.GetMyGameResults(ctx, pool, hash, matchID); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("unauthorized results lookup returned %v", err)
		}
	}

	rematch, err := database.RematchGame(ctx, pool, room.Slug, host.NewHash, first.room.Game.Revision, nil)
	if err != nil || rematch.ID != room.ID || rematch.Game.MatchID == matchID {
		t.Fatalf("bot rematch did not create a distinct match in the same room: %v", err)
	}
	retry, err := database.RematchGame(ctx, pool, room.Slug, host.NewHash, first.room.Game.Revision, nil)
	if err != nil || retry.Game.MatchID != rematch.Game.MatchID {
		t.Fatalf("retry created another rematch: %v", err)
	}
	assertMyGameIDs(t, pool, host.HistoryHash, matchID)
	seedMyGamesFinalDraft(t, pool, rematch, 0, false)
	rematch, err = database.PlayMove(ctx, pool, room.Slug, host.NewHash, rematch.Game.Revision, myGamesFinalDraft)
	if err != nil || !rematch.Game.Finished {
		t.Fatalf("finish bot rematch: %v", err)
	}
	if err := database.CloseBotGame(ctx, pool, room.Slug, host.NewHash); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateSoloGame(ctx, pool, room.ID, game.BotBeginner, host, 4, database.UndoOff); !errors.Is(err, database.ErrSoloStartConflict) {
		t.Fatalf("a delayed request reused a closed and archived room ID: %v", err)
	}
	assertMyGameIDs(t, pool, host.HistoryHash, rematch.Game.MatchID, matchID)
	retained, err := database.GetMyGameReplay(ctx, pool, host.HistoryHash, matchID)
	if err != nil || !reflect.DeepEqual(retained, archived) {
		t.Fatalf("bot rematch or room closure changed archived replay: %v", err)
	}

	savedAfterClose, err := database.GetMyGameResults(ctx, pool, host.HistoryHash, matchID)
	if err != nil || !reflect.DeepEqual(savedAfterClose, saved) {
		t.Fatalf("the replacement or closed room changed the archived result: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE my_games SET replay = NULL WHERE match_id = $1", matchID); err != nil {
		t.Fatal(err)
	}
	withoutReplay, err := database.GetMyGameResults(ctx, pool, host.HistoryHash, matchID)
	if err != nil || withoutReplay.History != nil || withoutReplay.Winner != saved.Winner || withoutReplay.Names != saved.Names {
		t.Fatalf("older match should still return an outcome with no replay: %+v, %v", withoutReplay, err)
	}
	if _, err := database.GetMyGameReplay(ctx, pool, host.HistoryHash, matchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("old result unexpectedly permitted replay: %v", err)
	}

	newSeatSession := guestSession()
	newSeatSession.HistoryHash = host.HistoryHash
	otherRoom, _, err := database.CreateSoloGame(ctx, pool, "9384e364-9d83-4e8f-b45a-7b9775a00ce1", game.BotIntermediate, newSeatSession, 6, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	seedMyGamesFinalDraft(t, pool, otherRoom, 0, false)
	otherRoom, err = database.PlayMove(ctx, pool, otherRoom.Slug, newSeatSession.NewHash, otherRoom.Game.Revision, myGamesFinalDraft)
	if err != nil || !otherRoom.Game.Finished {
		t.Fatalf("finish new room with same history cookie: %v", err)
	}
	assertMyGameIDs(t, pool, host.HistoryHash, otherRoom.Game.MatchID, rematch.Game.MatchID, matchID)
	if _, err := pool.Exec(ctx, "UPDATE history_guests SET expires_at = clock_timestamp() - interval '1 second' WHERE token_hash = $1", host.HistoryHash); err != nil {
		t.Fatal(err)
	}
	assertMyGameIDs(t, pool, host.HistoryHash)
	if _, err := database.EnsureHistoryGuest(ctx, pool, host.HistoryHash, time.Now().Add(time.Hour)); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expired history credential was restored: %v", err)
	}
}

func TestMyGamesArchivesBothHumanSeatsThroughClockAndRematch(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	seats := [2]database.RoomSession{historySession(t, pool), historySession(t, pool)}
	rules := database.ClockRules{InitialMinutes: 1}
	room, _, err := database.CreateRoom(ctx, pool, seats[0], database.RoomOptions{Variant: 5, ClockRules: &rules})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.JoinRoom(ctx, pool, room.Slug, seats[1], false); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Ada", "Riley"} {
		if _, err := database.RenamePlayer(ctx, pool, seats[i].NewHash, name); err != nil {
			t.Fatal(err)
		}
	}
	room, err = database.StartGame(ctx, pool, room.Slug, seats[0].NewHash, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	expire := func(room database.Room) {
		t.Helper()
		if _, err := pool.Exec(ctx, "UPDATE rooms SET clock_deadline = clock_timestamp() - interval '1 second' WHERE id = $1", room.ID); err != nil {
			t.Fatal(err)
		}
		if count, err := database.ExpireDueClocks(ctx, pool, 1); err != nil || count != 1 {
			t.Fatalf("clock worker settled %d rooms: %v", count, err)
		}
	}
	expire(room)
	loser := room.Game.Turn - 1
	winner := 1 - loser
	loss := assertMyGameIDs(t, pool, seats[loser].HistoryHash, room.Game.MatchID)[0]
	win := assertMyGameIDs(t, pool, seats[winner].HistoryHash, room.Game.MatchID)[0]
	names := [2]string{"Ada", "Riley"}
	if loss.Result != "loss" || win.Result != "win" || loss.OpponentType != "human" || win.OpponentType != "human" || loss.OpponentName != names[winner] || win.OpponentName != names[loser] {
		t.Fatalf("wrong timeout records: loser %+v, winner %+v", loss, win)
	}
	for i, seat := range seats {
		saved, err := database.GetMyGameResults(ctx, pool, seat.HistoryHash, room.Game.MatchID)
		if err != nil || saved.YourSeat != i+1 || saved.Winner != winner+1 || saved.History == nil ||
			saved.History.Events[len(saved.History.Events)-1].Table.TimedOutSeat != loser+1 {
			t.Fatalf("timeout outcome used the wrong viewer or loser: %+v, %v", saved, err)
		}
		assertArchivedBotLevel(t, saved, "")
		replay, err := database.GetMyGameReplay(ctx, pool, seat.HistoryHash, room.Game.MatchID)
		if err != nil || replay.Names != names || len(replay.History.Events) != 2 || replay.History.Events[1].Kind != "timeout" {
			t.Fatalf("owner did not receive the timeout replay: %v", err)
		}
	}
	if _, err := database.RespondToRematch(ctx, pool, room.Slug, seats[0].NewHash, 1, database.OfferRematch, nil); err != nil {
		t.Fatal(err)
	}
	accepted, err := database.RespondToRematch(ctx, pool, room.Slug, seats[1].NewHash, 1, database.AcceptRematch, nil)
	if err != nil || accepted.HumanRematch == nil {
		t.Fatalf("accept human rematch: %v", err)
	}
	rematch, err := database.GetRoom(ctx, pool, accepted.HumanRematch.RoomSlug, seats[0].NewHash)
	if err != nil || rematch.Game.MatchID == room.Game.MatchID {
		t.Fatalf("human rematch did not have a distinct match ID: %v", err)
	}
	if _, err := database.RenamePlayer(ctx, pool, seats[winner].NewHash, "Renamed"); err != nil {
		t.Fatal(err)
	}
	expire(rematch)
	for _, seat := range seats {
		assertMyGameIDs(t, pool, seat.HistoryHash, rematch.Game.MatchID, room.Game.MatchID)
	}
	if old := assertMyGameIDs(t, pool, seats[loser].HistoryHash, rematch.Game.MatchID, room.Game.MatchID)[1]; old.OpponentName != names[winner] {
		t.Fatalf("renaming a player changed an archived opponent name: %+v", old)
	}
	owner := database.VerifiedHistoryIdentity{Issuer: "https://issuer.example", Subject: "human-owner"}
	if _, err := database.ClaimGuestHistory(ctx, pool, owner, seats[loser].HistoryHash, 2); err != nil {
		t.Fatal(err)
	}
	saved, err := database.GetAccountMyGameResults(ctx, pool, owner, room.Game.MatchID)
	if err != nil {
		t.Fatal(err)
	}
	assertArchivedBotLevel(t, saved, "")
}

func TestMyGamesUsesRecordedTiebreakAndDoesNotAttachAnExistingSeat(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		name        string
		secondScore int
		secondRow   bool
		want        string
	}{
		{name: "equal score row advantage", secondScore: 7, want: "win"},
		{name: "equal score equal rows", secondScore: 5, secondRow: true, want: "tie"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			host := historySession(t, pool)
			guest := guestSession()
			room, _, err := database.CreateRoom(ctx, pool, host, database.RoomOptions{Variant: 5})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := database.JoinRoom(ctx, pool, room.Slug, guest, false); err != nil {
				t.Fatal(err)
			}
			guest.ExistingHash = guest.NewHash
			guest.HistoryHash = historySession(t, pool).HistoryHash
			if resumed, _, err := database.JoinRoom(ctx, pool, room.Slug, guest, false); err != nil || resumed.YourSeat != 2 {
				t.Fatalf("resume existing seat with later history credential: %v", err)
			}
			room, err = database.StartGame(ctx, pool, room.Slug, host.NewHash, database.UndoOff)
			if err != nil {
				t.Fatal(err)
			}
			seedMyGamesFinalDraft(t, pool, room, fixture.secondScore, fixture.secondRow)
			room, err = database.PlayMove(ctx, pool, room.Slug, host.NewHash, room.Game.Revision, myGamesFinalDraft)
			if err != nil || !room.Game.Finished || room.Game.Players[0].Score != room.Game.Players[1].Score {
				t.Fatalf("finish with equal scores: %v", err)
			}
			if got := assertMyGameIDs(t, pool, host.HistoryHash, room.Game.MatchID)[0]; got.Result != fixture.want {
				t.Fatalf("recorded outcome = %s, want %s", got.Result, fixture.want)
			}
			saved, err := database.GetMyGameResults(ctx, pool, host.HistoryHash, room.Game.MatchID)
			expectedWinner := 1
			if fixture.want == "tie" {
				expectedWinner = 0
			}
			if err != nil || saved.Winner != expectedWinner || saved.History == nil {
				t.Fatalf("recorded results lost the row tiebreak: %+v, %v", saved, err)
			}
			assertMyGameIDs(t, pool, guest.HistoryHash)
			if _, err := database.GetMyGameReplay(ctx, pool, guest.HistoryHash, room.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("late history credential gained replay access: %v", err)
			}
		})
	}
}
