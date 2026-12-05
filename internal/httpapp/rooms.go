package httpapp

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

var (
	roomIDPattern   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	roomSlugPattern = regexp.MustCompile(`^[a-z]{1,16}(-[a-z]{1,16}){3}$`)
)

func validRoomKey(key string) bool {
	return roomSlugPattern.MatchString(key) || roomIDPattern.MatchString(key)
}

func (a *app) lobby(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	hash := a.sessionHash(r)
	rooms, err := database.ListLobby(ctx, a.db, hash)
	if err != nil {
		slog.Error("lobby database request failed", "error", err)
		problem(w, http.StatusServiceUnavailable, "The lobby is temporarily unavailable. Please try again.")
		return
	}
	resumeGame, err := database.FindResumableGame(ctx, a.db, hash, preferredGame(r), false)
	if err != nil {
		slog.Error("resume game database request failed", "error", err)
	}
	writeJSON(w, http.StatusOK, struct {
		Rooms       []database.LobbyRoom `json:"rooms"`
		ResumeGame  string               `json:"resumeGame,omitempty"`
		LabsEnabled bool                 `json:"labsEnabled,omitempty"`
	}{rooms, resumeGame.Slug, a.labs.enabledFor(r)})
}

func preferredGame(r *http.Request) string {
	if preferred := r.Header.Get("X-Recent-Game"); roomSlugPattern.MatchString(preferred) {
		return preferred
	}
	return ""
}

func (a *app) experimentalResume(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	resume, err := database.FindResumableGame(ctx, a.db, a.sessionHash(r), preferredGame(r), true)
	if err != nil {
		slog.Error("experimental resume database request failed", "error", err)
		problem(w, http.StatusServiceUnavailable, "Your game could not be loaded. Please try again.")
		return
	}
	writeJSON(w, http.StatusOK, resume)
}

func (a *app) getRoom(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	room, err := database.GetRoom(ctx, a.db, id, a.sessionHash(r))
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

// The create and join routes both claim a seat and issue a guest cookie only
// after the seat and session have been committed together.
func (a *app) saveRoom(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var fromLobby, ok bool
	var options database.RoomOptions
	if id == "" {
		options, ok = a.readCreateOptions(w, r)
	} else {
		fromLobby, ok = a.readBoolOption(w, r, "fromLobby", false)
	}
	if !ok {
		return
	}
	if id != "" && !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	if !a.allowRoomWrite(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	cookie, hash := a.newGuestCookie()
	session := database.RoomSession{ExistingHash: a.sessionHash(r), NewHash: hash, ExpiresAt: cookie.Expires, HistoryHash: a.historyHash(r)}
	var room database.Room
	var newSession bool
	var err error
	status := http.StatusOK
	if id == "" {
		room, newSession, err = database.CreateRoom(ctx, a.db, session, options)
		status = http.StatusCreated
	} else {
		room, newSession, err = database.JoinRoom(ctx, a.db, id, session, fromLobby)
	}
	if err != nil {
		roomError(w, err)
		return
	}
	if newSession {
		http.SetCookie(w, cookie)
	}
	if status == http.StatusCreated {
		w.Header().Set("Location", roomLocation(room))
	}
	writeJSON(w, status, room)
}

func roomLocation(room database.Room) string {
	if room.Variant != game.ClassicSize {
		return "/experimental/room/" + room.Slug
	}
	return "/room/" + room.Slug
}

func readVariant(w http.ResponseWriter, raw json.RawMessage) (int, bool) {
	if raw == nil {
		return game.ClassicSize, true
	}
	var variant int
	if json.Unmarshal(raw, &variant) != nil || !game.ValidVariant(variant) || variant == game.ClassicSize {
		problem(w, http.StatusBadRequest, "Choose 4, 6 or 7 colors for an experimental game.")
		return 0, false
	}
	return variant, true
}

func (a *app) readCreateOptions(w http.ResponseWriter, r *http.Request) (database.RoomOptions, bool) {
	var options database.RoomOptions
	var input map[string]json.RawMessage
	if !a.readJSON(w, r, &input) {
		return options, false
	}
	if input == nil {
		problem(w, http.StatusBadRequest, "Send a JSON object with the room settings.")
		return options, false
	}
	for key := range input {
		if key != "listed" && key != "variant" && key != "clockRules" {
			problem(w, http.StatusBadRequest, "Unknown room setting.")
			return options, false
		}
	}
	var ok bool
	options.Variant, ok = readVariant(w, input["variant"])
	if !ok {
		return options, false
	}
	var listed *bool
	if raw := input["listed"]; raw != nil && (json.Unmarshal(raw, &listed) != nil || listed == nil) {
		problem(w, http.StatusBadRequest, "Send a boolean listed field.")
		return options, false
	}
	options.Listed = listed != nil && *listed
	if raw := input["clockRules"]; raw != nil {
		options.ClockRules, ok = readClockRules(w, raw)
		if !ok {
			return options, false
		}
	}
	if err := options.Validate(); err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return options, false
	}
	return options, true
}

func readClockRules(w http.ResponseWriter, raw json.RawMessage) (*database.ClockRules, bool) {
	var fields map[string]*int
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		problem(w, http.StatusBadRequest, "Send clockRules as an object with whole-number minutes and seconds.")
		return nil, false
	}
	rules := &database.ClockRules{InitialMinutes: 10, IncrementSeconds: 5}
	for key, value := range fields {
		if value == nil {
			problem(w, http.StatusBadRequest, "Clock settings must be whole numbers.")
			return nil, false
		}
		switch key {
		case "initialMinutes":
			rules.InitialMinutes = *value
		case "incrementSeconds":
			rules.IncrementSeconds = *value
		default:
			problem(w, http.StatusBadRequest, "Unknown clock setting.")
			return nil, false
		}
	}
	return rules, true
}

func (a *app) allowRoomWrite(w http.ResponseWriter) bool {
	if a.allowCreation(time.Now()) {
		return true
	}
	w.Header().Set("Retry-After", "60")
	problem(w, http.StatusTooManyRequests, "Too many requests. Try again in a minute.")
	return false
}

func (a *app) setRoomListing(w http.ResponseWriter, r *http.Request) {
	listed, ok := a.readBoolOption(w, r, "listed", true)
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
	room, err := database.SetRoomListing(ctx, a.db, id, a.sessionHash(r), listed)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *app) setRoomBot(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled *bool           `json:"enabled"`
		Level   json.RawMessage `json:"level"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	if input.Enabled == nil {
		problem(w, http.StatusBadRequest, "Send a boolean enabled field.")
		return
	}
	var level game.BotLevel
	if input.Level != nil {
		if !*input.Enabled || json.Unmarshal(input.Level, &level) != nil || !level.Valid() {
			problem(w, http.StatusBadRequest, "Choose a valid level when adding or updating a bot.")
			return
		}
	}
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	room, err := database.SetRoomBot(ctx, a.db, id, a.sessionHash(r), *input.Enabled, level)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

// The optional lobby flag on join defaults to joining by invitation.
// The listing route requires an explicit boolean.
func (a *app) readBoolOption(w http.ResponseWriter, r *http.Request, name string, required bool) (bool, bool) {
	var input map[string]*bool
	if !a.readJSON(w, r, &input) {
		return false, false
	}
	if input != nil && len(input) == 0 && !required {
		return false, true
	}
	value := input[name]
	if value == nil || len(input) != 1 {
		problem(w, http.StatusBadRequest, "Send a JSON object with a boolean "+name+" field.")
		return false, false
	}
	return *value, true
}

func (a *app) readEmptyObject(w http.ResponseWriter, r *http.Request) bool {
	var input *struct{}
	if !a.readJSON(w, r, &input) {
		return false
	}
	if input == nil {
		problem(w, http.StatusBadRequest, "Send an empty JSON object.")
		return false
	}
	return true
}

func roomError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		problem(w, http.StatusNotFound, "Room not found. Check the invitation link.")
	case errors.Is(err, database.ErrRoomFull):
		problem(w, http.StatusConflict, "Both seats in this room are taken.")
	case errors.Is(err, database.ErrNoSeat), errors.Is(err, database.ErrNotHost), errors.Is(err, database.ErrStartRequiresHost):
		problem(w, http.StatusForbidden, err.Error())
	case errors.Is(err, database.ErrInvalidUndoMode):
		problem(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, database.ErrClockPrivate), errors.Is(err, database.ErrExperimentalListing), errors.Is(err, database.ErrExperimentalBot), errors.Is(err, database.ErrNotListed), errors.Is(err, database.ErrNeedPlayers), errors.Is(err, database.ErrNotStarted),
		errors.Is(err, database.ErrStaleMove), errors.Is(err, database.ErrIllegalMove), errors.Is(err, database.ErrGameStarted),
		errors.Is(err, database.ErrNeedBotGame), errors.Is(err, database.ErrRematchUnavailable), errors.Is(err, database.ErrStaleRematch),
		errors.Is(err, database.ErrSoloStartConflict), errors.Is(err, database.ErrHumanRematchUnavailable),
		errors.Is(err, database.ErrUndoUnavailable), errors.Is(err, database.ErrStaleUndo), errors.Is(err, database.ErrExplanationUnavailable), errors.Is(err, database.ErrCoachUnavailable):
		problem(w, http.StatusConflict, err.Error())
	default:
		slog.Error("room database request failed", "error", err)
		problem(w, http.StatusServiceUnavailable, "The room is temporarily unavailable. Please try again.")
	}
}
