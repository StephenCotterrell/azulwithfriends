package database

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrHistoryClaimChanged = errors.New("This browser's game count has changed. Review the new count before adding games.")
	ErrHistoryClaimEmpty   = errors.New("There are no completed games to add from this browser.")
	ErrHistoryIdentity     = errors.New("A verified account identity is required.")
)

// VerifiedHistoryIdentity comes from server-side authentication. Never
// construct it from an account ID, issuer or subject supplied in request data.
type VerifiedHistoryIdentity struct {
	Issuer  string
	Subject string
}

func (i VerifiedHistoryIdentity) present() bool {
	return i.Issuer != "" && i.Subject != ""
}

type GuestHistoryClaim struct {
	GameCount  int
	AddedCount int
}

// CountGuestHistoryForClaim reads the number to show before the user confirms
// a transfer. ClaimGuestHistory checks the count again under the claim lock.
func CountGuestHistoryForClaim(ctx context.Context, pool *pgxpool.Pool, tokenHash []byte) (int, error) {
	var count int
	err := pool.QueryRow(ctx, `
		SELECT count(link.match_id)
		FROM history_guests g LEFT JOIN my_game_guest_links link ON link.guest_id = g.id
		WHERE g.token_hash = $1 AND g.expires_at > statement_timestamp() AND g.claimed_at IS NULL
		GROUP BY g.id`, tokenHash).Scan(&count)
	return count, err
}

// ClaimGuestHistory transfers the confirmed snapshot once. Commit the copied
// links, receipt and guest credential consumption together. Any remaining
// active room continues with its independent seat session.
func ClaimGuestHistory(ctx context.Context, pool *pgxpool.Pool, identity VerifiedHistoryIdentity, tokenHash []byte, expectedCount int) (GuestHistoryClaim, error) {
	if !identity.present() {
		return GuestHistoryClaim{}, ErrHistoryIdentity
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return GuestHistoryClaim{}, err
	}
	defer tx.Rollback(ctx)

	var guestID string
	var claimedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id::text, claimed_at FROM history_guests
		WHERE token_hash = $1 AND expires_at > statement_timestamp() FOR UPDATE`, tokenHash).Scan(&guestID, &claimedAt)
	if err != nil {
		return GuestHistoryClaim{}, err
	}
	var claim GuestHistoryClaim
	if claimedAt != nil {
		// An exact owner can recover an earlier result if the response was lost.
		// Other accounts see the same result as a missing credential.
		err = tx.QueryRow(ctx, `
			SELECT c.game_count, c.added_count FROM history_guest_claims c
			JOIN history_accounts a ON a.id = c.account_id
			WHERE c.guest_id = $1 AND a.issuer = $2 AND a.subject = $3`, guestID, identity.Issuer, identity.Subject).
			Scan(&claim.GameCount, &claim.AddedCount)
		return claim, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM my_game_guest_links WHERE guest_id = $1`, guestID).Scan(&claim.GameCount); err != nil {
		return GuestHistoryClaim{}, err
	}
	if claim.GameCount != expectedCount {
		return claim, ErrHistoryClaimChanged
	}
	if claim.GameCount == 0 {
		return claim, ErrHistoryClaimEmpty
	}
	var accountID string
	err = tx.QueryRow(ctx, `
		INSERT INTO history_accounts (issuer, subject) VALUES ($1, $2)
		ON CONFLICT (issuer, subject) DO UPDATE SET subject = EXCLUDED.subject
		RETURNING id::text`, identity.Issuer, identity.Subject).Scan(&accountID)
	if err != nil {
		return GuestHistoryClaim{}, err
	}
	added, err := tx.Exec(ctx, `
		INSERT INTO my_game_account_links (account_id, match_id, seat)
		SELECT $2, match_id, seat FROM my_game_guest_links WHERE guest_id = $1
		ON CONFLICT (account_id, match_id) DO NOTHING`, guestID, accountID)
	if err != nil {
		return GuestHistoryClaim{}, err
	}
	claim.AddedCount = int(added.RowsAffected())
	if _, err := tx.Exec(ctx, `
		INSERT INTO history_guest_claims (guest_id, account_id, game_count, added_count)
		VALUES ($1, $2, $3, $4)`, guestID, accountID, claim.GameCount, claim.AddedCount); err != nil {
		return GuestHistoryClaim{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE history_guests SET claimed_at = clock_timestamp() WHERE id = $1`, guestID); err != nil {
		return GuestHistoryClaim{}, err
	}
	return claim, tx.Commit(ctx)
}
