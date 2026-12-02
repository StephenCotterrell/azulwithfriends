package database_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func startClockFixture(t *testing.T, pool *pgxpool.Pool, rules *database.ClockRules) (database.Room, [2]database.RoomSession) {
	t.Helper()
	ctx := t.Context()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	players := [2]database.RoomSession{guestSession(), guestSession()}
	room, _, err := database.CreateRoom(ctx, pool, players[0], database.RoomOptions{Variant: 5, ClockRules: rules})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.JoinRoom(ctx, pool, room.Slug, players[1], false); err != nil {
		t.Fatal(err)
	}
	room, err = database.StartGame(ctx, pool, room.Slug, players[0].NewHash, database.UndoOff)
	if err != nil {
		t.Fatal(err)
	}
	return room, players
}

func databaseTime(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	var now time.Time
	if err := pool.QueryRow(t.Context(), "SELECT clock_timestamp()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now
}

func TestClockAcceptedDraft(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sameSeat  bool
		increment int
	}{
		{"normal handoff without increment", false, 0},
		{"same seat after scoring and refill", true, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			pool := testPool(t)
			room, players := startClockFixture(t, pool, &database.ClockRules{InitialMinutes: 1, IncrementSeconds: tc.increment})
			seat := room.Game.Turn
			hash := players[seat-1].NewHash
			move := room.Game.LegalMoves[0]
			wantTurn, wantRound := 3-seat, 1
			if tc.sameSeat {
				// The last tile is in the center with the first-player marker.
				// The accepted draft must score, refill and return to the same seat.
				var state game.State
				if err := pool.QueryRow(ctx, "SELECT game_state FROM rooms WHERE id = $1", room.ID).Scan(&state); err != nil {
					t.Fatal(err)
				}
				for i := range state.Factories {
					state.Discard = append(state.Discard, state.Factories[i]...)
					state.Factories[i] = nil
				}
				last := len(state.Discard) - 1
				state.Center = []string{state.Discard[last]}
				state.Discard = state.Discard[:last]
				move = game.Move{Source: 0, Row: 1, Color: state.Center[0]}
				encoded, err := json.Marshal(state)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec(ctx, "UPDATE rooms SET game_state = $2::jsonb WHERE id = $1", room.ID, string(encoded)); err != nil {
					t.Fatal(err)
				}
				// Hold up writing the scoring frames. Neither participant
				// should pay for the time the server takes to save them.
				if _, err := pool.Exec(ctx, `
					CREATE TABLE scoring_write (began timestamptz, ended timestamptz);
					CREATE FUNCTION measure_scoring_write() RETURNS trigger LANGUAGE plpgsql AS $$
					DECLARE began_at timestamptz := clock_timestamp();
					BEGIN
						PERFORM pg_sleep(0.05);
						INSERT INTO scoring_write VALUES (began_at, clock_timestamp());
						RETURN NEW;
					END $$;
					CREATE TRIGGER scoring_write BEFORE INSERT ON room_history
					FOR EACH ROW EXECUTE FUNCTION measure_scoring_write()`, pgx.QueryExecModeSimpleProtocol); err != nil {
					t.Fatal(err)
				}
				wantTurn, wantRound = seat, 2
			}
			// Four seconds have elapsed from 12s. Keep the other seat's distinct
			// balance so starting the wrong clock cannot pass a handoff check.
			balances := []int64{17000, 17000}
			balances[seat-1] = 12000
			var deadline time.Time
			if err := pool.QueryRow(ctx, `
				UPDATE rooms SET clock_remaining_ms = $2, clock_deadline = clock_timestamp() + interval '8 seconds'
				WHERE id = $1 RETURNING clock_deadline`, room.ID, balances).Scan(&deadline); err != nil {
				t.Fatal(err)
			}
			revision := room.Game.Revision
			if _, err := database.PlayMove(ctx, pool, room.ID, hash, revision, game.Move{Color: "invalid"}); !errors.Is(err, database.ErrIllegalMove) {
				t.Fatalf("invalid draft: %v", err)
			}
			before := databaseTime(t, pool)
			accepted, err := database.PlayMove(ctx, pool, room.ID, hash, revision, move)
			after := databaseTime(t, pool)
			if err != nil {
				t.Fatal(err)
			}
			position := accepted.Game
			if position.Revision != revision+1 || position.Turn != wantTurn || position.Round != wantRound || position.Clock == nil || position.Clock.Deadline == nil {
				t.Fatalf("unexpected position after draft: %+v", position)
			}
			c := position.Clock
			// Bound the actual database cutoff independently on both sides of
			// the request, allowing one millisecond for rounding.
			gotBalance := c.RemainingMS[seat-1]
			incrementMS := int64(tc.increment) * 1000
			if lo, hi := deadline.Sub(after).Milliseconds()+incrementMS-1, deadline.Sub(before).Milliseconds()+incrementMS+1; gotBalance < lo || gotBalance > hi || c.RemainingMS[2-seat] != 17000 {
				t.Fatalf("balances = %v, expected mover in [%d, %d] ms and opponent 17000 ms", c.RemainingMS, lo, hi)
			}
			started := c.Deadline.Add(-time.Duration(c.RemainingMS[wantTurn-1]) * time.Millisecond)
			if started.Before(before.Add(-time.Millisecond)) || started.After(after.Add(time.Millisecond)) {
				t.Fatalf("next seat %d started at %s, outside %s..%s", wantTurn, started, before, after)
			}
			if tc.sameSeat {
				var began, ended time.Time
				if err := pool.QueryRow(ctx, "SELECT began, ended FROM scoring_write").Scan(&began, &ended); err != nil {
					t.Fatal(err)
				}
				if started.Before(ended) || gotBalance < deadline.Sub(began).Milliseconds()+incrementMS {
					t.Fatalf("scoring write %s .. %s was charged to a player: balance %d ms, restarted %s", began, ended, gotBalance, started)
				}
			}
			if _, err := database.PlayMove(ctx, pool, room.ID, hash, revision, move); !errors.Is(err, database.ErrStaleMove) {
				t.Fatalf("retry of accepted draft: %v", err)
			}
			refreshed, err := database.GetRoom(ctx, pool, room.Slug, players[2-seat].NewHash)
			if err != nil {
				t.Fatal(err)
			}
			saved := refreshed.Game.Clock
			if saved.RemainingMS != c.RemainingMS || !saved.Deadline.Equal(*c.Deadline) || refreshed.Game.Revision != position.Revision {
				t.Fatalf("retry or refresh changed clock: %+v -> %+v", c, saved)
			}
		})
	}
}

// Run the same real deadline race with the mover paused on either side of
// its cutoff check. Only the holder of the room lock can settle the action.
func TestClockMoveRacingTimeout(t *testing.T) {
	t.Run("draft waiting for room lock", func(t *testing.T) { runClockRace(t, false) })
	t.Run("accepted draft saving history", func(t *testing.T) { runClockRace(t, true) })
}

func runClockRace(t *testing.T, draftHoldsRoom bool) {
	ctx := t.Context()
	pool := testPool(t)
	room, players := startClockFixture(t, pool, &database.ClockRules{InitialMinutes: 1, IncrementSeconds: 5})
	var deadline time.Time
	if err := pool.QueryRow(ctx, `
		UPDATE rooms SET clock_deadline = clock_timestamp() + interval '2 seconds'
		WHERE id = $1 RETURNING clock_deadline`, room.ID).Scan(&deadline); err != nil {
		t.Fatal(err)
	}
	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	holder := blocker.Conn().PgConn().PID()
	if draftHoldsRoom {
		// The app acquires the room lock, accepts the move before its cutoff,
		// then waits here while persisting the accepted action.
		_, err = blocker.Exec(ctx, "LOCK TABLE room_history IN SHARE MODE")
	} else {
		_, err = blocker.Exec(ctx, "SELECT id FROM rooms WHERE id=$1 FOR UPDATE", room.ID)
	}
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		room database.Room
		err  error
	}
	done := make(chan result, 1)
	mover := room.Game.Turn
	go func() {
		next, err := database.PlayMove(ctx, pool, room.Slug, players[mover-1].NewHash, room.Game.Revision, room.Game.LegalMoves[0])
		done <- result{next, err}
	}()
	movePID := waitForClockRequest(t, pool, holder, deadline)
	if _, err := blocker.Exec(ctx, "SELECT pg_sleep_until($1)", deadline); err != nil {
		t.Fatal(err)
	}
	// A sweep races the queued move at its deadline while this room is
	// still locked. It must leave the decision to the transaction that
	// obtains the lock, with no independent terminal write.
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	n, sweepErr := database.ExpireDueClocks(check, pool, 10)
	cancel()
	if sweepErr != nil || n != 0 {
		t.Fatalf("sweep while room is locked: count %d, error %v", n, sweepErr)
	}
	// At this point the prior deadline is visible to the reader. When the
	// timely mover commits, the reader must recheck the new turn under lock.
	var readDone chan result
	if draftHoldsRoom {
		readDone = make(chan result, 1)
		go func() {
			fresh, err := database.GetRoom(ctx, pool, room.ID, players[2-mover].NewHash)
			readDone <- result{fresh, err}
		}()
		waitForClockRequest(t, pool, movePID, databaseTime(t, pool).Add(2*time.Second))
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	reply := <-done
	if reply.err != nil {
		t.Fatal(reply.err)
	}
	resulting := reply.room.Game
	wantEvent := "timeout"
	if draftHoldsRoom {
		wantEvent = "draft"
		fresh := <-readDone
		if fresh.err != nil || fresh.room.Game == nil || fresh.room.Game.Finished || fresh.room.Game.Revision != resulting.Revision || fresh.room.Game.Clock.Deadline == nil || !fresh.room.Game.Clock.Deadline.Equal(*resulting.Clock.Deadline) {
			t.Fatalf("reader returned stale game after handoff: %+v, error %v", fresh.room.Game, fresh.err)
		}
		if resulting.Finished || resulting.TimedOutSeat != 0 || resulting.LastMove == nil || resulting.LastMove.Seat != mover {
			t.Fatalf("on-time draft lost the race: finished %t, timeout %d, last move %+v", resulting.Finished, resulting.TimedOutSeat, resulting.LastMove)
		}
	} else if !resulting.Finished || resulting.TimedOutSeat != mover || resulting.LastMove != nil || reply.room.DraftMotion != nil {
		t.Fatalf("late draft applied: finished %t, timeout %d, last move %+v", resulting.Finished, resulting.TimedOutSeat, resulting.LastMove)
	}
	if n, err := database.ExpireDueClocks(ctx, pool, 10); err != nil || n != 0 {
		t.Fatalf("worker resolved the same deadline again: count %d, error %v", n, err)
	}
	history, err := database.GetHistory(ctx, pool, room.ID, players[mover-1].NewHash)
	if err != nil || history.Revision != room.Game.Revision+1 || len(history.Events) != 2 || history.Events[1].Kind != wantEvent {
		t.Fatalf("expected one %s after opening: revision %d, events %d, error %v", wantEvent, history.Revision, len(history.Events), err)
	}
}

// A goroutine start signal cannot prove when PostgreSQL actually blocked.
func waitForClockRequest(t *testing.T, pool *pgxpool.Pool, holder uint32, deadline time.Time) uint32 {
	t.Helper()
	for {
		var waiting *uint32
		var past bool
		if err := pool.QueryRow(t.Context(), `SELECT (SELECT pid FROM pg_stat_activity
			WHERE $1 = ANY(pg_blocking_pids(pid)) AND xact_start < $2 LIMIT 1), clock_timestamp() >= $2`, int32(holder), deadline).Scan(&waiting, &past); err != nil {
			t.Fatal(err)
		}
		if waiting != nil {
			return *waiting
		}
		if past {
			t.Fatal("request did not reach the lock before its deadline")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestClockIdleExpiryAfterRestart(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	dsn := pool.Config().ConnString()
	rules := &database.ClockRules{InitialMinutes: 1, IncrementSeconds: 5}
	idle, players := startClockFixture(t, pool, rules)
	untimed, others := startClockFixture(t, pool, nil)
	if _, err := pool.Exec(ctx, "UPDATE rooms SET clock_deadline = clock_timestamp() - interval '1 second' WHERE id=$1", idle.ID); err != nil {
		t.Fatal(err)
	}
	pool.Close()
	restarted, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	// Both workers recover the same persisted deadline. Observe via SQL
	// so a browser request cannot be responsible for settling the room.
	workerCtx, stopWorkers := context.WithCancel(ctx)
	stopped := make(chan struct{}, 2)
	for range 2 {
		go func() {
			database.RunClockWorker(workerCtx, restarted, nil)
			stopped <- struct{}{}
		}()
	}
	defer func() { stopWorkers(); <-stopped; <-stopped }()
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		var settled bool
		if err := restarted.QueryRow(check, "SELECT clock_deadline IS NULL FROM rooms WHERE id=$1", idle.ID).Scan(&settled); err != nil {
			t.Fatalf("waiting for restarted worker: %v", err)
		}
		if settled {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	loser := idle.Game.Turn
	restored, err := database.GetRoom(ctx, restarted, idle.ID, players[loser-1].NewHash)
	if err != nil {
		t.Fatal(err)
	}
	final := restored.Game
	if !final.Finished || final.TimedOutSeat != loser || final.Revision != idle.Game.Revision+1 || final.Clock.Deadline != nil || final.Clock.RemainingMS[loser-1] != 0 {
		t.Fatalf("unexpected idle timeout: %+v", final)
	}
	history, err := database.GetHistory(ctx, restarted, idle.ID, players[loser-1].NewHash)
	if err != nil || len(history.Events) != 2 || history.Events[1].Kind != "timeout" {
		t.Fatalf("two workers should record one timeout after opening: %+v, error %v", history, err)
	}
	if _, err := database.PlayMove(ctx, restarted, idle.ID, players[loser-1].NewHash, idle.Game.Revision, idle.Game.LegalMoves[0]); !errors.Is(err, database.ErrStaleMove) {
		t.Fatalf("late draft retried after timeout: %v", err)
	}
	still, err := database.GetRoom(ctx, restarted, untimed.ID, others[0].NewHash)
	if err != nil || still.ClockRules != nil || still.Game.Clock != nil || !reflect.DeepEqual(untimed.Game, still.Game) {
		t.Fatalf("expiry worker changed untimed game: %+v, error %v", still.Game, err)
	}
}
