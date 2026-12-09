package database_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/jackc/pgx/v5"
)

func TestMyGamesUpgradeWithColumnScopedSeatWriter(t *testing.T) {
	ctx := t.Context()
	dsn := dbtest.IsolatedDSN(t)
	owner, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	var canSwitchRoles bool
	var schema string
	err = owner.QueryRow(ctx, `SELECT rolsuper, current_schema() FROM pg_roles WHERE rolname = current_user`).Scan(&canSwitchRoles, &schema)
	if err != nil {
		t.Fatal(err)
	}
	if !canSwitchRoles {
		t.Skip("set TEST_DATABASE_URL to a disposable superuser to exercise distinct PostgreSQL roles")
	}

	// Recreate the schema and the column grants the previous app could use.
	legacy, err := filepath.Glob("migrations/0[01][0-9]_*.sql")
	if err != nil || len(legacy) < 14 {
		t.Fatalf("locate migrations 001–014: %v", err)
	}
	for _, path := range legacy[:14] {
		sql, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := owner.Exec(ctx, string(sql), pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatalf("apply %s: %v", path, err)
		}
	}
	appRole := schema + "_app"
	role := pgx.Identifier{appRole}.Sanitize()
	if _, err := owner.Exec(ctx, "CREATE ROLE "+role); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := owner.Exec(cleanup, "DROP OWNED BY "+role+"; DROP ROLE "+role, pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Error(err)
		}
	})
	grants := `CREATE TABLE schema_migrations(version integer PRIMARY KEY);
		INSERT INTO schema_migrations SELECT generate_series(1, 14);
		GRANT USAGE ON SCHEMA ` + pgx.Identifier{schema}.Sanitize() + ` TO ` + role + `;
		GRANT SELECT, INSERT, UPDATE ON players, sessions, rooms, room_rematches, room_history, turn_subscriptions TO ` + role + `;
		GRANT SELECT (room_id, number, player_id, is_bot, bot_level),
		      INSERT (room_id, number, player_id, is_bot, bot_level) ON room_seats TO ` + role
	if _, err := owner.Exec(ctx, grants, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}

	appURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	params := appURL.Query()
	params.Set("role", appRole)
	appURL.RawQuery = params.Encode()
	app, err := database.Open(ctx, appURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	if err := database.CheckSchema(ctx, app); err != nil {
		t.Fatalf("start as migrated application role: %v", err)
	}
	for _, table := range []string{"practice_question_attempts", "practice_question_completions"} {
		var appendOnly bool
		err := app.QueryRow(ctx, `SELECT has_table_privilege($1, 'SELECT') AND has_table_privilege($1, 'INSERT')
			AND NOT has_table_privilege($1, 'UPDATE,DELETE,TRUNCATE')`, table).Scan(&appendOnly)
		if err != nil || !appendOnly {
			t.Fatalf("expected append-only practice question access on %s: %v", table, err)
		}
	}
	session := guestSession()
	room, _, err := database.CreateRoom(ctx, app, session, database.RoomOptions{Variant: 5})
	if err != nil {
		t.Fatalf("create a waiting room as the application role: %v", err)
	}
	recent, err := database.ListRecentRooms(ctx, app, session.NewHash)
	if err != nil || len(recent) != 1 || recent[0].Slug != room.Slug {
		t.Fatalf("list recent rooms as the application role: %+v, %v", recent, err)
	}
	var tableInsert bool
	if err := app.QueryRow(ctx, `SELECT has_table_privilege('room_seats', 'INSERT')`).Scan(&tableInsert); err != nil || tableInsert {
		t.Fatalf("table-level seat INSERT = %v, %v; want no table-wide grant", tableInsert, err)
	}
	if _, err := owner.Exec(ctx, "REVOKE INSERT (history_guest_id) ON room_seats FROM "+role); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchema(ctx, app); err == nil || !strings.Contains(err.Error(), "INSERT room_seats.history_guest_id") {
		t.Fatalf("missing seat grant startup error = %v", err)
	}
}
