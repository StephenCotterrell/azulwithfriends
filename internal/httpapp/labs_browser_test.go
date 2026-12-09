package httpapp

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/golang-jwt/jwt/v5"
)

// The first deliberate question fails. The next two choose a supplied fact;
// the browser holds one response to exercise stale explanations.
type browserStageExplainer struct{ calls atomic.Int32 }

func (p *browserStageExplainer) Explain(_ context.Context, facts []game.StagedCoachFact) ([]string, error) {
	if p.calls.Add(1) == 1 {
		return nil, errors.New("local fixture provider unavailable")
	}
	for _, fact := range facts {
		if fact.ID == "played.score" {
			return []string{fact.ID}, nil
		}
	}
	return nil, errors.New("expected the rule engine’s score fact")
}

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

	// The explanation gate admits only a single development identity. Keep
	// the ordinary two-invitee server to test provenance across valid owners.
	staged := httptest.NewUnstartedServer(nil)
	t.Cleanup(staged.Close)
	stageConfig := config
	stageConfig.Origin = "http://" + staged.Listener.Addr().String()
	stageConfig.AllowedUserIDs = labsTestUser
	stageLabs, err := NewLabs(stageConfig)
	if err != nil {
		t.Fatal(err)
	}
	explainer := &browserStageExplainer{}
	if err := stageLabs.EnableStagedExplanations(explainer); err != nil {
		t.Fatal(err)
	}
	staged.Config.Handler = WithAccountsAndLabs(pool, dist, false, nil, nil, stageLabs.auth, stageLabs)
	staged.Start()

	fixtures := t.TempDir()
	writeToken := func(name, user, origin string) string {
		token := signLabsTestToken(t, key, jwt.MapClaims{"iss": config.Issuer, "azp": origin, "sub": user})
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
		"AZUL_LABS_ALLOWED_TOKEN_FILE="+writeToken("allowed", labsTestUser, enabled.URL),
		"AZUL_LABS_OTHER_INVITED_TOKEN_FILE="+writeToken("other-invitee", otherInvitee, enabled.URL),
		"AZUL_LABS_DENIED_TOKEN_FILE="+writeToken("unlisted", "user_UnlistedBrowserTester", enabled.URL),
		"AZUL_LABS_STAGED_ORIGIN="+staged.URL,
		"AZUL_LABS_STAGED_OWNER_FILE="+writeToken("staged-owner", labsTestUser, staged.URL),
		"AZUL_LABS_STAGED_DENIED_FILE="+writeToken("staged-denied", otherInvitee, staged.URL),
	)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("private coaching browser check: %v\n%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("Labs browser check: %v\n%s", err, output)
	}
	if n := explainer.calls.Load(); n != 3 {
		t.Fatalf("stage explanation calls = %d; want exactly three deliberate requests", n)
	}
	t.Logf("%s", output)
}
