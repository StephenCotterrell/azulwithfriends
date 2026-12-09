package httpapp

import (
	"crypto/rsa"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/golang-jwt/jwt/v5"
)

// Only the Clerk browser session and signing authority are simulated. Both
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
	enabled.Config.Handler = withBrowserStageDeal(t, pool, WithAccountPractice(pool, dist, false, nil, nil, clerk, nil, true), "/api/practice/solo-games", 2)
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
	t.Logf("%s", output)
}
