package httpapp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

// The protected mux supplies this identity only after verification of both
// the Clerk session and the Labs allowlist. No request body can name an owner.
func privateCoachIdentity(r *http.Request) database.VerifiedHistoryIdentity {
	i, _ := r.Context().Value(labsIdentityKey{}).(ClerkIdentity)
	return database.VerifiedHistoryIdentity{Issuer: i.Issuer, Subject: i.Subject}
}

func (a *app) createPrivateCoachGame(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID string `json:"id"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	if !roomIDPattern.MatchString(input.ID) {
		problem(w, http.StatusBadRequest, "Send a valid game request ID.")
		return
	}
	a.startSolo(w, r, func(ctx context.Context, session database.RoomSession) (database.Room, bool, error) {
		return database.CreatePrivateCoachGame(ctx, a.db, input.ID, session, privateCoachIdentity(r))
	})
}

func (a *app) finalScoreTip(w http.ResponseWriter, r *http.Request) {
	matchID := r.PathValue("match")
	const unavailable = "This game tip is unavailable."
	if !validArchivedMatch(matchID) {
		problem(w, http.StatusNotFound, unavailable)
		return
	}
	// This private pilot admits one bounded archive read and analysis on an
	// instance at a time. Normal gameplay does not use this gate.
	if !a.labs.tipBusy.CompareAndSwap(false, true) {
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusTooManyRequests, "Game tips are busy. Try again in a moment.")
		return
	}
	defer a.labs.tipBusy.Store(false)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	identity := privateCoachIdentity(r)
	history, err := database.GetPrivateCoachArchive(ctx, a.db, identity, a.historyHash(r), matchID)
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, http.StatusNotFound, unavailable)
		return
	}
	if err != nil {
		historyError(w, err)
		return
	}
	if history.MatchID != matchID || !history.Complete || history.Revision < 1 || len(history.Events) > game.MaxFinalScoreTipEvents {
		problem(w, http.StatusNotFound, unavailable)
		return
	}
	// The archived ownership query requires seat one, the human in this
	// private Classic/Beginner match. Never substitute a room's current replay.
	tip := game.BuildFinalScoreTip(ctx, history.Events, 1)
	if ctx.Err() != nil {
		problem(w, http.StatusServiceUnavailable, unavailable)
		return
	}
	if tip == nil {
		problem(w, http.StatusNotFound, unavailable)
		return
	}
	if _, valid := a.labs.auth.Verify(r); !valid {
		w.Header().Set("WWW-Authenticate", `Bearer realm="Labs"`)
		problem(w, http.StatusUnauthorized, "Sign in to continue.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		MatchID  string              `json:"matchId"`
		Revision int                 `json:"revision"`
		Tip      *game.FinalScoreTip `json:"tip"`
	}{matchID, history.Revision, tip})
}
