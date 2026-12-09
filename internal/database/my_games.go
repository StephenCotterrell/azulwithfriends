package database

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type MyGame struct {
	MatchID         string        `json:"matchId"`
	CompletedAt     time.Time     `json:"completedAt"`
	OpponentName    string        `json:"opponentName"`
	OpponentType    string        `json:"opponentType"`
	BotLevel        game.BotLevel `json:"botLevel,omitempty"`
	BoardSize       int           `json:"boardSize"`
	Result          string        `json:"result"`
	ReplayAvailable bool          `json:"replayAvailable"`
}

type MyGameReplay struct {
	History MatchHistory `json:"history"`
	Names   [2]string    `json:"names"`
}

// MyGameResults is an owner-scoped archived outcome. Older records can have no replay.
type MyGameResults struct {
	CompletedAt          time.Time     `json:"completedAt"`
	Names                [2]string     `json:"names"`
	YourSeat             int           `json:"yourSeat"`
	Winner               int           `json:"winner"`
	BotLevel             game.BotLevel `json:"botLevel,omitempty"`
	History              *MatchHistory `json:"history,omitempty"`
	PrivateCoachEligible bool          `json:"-"`
}

func GetMyGameResults(ctx context.Context, pool *pgxpool.Pool, tokenHash []byte, matchID string) (MyGameResults, error) {
	if len(tokenHash) == 0 {
		return MyGameResults{}, pgx.ErrNoRows
	}
	return getMyGameResults(ctx, pool, guestMyGames+" AND m.match_id = $2", tokenHash, matchID)
}

func getMyGameResults(ctx context.Context, pool *pgxpool.Pool, ownedMatchQuery string, args ...any) (MyGameResults, error) {
	var result MyGameResults
	err := pool.QueryRow(ctx, `SELECT m.completed_at, m.names, link.seat, m.winner, COALESCE(m.bot_level, ''), m.replay`+ownedMatchQuery, args...).
		Scan(&result.CompletedAt, &result.Names, &result.YourSeat, &result.Winner, &result.BotLevel, &result.History)
	return result, err
}

// EnsureHistoryGuest registers a newly generated credential. An existing hash
// retains its original expiry and cannot be restored once expired or claimed.
func EnsureHistoryGuest(ctx context.Context, db rowQuerier, tokenHash []byte, expiresAt time.Time) (string, error) {
	var id string
	err := db.QueryRow(ctx, `
		INSERT INTO history_guests (token_hash, expires_at)
		VALUES ($1, $2) ON CONFLICT (token_hash) DO NOTHING RETURNING id::text`, tokenHash, expiresAt).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return FindHistoryGuest(ctx, db, tokenHash)
	}
	return id, err
}

func FindHistoryGuest(ctx context.Context, db rowQuerier, tokenHash []byte) (string, error) {
	var id string
	err := db.QueryRow(ctx, `
		SELECT id::text FROM history_guests
		WHERE token_hash = $1 AND claimed_at IS NULL AND expires_at > statement_timestamp()
		FOR SHARE`, tokenHash).Scan(&id)
	return id, err
}

const guestMyGames = `
	FROM history_guests g JOIN my_game_guest_links link ON link.guest_id = g.id
	JOIN my_games m ON m.match_id = link.match_id
	WHERE g.token_hash = $1 AND g.claimed_at IS NULL AND g.expires_at > statement_timestamp()`

func ListMyGames(ctx context.Context, pool *pgxpool.Pool, tokenHash []byte) ([]MyGame, error) {
	if len(tokenHash) == 0 {
		return []MyGame{}, nil
	}
	return listMyGames(ctx, pool, guestMyGames, tokenHash)
}

func listMyGames(ctx context.Context, pool *pgxpool.Pool, ownershipQuery string, args ...any) ([]MyGame, error) {
	rows, err := pool.Query(ctx, `
		SELECT m.match_id, m.completed_at, m.names[3 - link.seat],
		       CASE WHEN m.bot_level IS NULL THEN 'human' ELSE 'bot' END,
		       COALESCE(m.bot_level, ''), m.board_size,
		       CASE WHEN m.winner = 0 THEN 'tie' WHEN m.winner = link.seat THEN 'win' ELSE 'loss' END,
		       m.replay IS NOT NULL`+ownershipQuery+`
		ORDER BY m.completed_at DESC, m.match_id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := []MyGame{}
	for rows.Next() {
		var match MyGame
		if err := rows.Scan(&match.MatchID, &match.CompletedAt, &match.OpponentName, &match.OpponentType,
			&match.BotLevel, &match.BoardSize, &match.Result, &match.ReplayAvailable); err != nil {
			return nil, err
		}
		matches = append(matches, match)
	}
	return matches, rows.Err()
}

func GetMyGameReplay(ctx context.Context, pool *pgxpool.Pool, tokenHash []byte, matchID string) (MyGameReplay, error) {
	if len(tokenHash) == 0 {
		return MyGameReplay{}, pgx.ErrNoRows
	}
	var replay MyGameReplay
	err := pool.QueryRow(ctx, `SELECT m.replay, m.names`+guestMyGames+`
		AND m.match_id = $2 AND m.replay IS NOT NULL`, tokenHash, matchID).
		Scan(&replay.History, &replay.Names)
	return replay, err
}

// Archive the result and its replay in the live game's transaction. Read the
// seats from storage because a clock worker can finish games without a browser.
func (s roomSnapshot) saveCompletedMatch(ctx context.Context, tx pgx.Tx) error {
	firstRevision := s.rematchFromRevision + 1
	owners, err := matchHistoryOwners(ctx, tx, s.room.ID, firstRevision)
	if err != nil || s.practiceAccountID == "" && len(owners) == 0 {
		return err
	}
	var variant int
	var privateUntimed bool
	var firstName, secondName string
	var botLevel game.BotLevel
	err = tx.QueryRow(ctx, `
		SELECT r.variant, r.listed_at IS NULL AND r.clock_initial_minutes IS NULL AND NOT first.is_bot,
		       COALESCE(p1.display_name, ''), COALESCE(p2.display_name, ''),
		       CASE WHEN second.is_bot THEN COALESCE(second.bot_level, $2) ELSE '' END
		FROM rooms r JOIN room_seats first ON first.room_id = r.id AND first.number = 1
		JOIN room_seats second ON second.room_id = r.id AND second.number = 2
		LEFT JOIN players p1 ON p1.id = first.player_id
		LEFT JOIN players p2 ON p2.id = second.player_id
		WHERE r.id = $1`, s.room.ID, game.BotCompetitive).Scan(&variant, &privateUntimed, &firstName, &secondName, &botLevel)
	if err != nil {
		return err
	}
	names := []string{seatLabel(1, firstName, "").DisplayName, seatLabel(2, secondName, botLevel).DisplayName}
	history, err := readMatchHistory(ctx, tx, s)
	if err != nil {
		return err
	}
	stored := struct {
		MatchHistory
		CoachOwner string `json:"privateCoachOwnerV1,omitempty"`
	}{MatchHistory: history}
	if privateUntimed && variant == game.ClassicSize && botLevel == game.BotBeginner &&
		s.state.Variant == game.ClassicSize && s.state.Finished && s.state.TimedOutSeat == 0 && history.Complete &&
		len(history.Events) >= 4 && len(history.Events) <= game.MaxFinalScoreTipEvents &&
		history.Events[0].Kind == "opening" && history.Events[len(history.Events)-1].Kind == "final" {
		stored.CoachOwner, err = openingCoachProof(ctx, tx, s.room.ID, firstRevision)
		if err != nil {
			return err
		}
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	winner := 0
	if len(s.state.Winners) == 1 {
		winner = s.state.Winners[0]
	}
	matchID := s.matchID()
	inserted, err := tx.Exec(ctx, `
		INSERT INTO my_games (match_id, room_id, board_size, bot_level, names, winner, replay)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, $7::jsonb)
		ON CONFLICT (match_id) DO NOTHING`, matchID, s.room.ID, variant, botLevel, names, winner, string(encoded))
	if err != nil || inserted.RowsAffected() == 0 {
		return err
	}
	if s.practiceAccountID != "" {
		_, err := tx.Exec(ctx, `INSERT INTO my_game_account_links (account_id, match_id, seat) VALUES ($1, $2, 1)`, s.practiceAccountID, matchID)
		return err
	}
	for _, owner := range owners {
		if owner.accountID != "" {
			if _, err := tx.Exec(ctx, `
				WITH completed_reservation AS (
					DELETE FROM history_claim_pending_matches
					WHERE room_id = $4 AND first_revision = $5 AND seat = $3 AND guest_id = $6
					RETURNING seat
				)
				INSERT INTO my_game_account_links (account_id, match_id, seat)
				SELECT $1, $2, seat FROM completed_reservation
				ON CONFLICT (account_id, match_id) DO NOTHING`, owner.accountID, matchID, owner.seat,
				s.room.ID, firstRevision, owner.guestID); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO my_game_guest_links (guest_id, match_id, seat) VALUES ($1, $2, $3)
			ON CONFLICT (guest_id, match_id) DO NOTHING`, owner.guestID, matchID, owner.seat); err != nil {
			return err
		}
	}
	return nil
}

type matchHistoryOwner struct {
	guestID   string
	seat      int
	claimed   bool
	unexpired bool
	accountID string
}

func lockMatchHistoryGuests(ctx context.Context, tx pgx.Tx, roomID string) ([]matchHistoryOwner, error) {
	rows, err := tx.Query(ctx, `
		SELECT g.id::text, seat.number, g.claimed_at IS NOT NULL, g.expires_at > statement_timestamp()
		FROM room_seats seat
		JOIN history_guests g ON g.id = seat.history_guest_id
		WHERE seat.room_id = $1
		ORDER BY g.id, seat.number FOR SHARE OF g`, roomID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (matchHistoryOwner, error) {
		var owner matchHistoryOwner
		err := row.Scan(&owner.guestID, &owner.seat, &owner.claimed, &owner.unexpired)
		return owner, err
	})
}

func matchHistoryOwners(ctx context.Context, tx pgx.Tx, roomID string, firstRevision int) ([]matchHistoryOwner, error) {
	locked, err := lockMatchHistoryGuests(ctx, tx, roomID)
	if err != nil {
		return nil, err
	}
	owners := locked[:0]
	for _, owner := range locked {
		if owner.claimed {
			// A claim we just waited on may have inserted the receipt after the
			// lock query's snapshot. Resolve the reservation in a fresh statement.
			err := tx.QueryRow(ctx, `
				SELECT claim.account_id::text FROM history_claim_pending_matches pending
				JOIN history_guest_claims claim ON claim.guest_id = pending.guest_id
				WHERE pending.room_id = $1 AND pending.first_revision = $2 AND pending.seat = $3 AND pending.guest_id = $4`,
				roomID, firstRevision, owner.seat, owner.guestID).Scan(&owner.accountID)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
		} else if !owner.unexpired {
			continue
		}
		owners = append(owners, owner)
	}
	return owners, nil
}
