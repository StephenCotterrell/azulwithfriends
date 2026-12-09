package database

import (
	"context"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RecentRoom struct {
	Slug         string        `json:"slug"`
	Variant      int           `json:"variant"`
	OpponentName string        `json:"opponentName,omitempty"`
	BotLevel     game.BotLevel `json:"botLevel,omitempty"`
	State        string        `json:"state"`
	ActivityAt   time.Time     `json:"activityAt"`
	MatchID      string        `json:"matchId,omitempty"`
}

// ListRecentRooms reads only the rooms the current guest can play. It leaves
// overdue clocks for the clock worker or a direct room visit to settle.
func ListRecentRooms(ctx context.Context, pool *pgxpool.Pool, sessionHash []byte) ([]RecentRoom, error) {
	rooms := []RecentRoom{}
	if len(sessionHash) == 0 {
		return rooms, nil
	}
	// Legacy timed rooms still have their turn start in the deadline and
	// starting balance. Room creation and listing cover other old and waiting rooms.
	rows, err := pool.Query(ctx, `
		SELECT r.id::text, r.slug, r.variant, r.game_revision > 0, r.rematch_from_revision,
		       opponent.number, COALESCE(p.display_name, ''),
		       CASE WHEN opponent.is_bot THEN COALESCE(opponent.bot_level, $2) ELSE '' END,
		       GREATEST(r.created_at, r.listed_at,
		         COALESCE((r.game_state->>'lastPlayedAt')::timestamptz,
		           r.clock_deadline - r.clock_remaining_ms[(r.game_state->>'turn')::int] * interval '1 millisecond')) AS activity_at
		FROM sessions s
		JOIN room_seats seat ON seat.player_id = s.player_id
		JOIN rooms r ON r.id = seat.room_id
		LEFT JOIN room_seats opponent ON opponent.room_id = r.id AND opponent.number <> seat.number
		LEFT JOIN players p ON p.id = opponent.player_id
		WHERE s.token_hash = $1 AND s.expires_at > statement_timestamp()
		  AND `+ordinaryRoom+`
		  AND (r.game_revision = 0 OR r.game_state->>'finished' = 'false')
		  AND (r.clock_deadline IS NULL OR r.clock_deadline > statement_timestamp())
		ORDER BY activity_at DESC, r.id
		LIMIT 3`, sessionHash, game.BotCompetitive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var room RecentRoom
		var id, opponentName string
		var rematchFromRevision int
		var active bool
		var opponentNumber *int
		var opponentLevel game.BotLevel
		if err := rows.Scan(&id, &room.Slug, &room.Variant, &active, &rematchFromRevision,
			&opponentNumber, &opponentName, &opponentLevel, &room.ActivityAt); err != nil {
			return nil, err
		}
		room.State = "waiting"
		if active {
			room.State = "active"
			room.MatchID = roomMatchID(id, rematchFromRevision)
		}
		if opponentNumber != nil {
			opponent := seatLabel(*opponentNumber, opponentName, opponentLevel)
			room.OpponentName, room.BotLevel = opponent.DisplayName, opponent.BotLevel
		}
		room.ActivityAt = room.ActivityAt.UTC()
		rooms = append(rooms, room)
	}
	return rooms, rows.Err()
}
