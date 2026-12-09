package database

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type MatchHistory struct {
	MatchID  string              `json:"matchId"`
	Revision int                 `json:"revision"`
	Complete bool                `json:"complete"`
	Events   []game.HistoryEvent `json:"events"`
}

var ErrExplanationUnavailable = errors.New("This move can only be explained from your complete, finished private Classic replay against Beginner.")

type historyWrite struct {
	before     *game.Table // nil for a new game
	events     []game.HistoryEvent
	coachProof string // Only set by private creation, on its initial opening batch.
}

// Save just this action's events alongside its committed room revision. If the
// previous action came from a version without recording, preserve its actual
// last known position as a baseline before the next recorded draft.
func (h historyWrite) save(ctx context.Context, tx pgx.Tx, s roomSnapshot, previousRevision int) error {
	baseline := "[]"
	if h.before != nil {
		encoded, err := json.Marshal([]game.HistoryEvent{{Kind: "baseline", Table: *h.before}})
		if err != nil {
			return err
		}
		baseline = string(encoded)
	}
	events, err := json.Marshal(h.events)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO room_history (room_id, revision, events)
		VALUES ($1, $2, CASE WHEN EXISTS (
			SELECT 1 FROM room_history WHERE room_id = $1 AND revision = $3
		) THEN '[]'::jsonb ELSE $4::jsonb END ||
		CASE WHEN $6::text = '' THEN $5::jsonb
		     ELSE jsonb_set($5::jsonb, '{0,privateCoachOwnerV1}', to_jsonb($6::text)) END)`,
		s.room.ID, s.revision, previousRevision, baseline, string(events), h.coachProof)
	return err
}

// Remove abandoned draft batches and move the head of the retained history to
// the new room revision. If a prior writer skipped that batch, retain the gap.
func rewindHistory(ctx context.Context, tx pgx.Tx, s roomSnapshot, targetRevision int) error {
	baseline, err := json.Marshal([]game.HistoryEvent{{Kind: "baseline", Table: s.state.PublicTable()}})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		WITH reverted AS (
			DELETE FROM room_history WHERE room_id = $1 AND revision >= $2
			RETURNING revision, events
		)
		INSERT INTO room_history (room_id, revision, events)
		VALUES ($1, $3, COALESCE((SELECT events FROM reverted WHERE revision = $2), $4::jsonb))`,
		s.room.ID, targetRevision, s.revision, string(baseline))
	return err
}

func GetHistory(ctx context.Context, pool *pgxpool.Pool, key string, sessionHash []byte) (MatchHistory, error) {
	return readHistory(ctx, pool, key, sessionHash, "", nil)
}

// ExplainHistoryDraft takes its move and both public frames from the same
// participant-authorized recording. The index counts every event, including
// automatic bot drafts, scoring and refills.
func ExplainHistoryDraft(ctx context.Context, pool *pgxpool.Pool, key string, sessionHash []byte, matchID string, index int) (game.DraftAnalysis, error) {
	if matchID == "" {
		return game.DraftAnalysis{}, ErrExplanationUnavailable
	}
	history, err := readHistory(ctx, pool, key, sessionHash, matchID, nil)
	if err != nil {
		return game.DraftAnalysis{}, err
	}
	if index <= 0 || index >= len(history.Events) {
		return game.DraftAnalysis{}, ErrExplanationUnavailable
	}
	analysis, err := game.AnalyzeRecordedClassicDraft(history.Events[index-1], history.Events[index])
	if err != nil || !matchesRecordedOutcome(analysis, history.Events[index+1:]) {
		return game.DraftAnalysis{}, ErrExplanationUnavailable
	}
	return analysis, nil
}

// The recorded draft precedes wall tiling. Check the actual line against the
// separate award checkpoints before explaining its points with today's engine.
func matchesRecordedOutcome(analysis game.DraftAnalysis, following []game.HistoryEvent) bool {
	b := analysis.Actual
	if !b.RoundEnded {
		return len(following) > 0 && following[0].Kind == "draft" && following[0].Table.Round == analysis.Round && !following[0].Table.Finished
	}
	if len(following) < 2 || following[0].Kind != "scoring" {
		return false
	}
	scored := following[0].Table
	if scored.Finished || scored.Turn != 0 || scored.Round != analysis.Round || scored.LastRound == nil || scored.LastRound.Round != analysis.Round ||
		scored.LastRound.Players[0] != b.Awarded || scored.Players[0].Bonus != (game.Bonus{}) || scored.Players[0].Score != b.ScoreBefore+b.Awarded.Wall-b.Awarded.Penalty {
		return false
	}
	settled := following[1]
	if settled.Table.Finished != b.GameEnded || settled.Table.Players[0].Score != b.ScoreAfter || settled.Table.Players[0].Bonus != b.AwardedBonus {
		return false
	}
	if b.GameEnded {
		return len(following) == 2 && settled.Kind == "final" && settled.Table.Round == analysis.Round
	}
	return settled.Kind == "refill" && settled.Table.Round > 0 && settled.Table.Round-1 == analysis.Round
}

// An explanation pins the room and recording to the supplied match ID. Plain
// replay reads also support active matches, multiplayer, variants and gaps.
func readHistory(ctx context.Context, pool *pgxpool.Pool, key string, sessionHash []byte, explanationMatchID string, owner *VerifiedHistoryIdentity) (MatchHistory, error) {
	if len(sessionHash) == 0 {
		return MatchHistory{}, ErrNoSeat
	}
	// A concurrent draft or rematch must not change the event stream between
	// reading the authorized position and reading that match's events.
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return MatchHistory{}, err
	}
	defer tx.Rollback(ctx)
	s, err := readRoomFor(ctx, tx, key, sessionHash, owner)
	if err != nil {
		return MatchHistory{}, err
	}
	if s.room.YourSeat == 0 {
		return MatchHistory{}, ErrNoSeat
	}
	if s.state == nil {
		return MatchHistory{}, ErrNotStarted
	}
	if explanationMatchID != "" && (s.matchID() != explanationMatchID || s.room.YourSeat != 1 || !s.isBotGame() || s.room.Seats[1].BotLevel != game.BotBeginner ||
		s.hasListing || s.room.ClockRules != nil ||
		s.room.Variant != game.ClassicSize || s.state.Variant != game.ClassicSize || !s.state.Finished || s.state.TimedOutSeat != 0) {
		return MatchHistory{}, ErrExplanationUnavailable
	}
	history, err := readMatchHistory(ctx, tx, s)
	if err != nil {
		return MatchHistory{}, err
	}
	if explanationMatchID != "" {
		if !history.Complete || len(history.Events) < 2 || history.Events[0].Kind != "opening" {
			return MatchHistory{}, ErrExplanationUnavailable
		}
		last := history.Events[len(history.Events)-1]
		recorded := game.State{Table: last.Table}
		if last.Kind != "final" || !reflect.DeepEqual(recorded.PublicTable(), s.state.PublicTable()) {
			return MatchHistory{}, ErrExplanationUnavailable
		}
	}
	return history, tx.Commit(ctx)
}

func readMatchHistory(ctx context.Context, tx pgx.Tx, s roomSnapshot) (MatchHistory, error) {
	rows, err := tx.Query(ctx, `
		SELECT revision, events FROM room_history
		WHERE room_id = $1 AND revision > $2 AND revision <= $3 ORDER BY revision`,
		s.room.ID, s.rematchFromRevision, s.revision)
	if err != nil {
		return MatchHistory{}, err
	}
	defer rows.Close()
	history := MatchHistory{MatchID: s.matchID(), Revision: s.revision, Complete: true}
	var lastRevision int
	for rows.Next() {
		var batch []game.HistoryEvent
		if err := rows.Scan(&lastRevision, &batch); err != nil {
			return MatchHistory{}, err
		}
		for _, event := range batch {
			if event.Kind == "baseline" {
				history.Complete = false
			}
		}
		history.Events = append(history.Events, batch...)
	}
	if err := rows.Err(); err != nil {
		return MatchHistory{}, err
	}
	if lastRevision != s.revision {
		// An older writer may still be serving moves during deployment. A
		// read never invents the missed drafts or mutates the stored log.
		history.Complete = false
		history.Events = append(history.Events, game.HistoryEvent{Kind: "baseline", Table: s.state.PublicTable()})
	}
	return history, nil
}
