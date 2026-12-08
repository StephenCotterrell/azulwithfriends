package database

import (
	"context"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5/pgxpool"
)

const accountMyGames = `
	FROM history_accounts a JOIN my_game_account_links link ON link.account_id = a.id
	JOIN my_games m ON m.match_id = link.match_id
	WHERE a.issuer = $1 AND a.subject = $2`

// ListAccountMyGames reads the history linked to a verified account. An
// account that has never imported any history does not need a database record.
func ListAccountMyGames(ctx context.Context, pool *pgxpool.Pool, identity VerifiedHistoryIdentity) ([]MyGame, error) {
	if !identity.present() {
		return nil, ErrHistoryIdentity
	}
	return listMyGames(ctx, pool, accountMyGames, identity.Issuer, identity.Subject)
}

func GetAccountMyGameResults(ctx context.Context, pool *pgxpool.Pool, identity VerifiedHistoryIdentity, matchID string) (MyGameResults, error) {
	if !identity.present() {
		return MyGameResults{}, ErrHistoryIdentity
	}
	var result MyGameResults
	err := pool.QueryRow(ctx, `SELECT m.completed_at, m.names, link.seat, m.winner, COALESCE(m.bot_level, ''), m.replay,
		CASE WHEN link.seat = 1 AND m.replay ? 'privateCoachOwnerV1'
		     THEN COALESCE((`+eligibleCoachArchive+`), false) ELSE false END
		FROM history_accounts a JOIN my_game_account_links link ON link.account_id = a.id
		JOIN my_games m ON m.match_id = link.match_id
		WHERE m.match_id = $1 AND a.issuer = $5 AND a.subject = $6`,
		matchID, privateCoachProof(matchID, identity), game.MaxFinalScoreTipEvents, maxCoachArchiveBytes,
		identity.Issuer, identity.Subject).
		Scan(&result.CompletedAt, &result.Names, &result.YourSeat, &result.Winner, &result.BotLevel, &result.History, &result.PrivateCoachEligible)
	return result, err
}

func GetAccountMyGameReplay(ctx context.Context, pool *pgxpool.Pool, identity VerifiedHistoryIdentity, matchID string) (MyGameReplay, error) {
	if !identity.present() {
		return MyGameReplay{}, ErrHistoryIdentity
	}
	var replay MyGameReplay
	err := pool.QueryRow(ctx, `SELECT m.replay, m.names`+accountMyGames+`
		AND m.match_id = $3 AND m.replay IS NOT NULL`, identity.Issuer, identity.Subject, matchID).
		Scan(&replay.History, &replay.Names)
	return replay, err
}
