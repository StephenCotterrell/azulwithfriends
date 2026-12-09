package httpapp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/jackc/pgx/v5"
)

func (a *app) myGamesAccountConfig(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	writeJSON(w, http.StatusOK, struct {
		Enabled         bool   `json:"enabled"`
		PublishableKey  string `json:"publishableKey,omitempty"`
		PracticeEnabled bool   `json:"practiceEnabled,omitempty"`
	}{a.clerk != nil, a.clerk.PublishableKey(), a.practice.enabledFor(r)})
}

func (a *app) myGamesIdentity(w http.ResponseWriter, r *http.Request) (database.VerifiedHistoryIdentity, bool) {
	privatePage(w)
	if a.clerk == nil {
		problem(w, http.StatusNotFound, "My Games accounts are unavailable.")
		return database.VerifiedHistoryIdentity{}, false
	}
	identity, ok := a.clerk.Verify(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="My Games"`)
		problem(w, http.StatusUnauthorized, "Sign in with a verified session to continue.")
		return database.VerifiedHistoryIdentity{}, false
	}
	return database.VerifiedHistoryIdentity{Issuer: identity.Issuer, Subject: identity.Subject}, true
}

func (a *app) listAccountMyGames(w http.ResponseWriter, r *http.Request) {
	identity, ok := a.myGamesIdentity(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	matches, err := database.ListAccountMyGames(ctx, a.db, identity)
	if err != nil {
		historyError(w, err)
		return
	}
	var practiceRoom string
	if a.practice.enabledFor(r) {
		practiceRoom, err = database.FindPracticeRoom(ctx, a.db, a.practiceSeat(r), identity)
		if err != nil {
			historyError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		myGamesResponse
		PracticeRoom string `json:"practiceRoom,omitempty"`
	}{myGamesResponse{Matches: matches}, practiceRoom})
}

func (a *app) accountMyGameReplay(w http.ResponseWriter, r *http.Request) {
	identity, ok := a.myGamesIdentity(w, r)
	if !ok {
		return
	}
	matchID := r.PathValue("match")
	if !validArchivedMatch(matchID) {
		problem(w, http.StatusNotFound, "This replay isn’t available for this account.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	replay, err := database.GetAccountMyGameReplay(ctx, a.db, identity, matchID)
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, http.StatusNotFound, "This replay isn’t available for this account.")
		return
	}
	if err != nil {
		historyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, replay)
}

func (a *app) accountMyGameResults(w http.ResponseWriter, r *http.Request) {
	identity, ok := a.myGamesIdentity(w, r)
	if !ok {
		return
	}
	matchID := r.PathValue("match")
	if !validArchivedMatch(matchID) {
		problem(w, http.StatusNotFound, "This result isn’t available for this account.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result, err := database.GetAccountMyGameResults(ctx, a.db, identity, matchID)
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, http.StatusNotFound, "This result isn’t available for this account.")
		return
	}
	if err != nil {
		historyError(w, err)
		return
	}
	// Account history and Labs can use different verifiers. An exact owner
	// of a pilot archive receives this hint only with a valid Labs session.
	if result.PrivateCoachEligible && a.labs.enabledFor(r) {
		coachIdentity, allowed := a.labs.auth.Verify(r)
		if allowed && a.labs.allowedUsers[coachIdentity.Subject] && coachIdentity.Issuer == identity.Issuer && coachIdentity.Subject == identity.Subject {
			writeJSON(w, http.StatusOK, struct {
				database.MyGameResults
				CoachTipEligible bool `json:"coachTipEligible"`
			}{result, true})
			return
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *app) countGuestClaim(w http.ResponseWriter, r *http.Request) {
	identity, ok := a.myGamesIdentity(w, r)
	if !ok {
		return
	}
	hash := a.historyHash(r)
	count := 0
	if hash != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		var err error
		count, err = database.CountGuestHistoryForClaim(ctx, a.db, hash)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			historyError(w, err)
			return
		}
	}
	var confirmation string
	if count > 0 {
		confirmation = historyClaimConfirmation(hash, identity, count)
	}
	writeJSON(w, http.StatusOK, struct {
		Count        int    `json:"count"`
		Confirmation string `json:"confirmation,omitempty"`
	}{count, confirmation})
}

// Bind the offered game count to the verified account and this generation of
// the browser cookie. The same proof survives an exact retry after import.
func historyClaimConfirmation(hash []byte, identity database.VerifiedHistoryIdentity, count int) string {
	mac := hmac.New(sha256.New, hash)
	mac.Write([]byte("azul-my-games-claim\x00" + identity.Issuer + "\x00" + identity.Subject + "\x00" + strconv.Itoa(count)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *app) claimGuestHistory(w http.ResponseWriter, r *http.Request) {
	identity, ok := a.myGamesIdentity(w, r)
	if !ok {
		return
	}
	var input struct {
		Count        int    `json:"count"`
		Confirmation string `json:"confirmation"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	if input.Count < 1 || input.Confirmation == "" {
		problem(w, http.StatusBadRequest, "Check this browser’s saved games before linking them.")
		return
	}
	hash := a.historyHash(r)
	if hash == nil {
		problem(w, http.StatusNotFound, "There are no games to add from this browser.")
		return
	}
	expected := historyClaimConfirmation(hash, identity, input.Count)
	if !hmac.Equal([]byte(expected), []byte(input.Confirmation)) {
		problem(w, http.StatusConflict, "This browser’s saved games have changed. Try again.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	claim, err := database.ClaimGuestHistory(ctx, a.db, identity, hash, input.Count)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		problem(w, http.StatusNotFound, "There are no games to add from this browser.")
	case errors.Is(err, database.ErrHistoryClaimChanged):
		writeJSON(w, http.StatusConflict, struct {
			Error string `json:"error"`
			Count int    `json:"count"`
		}{err.Error(), claim.GameCount})
	case err != nil:
		historyError(w, err)
	default:
		// Keep the consumed cookie available for an exact same-account retry.
		// The next guest game replaces it through the normal browser setup.
		writeJSON(w, http.StatusOK, struct {
			GameCount  int `json:"gameCount"`
			AddedCount int `json:"addedCount"`
		}{claim.GameCount, claim.AddedCount})
	}
}
