package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The proof identifies one verified account and one match. It supplies
// provenance, never authorization on its own. Public history types omit it.
func privateCoachProof(matchID string, identity VerifiedHistoryIdentity) string {
	sum := sha256.Sum256([]byte("azul.final-score-tip.v1\x00" + matchID + "\x00" + identity.Issuer + "\x00" + identity.Subject))
	return hex.EncodeToString(sum[:])
}

// An undo can move an opening batch to a higher revision while retaining its
// original JSON. A rematch removes it and begins a fresh, unmarked recording.
func openingCoachProof(ctx context.Context, tx pgx.Tx, roomID string, firstRevision int) (string, error) {
	var proof string
	err := tx.QueryRow(ctx, `
		SELECT COALESCE((SELECT CASE WHEN events #>> '{0,kind}' = 'opening'
			THEN events #>> '{0,privateCoachOwnerV1}' END
			FROM room_history WHERE room_id = $1 AND revision >= $2
			ORDER BY revision LIMIT 1), '')`, roomID, firstRevision).Scan(&proof)
	return proof, err
}

const maxCoachArchiveBytes = 8 << 20

// $2 is the match-bound owner proof, $3 the maximum number of frames and $4
// the byte limit. Apply both limits before returning any JSON to Go.
const eligibleCoachArchive = `
	m.replay->>'privateCoachOwnerV1' = $2 AND m.replay->>'matchId' = m.match_id
	AND m.board_size = 5 AND m.bot_level = 'beginner' AND m.replay->'complete' = 'true'::jsonb
	AND m.replay #>> '{events,0,kind}' = 'opening' AND m.replay #>> '{events,-1,kind}' = 'final'
	AND m.replay #> '{events,0,table,variant}' = '5'::jsonb AND m.replay #> '{events,-1,table,variant}' = '5'::jsonb
	AND m.replay #> '{events,-1,table,finished}' = 'true'::jsonb
	AND COALESCE(m.replay #> '{events,-1,table,timedOutSeat}', '0'::jsonb) = '0'::jsonb
	AND CASE WHEN jsonb_typeof(m.replay->'events') = 'array'
		THEN jsonb_array_length(m.replay->'events') BETWEEN 4 AND $3 ELSE false END
	AND octet_length(m.replay::text) <= $4`

// GetPrivateCoachArchive resolves both results entry points from one immutable
// archive. A verified starter also needs an exact seat-one account link or a
// currently valid, unclaimed history cookie belonging to that archived seat.
func GetPrivateCoachArchive(ctx context.Context, pool *pgxpool.Pool, identity VerifiedHistoryIdentity, historyHash []byte, matchID string) (MatchHistory, error) {
	if !identity.present() || matchID == "" {
		return MatchHistory{}, pgx.ErrNoRows
	}
	var raw []byte
	err := pool.QueryRow(ctx, `SELECT m.replay - 'privateCoachOwnerV1' FROM my_games m
		WHERE m.match_id = $1 AND `+eligibleCoachArchive+` AND (
			EXISTS (SELECT 1 FROM history_accounts a
				JOIN my_game_account_links link ON link.account_id = a.id
				WHERE a.issuer = $5 AND a.subject = $6 AND link.match_id = m.match_id AND link.seat = 1)
			OR EXISTS (SELECT 1 FROM history_guests g
				JOIN my_game_guest_links link ON link.guest_id = g.id
				WHERE g.token_hash = $7 AND g.claimed_at IS NULL AND g.expires_at > statement_timestamp()
				AND link.match_id = m.match_id AND link.seat = 1))`,
		matchID, privateCoachProof(matchID, identity), game.MaxFinalScoreTipEvents, maxCoachArchiveBytes,
		identity.Issuer, identity.Subject, historyHash).Scan(&raw)
	if err != nil {
		return MatchHistory{}, err
	}
	var history MatchHistory
	if json.Unmarshal(raw, &history) != nil || history.Revision < 1 {
		return MatchHistory{}, pgx.ErrNoRows
	}
	return history, nil
}
