package httpapp

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func TestMyGamesBrowserCredential(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := New(pool, t.TempDir(), true)
	const browserPath = "/api/my-games/browser"
	const name = "__Host-azul_history"

	foreign := httptest.NewRequest("POST", "https://game.example"+browserPath, strings.NewReader("{}"))
	foreign.Header.Set("Content-Type", "application/json")
	foreign.Header.Set("Origin", "https://foreign.example")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, foreign)
	if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
		t.Fatalf("cross-origin request issued a credential: %d %s", w.Code, w.Body)
	}

	unknown := &http.Cookie{Name: name, Value: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}
	created := sendRequest(handler, "POST", browserPath, "{}", unknown)
	cookies := created.Result().Cookies()
	if created.Code != http.StatusCreated || len(cookies) != 1 {
		t.Fatalf("browser setup failed: %d %s", created.Code, created.Body)
	}
	cookie := cookies[0]
	if cookie.Name != name || cookie.Value == unknown.Value || !cookie.HttpOnly || !cookie.Secure ||
		cookie.Path != "/" || cookie.Domain != "" || cookie.SameSite != http.SameSiteLaxMode ||
		cookie.MaxAge != int(historyCookieLifetime.Seconds()) {
		t.Fatalf("unexpected history cookie attributes for %s", cookie.Name)
	}
	retry := sendRequest(handler, "POST", browserPath, "{}", cookie)
	if retry.Code != http.StatusOK || len(retry.Result().Cookies()) != 0 {
		t.Fatalf("browser setup retry rotated the credential: %d %s", retry.Code, retry.Body)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE history_guests SET expires_at = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	renewed := sendRequest(handler, "POST", browserPath, "{}", cookie)
	renewedCookies := renewed.Result().Cookies()
	if renewed.Code != http.StatusCreated || len(renewedCookies) != 1 || renewedCookies[0].Value == cookie.Value {
		t.Fatalf("expired browser credential was reused: %d %s", renewed.Code, renewed.Body)
	}
}

func TestMyGamesRoutesArePrivate(t *testing.T) {
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<div id=\"root\"></div>"), 0600); err != nil {
		t.Fatal(err)
	}
	handler := New(nil, dist, true)
	match := "c31b16ac-f8fa-40c5-a82f-5a9ceebdadf1:1"

	for _, path := range []string{"/my-games", "/my-games/", "/my-games/" + match + "/replay", "/my-games/" + match + "/replay/",
		"/my-games/" + match + "/results", "/my-games/" + match + "/results/",
		"/my-games/account/" + match + "/results", "/my-games/account/" + match + "/results/"} {
		got := sendRequest(handler, "GET", path, "", nil)
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "root") ||
			got.Header().Get("Referrer-Policy") != "no-referrer" ||
			got.Header().Get("X-Robots-Tag") != "noindex, nofollow" ||
			got.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("unexpected private shell at %s: %d %v", path, got.Code, got.Header())
		}
	}
	seat := &http.Cookie{Name: "__Host-azul_guest", Value: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}
	list := sendRequest(handler, "GET", "/api/my-games", "", seat)
	if list.Code != http.StatusOK || strings.TrimSpace(list.Body.String()) != `{"matches":[]}` || list.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("seat cookie changed history access: %d %s", list.Code, list.Body)
	}
	results := sendRequest(handler, "GET", "/api/my-games/"+match+"/results", "", seat)
	if results.Code != http.StatusNotFound || results.Header().Get("Cache-Control") != "no-store" ||
		results.Header().Get("X-Robots-Tag") != "noindex, nofollow" || results.Header().Get("Referrer-Policy") != "no-referrer" ||
		len(results.Result().Cookies()) != 0 {
		t.Fatalf("unexpected response to seat-only results lookup: %d %s", results.Code, results.Body)
	}
	replay := sendRequest(handler, "GET", "/api/my-games/"+match+"/replay", "", seat)
	if replay.Code != http.StatusNotFound || replay.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("seat cookie allowed private replay lookup: %d %s", replay.Code, replay.Body)
	}
}

func TestMyGamesRecentRoomsUseOnlyTheSeatCredential(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	handler := New(pool, t.TempDir(), true)
	read := func(cookie *http.Cookie) []database.RecentRoom {
		t.Helper()
		response := sendRequest(handler, http.MethodGet, "/api/my-games/recent-rooms", "", cookie)
		var recent struct {
			Rooms []database.RecentRoom `json:"rooms"`
		}
		decoder := json.NewDecoder(response.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&recent); err != nil || response.Code != http.StatusOK || recent.Rooms == nil ||
			len(response.Result().Cookies()) != 0 || response.Header().Get("Cache-Control") != "no-store" ||
			response.Header().Get("Referrer-Policy") != "no-referrer" || response.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
			t.Fatalf("recent rooms response status %d, rooms %+v, headers %v, decode err %v", response.Code, recent.Rooms, response.Header(), err)
		}
		return recent.Rooms
	}
	created := sendRequest(handler, http.MethodPost, "/api/rooms", `{}`, nil)
	room := readGameRoom(t, created)
	host := created.Result().Cookies()[0]
	if rooms := read(host); len(rooms) != 1 || rooms[0].State != "waiting" || rooms[0].Slug != room.Slug ||
		rooms[0].Variant != game.ClassicSize || rooms[0].OpponentName != "" || rooms[0].MatchID != "" || rooms[0].ActivityAt.IsZero() {
		t.Fatalf("unexpected waiting room: %+v", rooms)
	}
	history := sendRequest(handler, http.MethodPost, "/api/my-games/browser", `{}`, nil)
	if history.Code != http.StatusCreated || len(history.Result().Cookies()) != 1 {
		t.Fatalf("could not prepare history credential: %d", history.Code)
	}
	if rooms := read(history.Result().Cookies()[0]); len(rooms) != 0 {
		t.Fatalf("history cookie should not grant seat access: %+v", rooms)
	}
	if rooms := read(nil); len(rooms) != 0 {
		t.Fatalf("anonymous visitor can see recent rooms: %+v", rooms)
	}
	base := "/api/rooms/" + room.Slug
	readGameRoom(t, sendRequest(handler, http.MethodPost, base+"/bot", `{"enabled":true,"level":"beginner"}`, host))
	started := readGameRoom(t, sendRequest(handler, http.MethodPost, base+"/start", `{}`, host))
	if rooms := read(host); len(rooms) != 1 || rooms[0].State != "active" || rooms[0].MatchID != started.Game.MatchID ||
		rooms[0].OpponentName != "Azul Bot" || rooms[0].BotLevel != game.BotBeginner {
		t.Fatalf("unexpected active room: %+v", rooms)
	}
}
