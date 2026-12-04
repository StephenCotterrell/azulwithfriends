package database_test

import (
	"errors"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func finishInFlightClaimSolo(t *testing.T, pool *pgxpool.Pool, room database.Room, sessionHash []byte) database.Room {
	t.Helper()
	seedMyGamesFinalDraft(t, pool, room, 0, false)
	finished, err := database.PlayMove(t.Context(), pool, room.Slug, sessionHash, room.Game.Revision, myGamesFinalDraft)
	if err != nil || finished.Game == nil || !finished.Game.Finished {
		t.Fatalf("finish solo match: %v", err)
	}
	return finished
}

func assertInFlightAccountGames(t *testing.T, pool *pgxpool.Pool, owner database.VerifiedHistoryIdentity, ids ...string) {
	t.Helper()
	games, err := database.ListAccountMyGames(t.Context(), pool, owner)
	if err != nil || len(games) != len(ids) {
		t.Fatalf("%s's account games = %+v, %v, want IDs %v", owner.Subject, games, err, ids)
	}
	for i, match := range games {
		if match.MatchID != ids[i] {
			t.Fatalf("%s's account game %d = %q, want %q", owner.Subject, i, match.MatchID, ids[i])
		}
	}
}

func TestInFlightGuestMatchFinishesForOriginalClaimingAccount(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	original := historySession(t, pool)
	room, _, err := database.CreateSoloGame(ctx, pool, "4b16010e-d892-4c47-a7df-d7a1d9cfb7c2", game.BotBeginner, original, 4, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	first := finishInFlightClaimSolo(t, pool, room, original.NewHash)
	inFlight, err := database.RematchGame(ctx, pool, first.Slug, original.NewHash, first.Game.Revision, original.HistoryHash)
	if err != nil || inFlight.Game == nil || inFlight.Game.MatchID == first.Game.MatchID || inFlight.Game.Finished {
		t.Fatalf("start owned rematch before claiming: %v", err)
	}
	assertMyGameIDs(t, pool, original.HistoryHash, first.Game.MatchID)
	ownerA := claimHistoryBeforeRematch(t, pool, "first-account", original.HistoryHash)
	assertInFlightAccountGames(t, pool, ownerA, first.Game.MatchID)
	if _, err := database.GetAccountMyGameReplay(ctx, pool, ownerA, inFlight.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("still-active match appeared in archived replays: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE history_guests SET expires_at = clock_timestamp() - interval '1 second' WHERE token_hash = $1", original.HistoryHash); err != nil {
		t.Fatal(err)
	}

	// A fresh browser history credential can save and transfer its own games
	// even when the room-seat cookie is still the one that started the rematch.
	fresh := historySession(t, pool)
	fresh.ExistingHash = original.NewHash
	secondRoom, newSeatSession, err := database.CreateSoloGame(ctx, pool, "fa12af5c-1edb-45c5-91f1-1a9b0c940cee", game.BotBeginner, fresh, 4, database.UndoOff)
	if err != nil || newSeatSession {
		t.Fatalf("create fresh history on existing seat session: new session %t, %v", newSeatSession, err)
	}
	second := finishInFlightClaimSolo(t, pool, secondRoom, original.NewHash)
	ownerB := claimHistoryBeforeRematch(t, pool, "second-account", fresh.HistoryHash)
	assertInFlightAccountGames(t, pool, ownerB, second.Game.MatchID)

	finished := finishInFlightClaimSolo(t, pool, inFlight, original.NewHash)
	if finished.Game.MatchID != inFlight.Game.MatchID {
		t.Fatal("completion changed the linked match ID")
	}
	assertInFlightAccountGames(t, pool, ownerA, finished.Game.MatchID, first.Game.MatchID)
	assertInFlightAccountGames(t, pool, ownerB, second.Game.MatchID)
	replay, err := database.GetAccountMyGameReplay(ctx, pool, ownerA, finished.Game.MatchID)
	if err != nil || replay.History.MatchID != finished.Game.MatchID || len(replay.History.Events) == 0 || !replay.History.Events[len(replay.History.Events)-1].Table.Finished {
		t.Fatalf("claiming account did not receive the finished replay: %v", err)
	}
	if _, err := database.GetAccountMyGameReplay(ctx, pool, ownerB, finished.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("new account gained the previous account's replay: %v", err)
	}
	for _, hash := range [][]byte{original.HistoryHash, fresh.HistoryHash} {
		assertMyGameIDs(t, pool, hash)
		if _, err := database.GetMyGameReplay(ctx, pool, hash, finished.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("consumed history credential gained a linked replay: %v", err)
		}
	}

	withoutCredential, err := database.RematchGame(ctx, pool, finished.Slug, original.NewHash, finished.Game.Revision, nil)
	if err != nil || withoutCredential.Game == nil || withoutCredential.Game.MatchID == finished.Game.MatchID {
		t.Fatalf("start new rematch without history credential: %v", err)
	}
	unlinked := finishInFlightClaimSolo(t, pool, withoutCredential, original.NewHash)
	assertInFlightAccountGames(t, pool, ownerA, finished.Game.MatchID, first.Game.MatchID)
	assertInFlightAccountGames(t, pool, ownerB, second.Game.MatchID)
	if _, err := database.GetAccountMyGameReplay(ctx, pool, ownerA, unlinked.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("new rematch followed the already-consumed history credential: %v", err)
	}
}

func TestInFlightClaimIncludesWaitingSeatButNotLaterHumanRematch(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	host := historySession(t, pool)
	solo, _, err := database.CreateSoloGame(ctx, pool, "5d504efd-0465-4eb9-82ec-0a12d7c6a52c", game.BotBeginner, host, 4, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	first := finishInFlightClaimSolo(t, pool, solo, host.NewHash)
	second, err := database.RematchGame(ctx, pool, solo.Slug, host.NewHash, first.Game.Revision, host.HistoryHash)
	if err != nil {
		t.Fatal(err)
	}
	host.ExistingHash = host.NewHash
	waiting, _, err := database.CreateRoom(ctx, pool, host, database.RoomOptions{Variant: 5, ClockRules: &database.ClockRules{InitialMinutes: 1}})
	if err != nil || waiting.Game != nil || len(waiting.Seats) != 1 {
		t.Fatalf("create a waiting room before claiming: %v", err)
	}
	preview, err := database.CountGuestHistoryForClaim(ctx, pool, host.HistoryHash)
	if err != nil || preview != 1 {
		t.Fatalf("claim preview = %d, %v, want one completed game", preview, err)
	}
	second = finishInFlightClaimSolo(t, pool, second, host.NewHash)
	owner := database.VerifiedHistoryIdentity{Issuer: "https://issuer.example", Subject: "waiting-host"}
	claim, err := database.ClaimGuestHistory(ctx, pool, owner, host.HistoryHash, preview)
	if !errors.Is(err, database.ErrHistoryClaimChanged) || claim.GameCount != 2 {
		t.Fatalf("stale claim after another game finished = %+v, %v", claim, err)
	}
	assertInFlightAccountGames(t, pool, owner)
	assertMyGameIDs(t, pool, host.HistoryHash, second.Game.MatchID, first.Game.MatchID)
	claim, err = database.ClaimGuestHistory(ctx, pool, owner, host.HistoryHash, claim.GameCount)
	if err != nil || claim.GameCount != 2 || claim.AddedCount != 2 {
		t.Fatalf("claim after reconfirming new count = %+v, %v", claim, err)
	}
	assertInFlightAccountGames(t, pool, owner, second.Game.MatchID, first.Game.MatchID)

	guest := historySession(t, pool)
	if _, _, err := database.JoinRoom(ctx, pool, waiting.Slug, guest, false); err != nil {
		t.Fatal(err)
	}
	started, err := database.StartGame(ctx, pool, waiting.Slug, host.NewHash, database.UndoOff)
	if err != nil || started.Game == nil {
		t.Fatalf("start waiting room after claim: %v", err)
	}
	settleMyGamesTimedRoom(t, pool, started)
	assertInFlightAccountGames(t, pool, owner, started.Game.MatchID, second.Game.MatchID, first.Game.MatchID)
	assertMyGameIDs(t, pool, guest.HistoryHash, started.Game.MatchID)
	if _, err := database.GetAccountMyGameReplay(ctx, pool, owner, started.Game.MatchID); err != nil {
		t.Fatalf("previously assigned waiting seat did not receive its replay: %v", err)
	}

	if _, err := database.RespondToRematch(ctx, pool, started.Slug, host.NewHash, 1, database.OfferRematch, nil); err != nil {
		t.Fatalf("offer human rematch without history credential: %v", err)
	}
	accepted, err := database.RespondToRematch(ctx, pool, started.Slug, guest.NewHash, 1, database.AcceptRematch, nil)
	if err != nil || accepted.HumanRematch == nil || accepted.HumanRematch.RoomSlug == "" {
		t.Fatalf("accept human rematch: %v", err)
	}
	rematch, err := database.GetRoom(ctx, pool, accepted.HumanRematch.RoomSlug, host.NewHash)
	if err != nil || rematch.Game == nil || rematch.Game.MatchID == started.Game.MatchID {
		t.Fatalf("load human rematch: %v", err)
	}
	settleMyGamesTimedRoom(t, pool, rematch)
	assertMyGameIDs(t, pool, guest.HistoryHash, rematch.Game.MatchID, started.Game.MatchID)
	assertInFlightAccountGames(t, pool, owner, started.Game.MatchID, second.Game.MatchID, first.Game.MatchID)
	if _, err := database.GetAccountMyGameReplay(ctx, pool, owner, rematch.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("new human rematch followed the already-consumed history credential: %v", err)
	}
}
