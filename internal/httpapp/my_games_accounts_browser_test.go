package httpapp

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachchat"
	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/golang-jwt/jwt/v5"
)

// The first two questions demonstrate success for separate verified accounts.
// The third simulates a definitive provider error. Playwright holds the fourth
// successful response while its owner discards the reviewed move.
type browserPracticeSelector struct{ calls atomic.Int32 }

func (p *browserPracticeSelector) Select(_ context.Context, question string, facts []coachchat.Fact) (coachchat.Selection, error) {
	call := p.calls.Add(1)
	want, ok := coachchat.NormalizeQuestion("How would this affect my score?")
	if !ok || question != want || len(facts) != 1 || facts[0].ID != "played.score" || facts[0].Text == "" {
		return coachchat.Selection{}, errors.New("expected the normalized topic and only its public score evidence")
	}
	if call == 3 {
		return coachchat.Selection{}, errors.New("fixture provider unavailable")
	}
	return coachchat.Selection{FactIDs: []string{facts[0].ID}}, nil
}

// The browser session, signing authority, and optional question provider are simulated. Both
// servers use the production HTTP handlers, built React app and PostgreSQL.
func TestMyGamesAccountsInBrowser(t *testing.T) {
	if os.Getenv("AZUL_MY_GAMES_ACCOUNT_BROWSER_TEST") != "1" {
		t.Skip("set AZUL_MY_GAMES_ACCOUNT_BROWSER_TEST=1 to run the browser check")
	}
	dist := filepath.Join("..", "..", "web", "dist")
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err != nil {
		t.Fatal("build the frontend before running the browser check")
	}
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	disabled := httptest.NewServer(New(pool, dist, false))
	t.Cleanup(disabled.Close)
	enabled := httptest.NewUnstartedServer(nil)
	t.Cleanup(enabled.Close)
	config, key := clerkVerifierFixture(t, "https://clerk.azul-history.invalid", "http://"+enabled.Listener.Addr().String(), "pk_test_")
	clerk, err := NewClerkAuth(config)
	if err != nil {
		t.Fatal(err)
	}
	const paidA, paidB = "user_PracticeBrowserPaidA", "user_PracticeBrowserPaidB"
	selector := &browserPracticeSelector{}
	questions, err := NewPracticeQuestions(paidA+","+paidB, selector, database.PracticeQuestionLimits{Global: 12, PerAccount: 6})
	if err != nil {
		t.Fatal(err)
	}
	handler := WithPracticeQuestions(pool, dist, false, nil, nil, clerk, nil, true, questions)
	enabled.Config.Handler = withBrowserStageDeal(t, pool, handler, "/api/practice/solo-games", 4)
	enabled.Start()

	_, unrelatedKey := clerkVerifierFixture(t, config.Issuer, config.Origin, "pk_test_")
	now := time.Now()
	type session struct {
		Token  string        `json:"token"`
		Claims jwt.MapClaims `json:"claims"`
	}
	makeSession := func(signing *rsa.PrivateKey, user, sid string) session {
		claims := jwt.MapClaims{
			"iss": config.Issuer, "azp": config.Origin, "sub": user, "sid": sid, "sts": "active",
			"iat": now.Add(-time.Second).Unix(), "nbf": now.Add(-time.Second).Unix(),
			"exp": now.Add(5 * time.Minute).Unix(),
		}
		token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(signing)
		if err != nil {
			t.Fatal(err)
		}
		return session{token, claims}
	}
	sessions, err := json.Marshal(map[string]session{
		"paidA":      makeSession(key, paidA, "sess_PracticeBrowserPaidA"),
		"paidB":      makeSession(key, paidB, "sess_PracticeBrowserPaidB"),
		"owner":      makeSession(key, "user_HistoryBrowserOwner", "sess_HistoryBrowserFirst"),
		"elsewhere":  makeSession(key, "user_HistoryBrowserOwner", "sess_HistoryBrowserSecond"),
		"other":      makeSession(key, "user_HistoryBrowserOther", "sess_HistoryBrowserOther"),
		"unverified": makeSession(unrelatedKey, "user_HistoryBrowserOwner", "sess_HistoryBrowserUnverified"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sessionFile := filepath.Join(t.TempDir(), "synthetic-sessions.json")
	if err := os.WriteFile(sessionFile, sessions, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", filepath.Join("..", "..", "qa", "render", "my-games-accounts.mjs"))
	cmd.Env = append(os.Environ(),
		"AZUL_MY_GAMES_ACCOUNT_TEST_DISABLED_ORIGIN="+disabled.URL,
		"AZUL_MY_GAMES_ACCOUNT_TEST_ORIGIN="+enabled.URL,
		"AZUL_MY_GAMES_ACCOUNT_TEST_SESSIONS="+sessionFile,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("My Games account browser check: %v\n%s", err, output)
	}
	if calls := selector.calls.Load(); calls != 4 {
		t.Fatalf("fake question provider got %d calls, want four deliberate submissions", calls)
	}
	t.Logf("%s", output)
}
