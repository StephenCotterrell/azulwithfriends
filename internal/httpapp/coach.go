package httpapp

import (
	"context"
	"net/http"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

type coachTurn struct {
	MatchID  string `json:"matchId"`
	Revision int    `json:"revision"`
}

func (t coachTurn) valid(w http.ResponseWriter) bool {
	if t.MatchID == "" || t.Revision < 1 {
		problem(w, http.StatusBadRequest, "Send the current match and a positive board revision.")
		return false
	}
	return true
}

func (a *app) liveCoach(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	var input struct {
		coachTurn
		Prediction *struct {
			Source *int   `json:"source"`
			Color  string `json:"color"`
			Row    *int   `json:"row"`
		} `json:"prediction"`
	}
	if !a.readJSON(w, r, &input) || !input.valid(w) {
		return
	}
	var move *game.Move
	if p := input.Prediction; p != nil {
		if p.Source == nil || p.Color == "" || p.Row == nil {
			problem(w, http.StatusBadRequest, "A prediction needs a source, color and destination row.")
			return
		}
		move = &game.Move{Source: *p.Source, Color: p.Color, Row: *p.Row}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	advice, err := database.GetLiveCoach(ctx, a.db, id, a.sessionHash(r), input.MatchID, input.Revision, move)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, advice)
}

func (a *app) botPick(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	var input coachTurn
	if !a.readJSON(w, r, &input) || !input.valid(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	pick, err := database.GetBotPick(ctx, a.db, id, a.sessionHash(r), input.MatchID, input.Revision)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pick)
}
