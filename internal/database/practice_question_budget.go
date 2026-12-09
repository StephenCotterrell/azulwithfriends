package database

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	MaxPracticeQuestionsGlobal     = 12
	MaxPracticeQuestionsPerAccount = 6
)

type PracticeQuestionLimits struct {
	Global     int
	PerAccount int
}

func (l PracticeQuestionLimits) Valid() bool {
	return l.Global > 0 && l.Global <= MaxPracticeQuestionsGlobal && l.PerAccount > 0 && l.PerAccount <= MaxPracticeQuestionsPerAccount
}

var (
	ErrPracticeQuestionQuota     = errors.New("practice question allowance unavailable")
	ErrPracticeQuestionBusy      = errors.New("a practice question reservation is open")
	ErrPracticeQuestionDuplicate = errors.New("a question was already reserved for this turn")
)

// Persist opaque fingerprints only. Length prefixes keep adjacent fields
// unambiguous; domains separate account, turn and individual draft keys.
func questionKey(fields ...string) []byte {
	h := sha256.New()
	h.Write([]byte("azul.practice-question.v1"))
	for _, field := range fields {
		fmt.Fprintf(h, "%d:", len(field))
		h.Write([]byte(field))
	}
	return h.Sum(nil)
}

func questionKeys(identity VerifiedHistoryIdentity, matchID string, revision int) (account, turn []byte) {
	account = questionKey("account", identity.Issuer, identity.Subject)
	turn = questionKey("turn", string(account), matchID, strconv.Itoa(revision))
	return account, turn
}

type questionUsage struct {
	global, account int
	limits          PracticeQuestionLimits
}

// The first accepted limits, and any tighter limits used by a later accepted
// attempt, remain ceilings when a process restarts with different settings.
func readQuestionUsage(ctx context.Context, db rowQuerier, account, turn []byte, limits PracticeQuestionLimits) (questionUsage, error) {
	var u questionUsage
	var usedTurn, open bool
	err := db.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE a.account_key = $1),
		       LEAST($3::int, COALESCE(min(a.global_limit), $3)),
		       LEAST($4::int, COALESCE(min(a.account_limit), $4)),
		       COALESCE(bool_or(a.turn_key = $2), false),
		       COALESCE(bool_or(c.attempt_key IS NULL), false)
		FROM practice_question_attempts a
		LEFT JOIN practice_question_completions c USING (attempt_key)`,
		account, turn, limits.Global, limits.PerAccount).Scan(&u.global, &u.account, &u.limits.Global, &u.limits.PerAccount, &usedTurn, &open)
	switch {
	case err != nil:
		return questionUsage{}, err
	case usedTurn:
		return questionUsage{}, ErrPracticeQuestionDuplicate
	case u.global >= u.limits.Global || u.account >= u.limits.PerAccount:
		return questionUsage{}, ErrPracticeQuestionQuota
	case open:
		return questionUsage{}, ErrPracticeQuestionBusy
	default:
		return u, nil
	}
}

// PracticeQuestionAvailable is advisory. Call it only after independently
// verifying the player's eligibility and seat. Reserve rechecks before spend.
func PracticeQuestionAvailable(ctx context.Context, pool *pgxpool.Pool, identity VerifiedHistoryIdentity, matchID string, revision int, limits PracticeQuestionLimits) (bool, error) {
	if pool == nil || !limits.Valid() || !identity.present() || matchID == "" || revision < 1 {
		return false, ErrPracticeQuestionQuota
	}
	account, turn := questionKeys(identity, matchID, revision)
	_, err := readQuestionUsage(ctx, pool, account, turn, limits)
	if errors.Is(err, ErrPracticeQuestionDuplicate) || errors.Is(err, ErrPracticeQuestionQuota) || errors.Is(err, ErrPracticeQuestionBusy) {
		return false, nil
	}
	return err == nil, err
}

type PracticeQuestionAttempt struct {
	pool *pgxpool.Pool
	key  []byte
}

// ReservePracticeQuestion spends one lifetime slot before any paid dispatch.
// No row or pool connection stays locked during the external call. An open
// attempt (including an unknown commit or provider outcome) blocks subsequent
// dispatches indefinitely, so restart and timeout cannot grant another attempt.
func ReservePracticeQuestion(ctx context.Context, pool *pgxpool.Pool, roomKey string, seatHash []byte, identity VerifiedHistoryIdentity, matchID string, revision int, move game.Move, limits PracticeQuestionLimits) (*PracticeQuestionAttempt, error) {
	if pool == nil || !limits.Valid() {
		return nil, ErrPracticeQuestionQuota
	}
	if !identity.present() || len(seatHash) == 0 {
		return nil, pgx.ErrNoRows
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// A transaction lock works through transaction-pooling proxies. Scope it
	// to this ledger so independent schemas cannot consume each other's limit.
	var locked bool
	err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext('azul.practice-question.v1'), 'practice_question_attempts'::regclass::oid::int)`).Scan(&locked)
	if err != nil {
		return nil, err
	}
	if !locked {
		return nil, ErrPracticeQuestionBusy
	}
	if err := lockRoom(ctx, tx, roomKey); err != nil {
		return nil, err
	}
	s, err := readRoomFor(ctx, tx, roomKey, seatHash, &identity)
	if err != nil {
		return nil, err
	}
	if matchID != s.matchID() || revision != s.revision {
		return nil, ErrStaleMove
	}
	if s.state.Finished || s.state.TimedOutSeat != 0 || s.state.Turn != 1 {
		return nil, ErrCoachUnavailable
	}
	if !slices.Contains(s.state.View().LegalMoves, move) {
		return nil, ErrIllegalMove
	}

	account, turn := questionKeys(identity, matchID, revision)
	u, err := readQuestionUsage(ctx, tx, account, turn, limits)
	if err != nil {
		return nil, err
	}
	key := questionKey("draft", string(turn), strconv.Itoa(move.Source), move.Color, strconv.Itoa(move.Row))
	if _, err := tx.Exec(ctx, "SET LOCAL synchronous_commit = on"); err != nil {
		return nil, err
	}
	// The room lock can have waited since the transaction started. Recheck
	// the seat's expiry against real time in the spending statement itself.
	written, err := tx.Exec(ctx, `INSERT INTO practice_question_attempts
		(global_slot, account_slot, account_key, turn_key, attempt_key, global_limit, account_limit)
		SELECT $1,$2,$3,$4,$5,$6,$7
		WHERE EXISTS (SELECT 1 FROM sessions WHERE token_hash = $8 AND expires_at > clock_timestamp())`,
		u.global+1, u.account+1, account, turn, key, u.limits.Global, u.limits.PerAccount, seatHash)
	if err != nil {
		return nil, err
	}
	if written.RowsAffected() != 1 {
		return nil, pgx.ErrNoRows
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &PracticeQuestionAttempt{pool: pool, key: key}, nil
}

// Finish records a definitive outcome (or known non-dispatch). Never call it
// for an ambiguous provider outcome. Retrying this insert cannot refund or
// repeat the spent request.
func (a *PracticeQuestionAttempt) Finish(ctx context.Context) error {
	if a == nil || a.pool == nil || len(a.key) != sha256.Size {
		return ErrPracticeQuestionQuota
	}
	_, err := a.pool.Exec(ctx, `INSERT INTO practice_question_completions (attempt_key) VALUES ($1) ON CONFLICT DO NOTHING`, a.key)
	return err
}
