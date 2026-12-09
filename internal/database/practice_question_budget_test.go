package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	questionRoomA = "6b000000-0000-4000-8000-000000000001"
	questionRoomB = "6b000000-0000-4000-8000-000000000002"
)

type questionRoom struct {
	room  database.Room
	seat  database.RoomSession
	owner database.VerifiedHistoryIdentity
}

func newQuestionRoom(t *testing.T, db *pgxpool.Pool, id, subject string) questionRoom {
	t.Helper()
	q := questionRoom{seat: guestSession(), owner: database.VerifiedHistoryIdentity{Issuer: "https://local.invalid", Subject: subject}}
	var err error
	q.room, _, err = database.CreateAccountPractice(t.Context(), db, id, q.seat, q.owner)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func (q questionRoom) reserve(ctx context.Context, db *pgxpool.Pool, limits database.PracticeQuestionLimits) (*database.PracticeQuestionAttempt, error) {
	g := q.room.Game
	return database.ReservePracticeQuestion(ctx, db, q.room.Slug, q.seat.NewHash, q.owner, g.MatchID, g.Revision, g.LegalMoves[0], limits)
}

func (q questionRoom) checkAvailable(t *testing.T, db *pgxpool.Pool, limits database.PracticeQuestionLimits, want bool) {
	t.Helper()
	got, err := database.PracticeQuestionAvailable(t.Context(), db, q.owner, q.room.Game.MatchID, q.room.Game.Revision, limits)
	if err != nil || got != want {
		t.Fatalf("available=%t, err=%v, want %t", got, err, want)
	}
}

func (q *questionRoom) advance(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	g := q.room.Game
	room, err := database.PlayPracticeMove(t.Context(), db, q.room.ID, q.seat.NewHash, g.MatchID, g.Revision, g.LegalMoves[0], q.owner)
	if err != nil {
		t.Fatal(err)
	}
	q.room = room
}

func assertQuestionCounts(t *testing.T, db *pgxpool.Pool, attempts, closed int) {
	t.Helper()
	var a, c int
	err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM practice_question_attempts), (SELECT count(*) FROM practice_question_completions)`).Scan(&a, &c)
	if err != nil || a != attempts || c != closed {
		t.Fatalf("ledger has %d attempts, %d completions, want %d and %d: %v", a, c, attempts, closed, err)
	}
}

func TestPracticeQuestionConcurrentLifetimeLimits(t *testing.T) {
	ctx, db := t.Context(), testPool(t)
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	replica, err := database.Open(ctx, db.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(replica.Close)
	a := newQuestionRoom(t, db, questionRoomA, "user_A")
	b := newQuestionRoom(t, db, questionRoomB, "user_B")
	limits := database.PracticeQuestionLimits{Global: 3, PerAccount: 2}
	a.checkAvailable(t, db, limits, true)
	type admission struct {
		attempt *database.PracticeQuestionAttempt
		err     error
	}
	start := make(chan struct{})
	const racers = 12
	results := make(chan admission, racers)
	for i := range racers {
		pool := db
		if i%2 != 0 {
			pool = replica
		}
		go func() { <-start; grant, err := a.reserve(ctx, pool, limits); results <- admission{grant, err} }()
	}
	close(start)
	var first *database.PracticeQuestionAttempt
	for range racers {
		r := <-results
		if r.err != nil {
			if r.attempt != nil || (!errors.Is(r.err, database.ErrPracticeQuestionBusy) && !errors.Is(r.err, database.ErrPracticeQuestionDuplicate)) {
				t.Fatalf("race returned %v", r.err)
			}
		} else {
			if r.attempt == nil || first != nil {
				t.Fatal("multiple or empty successful reservations")
			}
			first = r.attempt
		}
	}
	if first == nil {
		t.Fatal("no reservation made")
	}
	assertQuestionCounts(t, replica, 1, 0)
	b.checkAvailable(t, replica, limits, false)
	if _, err := b.reserve(ctx, replica, limits); !errors.Is(err, database.ErrPracticeQuestionBusy) {
		t.Fatalf("second globally in-flight call: %v", err)
	}
	for range 2 {
		if err := first.Finish(ctx); err != nil {
			t.Fatal(err)
		}
	}
	assertQuestionCounts(t, db, 1, 1)
	// A fresh receipt, room alias, second pool, or a different legal placement
	// for the same owner/match/revision cannot dispatch the turn again.
	a.checkAvailable(t, replica, limits, false)
	g := a.room.Game
	if _, err := database.ReservePracticeQuestion(ctx, replica, a.room.ID, a.seat.NewHash, a.owner, g.MatchID, g.Revision, g.LegalMoves[1], limits); !errors.Is(err, database.ErrPracticeQuestionDuplicate) {
		t.Fatalf("retargeted same turn: %v", err)
	}
	a.advance(t, db)
	higher := database.PracticeQuestionLimits{Global: 12, PerAccount: 6}
	second, err := a.reserve(ctx, replica, higher)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	a.advance(t, db)
	a.checkAvailable(t, replica, higher, false)
	if _, err := a.reserve(ctx, replica, higher); !errors.Is(err, database.ErrPracticeQuestionQuota) {
		t.Fatalf("increased prior owner's lifetime cap: %v", err)
	}
	b.checkAvailable(t, replica, higher, true)
	last, err := b.reserve(ctx, replica, higher)
	if err != nil {
		t.Fatal(err)
	}
	if err := last.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	b.advance(t, db)
	b.checkAvailable(t, db, higher, false)
	if _, err := b.reserve(ctx, db, higher); !errors.Is(err, database.ErrPracticeQuestionQuota) {
		t.Fatalf("increased prior global lifetime cap: %v", err)
	}
	assertQuestionCounts(t, db, 3, 3)
}

func TestPracticeQuestionCrashLeavesPaidRequestsBlocked(t *testing.T) {
	ctx, db := t.Context(), testPool(t)
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	a := newQuestionRoom(t, db, questionRoomA, "user_Crash")
	b := newQuestionRoom(t, db, questionRoomB, "user_Other")
	limits := database.PracticeQuestionLimits{Global: 4, PerAccount: 3}
	initial, err := database.Open(ctx, db.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.reserve(ctx, initial, limits); err != nil {
		initial.Close()
		t.Fatal(err)
	}
	initial.Close() // Simulate losing the process between durable spend and a confirmed response.
	// An unresolved request blocks paid access, without preventing play,
	// closing the room, or running the normal startup schema check.
	if err := database.ClosePracticeRoom(ctx, db, a.room.ID, a.seat.NewHash, a.room.Game.MatchID, a.room.Game.Revision, a.owner); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	b.advance(t, db)
	b.checkAvailable(t, db, limits, false)
	if _, err := b.reserve(ctx, db, limits); !errors.Is(err, database.ErrPracticeQuestionBusy) {
		t.Fatalf("lost reservation reopened after restart: %v", err)
	}
	assertQuestionCounts(t, db, 1, 0)
}

func TestPracticeQuestionRejectsIneligibleMovesAndLedgerFailure(t *testing.T) {
	ctx, db := t.Context(), testPool(t)
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	a := newQuestionRoom(t, db, questionRoomA, "user_Original")
	other := guestSession()
	plain, _, err := database.CreateSoloGame(ctx, db, questionRoomB, game.BotBeginner, other, game.ClassicSize, database.UndoOnce)
	if err != nil {
		t.Fatal(err)
	}
	g := a.room.Game
	limits := database.PracticeQuestionLimits{Global: 4, PerAccount: 2}
	for _, tc := range []struct {
		name, key string
		seat      []byte
		id        database.VerifiedHistoryIdentity
		match     string
		rev       int
		move      game.Move
		want      error
	}{
		{"wrong account", a.room.ID, a.seat.NewHash, database.VerifiedHistoryIdentity{Issuer: a.owner.Issuer, Subject: "user_Different"}, g.MatchID, g.Revision, g.LegalMoves[0], pgx.ErrNoRows},
		{"wrong seat", a.room.ID, other.NewHash, a.owner, g.MatchID, g.Revision, g.LegalMoves[0], pgx.ErrNoRows},
		{"ordinary room", plain.ID, other.NewHash, a.owner, plain.Game.MatchID, plain.Game.Revision, plain.Game.LegalMoves[0], pgx.ErrNoRows},
		{"different match", a.room.ID, a.seat.NewHash, a.owner, plain.Game.MatchID, g.Revision, g.LegalMoves[0], database.ErrStaleMove},
		{"stale revision", a.room.ID, a.seat.NewHash, a.owner, g.MatchID, g.Revision + 1, g.LegalMoves[0], database.ErrStaleMove},
		{"illegal move", a.room.ID, a.seat.NewHash, a.owner, g.MatchID, g.Revision, game.Move{Color: "blue", Source: -2}, database.ErrIllegalMove},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempt, err := database.ReservePracticeQuestion(ctx, db, tc.key, tc.seat, tc.id, tc.match, tc.rev, tc.move, limits)
			if attempt != nil || !errors.Is(err, tc.want) {
				t.Fatalf("unexpected reservation/error: %v", err)
			}
		})
	}
	for _, bad := range []database.PracticeQuestionLimits{{}, {Global: 13, PerAccount: 2}, {Global: 3, PerAccount: 7}, {Global: 2, PerAccount: -1}} {
		if bad.Valid() {
			t.Fatal("accepted missing or oversized limits")
		}
		if grant, err := a.reserve(ctx, db, bad); grant != nil || !errors.Is(err, database.ErrPracticeQuestionQuota) {
			t.Fatalf("invalid caps allowed dispatch: %v", err)
		}
	}
	assertQuestionCounts(t, db, 0, 0)

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT 1 FROM rooms WHERE id=$1 FOR UPDATE", a.room.ID); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	grant, err := a.reserve(wait, db, limits)
	cancel()
	if grant != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("admitted during uncommitted room mutation: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	assertQuestionCounts(t, db, 0, 0)

	if _, err := db.Exec(ctx, "ALTER TABLE practice_question_completions RENAME TO unavailable_completions"); err != nil {
		t.Fatal(err)
	}
	if ok, err := database.PracticeQuestionAvailable(ctx, db, a.owner, g.MatchID, g.Revision, limits); err == nil || ok {
		t.Fatal("missing ledger reported available")
	}
	if attempt, err := a.reserve(ctx, db, limits); err == nil || attempt != nil {
		t.Fatal("missing ledger allowed dispatch")
	}
	if err := database.CheckSchema(ctx, db); err != nil {
		t.Fatal("optional paid ledger interrupted normal startup")
	}
	a.advance(t, db)
}

func TestPracticeQuestionLedgerStoresOnlyOpaqueKeys(t *testing.T) {
	ctx, db := t.Context(), testPool(t)
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	a := newQuestionRoom(t, db, questionRoomA, "user_PrivacyFixture")
	if _, err := a.reserve(ctx, db, database.PracticeQuestionLimits{Global: 1, PerAccount: 1}); err != nil {
		t.Fatal(err)
	}
	var row string
	if err := db.QueryRow(ctx, "SELECT to_jsonb(a)::text FROM practice_question_attempts a").Scan(&row); err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{a.owner.Issuer, a.owner.Subject, a.room.ID, a.room.Slug, a.room.Game.MatchID, a.room.Game.LegalMoves[0].Color} {
		if strings.Contains(row, private) {
			t.Fatal("reservation retained a raw account or board field")
		}
	}
}
