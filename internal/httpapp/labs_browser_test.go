package httpapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The fake can select only from the complementary lessons sent by the server.
// Its second reply deliberately attempts to return the old base score fact.
type browserStageExplainer struct {
	calls atomic.Int32
	t     *testing.T
}

func (p *browserStageExplainer) Explain(_ context.Context, lessons []game.StagedCoachFact) ([]string, error) {
	call := p.calls.Add(1)
	var floor bool
	for _, lesson := range lessons {
		if !game.IsStagedLessonID(lesson.ID) || lesson.Text == "" {
			p.t.Errorf("non-lesson reached simulated provider: %q", lesson.ID)
		}
		floor = floor || lesson.ID == "lesson.floor"
	}
	if len(lessons) < 2 || !floor {
		return nil, errors.New("expected a choice of complementary lessons including the floor effect")
	}
	if call == 2 {
		return []string{"played.score"}, nil
	}
	return []string{"lesson.floor"}, nil
}

// Replace only newly enrolled rooms' random opening deals in this isolated test.
// Labs keeps its signed history proof; Practice keeps its account owner in the
// game state. Production creates the rooms, seats and cookies before this runs.
func withBrowserStageDeal(t *testing.T, pool *pgxpool.Pool, handler http.Handler, createPath string, limit int32) http.Handler {
	t.Helper()
	deal := stagedFixtureDeal([][]string{
		{"blue", "red", "white", "black"}, {"black", "blue", "red", "white"},
		{"red", "white", "blue", "black"}, {"white", "red", "black", "blue"},
		{"yellow", "yellow", "black", "white"},
	})
	state, err := json.Marshal(deal)
	if err != nil {
		t.Fatal(err)
	}
	opening, err := json.Marshal(deal.PublicTable())
	if err != nil {
		t.Fatal(err)
	}
	var creations atomic.Int32
	practice := createPath == "/api/practice/solo-games"
	mux := http.NewServeMux()
	mux.Handle("/", handler)
	mux.HandleFunc("POST "+createPath, func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		if rec.Code != http.StatusCreated || creations.Add(1) > limit {
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		var room database.Room
		if err := json.Unmarshal(rec.Body.Bytes(), &room); err != nil || room.Game == nil || room.YourSeat != 1 {
			t.Errorf("invalid signed fixture creation: %v", err)
			http.Error(w, "invalid fixture room", 500)
			return
		}
		rows, err := pool.Exec(r.Context(), `WITH fixture AS (
			UPDATE rooms SET game_state=$2::jsonb || CASE WHEN $5
				THEN jsonb_build_object('accountPracticeOwner',game_state->'accountPracticeOwner')
				ELSE '{}'::jsonb END, game_revision=1
			WHERE id=$1 AND game_revision=$4 AND (NOT $5 OR game_state ? 'accountPracticeOwner') RETURNING id
		) UPDATE room_history SET revision=1,
			events=jsonb_build_array(jsonb_set(events->0,'{table}',$3::jsonb))
			FROM fixture WHERE room_id=fixture.id AND revision=$4
			AND ($5 OR events->0 ? 'privateCoachOwnerV1')`, room.ID, string(state), string(opening), room.Game.Revision, practice)
		if err != nil || rows.RowsAffected() != 1 {
			t.Errorf("set signed fixture opening: rows=%d, err=%v", rows.RowsAffected(), err)
			http.Error(w, "fixture opening unavailable", 500)
			return
		}
		room.Game.Revision, room.Game.View = 1, deal.View()
		room.OpeningMotion, room.DraftMotion = nil, nil
		writeJSON(w, http.StatusCreated, room)
	})
	return mux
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
	// The first signed room on this ordinary Labs server exercises the free
	// yellow-tile lesson. No explanation provider is installed here.
	enabled.Config.Handler = withBrowserStageDeal(t, pool, WithAccountsAndLabs(pool, dist, false, nil, nil, labs.auth, labs), "/api/labs/solo-games", 1)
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
	explainer := &browserStageExplainer{t: t}
	if err := stageLabs.EnableStagedExplanations(explainer); err != nil {
		t.Fatal(err)
	}
	staged.Config.Handler = withBrowserStageDeal(t, pool, WithAccountsAndLabs(pool, dist, false, nil, nil, stageLabs.auth, stageLabs), "/api/labs/solo-games", 1)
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
	if n := explainer.calls.Load(); n != 4 {
		t.Fatalf("stage explanation calls = %d; want exactly four deliberate requests", n)
	}
	t.Logf("%s", output)
}
