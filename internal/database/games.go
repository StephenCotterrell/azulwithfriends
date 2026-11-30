package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
		room, err := GetRoom(ctx, tx, id, session.ExistingHash)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Room{}, false, err
		}
		if room.Variant != variant || room.YourSeat != 1 || room.Game == nil || len(room.Seats) != roomCapacity || !room.Seats[1].IsBot {
			return Room{}, false, ErrSoloStartConflict
		}
		return room, false, nil
	}
	if err != nil {
		return Room{}, false, err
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
	started, err := commitGame(ctx, tx, snapshot, true, historyWrite{})
	return started, newSession, err
}

// StartGame is safe for the host to repeat, including after the last round.
func StartGame(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, undoMode UndoMode) (Room, error) {
	if !undoMode.Valid() {
		return Room{}, ErrInvalidUndoMode
	}
	return changeGame(ctx, pool, id, sessionHash, start, 0, game.Move{}, undoMode)
}

func PlayMove(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, revision int, move game.Move) (Room, error) {
	return changeGame(ctx, pool, id, sessionHash, draft, revision, move, UndoOff)
}

func RematchGame(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, revision int) (Room, error) {
	return changeGame(ctx, pool, id, sessionHash, rematch, revision, game.Move{}, UndoOff)
}

func UndoMove(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, revision int) (Room, error) {
	return changeGame(ctx, pool, id, sessionHash, undo, revision, game.Move{}, UndoOff)
}

func changeGame(ctx context.Context, pool *pgxpool.Pool, id string, sessionHash []byte, action gameAction, revision int, move game.Move, undoMode UndoMode) (Room, error) {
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
	snapshot, err := readRoom(ctx, tx, id, sessionHash)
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
		if _, err := tx.Exec(ctx, "DELETE FROM room_history WHERE room_id = $1", snapshot.room.ID); err != nil {
			return Room{}, err
		}
		snapshot.rematchFromRevision = revision
		snapshot.undoState = nil
	case draft:
		if snapshot.state == nil {
			return Room{}, ErrNotStarted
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
	if err := snapshot.saveGameState(ctx, tx); err != nil {
		return Room{}, err
	}
	if err := history.save(ctx, tx, snapshot, previousRevision); err != nil {
		return Room{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Room{}, err
	}
	return snapshot.publicRoom(), nil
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
	_, err = tx.Exec(ctx, `
		UPDATE rooms SET game_state = $2::jsonb, game_revision = $3, rematch_from_revision = $4,
		                 bot_undo_mode = CASE WHEN game_revision = 0 THEN $5 ELSE bot_undo_mode END,
		                 bot_undo_state = $6::jsonb
		WHERE id = $1`, s.room.ID, string(encoded), s.revision, s.rematchFromRevision, mode, undoState)
	return err
}
