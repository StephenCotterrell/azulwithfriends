package httpapp

import (
	"context"
	"encoding/base64"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/golang-jwt/jwt/v5"
)

// Run with a built frontend and a local Playwright Chromium installation.
// Both servers use the production handlers. Only the Clerk browser session
// and the test-only signing authority are supplied by the fixture.
func TestPrivateLabsInBrowser(t *testing.T) {
	if os.Getenv("AZUL_LABS_BROWSER_TEST") != "1" {
		t.Skip("set AZUL_LABS_BROWSER_TEST=1 to run the browser check")
	}
	dist := filepath.Join("..", "..", "web", "dist")
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err != nil {
		t.Fatal("build the frontend before running the Labs browser check")
	}
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	disabled := httptest.NewServer(New(pool, dist, false))
	t.Cleanup(disabled.Close)
	enabled := httptest.NewUnstartedServer(nil)
	t.Cleanup(enabled.Close)
	key := newLabsTestKey(t)
	config := labsTestConfig(t, key)
	const otherInvitee = "user_AnotherInvitedBrowserTester"
	config.AllowedUserIDs += "," + otherInvitee
	const host = "clerk.azul-labs.invalid"
	config.Issuer = "https://" + host
	config.PublishableKey = "pk_test_" + base64.RawStdEncoding.EncodeToString([]byte(host+"$"))
	config.Origin = "http://" + enabled.Listener.Addr().String()
	labs, err := NewLabs(config)
	if err != nil {
		t.Fatal(err)
	}
	enabled.Config.Handler = WithAccountsAndLabs(pool, dist, false, nil, nil, labs.auth, labs)
	enabled.Start()

	fixtures := t.TempDir()
	writeToken := func(name, user string) string {
		token := signLabsTestToken(t, key, jwt.MapClaims{"iss": config.Issuer, "azp": config.Origin, "sub": user})
		path := filepath.Join(fixtures, name)
		if err := os.WriteFile(path, []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Bound the real game, replay and deliberately delayed response scenarios
	// independently of the package-wide Go test timeout.
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join("..", "..", "qa", "render", "labs.mjs"))
	cmd.Env = append(os.Environ(),
		"AZUL_LABS_TEST_DISABLED_ORIGIN="+disabled.URL,
		"AZUL_LABS_TEST_ENABLED_ORIGIN="+enabled.URL,
		"AZUL_LABS_ALLOWED_TOKEN_FILE="+writeToken("allowed", labsTestUser),
		"AZUL_LABS_OTHER_INVITED_TOKEN_FILE="+writeToken("other-invitee", otherInvitee),
		"AZUL_LABS_DENIED_TOKEN_FILE="+writeToken("unlisted", "user_UnlistedBrowserTester"),
	)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("private coaching browser check: %v\n%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("Labs browser check: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
