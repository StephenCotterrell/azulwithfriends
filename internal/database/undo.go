package database

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

type UndoMode string

const (
	UndoOff       UndoMode = "off"
	UndoOnce      UndoMode = "once"
	UndoUnlimited UndoMode = "unlimited"
)

var (
	ErrInvalidUndoMode = errors.New("Choose a valid undo setting.")
	ErrUndoUnavailable = errors.New("There is no move you can undo.")
	ErrStaleUndo       = errors.New("The board has changed. Use the current board to undo a move.")
)

func (m UndoMode) Valid() bool {
	return m == UndoOff || m == UndoOnce || m == UndoUnlimited
}

// BotUndo is the public undo projection, separate from the private game states.
type BotUndo struct {
	UndoMode          UndoMode `json:"undoMode"`
	CanUndo           bool     `json:"canUndo"`
	UndoUsedThisRound bool     `json:"undoUsedThisRound,omitempty"`
}

// Each checkpoint precedes a human draft and includes the private bag,
// discard and shuffle state. Entries only span the current round.
type botUndoState struct {
	Round    int        `json:"round"`
	Revision int        `json:"revision"`
	Used     bool       `json:"used,omitempty"`
	Turns    []undoTurn `json:"turns,omitempty"`
}

type undoTurn struct {
	Revision int             `json:"revision"`
	State    json.RawMessage `json:"state"`
}

func (s roomSnapshot) canUndo() bool {
	return s.state != nil && !s.state.Finished && s.room.YourSeat == 1 && s.state.Turn == 1 &&
		s.isBotGame() && s.undoMode != UndoOff && s.undoState != nil &&
		s.undoState.Round == s.state.Round && s.undoState.Revision == s.revision &&
		!s.undoState.Used && len(s.undoState.Turns) > 0
}

func (s *roomSnapshot) rememberBotTurn() error {
	if !s.isBotGame() || s.undoMode == UndoOff || s.state.Finished || s.state.Turn != 1 || s.room.YourSeat != 1 {
		return nil
	}
	if s.undoState == nil || s.undoState.Round != s.state.Round || s.undoState.Revision <= s.rematchFromRevision {
		s.undoState = &botUndoState{Round: s.state.Round}
	}
	if s.undoState.Used {
		return nil
	}
	if s.undoMode == UndoOnce || s.undoState.Revision != s.revision {
		// A server version predating undo can advance the room without adding a
		// checkpoint. Keep the current position as the earliest legal rewind.
		s.undoState.Turns = nil
	}
	encoded, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	s.undoState.Turns = append(s.undoState.Turns, undoTurn{Revision: s.revision, State: encoded})
	return nil
}

func rewindBotTurn(ctx context.Context, tx pgx.Tx, s roomSnapshot, revision int) (Room, error) {
	if !s.isBotGame() || s.room.YourSeat != 1 || s.state == nil || s.undoMode == UndoOff {
		return Room{}, ErrUndoUnavailable
	}
	if revision != s.revision {
		return Room{}, ErrStaleUndo
	}
	if !s.canUndo() {
		return Room{}, ErrUndoUnavailable
	}
	last := len(s.undoState.Turns) - 1
	turn := s.undoState.Turns[last]
	var restored game.State
	if err := json.Unmarshal(turn.State, &restored); err != nil {
		return Room{}, err
	}
	if turn.Revision <= s.rematchFromRevision || turn.Revision >= s.revision ||
		restored.Round != s.state.Round || restored.Turn != 1 || restored.Finished {
		return Room{}, ErrUndoUnavailable
	}
	s.state = &restored
	s.revision++
	s.undoState.Revision = s.revision
	s.undoState.Turns = s.undoState.Turns[:last]
	s.undoState.Used = s.undoMode == UndoOnce
	if err := s.saveGameState(ctx, tx); err != nil {
		return Room{}, err
	}
	if err := rewindHistory(ctx, tx, s, turn.Revision); err != nil {
		return Room{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Room{}, err
	}
	return s.publicRoom(), nil
}
