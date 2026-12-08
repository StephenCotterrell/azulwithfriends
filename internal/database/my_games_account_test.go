package database_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAccountMyGamesRequiresExplicitClaimAndVerifiedOwner(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	play := func(roomID string, browser database.RoomSession) database.Room {
		t.Helper()
		room, _, err := database.CreateSoloGame(ctx, pool, roomID, game.BotBeginner, browser, 4, database.UndoOff)
		if err != nil {
			t.Fatal(err)
		}
		seedMyGamesFinalDraft(t, pool, room, 0, false)
		room, err = database.PlayMove(ctx, pool, room.Slug, browser.NewHash, room.Game.Revision, myGamesFinalDraft)
		if err != nil || !room.Game.Finished {
			t.Fatalf("finish guest game: %v", err)
		}
		return room
	}
	firstBrowser := historySession(t, pool)
	secondBrowser := historySession(t, pool)
	first := play("5818de13-eaae-4b4a-b2cb-9a1ce6281b54", firstBrowser)
	second := play("7e6e151d-ea21-4efd-94b7-320aefa55cd4", secondBrowser)
	firstID, secondID := first.Game.MatchID, second.Game.MatchID
	firstGame := assertMyGameIDs(t, pool, firstBrowser.HistoryHash, firstID)[0]
	secondGame := assertMyGameIDs(t, pool, secondBrowser.HistoryHash, secondID)[0]
	guestReplay, err := database.GetMyGameReplay(ctx, pool, firstBrowser.HistoryHash, firstID)
	if err != nil {
		t.Fatal(err)
	}

	guestResults, err := database.GetMyGameResults(ctx, pool, firstBrowser.HistoryHash, firstID)
	if err != nil {
		t.Fatal(err)
	}
	assertArchivedBotLevel(t, guestResults, game.BotBeginner)

	const issuer, subject = "https://issuer.example", "owner"
	owner := database.VerifiedHistoryIdentity{Issuer: issuer, Subject: subject}
	elsewhere, err := database.Open(ctx, pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(elsewhere.Close)
	assertAccountGames := func(db *pgxpool.Pool, identity database.VerifiedHistoryIdentity, expected ...database.MyGame) {
		t.Helper()
		games, err := database.ListAccountMyGames(ctx, db, identity)
		if err != nil || games == nil || len(games) != len(expected) {
			t.Fatalf("account games = %+v, %v, want %+v", games, err, expected)
		}
		for i, game := range games {
			if !reflect.DeepEqual(game, expected[i]) {
				t.Fatalf("account game %d = %+v, want %+v", i, game, expected[i])
			}
		}
	}
	assertAccountGames(pool, owner)
	if _, err := database.GetAccountMyGameReplay(ctx, pool, owner, firstID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unclaimed replay lookup returned %v", err)
	}
	claim, err := database.ClaimGuestHistory(ctx, pool, owner, firstBrowser.HistoryHash, 1)
	if err != nil || claim.GameCount != 1 || claim.AddedCount != 1 {
		t.Fatalf("first browser claim = %+v, %v", claim, err)
	}

	// Use a separate connection with the same verified identity and no browser
	// or seat credential. The second browser remains private until its claim.
	ownerElsewhere := database.VerifiedHistoryIdentity{Issuer: issuer, Subject: subject}
	assertAccountGames(elsewhere, ownerElsewhere, firstGame)
	accountReplay, err := database.GetAccountMyGameReplay(ctx, elsewhere, ownerElsewhere, firstID)
	if err != nil || !reflect.DeepEqual(accountReplay, guestReplay) {
		t.Fatalf("account replay differs from the archived guest replay: %v", err)
	}
	accountResults, err := database.GetAccountMyGameResults(ctx, elsewhere, ownerElsewhere, firstID)
	if err != nil || !reflect.DeepEqual(accountResults, guestResults) {
		t.Fatalf("account and guest results differ: %v", err)
	}
	assertArchivedBotLevel(t, accountResults, game.BotBeginner)
	if _, err := database.GetAccountMyGameResults(ctx, elsewhere, ownerElsewhere, secondID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unclaimed browser results lookup returned %v", err)
	}
	if _, err := database.GetAccountMyGameReplay(ctx, elsewhere, ownerElsewhere, secondID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unclaimed second browser replay lookup returned %v", err)
	}
	for _, stranger := range []database.VerifiedHistoryIdentity{
		{Issuer: issuer, Subject: "someone-else"},
		{Issuer: "https://other-issuer.example", Subject: subject},
	} {
		assertAccountGames(elsewhere, stranger)
		if _, err := database.GetAccountMyGameResults(ctx, elsewhere, stranger, firstID); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("another identity accessed the account results: %v", err)
		}
		if _, err := database.GetAccountMyGameReplay(ctx, elsewhere, stranger, firstID); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("another identity accessed the account replay: %v", err)
		}
	}
	assertMyGameIDs(t, pool, firstBrowser.HistoryHash)
	if _, err := database.GetMyGameResults(ctx, pool, firstBrowser.HistoryHash, firstID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("consumed browser credential accessed the archived results: %v", err)
	}
	if _, err := database.GetMyGameReplay(ctx, pool, firstBrowser.HistoryHash, firstID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("consumed browser credential accessed the archived replay: %v", err)
	}
	if _, err := database.GetHistory(ctx, pool, first.Slug, firstBrowser.NewHash); err != nil {
		t.Fatalf("claim disrupted existing room-seat access: %v", err)
	}
	assertMyGameIDs(t, pool, secondBrowser.HistoryHash, secondID)
	claim, err = database.ClaimGuestHistory(ctx, elsewhere, ownerElsewhere, secondBrowser.HistoryHash, 1)
	if err != nil || claim.GameCount != 1 || claim.AddedCount != 1 {
		t.Fatalf("second browser claim = %+v, %v", claim, err)
	}
	assertAccountGames(pool, owner, secondGame, firstGame)
	assertMyGameIDs(t, elsewhere, secondBrowser.HistoryHash)
}
