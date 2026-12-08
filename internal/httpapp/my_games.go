package httpapp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/jackc/pgx/v5"
)

const historyCookieLifetime = 365 * 24 * time.Hour

type myGamesResponse struct {
	Matches []database.MyGame `json:"matches"`
}

func (a *app) historyCookieName() string {
	if a.secureCookies {
		return "__Host-azul_history"
	}
	return "azul_history_local"
}

func (a *app) historyHash(r *http.Request) []byte {
	return browserTokenHash(r, a.historyCookieName())
}

func (a *app) prepareHistoryBrowser(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	if !a.readEmptyObject(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	ready := map[string]bool{"ready": true}
	if hash := a.historyHash(r); hash != nil {
		_, err := database.FindHistoryGuest(ctx, a.db, hash)
		if err == nil {
			writeJSON(w, http.StatusOK, ready)
			return
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			historyError(w, err)
			return
		}
	}
	if !a.historyGuests.allow(time.Now()) {
		w.Header().Set("Retry-After", "60")
		problem(w, http.StatusTooManyRequests, "Too many browsers are joining. Try again in a minute.")
		return
	}
	cookie, hash := newBrowserCookie(a.historyCookieName(), a.secureCookies, historyCookieLifetime)
	if _, err := database.EnsureHistoryGuest(ctx, a.db, hash, cookie.Expires); err != nil {
		historyError(w, err)
		return
	}
	http.SetCookie(w, cookie)
	writeJSON(w, http.StatusCreated, ready)
}

func (a *app) listMyGames(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	matches, err := database.ListMyGames(ctx, a.db, a.historyHash(r))
	if err != nil {
		historyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, myGamesResponse{Matches: matches})
}

func (a *app) listRecentRooms(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	rooms, err := database.ListRecentRooms(ctx, a.db, a.sessionHash(r))
	if err != nil {
		historyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Rooms []database.RecentRoom `json:"rooms"`
	}{Rooms: rooms})
}

func (a *app) myGameReplay(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	matchID := r.PathValue("match")
	hash := a.historyHash(r)
	if hash == nil || !validArchivedMatch(matchID) {
		historyError(w, pgx.ErrNoRows)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	replay, err := database.GetMyGameReplay(ctx, a.db, hash, matchID)
	if err != nil {
		historyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, replay)
}

func (a *app) myGameResults(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	matchID, hash := r.PathValue("match"), a.historyHash(r)
	if hash == nil || !validArchivedMatch(matchID) {
		problem(w, http.StatusNotFound, "This result isn’t available in this browser.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result, err := database.GetMyGameResults(ctx, a.db, hash, matchID)
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, http.StatusNotFound, "This result isn’t available in this browser.")
		return
	}
	if err != nil {
		historyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func validArchivedMatch(matchID string) bool {
	roomID, revision, ok := strings.Cut(matchID, ":")
	if !ok || !roomIDPattern.MatchString(roomID) || len(revision) == 0 || len(revision) > 10 {
		return false
	}
	start, err := strconv.ParseInt(revision, 10, 32)
	return err == nil && start > 0 && strconv.FormatInt(start, 10) == revision
}

func historyError(w http.ResponseWriter, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, http.StatusNotFound, "This replay isn’t available in this browser.")
		return
	}
	slog.Error("my games database request failed", "error", err)
	problem(w, http.StatusServiceUnavailable, "My Games is temporarily unavailable. Please try again.")
}
