package database

import (
	"context"
	"errors"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrCoachUnavailable = errors.New("The live coach is available on your turn in a private Classic game against Beginner.")

type LiveCoach struct {
	MatchID  string `json:"matchId"`
	Revision int    `json:"revision"`
	game.TurnAdvice
}

func GetLiveCoach(ctx context.Context, pool *pgxpool.Pool, key string, sessionHash []byte, matchID string, revision int, prediction *game.Move) (LiveCoach, error) {
	table, err := readCoachPosition(ctx, pool, key, sessionHash, matchID, revision)
	if err != nil {
		return LiveCoach{}, err
	}
	advice, err := game.CoachClassicTurn(table, prediction)
	if err != nil {
		return LiveCoach{}, ErrIllegalMove
	}
	return LiveCoach{MatchID: matchID, Revision: revision, TurnAdvice: advice}, nil
}

type BotPick struct {
	MatchID    string        `json:"matchId"`
	Revision   int           `json:"revision"`
	Difficulty game.BotLevel `json:"difficulty"`
	Move       game.Move     `json:"move"`
}

// GetBotPick applies the eligible room's Beginner opponent policy to the human seat.
func GetBotPick(ctx context.Context, pool *pgxpool.Pool, key string, sessionHash []byte, matchID string, revision int) (BotPick, error) {
	table, err := readCoachPosition(ctx, pool, key, sessionHash, matchID, revision)
	if err != nil {
		return BotPick{}, err
	}
	move, ok := (game.State{Table: table}).BotMoveAtLevel(game.BotBeginner)
	if !ok {
		return BotPick{}, ErrCoachUnavailable
	}
	return BotPick{MatchID: matchID, Revision: revision, Difficulty: game.BotBeginner, Move: move}, nil
}

// CheckCoachTurn rechecks the same private-seat and human-turn boundary used
// by the deterministic coach, including after an asynchronous answer.
func CheckCoachTurn(ctx context.Context, pool *pgxpool.Pool, key string, sessionHash []byte, matchID string, revision int) error {
	_, err := readCoachPosition(ctx, pool, key, sessionHash, matchID, revision)
	return err
}

// Read the participant, opponent, position and revision in one statement.
// Only public board fields cross the database boundary. A pre-variant game
// inherits its room's size, just as it does when reading durable game state.
func readCoachPosition(ctx context.Context, pool *pgxpool.Pool, key string, sessionHash []byte, matchID string, revision int) (game.Table, error) {
	if len(sessionHash) == 0 {
		return game.Table{}, ErrNoSeat
	}
	var s roomSnapshot
	var table *game.Table
	err := pool.QueryRow(ctx, `
		SELECT r.id::text, r.game_revision, r.rematch_from_revision, COALESCE(viewer.number, 0),
		       CASE WHEN viewer.number = 1 AND opponent.is_bot AND opponent.bot_level = $3
		                 AND r.variant = $4 AND r.game_state IS NOT NULL
		                 AND r.listed_at IS NULL AND r.clock_initial_minutes IS NULL THEN
		           jsonb_build_object('variant', r.variant) || (
		               SELECT jsonb_object_agg(field, r.game_state->field)
		               FROM unnest(ARRAY['variant','round','turn','finished','timedOutSeat','factories','center',
		                                 'markerInCenter','players','winners','lastMove','lastRound']) AS fields(field)
		               WHERE r.game_state ? field
		           )
		       END
		FROM rooms r
		LEFT JOIN sessions sess ON sess.token_hash = $2 AND sess.expires_at > now()
		LEFT JOIN room_seats viewer ON viewer.room_id = r.id AND viewer.player_id = sess.player_id
		LEFT JOIN room_seats opponent ON opponent.room_id = r.id AND opponent.number = 2
		WHERE `+roomKeyColumn(key)+` = $1`, key, sessionHash, game.BotBeginner, game.ClassicSize).Scan(
		&s.room.ID, &s.revision, &s.rematchFromRevision, &s.room.YourSeat, &table)
	if err != nil {
		return game.Table{}, err
	}
	if s.room.YourSeat == 0 {
		return game.Table{}, ErrNoSeat
	}
	if table == nil || table.Variant != game.ClassicSize || table.Finished || table.TimedOutSeat != 0 || table.Turn != 1 {
		return game.Table{}, ErrCoachUnavailable
	}
	if matchID != s.matchID() || revision != s.revision {
		return game.Table{}, ErrStaleMove
	}
	return *table, nil
}
