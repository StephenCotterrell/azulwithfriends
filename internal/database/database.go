package database

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_guest_sessions.sql
var guestSessionMigration string

//go:embed migrations/002_rooms.sql
var roomMigration string

//go:embed migrations/003_games.sql
var gameMigration string

//go:embed migrations/004_lobby.sql
var lobbyMigration string

//go:embed migrations/005_bot_seats.sql
var botSeatMigration string

//go:embed migrations/006_player_rooms_index.sql
var playerRoomsIndexMigration string

//go:embed migrations/007_bot_level.sql
var botLevelMigration string

//go:embed migrations/008_bot_rematch.sql
var botRematchMigration string

//go:embed migrations/009_match_history.sql
var matchHistoryMigration string

//go:embed migrations/010_human_rematch.sql
var humanRematchMigration string

//go:embed migrations/011_room_variant.sql
var roomVariantMigration string

//go:embed migrations/012_turn_alerts.sql
var turnAlertMigration string

//go:embed migrations/013_bot_undo.sql
var botUndoMigration string

//go:embed migrations/014_chess_clock.sql
var chessClockMigration string

//go:embed migrations/015_my_games.sql
var myGamesMigration string

//go:embed migrations/016_my_games_account_claim.sql
var myGamesAccountClaimMigration string

//go:embed migrations/017_my_games_account_access.sql
var myGamesAccountAccessMigration string

//go:embed migrations/018_my_games_pending_claims.sql
var myGamesPendingClaimsMigration string

//go:embed migrations/019_my_games_seat_access.sql
var myGamesSeatAccessMigration string

//go:embed migrations/020_practice_question_attempts.sql
var practiceQuestionAttemptsMigration string

func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection settings")
	}
	config.MaxConns = 5
	config.MinConns = 0
	config.MaxConnIdleTime = 2 * time.Minute
	config.ConnConfig.ConnectTimeout = 8 * time.Second
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	return pgxpool.NewWithConfig(ctx, config)
}

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(rollback)
	}()

	// A queued ALTER can block new game requests behind it. Give lock
	// acquisition a short wait and cap time spent holding locks across versions.
	migrationCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if _, err := tx.Exec(migrationCtx, `SELECT set_config('lock_timeout', '2s', true),
		set_config('statement_timeout', '8s', true)`); err != nil {
		return err
	}

	// The transaction lock also covers the first creation of the version table.
	if _, err := tx.Exec(migrationCtx, "SELECT pg_advisory_xact_lock(hashtext('azulwithfriends.migrate'))"); err != nil {
		return err
	}
	if _, err := tx.Exec(migrationCtx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version integer PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return err
	}
	for _, migration := range []struct {
		version int
		sql     string
	}{
		{1, guestSessionMigration},
		{2, roomMigration},
		{3, gameMigration},
		{4, lobbyMigration},
		{5, botSeatMigration},
		{6, playerRoomsIndexMigration},
		{7, botLevelMigration},
		{8, botRematchMigration},
		{9, matchHistoryMigration},
		{10, humanRematchMigration},
		{11, roomVariantMigration},
		{12, turnAlertMigration},
		{13, botUndoMigration},
		{14, chessClockMigration},
		{15, myGamesMigration},
		{16, myGamesAccountClaimMigration},
		{17, myGamesAccountAccessMigration},
		{18, myGamesPendingClaimsMigration},
		{19, myGamesSeatAccessMigration},
		{20, practiceQuestionAttemptsMigration},
	} {
		var applied bool
		if err := tx.QueryRow(migrationCtx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)", migration.version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		if _, err := tx.Exec(migrationCtx, migration.sql, pgx.QueryExecModeSimpleProtocol); err != nil {
			return fmt.Errorf("apply migration %03d: %w", migration.version, err)
		}
		if _, err := tx.Exec(migrationCtx, "INSERT INTO schema_migrations(version) VALUES ($1)", migration.version); err != nil {
			return err
		}
	}
	return tx.Commit(migrationCtx)
}

func CheckSchema(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `
		SELECT p.id, p.display_name, s.token_hash, s.expires_at, r.id, r.game_revision, r.game_state, r.rematch_from_revision,
		       r.clock_initial_minutes, r.clock_increment_seconds, r.clock_remaining_ms, r.clock_deadline, r.clock_revision,
		       r.slug, r.listed_at, r.variant, r.bot_undo_mode, r.bot_undo_state, seat.number, seat.is_bot, seat.bot_level, h.revision, h.events,
		       proposal.attempt, proposal.offered_by, proposal.status, proposal.new_room_id, proposal.offered_history_guest_id, proposal.offered_history_attempt
		FROM players p JOIN sessions s ON s.player_id = p.id
		JOIN room_seats seat ON seat.player_id = p.id JOIN rooms r ON r.id = seat.room_id
		LEFT JOIN turn_subscriptions sub ON sub.session_hash = s.token_hash
		LEFT JOIN room_history h ON h.room_id = r.id
		LEFT JOIN room_rematches proposal ON proposal.room_id = r.id
		LEFT JOIN history_guests guest ON guest.id = seat.history_guest_id
		LEFT JOIN my_game_guest_links guest_game ON guest_game.guest_id = guest.id
		LEFT JOIN my_games played ON played.match_id = guest_game.match_id
		LEFT JOIN history_claim_pending_matches pending ON pending.room_id = r.id AND pending.seat = seat.number
		LIMIT 0`)
	if err != nil {
		return err
	}
	return checkMyGamesPrivileges(ctx, pool)
}

func checkMyGamesPrivileges(ctx context.Context, pool *pgxpool.Pool) error {
	var missing []string
	// These permissions are needed by history, rematches and room closure,
	// including when sign-in is disabled but claimed games remain in play.
	err := pool.QueryRow(ctx, `
		WITH required (operation, granted) AS (VALUES
			('INSERT room_seats.history_guest_id', has_column_privilege('room_seats', 'history_guest_id', 'INSERT')),
			('UPDATE room_seats.history_guest_id', has_column_privilege('room_seats', 'history_guest_id', 'UPDATE')),
			('INSERT room_rematches.offered_history_guest_id', has_column_privilege('room_rematches', 'offered_history_guest_id', 'INSERT')),
			('UPDATE room_rematches.offered_history_guest_id', has_column_privilege('room_rematches', 'offered_history_guest_id', 'UPDATE')),
			('INSERT room_rematches.offered_history_attempt', has_column_privilege('room_rematches', 'offered_history_attempt', 'INSERT')),
			('UPDATE room_rematches.offered_history_attempt', has_column_privilege('room_rematches', 'offered_history_attempt', 'UPDATE')),
			('INSERT history_guests', has_table_privilege('history_guests', 'INSERT')),
			('UPDATE history_guests.claimed_at', has_column_privilege('history_guests', 'claimed_at', 'UPDATE')),
			('INSERT my_games', has_table_privilege('my_games', 'INSERT')),
			('INSERT my_game_guest_links', has_table_privilege('my_game_guest_links', 'INSERT')),
			('SELECT history_accounts', has_table_privilege('history_accounts', 'SELECT')),
			('INSERT history_accounts', has_table_privilege('history_accounts', 'INSERT')),
			('UPDATE history_accounts.subject', has_column_privilege('history_accounts', 'subject', 'UPDATE')),
			('SELECT my_game_account_links', has_table_privilege('my_game_account_links', 'SELECT')),
			('INSERT my_game_account_links', has_table_privilege('my_game_account_links', 'INSERT')),
			('SELECT history_guest_claims', has_table_privilege('history_guest_claims', 'SELECT')),
			('INSERT history_guest_claims', has_table_privilege('history_guest_claims', 'INSERT')),
			('INSERT history_claim_pending_matches', has_table_privilege('history_claim_pending_matches', 'INSERT')),
			('DELETE history_claim_pending_matches', has_table_privilege('history_claim_pending_matches', 'DELETE'))
		)
		SELECT COALESCE(array_agg(operation ORDER BY operation), ARRAY[]::text[])
		FROM required WHERE NOT granted`).Scan(&missing)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return fmt.Errorf("My Games application role needs %s", strings.Join(missing, ", "))
	}
	return nil
}

type Player struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// Both the standalone guest flow and the room transaction share these queries.
type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func FindPlayer(ctx context.Context, db rowQuerier, hash []byte) (Player, error) {
	var player Player
	err := db.QueryRow(ctx, `
		SELECT p.id::text, p.display_name
		FROM sessions s JOIN players p ON p.id = s.player_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, hash).Scan(&player.ID, &player.DisplayName)
	return player, err
}

func RenamePlayer(ctx context.Context, pool *pgxpool.Pool, hash []byte, name string) (Player, error) {
	var player Player
	err := pool.QueryRow(ctx, `
		UPDATE players p SET display_name = $2
		FROM sessions s
		WHERE s.player_id = p.id AND s.token_hash = $1 AND s.expires_at > now()
		RETURNING p.id::text, p.display_name`, hash, name).Scan(&player.ID, &player.DisplayName)
	return player, err
}

func CreatePlayer(ctx context.Context, db rowQuerier, hash []byte, name string, expires time.Time) (Player, error) {
	player := Player{DisplayName: name}
	// Both inserts commit atomically, in one round trip to the database.
	err := db.QueryRow(ctx, `
		WITH new_player AS (
			INSERT INTO players(display_name) VALUES ($1) RETURNING id
		)
		INSERT INTO sessions(token_hash, player_id, expires_at)
		SELECT $2, id, $3 FROM new_player
		RETURNING player_id::text`, name, hash, expires).Scan(&player.ID)
	return player, err
}
