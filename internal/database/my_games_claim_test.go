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

func TestGuestHistoryClaimConcurrentCompletionAfterClaimLock(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	room, seats := startMyGamesTimedRoom(t, pool)
	hash := seats[0].HistoryHash
	guestID, err := database.FindHistoryGuest(ctx, pool, hash)
	if err != nil {
		t.Fatal(err)
	}
	linkHistoryClaimFixture(t, pool, guestID, "00000000-0000-4000-8000-000000000005:1", 1)
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION hold_history_claim() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			PERFORM pg_advisory_xact_lock(hashtextextended(current_schema(), 0));
			RETURN NEW;
		END;
		$$;
		CREATE TRIGGER hold_history_claim BEFORE INSERT ON history_guest_claims
		FOR EACH ROW EXECUTE FUNCTION hold_history_claim();`, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE rooms SET clock_deadline = clock_timestamp() - interval '1 second' WHERE id = $1", room.ID); err != nil {
		t.Fatal(err)
	}
	gate, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback(ctx)
	if _, err := gate.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(current_schema(), 0))"); err != nil {
		t.Fatal(err)
	}
	identity := database.VerifiedHistoryIdentity{Issuer: "https://issuer.example", Subject: "account-a"}
	type attempt struct {
		claim database.GuestHistoryClaim
		err   error
	}
	claimed := make(chan attempt, 1)
	go func() {
		claim, err := database.ClaimGuestHistory(ctx, pool, identity, hash, 1)
		claimed <- attempt{claim, err}
	}()
	claimerPID := waitForClockRequest(t, pool, gate.Conn().PgConn().PID(), databaseTime(t, pool).Add(5*time.Second))

	type completion struct {
		count int
		err   error
	}
	completed := make(chan completion, 1)
	go func() {
		count, err := database.ExpireDueClocks(ctx, pool, 1)
		completed <- completion{count, err}
	}()
	// The finalizer must already be waiting with its earlier SQL snapshot when
	// the claim inserts the reservation. This also checks room/guest lock order.
	waitForClockRequest(t, pool, claimerPID, databaseTime(t, pool).Add(5*time.Second))
	if err := gate.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-claimed; got.err != nil || got.claim != (database.GuestHistoryClaim{GameCount: 1, AddedCount: 1}) {
		t.Fatalf("claim racing completion: %+v, %v", got.claim, got.err)
	}
	if got := <-completed; got.err != nil || got.count != 1 {
		t.Fatalf("completion racing claim: %d, %v", got.count, got.err)
	}
	if replay, err := database.GetAccountMyGameReplay(ctx, pool, identity, room.Game.MatchID); err != nil || replay.History.MatchID != room.Game.MatchID {
		t.Fatalf("racing completion is absent from the claim account: %v", err)
	}
	assertNoPendingHistoryClaim(t, pool, room.ID)
}

func TestGuestHistoryClaimClearsPendingSeatsWhenRoomCloses(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	_, hash := seedHistoryClaimGuest(t, pool, "00000000-0000-4000-8000-000000000006:1", 1)
	host := guestSession()
	host.HistoryHash = hash
	const roomID = "00000000-0000-4000-8000-000000000007"
	room, _, err := database.CreateSoloGame(ctx, pool, roomID, "noob", host, 5, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	identity := database.VerifiedHistoryIdentity{Issuer: "https://issuer.example", Subject: "account-a"}
	if _, err := database.ClaimGuestHistory(ctx, pool, identity, hash, 1); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM history_claim_pending_matches WHERE room_id = $1", room.ID).Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("pending seat before closure: %d, %v", pending, err)
	}
	if err := database.CloseBotGame(ctx, pool, room.Slug, host.NewHash); err != nil {
		t.Fatal(err)
	}
	assertNoPendingHistoryClaim(t, pool, room.ID)
	if _, err := database.GetAccountMyGameReplay(ctx, pool, identity, room.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("abandoned game was archived: %v", err)
	}
}

func assertNoPendingHistoryClaim(t *testing.T, pool *pgxpool.Pool, roomID string) {
	t.Helper()
	var pending int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM history_claim_pending_matches WHERE room_id = $1", roomID).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("found %d leftover reservations: %v", pending, err)
	}
}
