package httpapp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/golang-jwt/jwt/v5"
)

func TestPrivateTipRoutesRequireVerifiedLabsBeforeWork(t *testing.T) {
	key := newLabsTestKey(t)
	labs, err := NewLabs(labsTestConfig(t, key))
	if err != nil {
		t.Fatal(err)
	}
	site := WithWorkersAndLabs(nil, t.TempDir(), true, nil, nil, labs)
	disabled := New(nil, t.TempDir(), true)
	token := signLabsTestToken(t, key, nil)
	const match = "6622a61e-7d0c-4151-839f-26cb9331556e:1"
	paths := []struct{ method, path, body string }{
		{"GET", "/api/labs/matches/" + match + "/final-score-tip", ""},
		{"POST", "/api/labs/solo-games", `{"id":"6622a61e-7d0c-4151-839f-26cb9331556e"}`},
	}
	for _, route := range paths {
		for _, tc := range []struct {
			handler http.Handler
			want    int
		}{
			{withCoachBearer(disabled, token), 404}, {site, 401}, {withCoachBearer(site, "invalid"), 401},
			{withCoachBearer(site, signLabsTestToken(t, key, jwt.MapClaims{"sub": "user_NotInvited"})), 403},
		} {
			w := sendRequest(tc.handler, route.method, route.path, route.body, nil)
			if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" || len(w.Result().Cookies()) != 0 {
				t.Fatalf("%s: status %d, want %d, headers %v", route.path, w.Code, tc.want, w.Header())
			}
		}
	}
	private := withCoachBearer(site, token)
	if w := sendRequest(private, "GET", "/api/labs/matches/invalid/final-score-tip", "", nil); w.Code != 404 {
		t.Fatal("malformed match reached storage")
	}
	if w := sendRequest(private, "POST", "/api/labs/solo-games", `{"id":"6622a61e-7d0c-4151-839f-26cb9331556e","level":"master"}`, nil); w.Code != 400 {
		t.Fatal("client selected a private-game difficulty")
	}
	if w := sendRequest(private, "GET", "/api/matches/"+match+"/final-score-tip", "", nil); w.Code != 404 {
		t.Fatal("unprotected tip route is registered")
	}
	labs.tipBusy.Store(true)
	w := sendRequest(private, "GET", paths[0].path, "", nil)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("overlapping tip request was not bounded")
	}
}

func TestPrivateFinalScoreTipUsesOnlyOwnedCompletedArchive(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	key := newLabsTestKey(t)
	config := labsTestConfig(t, key)
	const other = "user_SecondInvited"
	config.AllowedUserIDs += "," + other
	labs, err := NewLabs(config)
	if err != nil {
		t.Fatal(err)
	}
	dist := t.TempDir()
	site := WithAccountsAndLabs(pool, dist, true, nil, nil, labs.auth, labs)
	token := signLabsTestToken(t, key, nil)
	owner := withCoachBearer(site, token)
	another := withCoachBearer(site, signLabsTestToken(t, key, jwt.MapClaims{"sub": other}))
	browser := sendRequest(site, "POST", "/api/my-games/browser", "{}", nil).Result().Cookies()[0]
	outsider := sendRequest(site, "POST", "/api/my-games/browser", "{}", nil).Result().Cookies()[0]
	const id = "6622a61e-7d0c-4151-839f-26cb9331556e"
	created := sendRequest(owner, "POST", "/api/labs/solo-games", `{"id":"`+id+`"}`, browser)
	host := created.Result().Cookies()
	if created.Code != 201 || len(host) != 1 || created.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("private start %d: %s", created.Code, created.Body)
	}
	room := readGameRoom(t, created)
	if room.Game == nil || !room.Game.PrivateSolo || room.Game.Variant != game.ClassicSize || room.Seats[1].BotLevel != game.BotBeginner {
		t.Fatal("unexpected private game")
	}
	match := room.Game.MatchID
	tipPath := func(match string) string { return "/api/labs/matches/" + match + "/final-score-tip" }
	get := func(h http.Handler, match string, c *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		w := sendRequest(h, "GET", tipPath(match), "", c)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cached private tip response")
		}
		return w
	}
	if w := get(owner, match, browser); w.Code != 404 {
		t.Fatal("active game returned a tip")
	}

	// A deliberate first floor placement guarantees at least one instructive
	// legal alternative, independent of the random first factory deal.
	var floor *game.Move
	for _, m := range room.Game.LegalMoves {
		if m.Row == 0 {
			floor = &m
			break
		}
	}
	if floor == nil {
		t.Fatal("no legal floor move in initial human turn")
	}
	playPath := "/api/rooms/" + room.Slug
	next := readGameRoom(t, sendRequest(site, "POST", playPath+"/moves", moveBody(t, room.Game.Revision, *floor), host[0])).Game
	final := finishBotGame(t, site, playPath, host[0], next)
	for _, tc := range []struct {
		h    http.Handler
		c    *http.Cookie
		want int
	}{
		{site, browser, 401}, {owner, nil, 404}, {owner, host[0], 404}, {owner, outsider, 404}, {another, browser, 404},
	} {
		if w := get(tc.h, match, tc.c); w.Code != tc.want {
			t.Fatalf("archived owner/seat guard = %d, want %d", w.Code, tc.want)
		}
	}
	tip := get(owner, match, browser)
	var result struct {
		MatchID  string
		Revision int
		Tip      *game.FinalScoreTip
	}
	if tip.Code != 200 || json.Unmarshal(tip.Body.Bytes(), &result) != nil || result.MatchID != match || result.Revision != final.Revision || result.Tip == nil {
		t.Fatalf("invalid selected result: %d %s", tip.Code, tip.Body)
	}
	history := getHistory(t, site, playPath, host[0], final)
	idx := result.Tip.DraftEventIndex
	if idx <= 0 || idx >= len(history.Events) || result.Tip.PreEventIndex != idx-1 || history.Events[idx].Table.LastMove == nil ||
		history.Events[idx].Table.LastMove.Move != result.Tip.Actual.Move || history.Events[idx].Table.LastMove.Seat != 1 {
		t.Fatal("tip points to a different draft")
	}
	raw := tip.Body.String()
	for _, field := range []string{`"history":`, `"events":`, `"names":`, "privateCoachOwnerV1", labsTestUser} {
		if strings.Contains(raw, field) {
			t.Fatalf("private response contained %q", field)
		}
	}
	for _, path := range []string{"/results", "/replay"} {
		got := sendRequest(site, "GET", "/api/my-games/"+match+path, "", browser)
		if got.Code != 200 || strings.Contains(got.Body.String(), "coachTipEligible") || strings.Contains(got.Body.String(), `"tip":`) || strings.Contains(got.Body.String(), "privateCoachOwnerV1") {
			t.Fatal("private fields leaked into ordinary archive")
		}
	}
	// An account claim permits cross-device access, but the ordinary signed
	// account response only hints when the same Labs flag/identity also passes.
	claim := "/api/my-games/account/claim"
	confirmation := sendRequest(owner, "GET", claim, "", browser)
	if got := sendRequest(owner, "POST", claim, confirmation.Body.String(), browser); got.Code != 200 {
		t.Fatalf("claim %d: %s", got.Code, got.Body)
	}
	accountPath := "/api/my-games/account/" + match + "/results"
	account := sendRequest(owner, "GET", accountPath, "", nil)
	if account.Code != 200 || !strings.Contains(account.Body.String(), `"coachTipEligible":true`) || strings.Contains(account.Body.String(), `"tip":`) {
		t.Fatal("missing or unsafe account-only discovery hint")
	}
	noLabs := withCoachBearer(WithMyGamesAccounts(pool, dist, true, nil, nil, labs.auth), token)
	if w := sendRequest(noLabs, "GET", accountPath, "", nil); w.Code != 200 || strings.Contains(w.Body.String(), "coachTipEligible") {
		t.Fatal("disabled Labs exposed account hint")
	}
	if w := get(owner, match, nil); w.Code != 200 || w.Body.String() != raw {
		t.Fatal("linked account did not recover the same immutable tip")
	}
	rematch := readGameRoom(t, sendRequest(site, "POST", playPath+"/rematch", fmt.Sprintf(`{"revision":%d}`, final.Revision), host[0])).Game
	if rematch.MatchID == match || get(owner, rematch.MatchID, nil).Code != 404 || get(owner, match, nil).Body.String() != raw {
		t.Fatal("tip followed a room into its rematch")
	}
	// Even an otherwise owned row carrying proof must pass the engine's
	// public replay validation. No cached success may answer after corruption.
	_, err = pool.Exec(t.Context(), `UPDATE my_games SET replay=jsonb_set(replay,'{events,0,table,players,0,score}','23') WHERE match_id=$1`, match)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(owner, match, nil); w.Code != 404 || reflect.DeepEqual(w.Body.Bytes(), tip.Body.Bytes()) {
		t.Fatal("corrupt replay returned a tip")
	}
}
