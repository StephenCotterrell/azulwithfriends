package database

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RunClockWorker recovers persisted deadlines at startup. Timed game writes
// wake it when the earliest deadline may have changed. An idle installation
// can let Postgres sleep between infrequent recovery checks.
func RunClockWorker(ctx context.Context, db *pgxpool.Pool, changed <-chan struct{}) {
	const recoveryInterval = 30 * time.Minute
	// A retiring instance can still commit timed moves while its HTTP
	// requests drain. Rediscover those deadlines during the rollout overlap.
	startupRecovery := time.Now().Add(time.Minute)
	for ctx.Err() == nil {
		delay := recoveryInterval
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		var seconds float64
		err := db.QueryRow(check, `
			SELECT EXTRACT(EPOCH FROM (clock_deadline - clock_timestamp()))::float8
			FROM rooms WHERE clock_deadline IS NOT NULL
			ORDER BY clock_deadline LIMIT 1`).Scan(&seconds)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			err = nil
		case err == nil && seconds <= 0:
			var expired int
			expired, err = ExpireDueClocks(check, db, 32)
			delay = 0
			if expired == 0 {
				// A concurrent move or sweeper may still hold the room lock.
				delay = 100 * time.Millisecond
			}
		case err == nil:
			delay = min(time.Duration(seconds*float64(time.Second)), recoveryInterval)
		}
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("could not check chess clock deadlines", "error", err)
			delay = 5 * time.Second
		}
		if time.Now().Before(startupRecovery) {
			delay = min(delay, 2*time.Second)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
		case <-changed:
		case <-timer.C:
		}
		timer.Stop()
	}
}
