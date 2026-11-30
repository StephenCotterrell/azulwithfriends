package database

import (
	"context"
	"errors"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// GameClock stores both balances at the beginning of a turn. While a turn
// is running, its seat's live balance is Deadline minus database time.
type GameClock struct {
	RemainingMS [2]int64   `json:"remainingMs"`
	Deadline    *time.Time `json:"deadline,omitempty"`
	ServerNow   time.Time  `json:"serverNow"`
}

// A separate statement after the row lock measures actual wall time even
// when this transaction waited for another writer past the deadline.
func databaseTime(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var now time.Time
	err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now)
	return now, err
}

func (c *GameClock) creditDraft(seat int, cutoff time.Time, incrementSeconds int) {
	// Keep the last fractional millisecond of a legal move with zero increment.
	remaining := (c.Deadline.Sub(cutoff) + time.Millisecond - 1).Milliseconds()
	c.RemainingMS[seat-1] = remaining + int64(incrementSeconds)*1000
}

func (c *GameClock) startTurn(seat int, now time.Time) {
	deadline := now.Add(time.Duration(c.RemainingMS[seat-1]) * time.Millisecond)
	c.ServerNow, c.Deadline = now, &deadline
}

// The move path and the background worker both hold the same room row lock.
// Timeout is a game action in its own right; it awards no tiles or points.
func commitTimeout(ctx context.Context, tx pgx.Tx, snapshot roomSnapshot, cutoff time.Time) (Room, error) {
	state := snapshot.state
	before := state.PublicTable()
	loser := state.Turn
	snapshot.clock.RemainingMS[loser-1] = 0
	snapshot.clock.ServerNow = cutoff
	state.TimedOutSeat = loser
	state.Winners = []int{3 - loser}
	state.Turn = 0
	state.Finished = true
	history := historyWrite{
		before: &before,
		events: []game.HistoryEvent{{Kind: "timeout", Table: state.PublicTable()}},
	}
	return commitGame(ctx, tx, snapshot, false, history)
}

// ExpireDueClocks resolves at most limit games, committing each separately.
// Indexed deadlines persist across restarts. SKIP LOCKED lets other workers
// and ordinary moves make progress independently on different rooms.
func ExpireDueClocks(ctx context.Context, pool *pgxpool.Pool, limit int) (int, error) {
	count := 0
	for count < limit {
		expired, err := expireNextClock(ctx, pool)
		if !expired || err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func expireNextClock(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var snapshot roomSnapshot
	var clock GameClock
	err = tx.QueryRow(ctx, `
		SELECT id::text, game_state, game_revision, rematch_from_revision, clock_remaining_ms, clock_deadline
		FROM rooms WHERE clock_deadline <= statement_timestamp()
		ORDER BY clock_deadline LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(
		&snapshot.room.ID, &snapshot.state, &snapshot.revision, &snapshot.rematchFromRevision,
		&clock.RemainingMS, &clock.Deadline)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now, err := databaseTime(ctx, tx)
	if err != nil || clock.Deadline.After(now) {
		return false, err
	}
	snapshot.clock = &clock
	_, err = commitTimeout(ctx, tx, snapshot, now)
	return err == nil, err
}
