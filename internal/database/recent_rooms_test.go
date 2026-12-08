package database_test

import (
	"slices"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func TestRecentRoomsActivityAndSeatAccess(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	host := guestSession()
	older, _, err := database.CreateSoloGame(ctx, pool, "0ed18600-3ff4-4fb6-86a5-816dd46d031c", game.BotBeginner, host, 7, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	host.ExistingHash = host.NewHash
	create := func(variant int, listed bool) database.Room {
		t.Helper()
		room, _, err := database.CreateRoom(ctx, pool, host, database.RoomOptions{Variant: variant, Listed: listed})
		if err != nil {
			t.Fatal(err)
		}
		return room
	}
	listed := create(5, true)
	ready := create(6, false)
	open := create(4, false)
	friend := guestSession()
	if _, _, err := database.JoinRoom(ctx, pool, ready.Slug, friend, false); err != nil {
		t.Fatal(err)
	}

	base := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	if _, err := pool.Exec(ctx, `UPDATE rooms SET created_at = $1, game_state = game_state - 'lastPlayedAt' WHERE id = $2`, base, older.ID); err != nil {
		t.Fatal(err)
	}
	listedAt := base.Add(40 * time.Minute) // No longer public, but its current host can still enter it.
	if _, err := pool.Exec(ctx, "UPDATE rooms SET created_at = $1, listed_at = $2 WHERE id = $3", base, listedAt, listed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE rooms SET created_at = $1 WHERE id = $2", base.Add(time.Hour), ready.ID); err != nil {
		t.Fatal(err)
	}
	read := func(hash []byte, want ...string) []database.RecentRoom {
		t.Helper()
		rooms, err := database.ListRecentRooms(ctx, pool, hash)
		var slugs []string
		for _, room := range rooms {
			slugs = append(slugs, room.Slug)
		}
		if err != nil || rooms == nil || !slices.Equal(slugs, want) {
			t.Fatalf("recent rooms = %v, want %v: %v", slugs, want, err)
		}
		return rooms
	}
	read(nil)
	read(guestSession().NewHash)
	withoutMove := read(host.NewHash, open.Slug, ready.Slug, listed.Slug)
	if withoutMove[0].State != "waiting" || withoutMove[0].MatchID != "" || withoutMove[0].OpponentName != "" ||
		withoutMove[1].OpponentName != "Player 2" || !withoutMove[2].ActivityAt.Equal(listedAt) {
		t.Fatalf("waiting states or listing fallback are wrong: %+v", withoutMove)
	}
	if guestRooms := read(friend.NewHash, ready.Slug); guestRooms[0].OpponentName != "Player 1" {
		t.Fatalf("joining seat sees the wrong opponent: %+v", guestRooms)
	}

	moved, err := database.PlayMove(ctx, pool, older.Slug, host.NewHash, older.Game.Revision, older.Game.LegalMoves[0])
	if err != nil {
		t.Fatal(err)
	}
	active := read(host.NewHash, older.Slug, open.Slug, ready.Slug)[0]
	if active.State != "active" || active.Variant != 7 || active.MatchID != moved.Game.MatchID ||
		active.OpponentName != "Azul Bot" || active.BotLevel != game.BotBeginner || !active.ActivityAt.After(withoutMove[0].ActivityAt) {
		t.Fatalf("committed play did not move the existing game to the top: %+v", active)
	}
	if err := database.CloseBotGame(ctx, pool, older.Slug, host.NewHash); err != nil {
		t.Fatal(err)
	}
	read(host.NewHash, open.Slug, ready.Slug, listed.Slug)
	if _, err := pool.Exec(ctx, "UPDATE sessions SET expires_at = statement_timestamp() WHERE token_hash = $1", friend.NewHash); err != nil {
		t.Fatal(err)
	}
	read(friend.NewHash)
}

func TestRecentRoomsDoesNotSettleOverdueClock(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	room, seats := startMyGamesTimedRoom(t, pool)
	if _, err := pool.Exec(ctx, `UPDATE rooms SET game_state = game_state - 'lastPlayedAt' WHERE id = $1`, room.ID); err != nil {
		t.Fatal(err)
	}
	rooms, err := database.ListRecentRooms(ctx, pool, seats[0].NewHash)
	clock := room.Game.Clock
	turnStart := clock.Deadline.Add(-time.Duration(clock.RemainingMS[room.Game.Turn-1]) * time.Millisecond)
	if err != nil || len(rooms) != 1 || !rooms[0].ActivityAt.Equal(turnStart) {
		t.Fatalf("legacy timed room should use its turn start %v: %+v, %v", turnStart, rooms, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE rooms SET clock_deadline = statement_timestamp() - interval '1 second' WHERE id = $1", room.ID); err != nil {
		t.Fatal(err)
	}
	if rooms, err := database.ListRecentRooms(ctx, pool, seats[0].NewHash); err != nil || len(rooms) != 0 {
		t.Fatalf("recent rooms included an overdue clock: %+v, %v", rooms, err)
	}
	var revision int
	var finished bool
	if err := pool.QueryRow(ctx, "SELECT game_revision, (game_state->>'finished')::boolean FROM rooms WHERE id = $1", room.ID).Scan(&revision, &finished); err != nil || revision != room.Game.Revision || finished {
		t.Fatalf("recent rooms changed the underlying game: revision %d, finished %t, err %v", revision, finished, err)
	}
	if settled, err := database.GetRoom(ctx, pool, room.Slug, seats[0].NewHash); err != nil || !settled.Game.Finished || settled.Game.TimedOutSeat == 0 {
		t.Fatalf("a direct visit should still settle the timed game: %+v, %v", settled, err)
	}
	if rooms, err := database.ListRecentRooms(ctx, pool, seats[0].NewHash); err != nil || len(rooms) != 0 {
		t.Fatalf("recent rooms included the finished game: %+v, %v", rooms, err)
	}
}
