package database

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The room is the authorization boundary for first opt-in. A guest can enable
// device-wide turn alerts only after taking a seat in a two-human game.
func SubscribeTurns(ctx context.Context, db *pgxpool.Pool, hash []byte, roomID, endpoint, publicKey, auth string) error {
	tag, err := db.Exec(ctx, `
        INSERT INTO turn_subscriptions(session_hash,endpoint,p256dh,auth)
        SELECT s.token_hash,$3,$4,$5 FROM sessions s
        JOIN room_seats own ON own.player_id = s.player_id
        JOIN rooms r ON own.room_id = r.id
        WHERE s.token_hash = $1 AND s.expires_at > now() AND r.id = $2
          AND r.game_state IS NOT NULL AND NOT (r.game_state->>'finished')::boolean
          AND EXISTS (SELECT 1 FROM room_seats other_seat WHERE other_seat.room_id = r.id
                      AND other_seat.number <> own.number AND NOT other_seat.is_bot)
        ON CONFLICT (session_hash) DO UPDATE SET endpoint = EXCLUDED.endpoint, p256dh = EXCLUDED.p256dh,
            auth = EXCLUDED.auth, enabled_at = CASE WHEN turn_subscriptions.endpoint = EXCLUDED.endpoint
            THEN turn_subscriptions.enabled_at ELSE clock_timestamp() END`, hash, roomID, endpoint, publicKey, auth)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNoSeat
	}
	return err
}

func TurnSubscriptionActive(ctx context.Context, db *pgxpool.Pool, hash []byte, endpoint string) (bool, error) {
	var active bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM turn_subscriptions sub JOIN sessions s ON s.token_hash = sub.session_hash
        WHERE s.token_hash = $1 AND s.expires_at > now() AND sub.endpoint = $2)`, hash, endpoint).Scan(&active)
	return active, err
}

func UnsubscribeTurns(ctx context.Context, db *pgxpool.Pool, hash []byte, endpoint string) error {
	_, err := db.Exec(ctx, "DELETE FROM turn_subscriptions WHERE session_hash = $1 AND endpoint = $2", hash, endpoint)
	return err
}
