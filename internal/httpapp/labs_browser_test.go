package httpapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachchat"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/golang-jwt/jwt/v5"
)

// This in-process provider receives the same input as the model adapter. It
// owns no network client or credentials and selects one server-built fact.
type browserFactProvider struct {
	t     *testing.T
	calls atomic.Int32
}

func (p *browserFactProvider) Select(_ context.Context, question string, facts []coachchat.Fact) (coachchat.Selection, error) {
	call := p.calls.Add(1)
	expected := []string{"how many points would i score", "what could the bot take next", "why this line"}
	if call > int32(len(expected)) || question != expected[call-1] {
		p.t.Error("provider received an unexpected call or unnormalized question")
	}
	wire, err := json.Marshal(facts)
	if err != nil || len(facts) == 0 || len(facts) > coachchat.MaxFacts || len(wire) > coachchat.MaxFactsJSONBytes {
		p.t.Error("provider received an invalid fact packet")
	}
	for _, private := range []string{labsTestUser, "sess_LabsTester", "tester@example.test", "azul_guest_local", "Bearer ", "eyJ", "clerk.azul-labs.invalid"} {
		if strings.Contains(string(wire), private) {
			p.t.Error("provider received identity or session data")
		}
	}
	if regexp.MustCompile(`(?i)[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}`).Match(wire) {
		p.t.Error("provider received an identifier in game facts")
	}
	if call == 1 || call == 2 {
		for _, fact := range facts {
			if fact.ID != "method" && !strings.HasPrefix(fact.ID, "alternative1.") {
				p.t.Error("provider received evidence for a different selected branch")
			}
		}
	}
	if call == 1 {
		return coachchat.Selection{FactIDs: []string{"alternative1.score"}}, nil
	}
	if call == 3 {
		return coachchat.Selection{FactIDs: []string{"pick.score"}}, nil
	}
	return coachchat.Selection{FactIDs: []string{}}, nil
}

// Run with a built frontend and a local Playwright Chromium installation. All
// three origins use production handlers and offline signed Clerk sessions.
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
	key := newLabsTestKey(t)
	config := labsTestConfig(t, key)
	const host = "clerk.azul-labs.invalid"
	config.Issuer = "https://" + host
	config.PublishableKey = "pk_test_" + base64.RawStdEncoding.EncodeToString([]byte(host+"$"))
	fixtures := t.TempDir()
	provider := &browserFactProvider{t: t}
	startLabs := func(questions bool) *httptest.Server {
		server := httptest.NewUnstartedServer(nil)
		t.Cleanup(server.Close)
		config.Origin = "http://" + server.Listener.Addr().String()
		labs, err := NewLabs(config)
		if err != nil {
			t.Fatal(err)
		}
		if questions {
			path := filepath.Join(fixtures, "budget")
			if err := os.WriteFile(path, []byte("azul-coach-budget-v1\n"), 0600); err != nil {
				t.Fatal(err)
			}
			budget, err := coachchat.NewBudget(path)
			if err != nil {
				t.Fatal(err)
			}
			// Leave three requests so the actual hard-cap response is reachable
			// through a short browser scenario.
			for range coachchat.MaxBudgetRequests - 3 {
				reservation, err := budget.Reserve()
				if err != nil {
					t.Fatal(err)
				}
				if err := reservation.Finish(); err != nil {
					t.Fatal(err)
				}
			}
			if err := labs.EnableQuestions(provider, budget); err != nil {
				t.Fatal(err)
			}
		}
		server.Config.Handler = WithWorkersAndLabs(pool, dist, false, nil, nil, labs)
		server.Start()
		return server
	}
	enabled, questions := startLabs(false), startLabs(true)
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
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "XDG_CACHE_HOME", "PLAYWRIGHT_BROWSERS_PATH", "CHROMIUM_EXECUTABLE",
		"AZUL_LABS_WEBKIT_PREVIEW", "AZUL_COACH_PREVIEW_SCREENSHOTS", "AZUL_COACH_SCREENSHOTS"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Env = append(cmd.Env,
		"AZUL_LABS_TEST_DISABLED_ORIGIN="+disabled.URL,
		"AZUL_LABS_TEST_ENABLED_ORIGIN="+enabled.URL,
		"AZUL_LABS_ALLOWED_TOKEN_FILE="+writeToken("allowed", labsTestUser, enabled.URL),
		"AZUL_LABS_DENIED_TOKEN_FILE="+writeToken("unlisted", "user_UnlistedBrowserTester", enabled.URL),
		"AZUL_LABS_TEST_QUESTIONS_ORIGIN="+questions.URL,
		"AZUL_LABS_QUESTIONS_TOKEN_FILE="+writeToken("questions", labsTestUser, questions.URL),
	)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("private coaching browser check: %v\n%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("Labs browser check: %v\n%s", err, output)
	}
	if n := provider.calls.Load(); n != 3 {
		t.Fatalf("explicit browser submissions dispatched %d provider calls, want 3", n)
	}
	t.Logf("%s", output)
}
