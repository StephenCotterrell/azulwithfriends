package httpapp

import (
	"context"
	"net/http"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/jackc/pgx/v5"
)

func (a *app) respondToRematch(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Attempt  int                      `json:"attempt"`
		Response database.RematchResponse `json:"response"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	switch input.Response {
	case database.OfferRematch, database.AcceptRematch, database.DeclineRematch, database.CancelRematch:
	default:
		problem(w, http.StatusBadRequest, "Send an offer, acceptance, decline or cancellation.")
		return
	}
	if input.Attempt < 1 {
		problem(w, http.StatusBadRequest, "Send the rematch attempt.")
		return
	}
	id := r.PathValue("id")
	if !validRoomKey(id) {
		roomError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	room, err := database.RespondToRematch(ctx, a.db, id, a.sessionHash(r), input.Attempt, input.Response, a.historyHash(r))
	if err != nil {
		roomError(w, err)
		return
	}
	if room.HumanRematch != nil && room.HumanRematch.Status == "ready" {
		a.wakeClockWorker(room)
	}
	writeJSON(w, http.StatusOK, room)
}
