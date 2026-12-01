package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func seedHistoryClaimGuest(t *testing.T, pool *pgxpool.Pool, matchID string, seat int) (string, []byte) {
	t.Helper()
	hash := guestSession().NewHash
	id, err := database.EnsureHistoryGuest(t.Context(), pool, hash, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if matchID != "" {
		linkHistoryClaimFixture(t, pool, id, matchID, seat)
	}
	return id, hash
}

func linkHistoryClaimFixture(t *testing.T, tx interface {
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}, guestID, matchID string, seat int) {
	t.Helper()
	var batch pgx.Batch
	batch.Queue(`INSERT INTO my_games (match_id, room_id, board_size, names, winner)
		VALUES ($1, split_part($1, ':', 1)::uuid, 5, ARRAY['Riley', 'Ash'], 1) ON CONFLICT DO NOTHING`, matchID)
	batch.Queue(`INSERT INTO my_game_guest_links (guest_id, match_id, seat) VALUES ($1, $2, $3)`, guestID, matchID, seat)
	if err := tx.SendBatch(t.Context(), &batch).Close(); err != nil {
		t.Fatal(err)
	}
}

func TestGuestHistoryClaimChecksCountAndDeduplicates(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	const matchID = "00000000-0000-4000-8000-000000000001:1"
	_, first := seedHistoryClaimGuest(t, pool, matchID, 1)
	_, second := seedHistoryClaimGuest(t, pool, matchID, 2)
	_, empty := seedHistoryClaimGuest(t, pool, "", 0)
	identity := database.VerifiedHistoryIdentity{Issuer: "https://issuer.example", Subject: "account-a"}

	if count, err := database.CountGuestHistoryForClaim(ctx, pool, first); err != nil || count != 1 {
		t.Fatalf("claim preview = %d, %v", count, err)
	}
	if _, err := database.ClaimGuestHistory(ctx, pool, identity, empty, 0); !errors.Is(err, database.ErrHistoryClaimEmpty) {
		t.Fatalf("empty claim error = %v", err)
	}
	if _, err := database.FindHistoryGuest(ctx, pool, empty); err != nil {
		t.Fatalf("empty claim consumed the credential: %v", err)
	}
	if _, err := database.ClaimGuestHistory(ctx, pool, database.VerifiedHistoryIdentity{}, first, 1); !errors.Is(err, database.ErrHistoryIdentity) {
		t.Fatalf("missing identity error = %v", err)
	}
	if claim, err := database.ClaimGuestHistory(ctx, pool, identity, first, 2); !errors.Is(err, database.ErrHistoryClaimChanged) || claim.GameCount != 1 {
		t.Fatalf("stale claim = %+v, %v", claim, err)
	}
	for range 2 {
		claim, err := database.ClaimGuestHistory(ctx, pool, identity, first, 1)
		if err != nil || claim.GameCount != 1 || claim.AddedCount != 1 {
			t.Fatalf("claim or retry = %+v, %v", claim, err)
		}
	}
	if _, err := database.CountGuestHistoryForClaim(ctx, pool, first); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("consumed credential claim preview = %v", err)
	}
	if games, err := database.ListMyGames(ctx, pool, first); err != nil || len(games) != 0 {
		t.Fatalf("consumed guest can see history: %+v, %v", games, err)
	}
	if _, err := database.EnsureHistoryGuest(ctx, pool, first, time.Now().Add(time.Hour)); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("consumed credential could be re-registered: %v", err)
	}
	other := database.VerifiedHistoryIdentity{Issuer: identity.Issuer, Subject: "account-b"}
	if _, err := database.ClaimGuestHistory(ctx, pool, other, first, 1); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("another account can access the same claim: %v", err)
	}
	claim, err := database.ClaimGuestHistory(ctx, pool, identity, second, 1)
	if err != nil || claim.GameCount != 1 || claim.AddedCount != 0 {
		t.Fatalf("deduplicated claim = %+v, %v", claim, err)
	}
	var accounts, links, receipts, seat int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM history_accounts),
		(SELECT count(*) FROM my_game_account_links), (SELECT count(*) FROM history_guest_claims),
		(SELECT seat FROM my_game_account_links WHERE match_id = $1)`, matchID).Scan(&accounts, &links, &receipts, &seat); err != nil {
		t.Fatal(err)
	}
	if accounts != 1 || links != 1 || receipts != 2 || seat != 1 {
		t.Fatalf("accounts = %d, links = %d, receipts = %d, preserved seat = %d", accounts, links, receipts, seat)
	}
}

func TestGuestHistoryClaimSerializesCompetingAccounts(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	_, hash := seedHistoryClaimGuest(t, pool, "00000000-0000-4000-8000-000000000002:1", 1)
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, subject := range []string{"account-a", "account-b"} {
		go func() {
			<-start
			_, err := database.ClaimGuestHistory(ctx, pool, database.VerifiedHistoryIdentity{Issuer: "https://issuer.example", Subject: subject}, hash, 1)
			errs <- err
		}()
	}
	close(start)
	var successful, rejected int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			successful++
		case errors.Is(err, pgx.ErrNoRows):
			rejected++
		default:
			t.Fatal(err)
		}
	}
	if successful != 1 || rejected != 1 {
		t.Fatalf("competing claims = %d successful, %d rejected", successful, rejected)
	}
}

func TestGuestHistoryClaimCountsCompletionsCommittedBeforeLock(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	id, hash := seedHistoryClaimGuest(t, pool, "00000000-0000-4000-8000-000000000003:1", 1)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT id FROM history_guests WHERE id = $1 FOR SHARE`, id); err != nil {
		t.Fatal(err)
	}
	linkHistoryClaimFixture(t, tx, id, "00000000-0000-4000-8000-000000000004:1", 1)
	if count, err := database.CountGuestHistoryForClaim(ctx, pool, hash); err != nil || count != 1 {
		t.Fatalf("preview before completion committed = %d, %v", count, err)
	}
	type attempt struct {
		claim database.GuestHistoryClaim
		err   error
	}
	result := make(chan attempt, 1)
	go func() {
		claim, err := database.ClaimGuestHistory(ctx, pool, database.VerifiedHistoryIdentity{Issuer: "https://issuer.example", Subject: "account-a"}, hash, 1)
		result <- attempt{claim, err}
	}()
	waitForClockRequest(t, pool, tx.Conn().PgConn().PID(), databaseTime(t, pool).Add(5*time.Second))
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-result
	if !errors.Is(got.err, database.ErrHistoryClaimChanged) || got.claim.GameCount != 2 {
		t.Fatalf("concurrent completion claim = %+v, %v", got.claim, got.err)
	}
}
