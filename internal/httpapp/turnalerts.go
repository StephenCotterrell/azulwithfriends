package httpapp

import (
	"errors"
	"net/http"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/turnpush"
	"github.com/jackc/pgx/v5/pgconn"
)

func (a *app) subscribeTurns(w http.ResponseWriter, r *http.Request) {
	var sub turnpush.Subscription
	if !a.readJSON(w, r, &sub) {
		return
	}
	if a.push == nil {
		problem(w, http.StatusServiceUnavailable, "Turn alerts are currently unavailable.")
		return
	}
	id := r.PathValue("id")
	if !roomIDPattern.MatchString(id) || !turnpush.ValidSubscription(sub) {
		problem(w, http.StatusBadRequest, "This push subscription is unsupported.")
		return
	}
	hash := a.sessionHash(r)
	if hash == nil {
		roomError(w, database.ErrNoSeat)
		return
	}
	if err := database.SubscribeTurns(r.Context(), a.db, hash, id, sub.Endpoint, sub.Keys.P256dh, sub.Keys.Auth); err != nil {
		if errors.Is(err, database.ErrNoSeat) {
			roomError(w, err)
			return
		}
		// Provider endpoints and keys can appear in a PostgreSQL error detail.
		var conflict *pgconn.PgError
		if errors.As(err, &conflict) && conflict.Code == "23505" {
			problem(w, http.StatusConflict, "Couldn’t link this browser. Turn off turn alerts and try again.")
		} else {
			problem(w, http.StatusServiceUnavailable, "Couldn’t save turn alerts. Please try again.")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": true})
}

func (a *app) turnAlertStatus(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Endpoint string `json:"endpoint"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	hash := a.sessionHash(r)
	var enabled bool
	var err error
	if hash != nil && input.Endpoint != "" {
		if r.URL.Path == "/api/turn-alerts/unsubscribe" {
			err = database.UnsubscribeTurns(r.Context(), a.db, hash, input.Endpoint)
		} else {
			enabled, err = database.TurnSubscriptionActive(r.Context(), a.db, hash, input.Endpoint)
		}
	}
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "Couldn’t check turn alerts. Please try again.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": enabled})
}
