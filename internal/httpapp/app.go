package httpapp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/turnpush"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const sessionLifetime = 30 * 24 * time.Hour

type app struct {
	push          *turnpush.Service
	clockChanges  chan<- struct{}
	db            *pgxpool.Pool
	secureCookies bool
	cookieName    string
	origins       *http.CrossOriginProtection
	creations     creationWindow
	historyGuests creationWindow
	clerk         *ClerkAuth
	labs          *Labs
	practice      *accountPractice
}

func New(db *pgxpool.Pool, dist string, secureCookies bool) http.Handler {
	return WithWorkers(db, dist, secureCookies, nil, nil)
}

func WithWorkers(db *pgxpool.Pool, dist string, secureCookies bool, push *turnpush.Service, clockChanges chan<- struct{}) http.Handler {
	return WithMyGamesAccounts(db, dist, secureCookies, push, clockChanges, nil)
}

func WithMyGamesAccounts(db *pgxpool.Pool, dist string, secureCookies bool, push *turnpush.Service, clockChanges chan<- struct{}, clerk *ClerkAuth) http.Handler {
	return WithAccountsAndLabs(db, dist, secureCookies, push, clockChanges, clerk, nil)
}

func WithWorkersAndLabs(db *pgxpool.Pool, dist string, secureCookies bool, push *turnpush.Service, clockChanges chan<- struct{}, labs *Labs) http.Handler {
	return WithAccountsAndLabs(db, dist, secureCookies, push, clockChanges, nil, labs)
}

func WithAccountsAndLabs(db *pgxpool.Pool, dist string, secureCookies bool, push *turnpush.Service, clockChanges chan<- struct{}, clerk *ClerkAuth, labs *Labs) http.Handler {
	return WithAccountPractice(db, dist, secureCookies, push, clockChanges, clerk, labs, false)
}

func WithAccountPractice(db *pgxpool.Pool, dist string, secureCookies bool, push *turnpush.Service, clockChanges chan<- struct{}, clerk *ClerkAuth, labs *Labs, enabled bool) http.Handler {
	return WithPracticeQuestions(db, dist, secureCookies, push, clockChanges, clerk, labs, enabled, nil)
}

func WithPracticeQuestions(db *pgxpool.Pool, dist string, secureCookies bool, push *turnpush.Service, clockChanges chan<- struct{}, clerk *ClerkAuth, labs *Labs, enabled bool, questions *PracticeQuestions) http.Handler {
	a := &app{db: db, push: push, clockChanges: clockChanges, secureCookies: secureCookies, cookieName: "__Host-azul_guest", origins: http.NewCrossOriginProtection(), clerk: clerk, labs: labs}
	if enabled && clerk != nil && (secureCookies || strings.HasPrefix(clerk.origin, "http://")) {
		_, host, _ := strings.Cut(clerk.origin, "://")
		a.practice = &accountPractice{host: host, questions: questions}
	}
	if !secureCookies {
		a.cookieName = "azul_guest_local"
	}
	mux := http.NewServeMux()
	a.registerPractice(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/session", a.saveSession)
	mux.HandleFunc("POST /api/session/guest", a.ensureGuestSession)
	mux.HandleFunc("POST /api/my-games/browser", a.prepareHistoryBrowser)
	mux.HandleFunc("GET /api/my-games", a.listMyGames)
	mux.HandleFunc("GET /api/my-games/recent-rooms", a.listRecentRooms)
	mux.HandleFunc("GET /api/my-games/{match}/replay", a.myGameReplay)
	mux.HandleFunc("GET /api/my-games/{match}/results", a.myGameResults)
	mux.HandleFunc("GET /api/my-games/account/config", a.myGamesAccountConfig)
	mux.HandleFunc("GET /api/my-games/account", a.listAccountMyGames)
	mux.HandleFunc("GET /api/my-games/account/{match}/replay", a.accountMyGameReplay)
	mux.HandleFunc("GET /api/my-games/account/{match}/results", a.accountMyGameResults)
	mux.HandleFunc("GET /api/my-games/account/claim", a.countGuestClaim)
	mux.HandleFunc("POST /api/my-games/account/claim", a.claimGuestHistory)
	mux.HandleFunc("GET /api/turn-alerts/config", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"publicKey": push.PublicKey()})
	})
	mux.HandleFunc("POST /api/turn-alerts/status", a.turnAlertStatus)
	mux.HandleFunc("POST /api/turn-alerts/unsubscribe", a.turnAlertStatus)
	mux.HandleFunc("POST /api/rooms/{id}/turn-alerts", a.subscribeTurns)
	mux.HandleFunc("GET /api/me", a.me)
	mux.HandleFunc("GET /api/lobby", a.lobby)
	mux.HandleFunc("GET /api/experimental/resume", a.experimentalResume)
	mux.HandleFunc("POST /api/solo-games", a.createSoloGame)
	mux.HandleFunc("POST /api/rooms", a.saveRoom)
	mux.HandleFunc("GET /api/rooms/{id}", a.getRoom)
	mux.HandleFunc("GET /api/rooms/{id}/history", a.getHistory)
	mux.HandleFunc("POST /api/rooms/{id}/join", a.saveRoom)
	mux.HandleFunc("POST /api/rooms/{id}/listing", a.setRoomListing)
	mux.HandleFunc("POST /api/rooms/{id}/bot", a.setRoomBot)
	mux.HandleFunc("POST /api/rooms/{id}/start", a.startGame)
	mux.HandleFunc("POST /api/rooms/{id}/rematch", a.rematchGame)
	mux.HandleFunc("POST /api/rooms/{id}/rematch-offer", a.respondToRematch)
	mux.HandleFunc("POST /api/rooms/{id}/close", a.closeBotGame)
	mux.HandleFunc("POST /api/rooms/{id}/moves", a.playMove)
	mux.HandleFunc("POST /api/rooms/{id}/undo", a.undoMove)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) {
		problem(w, http.StatusNotFound, "Unknown API endpoint.")
	})
	files := staticFiles(http.Dir(dist))
	mux.Handle("GET /practice/room/{id}", files)
	mux.Handle("GET /practice/room/{id}/{$}", files)
	mux.Handle("GET /room/{id}", files)
	mux.Handle("GET /room/{id}/{$}", files)
	mux.Handle("GET /r/{id}", files)
	mux.Handle("GET /r/{id}/{$}", files)
	mux.Handle("GET /experimental", files)
	mux.Handle("GET /experimental/{$}", files)
	mux.Handle("GET /experimental/room/{id}", files)
	mux.Handle("GET /experimental/room/{id}/{$}", files)
	mux.Handle("GET /my-games", files)
	mux.Handle("GET /my-games/{$}", files)
	mux.Handle("GET /my-games/{match}/replay", files)
	mux.Handle("GET /my-games/{match}/results", files)
	mux.Handle("GET /my-games/{match}/replay/{$}", files)
	mux.Handle("GET /my-games/{match}/results/{$}", files)
	mux.Handle("GET /my-games/account/{match}/replay", files)
	mux.Handle("GET /my-games/account/{match}/results", files)
	mux.Handle("GET /my-games/account/{match}/replay/{$}", files)
	mux.Handle("GET /my-games/account/{match}/results/{$}", files)
	mux.Handle("GET /", files)
	return labs.routes(mux, a)
}

func (a *app) wakeClockWorker(room database.Room) {
	if room.ClockRules != nil {
		select {
		case a.clockChanges <- struct{}{}:
		default:
		}
	}
}

func staticFiles(dir http.Dir) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		isInvitation := r.PathValue("id") != ""
		isLabs := name == "/labs" || name == "/labs/"
		isMyGames := name == "/my-games" || name == "/my-games/" || r.PathValue("match") != ""
		if isInvitation || isMyGames || isLabs {
			privatePage(w)
		}
		if name == "/" || name == "/learn" || name == "/learn/" || name == "/experimental" || name == "/experimental/" || isInvitation || isMyGames || isLabs {
			name = "/index.html"
		}
		file, err := dir.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		if isMyGames {
			w.Header().Set("Cache-Control", "no-store")
		}
		if strings.HasPrefix(name, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeContent(w, r, info.Name(), info.ModTime(), file)
	}
}

func privatePage(w http.ResponseWriter) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func problem(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

type playerResponse struct {
	Player *database.Player `json:"player"`
}

func (a *app) sessionHash(r *http.Request) []byte {
	return browserTokenHash(r, a.cookieName)
}

func browserTokenHash(r *http.Request, name string) []byte {
	cookie, err := r.Cookie(name)
	if err != nil || len(cookie.Value) != 43 {
		return nil
	}
	token, err := base64.RawURLEncoding.Strict().DecodeString(cookie.Value)
	if err != nil || len(token) != 32 {
		return nil
	}
	hash := sha256.Sum256(token)
	return hash[:]
}

func databaseError(w http.ResponseWriter, err error) {
	slog.Error("guest session database request failed", "error", err)
	problem(w, http.StatusServiceUnavailable, "Your guest session couldn't be loaded or saved. Please try again.")
}

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	hash := a.sessionHash(r)
	if hash == nil {
		writeJSON(w, http.StatusOK, playerResponse{})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	player, err := database.FindPlayer(ctx, a.db, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusOK, playerResponse{})
		return
	}
	if err != nil {
		databaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, playerResponse{&player})
}

func (a *app) readJSON(w http.ResponseWriter, r *http.Request, input any) bool {
	if err := a.origins.Check(r); err != nil {
		problem(w, http.StatusForbidden, "Please make this request from the game site.")
		return false
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "Send a JSON request.")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil || decoder.Decode(new(any)) != io.EOF {
		problem(w, http.StatusBadRequest, "Send one JSON object with the expected fields.")
		return false
	}
	return true
}

// Establish the guest before starting a solo game. The browser then has the
// host credential even if the response containing the new room is lost.
func (a *app) ensureGuestSession(w http.ResponseWriter, r *http.Request) {
	if !a.readEmptyObject(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if hash := a.sessionHash(r); hash != nil {
		player, err := database.FindPlayer(ctx, a.db, hash)
		if err == nil {
			writeJSON(w, http.StatusOK, playerResponse{&player})
			return
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			databaseError(w, err)
			return
		}
	}
	a.createGuestSession(w, ctx, "")
}

func (a *app) saveSession(w http.ResponseWriter, r *http.Request) {
	var input struct {
		DisplayName string `json:"displayName"`
	}
	if !a.readJSON(w, r, &input) {
		return
	}
	name := strings.TrimSpace(input.DisplayName)
	if name == "" || utf8.RuneCountInString(name) > 24 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		problem(w, http.StatusBadRequest, "Choose a name between 1 and 24 characters without control characters.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if hash := a.sessionHash(r); hash != nil {
		player, err := database.RenamePlayer(ctx, a.db, hash, name)
		if err == nil {
			writeJSON(w, http.StatusOK, playerResponse{&player})
			return
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			databaseError(w, err)
			return
		}
	}
	a.createGuestSession(w, ctx, name)
}

func (a *app) createGuestSession(w http.ResponseWriter, ctx context.Context, name string) {
	if !a.allowCreation(time.Now()) {
		w.Header().Set("Retry-After", "60")
		problem(w, http.StatusTooManyRequests, "Too many guests are joining. Try again in a minute.")
		return
	}
	cookie, hash := a.newGuestCookie()
	player, err := database.CreatePlayer(ctx, a.db, hash, name, cookie.Expires)
	if err != nil {
		databaseError(w, err)
		return
	}
	http.SetCookie(w, cookie)
	writeJSON(w, http.StatusCreated, playerResponse{&player})
}

func (a *app) newGuestCookie() (*http.Cookie, []byte) {
	return newBrowserCookie(a.cookieName, a.secureCookies, sessionLifetime)
}

func newBrowserCookie(name string, secure bool, lifetime time.Duration) (*http.Cookie, []byte) {
	token := make([]byte, 32)
	rand.Read(token)
	hash := sha256.Sum256(token)
	cookie := &http.Cookie{
		Name: name, Value: base64.RawURLEncoding.EncodeToString(token), Path: "/",
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
		MaxAge: int(lifetime.Seconds()), Expires: time.Now().Add(lifetime).UTC(),
	}
	return cookie, hash[:]
}

// Bound anonymous writes on the single public instance without trusting forwarded IPs.
func (a *app) allowCreation(now time.Time) bool {
	return a.creations.allow(now)
}

type creationWindow struct {
	mu    sync.Mutex
	end   time.Time
	count int
}

func (c *creationWindow) allow(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !now.Before(c.end) {
		c.end = now.Add(time.Minute)
		c.count = 0
	}
	if c.count >= 60 {
		return false
	}
	c.count++
	return true
}
