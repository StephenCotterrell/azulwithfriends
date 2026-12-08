package database_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func finishCoachMatch(t *testing.T, db *pgxpool.Pool, room database.Room, seat []byte) database.Room {
	t.Helper()
	for turn := 0; !room.Game.Finished; turn++ {
		if turn >= game.MaxFinalScoreTipEvents {
			t.Fatal("fixture did not finish")
		}
		state := game.State{Table: room.Game.Table}
		m, ok := state.BotMoveAtLevel(game.BotBeginner)
		if !ok {
			t.Fatal("fixture lost its human turn")
		}
		var err error
		room, err = database.PlayMove(t.Context(), db, room.ID, seat, room.Game.Revision, m)
		if err != nil {
			t.Fatal(err)
		}
	}
	return room
}

func TestPrivateCoachArchiveOwnershipAndRematch(t *testing.T) {
	ctx, db := t.Context(), testPool(t)
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	owner := database.VerifiedHistoryIdentity{Issuer: "https://fixture.invalid", Subject: "user_FixtureOwner"}
	other := database.VerifiedHistoryIdentity{Issuer: owner.Issuer, Subject: "user_Another"}
	host, stranger := historySession(t, db), historySession(t, db)
	const roomID = "ba42bb76-317b-4c07-96e8-6243d198eac5"
	room, _, err := database.CreatePrivateCoachGame(ctx, db, roomID, host, owner)
	if err != nil {
		t.Fatal(err)
	}
	matchID := room.Game.MatchID
	host.ExistingHash = host.NewHash
	retry, fresh, err := database.CreatePrivateCoachGame(ctx, db, roomID, host, owner)
	if err != nil || fresh || retry.Game.MatchID != matchID {
		t.Fatalf("private start retry: %+v, %t, %v", retry.Game, fresh, err)
	}
	for _, tc := range []struct {
		s database.RoomSession
		i database.VerifiedHistoryIdentity
	}{{host, other}, {stranger, owner}} {
		if _, _, err := database.CreatePrivateCoachGame(ctx, db, roomID, tc.s, tc.i); !errors.Is(err, database.ErrSoloStartConflict) {
			t.Fatalf("resumed a different owner's start: %v", err)
		}
	}
	notFound := func(i database.VerifiedHistoryIdentity, hash []byte, id string) {
		t.Helper()
		if _, err := database.GetPrivateCoachArchive(ctx, db, i, hash, id); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("unexpected private archive lookup result: %v", err)
		}
	}
	notFound(owner, host.HistoryHash, matchID) // still playing

	// The initial opening batch survives an undo even though its revision moves.
	room, err = database.PlayMove(ctx, db, roomID, host.NewHash, room.Game.Revision, room.Game.LegalMoves[0])
	if err != nil {
		t.Fatal(err)
	}
	room, err = database.UndoMove(ctx, db, roomID, host.NewHash, room.Game.Revision)
	if err != nil {
		t.Fatal(err)
	}
	room = finishCoachMatch(t, db, room, host.NewHash)
	history, err := database.GetPrivateCoachArchive(ctx, db, owner, host.HistoryHash, matchID)
	if err != nil || history.MatchID != matchID || !history.Complete {
		t.Fatalf("missing eligible finish: %v", err)
	}
	live, err := database.GetHistory(ctx, db, roomID, host.NewHash)
	if err != nil || !reflect.DeepEqual(live, history) {
		t.Fatalf("returned different archived events: %v", err)
	}
	guestResult, err := database.GetMyGameResults(ctx, db, host.HistoryHash, matchID)
	if err != nil || guestResult.PrivateCoachEligible {
		t.Fatalf("ordinary browser results exposed an eligibility hint: %v", err)
	}
	notFound(other, host.HistoryHash, matchID)
	notFound(database.VerifiedHistoryIdentity{Issuer: "https://other.invalid", Subject: owner.Subject}, host.HistoryHash, matchID)
	notFound(owner, nil, matchID)
	notFound(owner, stranger.HistoryHash, matchID)
	notFound(owner, host.NewHash, matchID) // gameplay cookie is not an archive credential

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE history_guests SET expires_at = now() - interval '1 minute' WHERE token_hash = $1", host.HistoryHash)
	notFound(owner, host.HistoryHash, matchID)
	exec("UPDATE history_guests SET expires_at = now() + interval '1 day' WHERE token_hash = $1", host.HistoryHash)
	exec("UPDATE my_game_guest_links SET seat = 2 WHERE match_id = $1", matchID)
	notFound(owner, host.HistoryHash, matchID)
	exec("UPDATE my_game_guest_links SET seat = 1 WHERE match_id = $1", matchID)
	if _, err := database.ClaimGuestHistory(ctx, db, owner, host.HistoryHash, 1); err != nil {
		t.Fatal(err)
	}
	accountResult, err := database.GetAccountMyGameResults(ctx, db, owner, matchID)
	if err != nil || !accountResult.PrivateCoachEligible {
		t.Fatalf("eligible account archive unavailable: %v", err)
	}
	for _, result := range []any{live, history, guestResult, accountResult} {
		wire, err := json.Marshal(result)
		if err != nil || bytes.Contains(wire, []byte("privateCoach")) || bytes.Contains(wire, []byte("PrivateCoach")) || bytes.Contains(wire, []byte(owner.Subject)) {
			t.Fatalf("private metadata appeared in a regular JSON representation: %v", err)
		}
	}
	exec("UPDATE my_game_account_links SET seat = 2 WHERE match_id = $1", matchID)
	notFound(owner, host.HistoryHash, matchID) // claimed cookie cannot revive the original link
	exec("UPDATE my_game_account_links SET seat = 1 WHERE match_id = $1", matchID)
	next, err := database.RematchGame(ctx, db, roomID, host.NewHash, room.Game.Revision, stranger.HistoryHash)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreatePrivateCoachGame(ctx, db, roomID, host, owner); !errors.Is(err, database.ErrSoloStartConflict) {
		t.Fatalf("late create retry resumed a rematch: %v", err)
	}
	next = finishCoachMatch(t, db, next, host.NewHash)
	notFound(owner, stranger.HistoryHash, next.Game.MatchID)
	// Even copying the old marker to a separately owned rematch cannot rebind it.
	exec(`UPDATE my_games SET replay = jsonb_set(replay, '{privateCoachOwnerV1}',
		 (SELECT replay->'privateCoachOwnerV1' FROM my_games WHERE match_id = $1))
		 WHERE match_id = $2`, matchID, next.Game.MatchID)
	notFound(owner, stranger.HistoryHash, next.Game.MatchID)
	if err := database.CloseBotGame(ctx, db, roomID, host.NewHash); err != nil {
		t.Fatal(err)
	}
	old, err := database.GetPrivateCoachArchive(ctx, db, owner, nil, matchID)
	if err != nil || !reflect.DeepEqual(old, history) {
		t.Fatalf("owner's original account archive changed after closure: %v", err)
	}
}

func TestPrivateCoachCannotUpgradePublicGame(t *testing.T) {
	ctx, db := t.Context(), testPool(t)
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	host := historySession(t, db)
	const roomID = "8b6c5e3d-241f-4a92-9a14-a8f364ca90db"
	room, _, err := database.CreateSoloGame(ctx, db, roomID, game.BotBeginner, host, game.ClassicSize, database.UndoOnce)
	if err != nil {
		t.Fatal(err)
	}
	host.ExistingHash = host.NewHash
	i := database.VerifiedHistoryIdentity{Issuer: "https://fixture.invalid", Subject: "user_FixtureOwner"}
	if _, _, err := database.CreatePrivateCoachGame(ctx, db, roomID, host, i); !errors.Is(err, database.ErrSoloStartConflict) {
		t.Fatalf("public game was upgraded by retry: %v", err)
	}
	room = finishCoachMatch(t, db, room, host.NewHash)
	if _, err := database.GetPrivateCoachArchive(ctx, db, i, host.HistoryHash, room.Game.MatchID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("public archive became eligible: %v", err)
	}
}

func TestPrivateCoachArchiveRejectsUnverifiedFrames(t *testing.T) {
	ctx, db := t.Context(), testPool(t)
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	host := historySession(t, db)
	owner := database.VerifiedHistoryIdentity{Issuer: "https://fixture.invalid", Subject: "user_FixtureOwner"}
	room, _, err := database.CreatePrivateCoachGame(ctx, db, "2dada0c7-1e27-4937-b268-eef7543b1775", host, owner)
	if err != nil {
		t.Fatal(err)
	}
	room = finishCoachMatch(t, db, room, host.NewHash)
	matchID := room.Game.MatchID
	var original string
	if err := db.QueryRow(ctx, "SELECT replay FROM my_games WHERE match_id = $1", matchID).Scan(&original); err != nil {
		t.Fatal(err)
	}
	// Each variant models damage to one field of the same seated archive.
	for _, tc := range []struct{ name, changed string }{
		{"legacy", "$2::jsonb - 'privateCoachOwnerV1'"},
		{"other match", "jsonb_set($2::jsonb, '{matchId}', '\"another:1\"')"},
		{"incomplete", "jsonb_set($2::jsonb, '{complete}', 'false')"},
		{"wrong frame variant", "jsonb_set($2::jsonb, '{events,-1,table,variant}', '4')"},
		{"timeout", "jsonb_set($2::jsonb, '{events,-1,table,timedOutSeat}', '1')"},
		{"active", "jsonb_set($2::jsonb, '{events,-1,table,finished}', 'false')"},
		{"invalid tile", "jsonb_set($2::jsonb, '{events,0,table,factories,0,0}', '\"unknown\"')"},
		{"wrong events type", "jsonb_set($2::jsonb, '{events}', '{}')"},
		{"too many frames", `jsonb_set($2::jsonb, '{events}',
		 (($2::jsonb->'events') - -1) || (SELECT jsonb_agg('{}'::jsonb) FROM generate_series(1, 256))
		 || jsonb_build_array($2::jsonb #> '{events,-1}'))`},
		{"too many bytes", "$2::jsonb || jsonb_build_object('padding', repeat('x', 8*1024*1024))"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Exec(ctx, "UPDATE my_games SET replay = "+tc.changed+" WHERE match_id = $1", matchID, original); err != nil {
				t.Fatal(err)
			}
			if _, err := database.GetPrivateCoachArchive(ctx, db, owner, host.HistoryHash, matchID); !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("unsafe archive lookup returned %v", err)
			}
		})
	}
}

func TestPrivateCoachRechecksRoomSettingsAtFinish(t *testing.T) {
	ctx, db := t.Context(), testPool(t)
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, id, change string }{
		{"listing", "83582cfd-e38b-4c61-967b-d26d59c05619", "UPDATE rooms SET listed_at = now() WHERE id = $1"},
		{"wrong difficulty", "fb7934e3-b6ba-462a-93ac-254d156c0b40", "UPDATE room_seats SET bot_level = 'competitive' WHERE room_id = $1 AND number = 2"},
		{"clock", "099348de-6920-427b-862d-7b7af75ea245", `UPDATE rooms SET clock_initial_minutes = 10,
			clock_increment_seconds = 0, clock_deadline = statement_timestamp() - interval '1 minute',
			clock_remaining_ms = ARRAY[600000,600000], clock_revision = game_revision WHERE id = $1`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := historySession(t, db)
			owner := database.VerifiedHistoryIdentity{Issuer: "https://fixture.invalid", Subject: "user_FixtureOwner"}
			room, _, err := database.CreatePrivateCoachGame(ctx, db, tc.id, host, owner)
			if err != nil {
				t.Fatal(err)
			}
			seedMyGamesFinalDraft(t, db, room, 0, false)
			if _, err := db.Exec(ctx, tc.change, room.ID); err != nil {
				t.Fatal(err)
			}
			if tc.name == "clock" {
				if count, err := database.ExpireDueClocks(ctx, db, 1); err != nil || count != 1 {
					t.Fatalf("clock worker did not finish the game: %d, %v", count, err)
				}
			} else {
				room, err = database.PlayMove(ctx, db, room.ID, host.NewHash, room.Game.Revision, myGamesFinalDraft)
				if err != nil || !room.Game.Finished {
					t.Fatalf("fixture did not archive a completed game: %v", err)
				}
			}
			var marked bool
			if err := db.QueryRow(ctx, "SELECT replay ? 'privateCoachOwnerV1' FROM my_games WHERE match_id = $1", room.Game.MatchID).Scan(&marked); err != nil || marked {
				t.Fatalf("ineligible result was marked: %t, %v", marked, err)
			}
		})
	}
}
