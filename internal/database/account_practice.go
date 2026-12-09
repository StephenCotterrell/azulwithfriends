package database

import (
	"context"
	"errors"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Waiting rooms have no game_state. A present but invalid practice marker
// must never fall back to an ordinary guest room.
const ordinaryRoom = `NOT COALESCE(r.game_state ? 'accountPracticeOwner', false)`
const ownedPracticeRoom = `r.game_state->>'accountPracticeOwner' = (
	SELECT id::text FROM history_accounts WHERE issuer = $4 AND subject = $5)`

func (s roomSnapshot) isAccountPractice() bool {
	return s.practiceAccountID != "" && s.room.YourSeat == 1 && s.state != nil &&
		s.isBotGame() && s.room.Seats[1].BotLevel == game.BotBeginner &&
		s.state.Variant == game.ClassicSize && s.room.Variant == game.ClassicSize &&
		!s.hasListing && s.room.ClockRules == nil && s.rematchFromRevision == 0
}

func CreateAccountPractice(ctx context.Context, pool *pgxpool.Pool, id string, session RoomSession, identity VerifiedHistoryIdentity) (Room, bool, error) {
	if !identity.present() {
		return Room{}, false, ErrHistoryIdentity
	}
	// Save directly to this account when finished. A later browser history
	// import must never be able to claim the practice match.
	session.HistoryHash = nil
	return createSoloGame(ctx, pool, id, game.BotBeginner, session, game.ClassicSize, UndoOnce, "", &identity)
}

func GetPracticeRoom(ctx context.Context, pool *pgxpool.Pool, key string, hash []byte, identity VerifiedHistoryIdentity) (Room, error) {
	s, err := readRoomFor(ctx, pool, key, hash, &identity)
	if err != nil {
		return Room{}, err
	}
	return s.publicRoom(), nil
}

func GetPracticeHistory(ctx context.Context, pool *pgxpool.Pool, key string, hash []byte, identity VerifiedHistoryIdentity) (MatchHistory, error) {
	return readHistory(ctx, pool, key, hash, "", &identity)
}

func GetPracticePosition(ctx context.Context, pool *pgxpool.Pool, key string, hash []byte, matchID string, revision int, identity VerifiedHistoryIdentity) (game.Table, error) {
	s, err := readRoomFor(ctx, pool, key, hash, &identity)
	if err != nil {
		return game.Table{}, err
	}
	if matchID != s.matchID() || revision != s.revision {
		return game.Table{}, ErrStaleMove
	}
	if s.state.Finished || s.state.Turn != 1 || s.state.TimedOutSeat != 0 {
		return game.Table{}, ErrCoachUnavailable
	}
	return s.state.PublicTable(), nil
}

func PlayPracticeMove(ctx context.Context, pool *pgxpool.Pool, key string, hash []byte, matchID string, revision int, move game.Move, identity VerifiedHistoryIdentity) (Room, error) {
	return changeGame(ctx, pool, key, hash, draft, revision, move, UndoOff, nil, &gameOwner{matchID: matchID, practice: &identity})
}

func UndoPracticeMove(ctx context.Context, pool *pgxpool.Pool, key string, hash []byte, matchID string, revision int, identity VerifiedHistoryIdentity) (Room, error) {
	return changeGame(ctx, pool, key, hash, undo, revision, game.Move{}, UndoOff, nil, &gameOwner{matchID: matchID, practice: &identity})
}

func ClosePracticeRoom(ctx context.Context, pool *pgxpool.Pool, key string, hash []byte, matchID string, revision int, identity VerifiedHistoryIdentity) error {
	return closeBotGame(ctx, pool, key, hash, &identity, matchID, revision)
}

// FindPracticeRoom resumes the newest unfinished practice for this exact account
// and browser seat. A different browser can read completed games via My Games.
func FindPracticeRoom(ctx context.Context, pool *pgxpool.Pool, hash []byte, identity VerifiedHistoryIdentity) (string, error) {
	if !identity.present() || len(hash) == 0 {
		return "", nil
	}
	var slug string
	err := pool.QueryRow(ctx, `
		SELECT r.slug FROM sessions s
		JOIN room_seats seat ON seat.player_id = s.player_id AND seat.number = 1
		JOIN rooms r ON r.id = seat.room_id
		JOIN history_accounts a ON r.game_state->>'accountPracticeOwner' = a.id::text
		WHERE s.token_hash = $1 AND s.expires_at > statement_timestamp()
		  AND a.issuer = $2 AND a.subject = $3 AND r.game_state->>'finished' = 'false'
		ORDER BY r.created_at DESC, r.id LIMIT 1`, hash, identity.Issuer, identity.Subject).Scan(&slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return slug, err
}
