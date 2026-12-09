package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNoSeat             = errors.New("Join this room to play.")
	ErrStartRequiresHost  = errors.New("Only the room host can start the game.")
	ErrNeedPlayers        = errors.New("Both seats must be filled before starting.")
	ErrNotStarted         = errors.New("Start the game before drafting tiles.")
	ErrStaleMove          = errors.New("The board has changed. Choose your move on the current board.")
	ErrIllegalMove        = errors.New("That move is unavailable. Check whose turn it is and choose a legal move.")
	ErrRematchUnavailable = errors.New("A rematch is available after finishing a game against a bot.")
	ErrStaleRematch       = errors.New("The game has changed. Use the latest results to start a rematch.")
	ErrSoloStartConflict  = errors.New("This start request couldn’t be resumed. Select Play the computer to try again.")
)

type gameAction uint8

const (
	start gameAction = iota
	draft
	rematch
	undo
)

// CreateSoloGame commits the guest, both seats and a playable board together.
func CreateSoloGame(ctx context.Context, pool *pgxpool.Pool, id string, level game.BotLevel, session RoomSession, variant int, undoMode UndoMode) (Room, bool, error) {
	return createSoloGame(ctx, pool, id, level, session, variant, undoMode, "", nil)
}

// CreatePrivateCoachGame is called only by the authorized Labs creation route.
// A normal solo start cannot mark or upgrade an existing game.
func CreatePrivateCoachGame(ctx context.Context, pool *pgxpool.Pool, id string, session RoomSession, owner VerifiedHistoryIdentity) (Room, bool, error) {
	if !owner.present() {
		return Room{}, false, ErrHistoryIdentity
	}
	proof := privateCoachProof(roomMatchID(id, 0), owner)
	return createSoloGame(ctx, pool, id, game.BotBeginner, session, game.ClassicSize, UndoOnce, proof, nil)
}

func createSoloGame(ctx context.Context, pool *pgxpool.Pool, id string, level game.BotLevel, session RoomSession, variant int, undoMode UndoMode, coachProof string, practiceOwner *VerifiedHistoryIdentity) (Room, bool, error) {
	if !level.AvailableForVariant(variant) {
		return Room{}, false, ErrExperimentalBot
	}
	if !undoMode.Valid() {
		return Room{}, false, ErrInvalidUndoMode
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Room{}, false, err
	}
	defer tx.Rollback(ctx)

	room := Room{ID: id, Variant: variant}
	err = tx.QueryRow(ctx, "INSERT INTO rooms (id, variant) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING RETURNING slug", id, variant).Scan(&room.Slug)
	if errors.Is(err, pgx.ErrNoRows) {
		// A retry can recover the board only with the original host's cookie.
		snapshot, err := readRoomFor(ctx, tx, id, session.ExistingHash, practiceOwner)
		room := snapshot.publicRoom()
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Room{}, false, err
		}
		if room.Variant != variant || room.YourSeat != 1 || room.Game == nil || len(room.Seats) != roomCapacity || !room.Seats[1].IsBot {
			return Room{}, false, ErrSoloStartConflict
		}
		if coachProof != "" {
			if room.Game.MatchID != roomMatchID(id, 0) || !room.Game.PrivateSolo || room.Seats[1].BotLevel != game.BotBeginner {
				return Room{}, false, ErrSoloStartConflict
			}
			proof, err := openingCoachProof(ctx, tx, id, 1)
			if err != nil {
				return Room{}, false, err
			}
			if proof != coachProof {
				return Room{}, false, ErrSoloStartConflict
			}
		}
		return room, false, nil
	}
	if err != nil {
		return Room{}, false, err
	}
	// A closed room with an archived match permanently used this request ID.
	// Check after taking the ID so a concurrent close cannot precede this insert.
	var archived bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM my_games WHERE room_id = $1)", id).Scan(&archived); err != nil {
		return Room{}, false, err
	}
	if archived {
		return Room{}, false, ErrSoloStartConflict
	}
	room, newSession, err := seatPlayer(ctx, tx, room, session)
	if err != nil {
		return Room{}, false, err
	}
	if err := insertBotSeat(ctx, tx, id, level); err != nil {
		return Room{}, false, err
	}
	room.Seats = append(room.Seats, seatLabel(2, "", level))
	state, err := game.NewWithVariant(variant)
	if err != nil {
		return Room{}, false, err
	}
	snapshot := roomSnapshot{room: room, state: &state, undoMode: undoMode}
	if practiceOwner != nil {
		snapshot.practiceAccountID, err = ensureHistoryAccount(ctx, tx, *practiceOwner)
		if err != nil {
			return Room{}, false, err
		}
	}
	started, err := commitGame(ctx, tx, snapshot, true, historyWrite{coachProof: coachProof})
	return started, newSession, err
}

// StartGame is safe for the host to repeat, including after the last round.
func StartGame(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, undoMode UndoMode) (Room, error) {
	if !undoMode.Valid() {
		return Room{}, ErrInvalidUndoMode
	}
	return changeGame(ctx, pool, id, sessionHash, start, 0, game.Move{}, undoMode, nil, nil)
}

func PlayMove(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, revision int, move game.Move) (Room, error) {
	return changeGame(ctx, pool, id, sessionHash, draft, revision, move, UndoOff, nil, nil)
}

// A scoped write binds the requested match to either its private Labs opening
// proof or its account practice owner. Ordinary games have neither.
type gameOwner struct {
	matchID   string
	labsProof string
	practice  *VerifiedHistoryIdentity
}

// KeepStagedMove uses the ordinary draft/undo/bot/replay transaction. The
// opening provenance and match are rechecked under the same room write lock.
func KeepStagedMove(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, matchID string, revision int, move game.Move, identity VerifiedHistoryIdentity) (Room, error) {
	if !identity.present() || matchID == "" {
		return Room{}, pgx.ErrNoRows
	}
	owner := gameOwner{matchID: matchID, labsProof: privateCoachProof(matchID, identity)}
	return changeGame(ctx, pool, id, sessionHash, draft, revision, move, UndoOff, nil, &owner)
}

func RematchGame(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, revision int, historyHash []byte) (Room, error) {
	return changeGame(ctx, pool, id, sessionHash, rematch, revision, game.Move{}, UndoOff, historyHash, nil)
}

func UndoMove(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, revision int) (Room, error) {
	return changeGame(ctx, pool, id, sessionHash, undo, revision, game.Move{}, UndoOff, nil, nil)
}

func changeGame(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, action gameAction, revision int, move game.Move, undoMode UndoMode, historyHash []byte, owner *gameOwner) (Room, error) {
	if len(sessionHash) == 0 {
		return Room{}, ErrNoSeat
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Room{}, err
	}
	defer tx.Rollback(ctx)

	// The same room lock serializes seat claims and game updates.
	// Read the latest committed snapshot only after acquiring it.
	if err := lockRoom(ctx, tx, id); err != nil {
		return Room{}, err
	}
	var practice *VerifiedHistoryIdentity
	if owner != nil {
		practice = owner.practice
	}
	snapshot, err := readRoomFor(ctx, tx, id, sessionHash, practice)
	if err != nil {
		return Room{}, err
	}
	if snapshot.room.YourSeat == 0 {
		return Room{}, ErrNoSeat
	}
	if (action == start || action == rematch) && snapshot.room.YourSeat != 1 {
		return Room{}, ErrStartRequiresHost
	}
	isBotGame := snapshot.isBotGame()
	if isBotGame && snapshot.room.ClockRules != nil {
		return Room{}, ErrClockPrivate
	}
	if practice != nil && owner.matchID != snapshot.matchID() {
		return Room{}, ErrStaleMove
	}
	if owner != nil && owner.practice == nil {
		proof, err := openingCoachProof(ctx, tx, snapshot.room.ID, snapshot.rematchFromRevision+1)
		if err != nil {
			return Room{}, err
		}
		if proof != owner.labsProof || owner.matchID != snapshot.matchID() {
			return Room{}, pgx.ErrNoRows
		}
		if snapshot.room.YourSeat != 1 || !isBotGame || snapshot.room.Seats[1].BotLevel != game.BotBeginner ||
			snapshot.hasListing || snapshot.room.ClockRules != nil || snapshot.room.Variant != game.ClassicSize ||
			snapshot.state == nil || snapshot.state.Finished || snapshot.state.Turn != 1 {
			return Room{}, ErrCoachUnavailable
		}
	}
	var history historyWrite
	switch action {
	case start:
		if snapshot.state != nil {
			return snapshot.publicRoom(), nil
		}
		if len(snapshot.room.Seats) != roomCapacity {
			return Room{}, ErrNeedPlayers
		}
		if !isBotGame && undoMode != UndoOff {
			return Room{}, ErrUndoUnavailable
		}
		snapshot.undoMode = undoMode
	case rematch:
		if !isBotGame || snapshot.state == nil {
			return Room{}, ErrRematchUnavailable
		}
		// An exact retry can resume the rematch even after intervening drafts.
		if revision > 0 && revision == snapshot.rematchFromRevision {
			return snapshot.publicRoom(), nil
		}
		if !snapshot.state.Finished {
			return Room{}, ErrRematchUnavailable
		}
		if revision != snapshot.revision {
			return Room{}, ErrStaleRematch
		}
		// Only a newly started match can acquire the host's refreshed browser
		// credential. The previous result already has its own archived links.
		historyGuestID, err := findSeatHistoryGuest(ctx, tx, historyHash)
		if err != nil {
			return Room{}, err
		}
		if _, err := tx.Exec(ctx, `
			WITH previous_guest AS (
				SELECT guest.id FROM room_seats seat
				JOIN history_guests guest ON guest.id = seat.history_guest_id
				WHERE seat.room_id = $1 AND seat.number = 1 AND guest.claimed_at IS NULL
				  AND guest.expires_at > statement_timestamp() FOR SHARE OF guest
			), next_guest AS (
				SELECT COALESCE($2::uuid, (SELECT id FROM previous_guest)) AS id
			)
			UPDATE room_seats seat SET history_guest_id = next_guest.id FROM next_guest
			WHERE seat.room_id = $1 AND seat.number = 1 AND seat.history_guest_id IS DISTINCT FROM next_guest.id`,
			snapshot.room.ID, historyGuestID); err != nil {
			return Room{}, err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM room_history WHERE room_id = $1", snapshot.room.ID); err != nil {
			return Room{}, err
		}
		snapshot.rematchFromRevision = revision
		snapshot.undoState = nil
	case draft:
		if snapshot.state == nil {
			return Room{}, ErrNotStarted
		}
		clock := snapshot.clock
		var cutoff time.Time
		if clock != nil && clock.Deadline != nil {
			cutoff, err = databaseTime(ctx, tx)
			if err != nil {
				return Room{}, err
			}
			if !clock.Deadline.After(cutoff) {
				return commitTimeout(ctx, tx, snapshot, cutoff)
			}
		}
		if revision != snapshot.revision {
			return Room{}, ErrStaleMove
		}
		if err := snapshot.rememberBotTurn(); err != nil {
			return Room{}, err
		}
		before := snapshot.state.PublicTable()
		history.before = &before
		history.events, err = snapshot.state.ApplyRecorded(snapshot.room.YourSeat, move)
		if err != nil {
			return Room{}, ErrIllegalMove
		}
		if clock != nil {
			clock.creditDraft(before.Turn, cutoff, snapshot.room.ClockRules.IncrementSeconds)
		}
	case undo:
		return rewindBotTurn(ctx, tx, snapshot, revision)
	}
	if action != draft {
		state, err := game.NewWithVariant(snapshot.room.Variant)
		if err != nil {
			return Room{}, err
		}
		snapshot.state = &state
	}
	return commitGame(ctx, tx, snapshot, isBotGame, history)
}

func commitGame(ctx context.Context, tx pgx.Tx, snapshot roomSnapshot, isBotGame bool, history historyWrite) (Room, error) {
	previousRevision := snapshot.revision
	previousRound := snapshot.state.Round
	if history.before != nil {
		previousRound = history.before.Round
	}
	if history.before == nil {
		history.events = []game.HistoryEvent{{Kind: "opening", Table: snapshot.state.PublicTable()}}
		if rules := snapshot.room.ClockRules; rules != nil {
			initialMS := int64(rules.InitialMinutes) * 60_000
			snapshot.clock = &GameClock{RemainingMS: [2]int64{initialMS, initialMS}}
		}
	}
	// Revisions are scoped to the room, so a draft from an earlier game stays stale.
	snapshot.revision++
	// The first player is random, and the first-player marker can give the
	// bot consecutive drafts across rounds. Commit only when the host can
	// act again or the game has ended, so refreshes never need to drive it.
	for isBotGame && snapshot.state.Turn == 2 && !snapshot.state.Finished {
		botMove, ok := snapshot.state.BotMoveAtLevel(snapshot.room.Seats[1].BotLevel)
		if !ok {
			return Room{}, errors.New("bot has no move on its turn")
		}
		events, err := snapshot.state.ApplyRecorded(2, botMove)
		if err != nil {
			return Room{}, fmt.Errorf("apply bot move: %w", err)
		}
		history.events = append(history.events, events...)
		snapshot.revision++
	}
	if snapshot.state.Finished || snapshot.state.Round != previousRound {
		snapshot.undoState = nil
	} else if snapshot.undoState != nil {
		snapshot.undoState.Revision = snapshot.revision
	}
	if err := history.save(ctx, tx, snapshot, previousRevision); err != nil {
		return Room{}, err
	}
	// Start the next clock after scoring, refilling and recording the boards.
	// The final turn can belong to the same seat that just moved.
	if clock := snapshot.clock; clock != nil {
		if !snapshot.state.Finished {
			now, err := databaseTime(ctx, tx)
			if err != nil {
				return Room{}, err
			}
			clock.startTurn(snapshot.state.Turn, now)
		} else {
			clock.Deadline = nil
		}
	}
	if err := snapshot.saveGameState(ctx, tx); err != nil {
		return Room{}, err
	}
	if snapshot.state.Finished {
		if err := snapshot.saveCompletedMatch(ctx, tx); err != nil {
			return Room{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Room{}, err
	}
	room := snapshot.publicRoom()
	room.DraftMotion = history.draftMotion(previousRevision, room.Game)
	if isBotGame {
		room.OpeningMotion = history.botOpening(previousRevision, room.Game)
	}
	return room, nil
}

func (s roomSnapshot) saveGameState(ctx context.Context, tx pgx.Tx) error {
	encoded, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	mode := s.undoMode
	if mode == "" {
		mode = UndoOff
	}
	var undoState any
	if s.undoState != nil {
		encoded, err := json.Marshal(s.undoState)
		if err != nil {
			return err
		}
		undoState = string(encoded)
	}
	var balances []int64
	var deadline *time.Time
	if s.clock != nil {
		balances, deadline = s.clock.RemainingMS[:], s.clock.Deadline
	}
	_, err = tx.Exec(ctx, `
		UPDATE rooms SET game_state = jsonb_set($2::jsonb, '{lastPlayedAt}', to_jsonb(statement_timestamp()))
		                 || CASE WHEN $9::text = '' THEN '{}'::jsonb ELSE jsonb_build_object('accountPracticeOwner', $9::text) END,
		                 game_revision = $3, rematch_from_revision = $4,
		                 bot_undo_mode = CASE WHEN game_revision = 0 THEN $5 ELSE bot_undo_mode END,
		                 bot_undo_state = $6::jsonb,
		                 clock_remaining_ms = $7, clock_deadline = $8,
		                 clock_revision = CASE WHEN $7::bigint[] IS NOT NULL THEN $3::int END
		WHERE id = $1`, s.room.ID, string(encoded), s.revision, s.rematchFromRevision, mode, undoState, balances, deadline, s.practiceAccountID)
	return err
}
