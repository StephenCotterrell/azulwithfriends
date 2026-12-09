package database

import (
	"context"
	"errors"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotListed = errors.New("This room is no longer in the lobby.")
	ErrNotHost   = errors.New("Only the room host can change room settings.")
)

// A host can list again after an hour. Expiry affects discovery and lobby
// joins only; the invitation remains usable.
const listingActive = "r.listed_at > statement_timestamp() - interval '1 hour'"

type LobbyRoom struct {
	Slug     string `json:"slug"`
	HostName string `json:"hostName"`
	IsHost   bool   `json:"isHost"`
}

type ResumableGame struct {
	Slug    string `json:"resumeGame,omitempty"`
	Variant int    `json:"resumeVariant,omitempty"`
}

// The browser's last-opened slug only ranks the guest's games in this section.
func FindResumableGame(ctx context.Context, pool *pgxpool.Pool, sessionHash []byte, preferredSlug string, experimental bool) (ResumableGame, error) {
	if len(sessionHash) == 0 {
		return ResumableGame{}, nil
	}
	var found ResumableGame
	err := pool.QueryRow(ctx, `
		SELECT r.slug, r.variant
		FROM sessions s
		JOIN room_seats seat ON seat.player_id = s.player_id
		JOIN rooms r ON r.id = seat.room_id
		WHERE s.token_hash = $1 AND s.expires_at > now()
		  AND `+ordinaryRoom+`
		  AND (r.variant <> 5) = $3
		  AND r.game_revision > 0 AND r.game_state->>'finished' = 'false'
		ORDER BY (r.slug = $2) DESC, r.created_at DESC, r.id
		LIMIT 1`, sessionHash, preferredSlug, experimental).Scan(&found.Slug, &found.Variant)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResumableGame{}, nil
	}
	return found, err
}

func ListLobby(ctx context.Context, pool *pgxpool.Pool, sessionHash []byte) ([]LobbyRoom, error) {
	rows, err := pool.Query(ctx, `
		SELECT r.slug, p.display_name, s.player_id IS NOT NULL
		FROM rooms r
		JOIN room_seats host ON host.room_id = r.id AND host.number = 1
		JOIN players p ON p.id = host.player_id
		LEFT JOIN sessions s ON s.player_id = p.id AND s.token_hash = $1 AND s.expires_at > now()
		WHERE r.variant = 5 AND `+listingActive+` AND r.game_revision = 0
		  AND NOT EXISTS (SELECT 1 FROM room_seats guest WHERE guest.room_id = r.id AND guest.number = 2)
		ORDER BY r.listed_at DESC, r.id LIMIT 50`, sessionHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rooms := []LobbyRoom{}
	for rows.Next() {
		var room LobbyRoom
		var name string
		if err := rows.Scan(&room.Slug, &name, &room.IsHost); err != nil {
			return nil, err
		}
		room.HostName = seatLabel(1, name, "").DisplayName
		rooms = append(rooms, room)
	}
	return rooms, rows.Err()
}

func SetRoomListing(ctx context.Context, pool *pgxpool.Pool, key string, sessionHash []byte, listed bool) (Room, error) {
	if len(sessionHash) == 0 {
		return Room{}, ErrNotHost
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Room{}, err
	}
	defer tx.Rollback(ctx)
	room, err := lockHostRoom(ctx, tx, key, sessionHash)
	if err != nil {
		return Room{}, err
	}
	if listed && room.ClockRules != nil {
		return Room{}, ErrClockPrivate
	}
	if listed && room.Variant != game.ClassicSize {
		return Room{}, ErrExperimentalListing
	}
	if listed && (len(room.Seats) == roomCapacity || room.Game != nil) {
		return Room{}, ErrRoomFull
	}
	_, err = tx.Exec(ctx, "UPDATE rooms SET listed_at = CASE WHEN $2::boolean THEN statement_timestamp() END WHERE id = $1", room.ID, listed)
	if err != nil {
		return Room{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Room{}, err
	}
	room.Listed = listed
	return room, nil
}
