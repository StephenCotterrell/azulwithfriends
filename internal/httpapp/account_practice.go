package httpapp

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/jackc/pgx/v5"
)

type accountPractice struct {
	host      string
	stages    stageReceipts
	questions *PracticeQuestions
}

func (p *accountPractice) enabledFor(r *http.Request) bool {
	return p != nil && strings.EqualFold(r.Host, p.host)
}

func (a *app) practiceCookieName() string {
	if a.secureCookies {
		return "__Host-azul_practice_seat"
	}
	return "azul_practice_seat_local"
}

func (a *app) practiceSeat(r *http.Request) []byte {
	return practiceSeatHash(browserTokenHash(r, a.practiceCookieName()))
}

// A renamed cookie must not turn a practice player into a guest player (or
// the reverse), including when an older server reads the same sessions table.
func practiceSeatHash(tokenHash []byte) []byte {
	if len(tokenHash) == 0 {
		return nil
	}
	sum := sha256.Sum256(append([]byte("azul.practice-seat.v1\x00"), tokenHash...))
	return sum[:]
}

func (a *app) newPracticeCookie() (*http.Cookie, []byte) {
	cookie, tokenHash := newBrowserCookie(a.practiceCookieName(), a.secureCookies, sessionLifetime)
	return cookie, practiceSeatHash(tokenHash)
}

type practiceIdentityKey struct{}

func practiceIdentity(r *http.Request) (database.VerifiedHistoryIdentity, bool) {
	id, ok := r.Context().Value(practiceIdentityKey{}).(database.VerifiedHistoryIdentity)
	return id, ok
}

func (a *app) registerPractice(site *http.ServeMux) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/practice/seat", a.preparePracticeSeat)
	mux.HandleFunc("POST /api/practice/solo-games", a.createPracticeGame)
	mux.HandleFunc("GET /api/practice/rooms/{id}", a.practiceRoom)
	mux.HandleFunc("GET /api/practice/rooms/{id}/history", a.practiceHistory)
	mux.HandleFunc("GET /api/practice/rooms/{id}/coach/stage", a.stagedCapability)
	mux.HandleFunc("POST /api/practice/rooms/{id}/coach/stage", a.stageDraft)
	mux.HandleFunc("POST /api/practice/rooms/{id}/coach/stage/keep", a.keepStagedDraft)
	mux.HandleFunc("POST /api/practice/rooms/{id}/moves", a.practiceMove)
	mux.HandleFunc("POST /api/practice/rooms/{id}/undo", a.practiceUndo)
	mux.HandleFunc("POST /api/practice/rooms/{id}/close", a.practiceClose)
	protected := a.authorizedPractice(mux, 10*time.Second)
	site.Handle("GET /api/practice/", protected)
	site.Handle("POST /api/practice/", protected)
	site.Handle("POST /api/practice/rooms/{id}/coach/stage/question",
		a.authorizedPractice(http.HandlerFunc(a.askPracticeQuestion), 15*time.Second))
}

func (a *app) authorizedPractice(next http.Handler, timeout time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		privatePage(w)
		w.Header().Set("Cache-Control", "no-store")
		if !a.practice.enabledFor(r) {
			problem(w, http.StatusNotFound, "Coach practice is unavailable.")
			return
		}
		identity, ok := a.myGamesIdentity(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, practiceIdentityKey{}, identity)))
	})
}

// Prepare the credential before the first game so the same seat can retry the
// creation request if its response is lost.
func (a *app) preparePracticeSeat(w http.ResponseWriter, r *http.Request) {
	if !a.readEmptyObject(w, r) {
		return
	}
	if hash := a.practiceSeat(r); hash != nil {
		_, err := database.FindPlayer(r.Context(), a.db, hash)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]bool{"ready": true})
			return
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			databaseError(w, err)
			return
		}
	}
	if !a.allowRoomWrite(w) {
		return
	}
	cookie, hash := a.newPracticeCookie()
	if _, err := database.CreatePlayer(r.Context(), a.db, hash, "", cookie.Expires); err != nil {
		databaseError(w, err)
		return
	}
	http.SetCookie(w, cookie)
	writeJSON(w, http.StatusOK, map[string]bool{"ready": true})
}

func (a *app) createPracticeGame(w http.ResponseWriter, r *http.Request) {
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
	if !a.allowRoomWrite(w) {
		return
	}
	cookie, hash := a.newPracticeCookie()
	session := database.RoomSession{ExistingHash: a.practiceSeat(r), NewHash: hash, ExpiresAt: cookie.Expires}
	identity, _ := practiceIdentity(r)
	room, newSession, err := database.CreateAccountPractice(r.Context(), a.db, input.ID, session, identity)
	if err != nil {
		roomError(w, err)
		return
	}
	if newSession {
		http.SetCookie(w, cookie)
	}
	w.Header().Set("Location", "/practice/room/"+room.Slug)
	writeJSON(w, http.StatusCreated, room)
}

func validPracticeRoom(w http.ResponseWriter, r *http.Request) bool {
	if !validRoomKey(r.PathValue("id")) {
		roomError(w, pgx.ErrNoRows)
		return false
	}
	return true
}

func (a *app) practiceRoom(w http.ResponseWriter, r *http.Request) {
	if !validPracticeRoom(w, r) {
		return
	}
	owner, _ := practiceIdentity(r)
	room, err := database.GetPracticeRoom(r.Context(), a.db, r.PathValue("id"), a.practiceSeat(r), owner)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *app) practiceHistory(w http.ResponseWriter, r *http.Request) {
	if !validPracticeRoom(w, r) {
		return
	}
	owner, _ := practiceIdentity(r)
	history, err := database.GetPracticeHistory(r.Context(), a.db, r.PathValue("id"), a.practiceSeat(r), owner)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func (a *app) practiceMove(w http.ResponseWriter, r *http.Request) {
	var input struct {
		coachTurn
		Source *int   `json:"source"`
		Color  string `json:"color"`
		Row    *int   `json:"row"`
	}
	if !validPracticeRoom(w, r) || !a.readJSON(w, r, &input) || !input.valid(w) {
		return
	}
	if !validArchivedMatch(input.MatchID) || input.Source == nil || input.Color == "" || input.Row == nil {
		problem(w, http.StatusBadRequest, "Send the current match, source, color and destination row.")
		return
	}
	owner, _ := practiceIdentity(r)
	move := game.Move{Source: *input.Source, Color: input.Color, Row: *input.Row}
	room, err := database.PlayPracticeMove(r.Context(), a.db, r.PathValue("id"), a.practiceSeat(r), input.MatchID, input.Revision, move, owner)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *app) practiceTurn(w http.ResponseWriter, r *http.Request) (coachTurn, bool) {
	var turn coachTurn
	if !validPracticeRoom(w, r) || !a.readJSON(w, r, &turn) || !turn.valid(w) {
		return turn, false
	}
	if !validArchivedMatch(turn.MatchID) {
		problem(w, http.StatusBadRequest, "Send the current match.")
		return turn, false
	}
	return turn, true
}

func (a *app) practiceUndo(w http.ResponseWriter, r *http.Request) {
	turn, ok := a.practiceTurn(w, r)
	if !ok {
		return
	}
	owner, _ := practiceIdentity(r)
	room, err := database.UndoPracticeMove(r.Context(), a.db, r.PathValue("id"), a.practiceSeat(r), turn.MatchID, turn.Revision, owner)
	if err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *app) practiceClose(w http.ResponseWriter, r *http.Request) {
	turn, ok := a.practiceTurn(w, r)
	if !ok {
		return
	}
	owner, _ := practiceIdentity(r)
	if err := database.ClosePracticeRoom(r.Context(), a.db, r.PathValue("id"), a.practiceSeat(r), turn.MatchID, turn.Revision, owner); err != nil {
		roomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"closed": true})
}
