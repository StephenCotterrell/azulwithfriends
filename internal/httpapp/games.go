package httpapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

func (a *app) getHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	history, err := database.GetHistory(ctx, a.db, id, a.sessionHash(r))
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func (a *app) explainHistoryDraft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	matchID := query.Get("matchId")
	index, parseErr := strconv.ParseUint(query.Get("event"), 10, strconv.IntSize-1)
	if err != nil || len(query["matchId"]) != 1 || matchID == "" || len(query["event"]) != 1 || parseErr != nil {
		problem(w, http.StatusBadRequest, "Choose a replay match and a whole-number event index.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	analysis, err := database.ExplainHistoryDraft(ctx, a.db, id, a.sessionHash(r), matchID, int(index))
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, analysis)
}

func (a *app) createSoloGame(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID       string          `json:"id"`
		Level    json.RawMessage `json:"level"`
		Variant  json.RawMessage `json:"variant"`
		UndoMode json.RawMessage `json:"undoMode"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	if !roomIDPattern.MatchString(input.ID) {
		problem(w, http.StatusBadRequest, "Send a valid game request ID.")
		return
	}
	variant, ok := readVariant(w, input.Variant)
	if !ok {
		return
	}
	var level game.BotLevel
	if input.Level == nil {
		// Older clients sent only the request ID and started against Noob.
		level = game.BotNoob
		if variant != game.ClassicSize {
			level = game.BotBeginner
		}
	} else if json.Unmarshal(input.Level, &level) != nil || !level.Valid() {
		problem(w, http.StatusBadRequest, "Choose a valid bot personality.")
		return
	}
	if !level.AvailableForVariant(variant) {
		problem(w, http.StatusBadRequest, database.ErrExperimentalBot.Error())
		return
	}
	undoMode, ok := readUndoMode(w, input.UndoMode)
	if !ok {
		return
	}
	a.startSolo(w, r, func(ctx context.Context, session database.RoomSession) (database.Room, bool, error) {
		return database.CreateSoloGame(ctx, a.db, input.ID, level, session, variant, undoMode)
	})
}

func (a *app) startSolo(w http.ResponseWriter, r *http.Request, create func(context.Context, database.RoomSession) (database.Room, bool, error)) {
	if !a.allowRoomWrite(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	cookie, hash := a.newGuestCookie()
	session := database.RoomSession{ExistingHash: a.sessionHash(r), NewHash: hash, ExpiresAt: cookie.Expires, HistoryHash: a.historyHash(r)}
	room, newSession, err := create(ctx, session)
	if err != nil {
		roomError(w, err)
		return
	}
	if newSession {
		http.SetCookie(w, cookie)
	}
	w.Header().Set("Location", roomLocation(room))
	writeJSON(w, http.StatusCreated, room)
}

func (a *app) startGame(w http.ResponseWriter, r *http.Request) {
	var input *struct {
		UndoMode json.RawMessage `json:"undoMode"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	if input == nil {
		problem(w, http.StatusBadRequest, "Send a JSON object with the game settings.")
		return
	}
	undoMode, ok := readUndoMode(w, input.UndoMode)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	room, err := database.StartGame(ctx, a.db, id, a.sessionHash(r), undoMode)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func readUndoMode(w http.ResponseWriter, raw json.RawMessage) (database.UndoMode, bool) {
	if raw == nil {
		return database.UndoOff, true
	}
	var mode database.UndoMode
	if json.Unmarshal(raw, &mode) != nil || !mode.Valid() {
		problem(w, http.StatusBadRequest, database.ErrInvalidUndoMode.Error())
		return "", false
	}
	return mode, true
}

func (a *app) undoMove(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision int `json:"revision"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	if input.Revision < 1 {
		problem(w, http.StatusBadRequest, "Send the current board revision to undo a move.")
		return
	}
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	room, err := database.UndoMove(ctx, a.db, id, a.sessionHash(r), input.Revision)
	if err != nil {
		roomError(w, err)
		return
	}
	a.wakeClockWorker(room)
	writeJSON(w, http.StatusOK, room)
}

func (a *app) rematchGame(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision int `json:"revision"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	if input.Revision < 1 {
		problem(w, http.StatusBadRequest, "Send the revision of the finished game.")
		return
	}
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	room, err := database.RematchGame(ctx, a.db, id, a.sessionHash(r), input.Revision, a.historyHash(r))
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *app) closeBotGame(w http.ResponseWriter, r *http.Request) {
	if !a.readEmptyObject(w, r) {
		return
	}
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := database.CloseBotGame(ctx, a.db, id, a.sessionHash(r)); err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"closed": true})
}

func (a *app) playMove(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision int    `json:"revision"`
		Source   *int   `json:"source"`
		Color    string `json:"color"`
		Row      *int   `json:"row"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	if input.Revision < 1 || input.Source == nil || input.Row == nil || input.Color == "" {
		problem(w, http.StatusBadRequest, "Send the board revision, source, color and destination row.")
		return
	}
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	move := game.Move{Source: *input.Source, Color: input.Color, Row: *input.Row}
	started := time.Now()
	room, err := database.PlayMove(ctx, a.db, id, a.sessionHash(r), input.Revision, move)
	if err != nil {
		roomError(w, err)
		return
	}
	a.push.AfterMove(room, started)
	a.wakeClockWorker(room)
	writeJSON(w, http.StatusOK, room)
}
