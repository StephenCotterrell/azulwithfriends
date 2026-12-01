package database_test

import (
	"errors"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func claimHistoryBeforeRematch(t *testing.T, pool *pgxpool.Pool, subject string, historyHash []byte) database.VerifiedHistoryIdentity {
	t.Helper()
	owner := database.VerifiedHistoryIdentity{Issuer: "https://issuer.example", Subject: subject}
	claim, err := database.ClaimGuestHistory(t.Context(), pool, owner, historyHash, 1)
	if err != nil || claim.GameCount != 1 || claim.AddedCount != 1 {
		t.Fatalf("claim completed game = %+v, %v", claim, err)
	}
	return owner
}

func assertHistoryAfterRematch(t *testing.T, pool *pgxpool.Pool, owner database.VerifiedHistoryIdentity, firstID, rematchID string, oldHash, freshHash []byte) {
	t.Helper()
	ctx := t.Context()
	assertMyGameIDs(t, pool, oldHash)
	assertMyGameIDs(t, pool, freshHash, rematchID)
	games, err := database.ListAccountMyGames(ctx, pool, owner)
	if err != nil || len(games) != 1 || games[0].MatchID != firstID {
		t.Fatalf("account history after rematch = %+v, %v", games, err)
	}
	if _, err := database.GetAccountMyGameReplay(ctx, pool, owner, firstID); err != nil {
		t.Fatalf("imported replay inaccessible to account: %v", err)
	}
	if _, err := database.GetAccountMyGameReplay(ctx, pool, owner, rematchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("account accessed the unclaimed rematch replay: %v", err)
	}
	if _, err := database.GetMyGameReplay(ctx, pool, freshHash, firstID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("fresh browser credential accessed the imported replay: %v", err)
	}
	if _, err := database.GetMyGameReplay(ctx, pool, freshHash, rematchID); err != nil {
		t.Fatalf("rematch replay inaccessible to fresh browser credential: %v", err)
	}
}

func TestMyGamesBotRematchUsesFreshHistoryAfterClaim(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	host := historySession(t, pool)
	room, _, err := database.CreateSoloGame(ctx, pool, "10ba35c2-c277-4d80-ac53-32de2130fc07", game.BotBeginner, host, 4, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	finish := func(room database.Room) database.Room {
		t.Helper()
		seedMyGamesFinalDraft(t, pool, room, 0, false)
		finished, err := database.PlayMove(ctx, pool, room.Slug, host.NewHash, room.Game.Revision, myGamesFinalDraft)
		if err != nil || !finished.Game.Finished {
			t.Fatalf("finish bot game: %v", err)
		}
		return finished
	}
	first := finish(room)
	owner := claimHistoryBeforeRematch(t, pool, "bot-player", host.HistoryHash)
	freshHash := historySession(t, pool).HistoryHash
	rematch, err := database.RematchGame(ctx, pool, room.Slug, host.NewHash, first.Game.Revision, freshHash)
	if err != nil || rematch.Game.MatchID == first.Game.MatchID {
		t.Fatalf("start bot rematch after claiming history: %v", err)
	}
	assertMyGameIDs(t, pool, freshHash)
	otherHash := historySession(t, pool).HistoryHash
	retry, err := database.RematchGame(ctx, pool, room.Slug, host.NewHash, first.Game.Revision, otherHash)
	if err != nil || retry.Game.MatchID != rematch.Game.MatchID {
		t.Fatalf("retry did not resume existing bot rematch: %v", err)
	}
	rematch = finish(rematch)
	assertHistoryAfterRematch(t, pool, owner, first.Game.MatchID, rematch.Game.MatchID, host.HistoryHash, freshHash)
	assertMyGameIDs(t, pool, otherHash)
	if _, err := database.GetMyGameReplay(ctx, pool, otherHash, rematch.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("rematch retry with another credential changed replay ownership: %v", err)
	}
}

func startMyGamesTimedRoom(t *testing.T, pool *pgxpool.Pool) (database.Room, [2]database.RoomSession) {
	t.Helper()
	ctx := t.Context()
	seats := [2]database.RoomSession{historySession(t, pool), historySession(t, pool)}
	room, _, err := database.CreateRoom(ctx, pool, seats[0], database.RoomOptions{Variant: 5, ClockRules: &database.ClockRules{InitialMinutes: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.JoinRoom(ctx, pool, room.Slug, seats[1], false); err != nil {
		t.Fatal(err)
	}
	first, err := database.StartGame(ctx, pool, room.Slug, seats[0].NewHash, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	return first, seats
}

func settleMyGamesTimedRoom(t *testing.T, pool *pgxpool.Pool, room database.Room) {
	t.Helper()
	ctx := t.Context()
	if _, err := pool.Exec(ctx, "UPDATE rooms SET clock_deadline = clock_timestamp() - interval '1 second' WHERE id = $1", room.ID); err != nil {
		t.Fatal(err)
	}
	if count, err := database.ExpireDueClocks(ctx, pool, 1); err != nil || count != 1 {
		t.Fatalf("clock worker settled %d rooms: %v", count, err)
	}
}

func TestMyGamesHumanRematchUsesFreshHistoryForBothSeatsAfterClaim(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	first, seats := startMyGamesTimedRoom(t, pool)
	settleMyGamesTimedRoom(t, pool, first)
	owners := [2]database.VerifiedHistoryIdentity{
		claimHistoryBeforeRematch(t, pool, "human-first", seats[0].HistoryHash),
		claimHistoryBeforeRematch(t, pool, "human-second", seats[1].HistoryHash),
	}
	fresh := [2][]byte{historySession(t, pool).HistoryHash, historySession(t, pool).HistoryHash}
	if _, err := database.RespondToRematch(ctx, pool, first.Slug, seats[0].NewHash, 1, database.OfferRematch, fresh[0]); err != nil {
		t.Fatalf("offer human rematch: %v", err)
	}
	accepted, err := database.RespondToRematch(ctx, pool, first.Slug, seats[1].NewHash, 1, database.AcceptRematch, fresh[1])
	if err != nil || accepted.HumanRematch == nil || accepted.HumanRematch.RoomSlug == "" {
		t.Fatalf("accept human rematch: %v", err)
	}
	rematch, err := database.GetRoom(ctx, pool, accepted.HumanRematch.RoomSlug, seats[0].NewHash)
	if err != nil || rematch.Game.MatchID == first.Game.MatchID {
		t.Fatalf("load human rematch: %v", err)
	}
	settleMyGamesTimedRoom(t, pool, rematch)
	for i, seat := range seats {
		assertHistoryAfterRematch(t, pool, owners[i], first.Game.MatchID, rematch.Game.MatchID, seat.HistoryHash, fresh[i])
	}
}

func TestMyGamesHumanRematchDoesNotReuseCredentialFromEarlierOffer(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	first, seats := startMyGamesTimedRoom(t, pool)
	settleMyGamesTimedRoom(t, pool, first)
	priorOfferHash := historySession(t, pool).HistoryHash
	if _, err := database.RespondToRematch(ctx, pool, first.Slug, seats[0].NewHash, 1, database.OfferRematch, priorOfferHash); err != nil {
		t.Fatalf("offer human rematch: %v", err)
	}
	// The previous server can cancel the first offer and start one from the
	// opposite seat without writing the new history fields.
	if _, err := pool.Exec(ctx, "UPDATE room_rematches SET status = 'cancelled' WHERE room_id = $1", first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE room_rematches SET attempt = 2, offered_by = 2, status = 'offered' WHERE room_id = $1", first.ID); err != nil {
		t.Fatal(err)
	}
	accepted, err := database.RespondToRematch(ctx, pool, first.Slug, seats[0].NewHash, 2, database.AcceptRematch, nil)
	if err != nil || accepted.HumanRematch == nil || accepted.HumanRematch.RoomSlug == "" {
		t.Fatalf("accept later human rematch: %v", err)
	}
	rematch, err := database.GetRoom(ctx, pool, accepted.HumanRematch.RoomSlug, seats[1].NewHash)
	if err != nil || rematch.Game.MatchID == first.Game.MatchID {
		t.Fatalf("load later human rematch: %v", err)
	}
	settleMyGamesTimedRoom(t, pool, rematch)
	for _, seat := range seats {
		assertMyGameIDs(t, pool, seat.HistoryHash, rematch.Game.MatchID, first.Game.MatchID)
	}
	assertMyGameIDs(t, pool, priorOfferHash)
	if _, err := database.GetMyGameReplay(ctx, pool, priorOfferHash, rematch.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("earlier offer gained ownership of later rematch: %v", err)
	}
}
