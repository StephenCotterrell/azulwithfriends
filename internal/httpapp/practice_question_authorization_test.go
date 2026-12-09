package httpapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachchat"
	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/golang-jwt/jwt/v5"
)

// Exercise the real signed routes, seat cookies, room locks and attempt ledger.
// The provider sees only the canonical game topic and server-regenerated facts.
type questionTestProvider func(context.Context, string, []coachchat.Fact) (coachchat.Selection, error)

func (f questionTestProvider) Select(ctx context.Context, topic string, facts []coachchat.Fact) (coachchat.Selection, error) {
	return f(ctx, topic, facts)
}

type questionTestTurn struct {
	coachTurn
	Move    game.Move `json:"move"`
	Receipt string    `json:"receipt,omitempty"`
}

func (d questionTestTurn) ask(t *testing.T, topic string) string {
	t.Helper()
	return practiceJSON(t, struct {
		questionTestTurn
		Question string `json:"question"`
	}{d, topic})
}

const questionFixtureTopic = "What happens to my floor?"

func reviewQuestionFixture(t *testing.T, h http.Handler, g practiceTestGame, wantOffer bool) questionTestTurn {
	t.Helper()
	base := "/api/practice/rooms/" + g.room.ID
	room := readGameRoom(t, practiceCheck(t, h, "GET", base, "", g.seat, 200))
	draft := questionTestTurn{coachTurn: coachTurn{room.Game.MatchID, room.Game.Revision}, Move: game.Move{Source: 5, Color: "yellow", Row: 1}}
	result := practiceCheck(t, h, "POST", base+"/coach/stage", practiceJSON(t, draft), g.seat, 200)
	var offer struct {
		Receipt            string
		QuestionsAvailable bool
		Lessons            []game.StagedCoachFact
	}
	if err := json.Unmarshal(result.Body.Bytes(), &offer); err != nil || offer.Receipt == "" || offer.QuestionsAvailable != wantOffer || len(offer.Lessons) == 0 {
		t.Fatalf("free stage and paid offer did not match (offered=%t, lessons=%d): %v", offer.QuestionsAvailable, len(offer.Lessons), err)
	}
	draft.Receipt = offer.Receipt
	return draft
}

func TestPracticeQuestionInvitationOwnershipAndSpend(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	accounts, labs, key := practiceTestAuth(t)
	var calls atomic.Int32
	var answer string
	selector := questionTestProvider(func(ctx context.Context, topic string, facts []coachchat.Fact) (coachchat.Selection, error) {
		calls.Add(1)
		if ctx.Value(practiceIdentityKey{}) != nil {
			t.Error("provider context contained the signed account")
		}
		expected, ok := coachchat.NormalizeQuestion(questionFixtureTopic)
		if !ok || topic != expected || strings.EqualFold(topic, questionFixtureTopic) {
			t.Error("provider received an unexpected topic")
		}
		for _, fact := range facts {
			if strings.Contains(fact.ID, "floor") {
				answer = fact.Text
				return coachchat.Selection{FactIDs: []string{fact.ID}}, nil
			}
		}
		return coachchat.Selection{}, errors.New("fixture expected a verified floor consequence")
	})
	limits := database.PracticeQuestionLimits{Global: 2, PerAccount: 1}
	paid, err := NewPracticeQuestions("user_PilotAlpha,user_PilotBeta", selector, limits)
	if err != nil {
		t.Fatal(err)
	}
	dist := t.TempDir()
	mkSite := func() http.Handler {
		return withBrowserStageDeal(t, pool, WithPracticeQuestions(pool, dist, true, nil, nil, accounts, labs, true, paid), "/api/practice/solo-games", 8)
	}
	site := mkSite()
	token := func(subject string) string {
		return signLabsTestToken(t, key, jwt.MapClaims{"sub": subject})
	}
	alphaToken, betaToken := token("user_PilotAlpha"), token("user_PilotBeta")
	alpha, beta, regular := withCoachBearer(site, alphaToken), withCoachBearer(site, betaToken), withCoachBearer(site, token("user_Regular"))
	a := startTestPractice(t, alpha, "72000000-0000-4000-8000-000000000001", nil)
	b := startTestPractice(t, beta, "72000000-0000-4000-8000-000000000002", nil)
	c := startTestPractice(t, regular, "72000000-0000-4000-8000-000000000003", nil)
	ad := reviewQuestionFixture(t, alpha, a, true)
	bd := reviewQuestionFixture(t, beta, b, true)
	cd := reviewQuestionFixture(t, regular, c, false)
	path := func(g practiceTestGame) string { return "/api/practice/rooms/" + g.room.ID + "/coach/stage/question" }
	body := ad.ask(t, questionFixtureTopic)
	for _, check := range []struct {
		h    http.Handler
		g    practiceTestGame
		seat *http.Cookie
		body string
		want []int
	}{
		{site, a, a.seat, body, []int{401}},
		{regular, c, c.seat, cd.ask(t, questionFixtureTopic), []int{404}},
		{regular, a, a.seat, body, []int{404}},
		{beta, a, a.seat, body, []int{403, 404}},
		{alpha, a, b.seat, body, []int{403, 404}},
		{alpha, a, nil, body, []int{403, 404}},
		{alpha, a, a.seat, ad.ask(t, "See https://example.invalid/invite"), []int{400}},
	} {
		practiceCheck(t, check.h, "POST", path(check.g), check.body, check.seat, check.want...)
	}
	for _, mutate := range []func(*questionTestTurn){
		func(d *questionTestTurn) { d.Receipt = bd.Receipt },
		func(d *questionTestTurn) { d.Move.Row = 2 },
		func(d *questionTestTurn) { d.Revision++ },
		func(d *questionTestTurn) { d.MatchID = bd.MatchID },
	} {
		tampered := ad
		mutate(&tampered)
		practiceCheck(t, alpha, "POST", path(a), tampered.ask(t, questionFixtureTopic), a.seat, 403, 404, 409)
	}
	// Factory five has no first-player marker. The recognized question has no
	// evidence on this draft, and must neither spend a slot nor dispatch.
	empty := practiceCheck(t, alpha, "POST", path(a), ad.ask(t, "What happens to the marker?"), a.seat, 200)
	var noEvidence struct{ Statements []string }
	if err := json.Unmarshal(empty.Body.Bytes(), &noEvidence); err != nil || noEvidence.Statements == nil || len(noEvidence.Statements) != 0 {
		t.Fatal("unsupported marker claim did not return an empty factual answer")
	}
	free := WithAccountPractice(pool, dist, true, nil, nil, accounts, labs, true)
	practiceCheck(t, withCoachBearer(free, alphaToken), "POST", path(a), body, a.seat, 404)
	if calls.Load() != 0 {
		t.Fatal("a denied request invoked the provider")
	}
	for i, allowed := range []struct {
		h     http.Handler
		g     practiceTestGame
		draft questionTestTurn
	}{{alpha, a, ad}, {beta, b, bd}} {
		r := practiceCheck(t, allowed.h, "POST", path(allowed.g), allowed.draft.ask(t, questionFixtureTopic), allowed.g.seat, 200)
		var got struct {
			coachTurn
			Move       game.Move
			Statements []string
		}
		if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil || got.coachTurn != allowed.draft.coachTurn || got.Move != allowed.draft.Move ||
			len(got.Statements) != 1 || got.Statements[0] != answer || calls.Load() != int32(i+1) {
			t.Fatalf("paid answer was not bound to the requested move and canonical floor fact: %v", err)
		}
	}
	// A fresh app instance gives out fresh stage receipts. Its new receipts
	// cannot refill either persisted allowance, even in an unrelated new room.
	restarted := withCoachBearer(mkSite(), alphaToken)
	newGame := startTestPractice(t, restarted, "72000000-0000-4000-8000-000000000004", nil)
	unfunded := reviewQuestionFixture(t, restarted, newGame, false)
	practiceCheck(t, restarted, "POST", path(newGame), unfunded.ask(t, questionFixtureTopic), newGame.seat, 409, 429)
	if calls.Load() != 2 {
		t.Fatal("restarting the app refilled the request allowance")
	}
	// Free Keep remains usable for the regular account and after exhaustion.
	for _, test := range []struct {
		h http.Handler
		g practiceTestGame
		d questionTestTurn
	}{{regular, c, cd}, {restarted, newGame, unfunded}} {
		r := practiceCheck(t, test.h, "POST", strings.TrimSuffix(path(test.g), "question")+"keep", practiceJSON(t, test.d), test.g.seat, 200)
		if room := readGameRoom(t, r); room.Game.Revision <= test.d.Revision || !room.Game.CanUndo {
			t.Fatal("paid gating interrupted free gameplay")
		}
	}
}

// Keep is independent of a slow question, and a second process cannot
// dispatch on the same position while the first has a reserved attempt.
func TestPracticeQuestionLateAndConcurrent(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	accounts, _, key := practiceTestAuth(t)
	const subject = "user_PaidPractice"
	token := signLabsTestToken(t, key, jwt.MapClaims{"sub": subject})
	started, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var calls atomic.Int32
	selector := questionTestProvider(func(ctx context.Context, _ string, facts []coachchat.Fact) (coachchat.Selection, error) {
		calls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return coachchat.Selection{FactIDs: []string{facts[0].ID}}, nil
		case <-ctx.Done():
			return coachchat.Selection{}, coachchat.ErrProviderUncertain
		}
	})
	makeApp := func() http.Handler {
		q, err := NewPracticeQuestions(subject, selector, database.PracticeQuestionLimits{Global: 4, PerAccount: 3})
		if err != nil {
			t.Fatal(err)
		}
		h := WithPracticeQuestions(pool, t.TempDir(), true, nil, nil, accounts, nil, true, q)
		return withCoachBearer(withBrowserStageDeal(t, pool, h, "/api/practice/solo-games", 1), token)
	}
	first, second := makeApp(), makeApp()
	room := startTestPractice(t, first, "72000000-0000-4000-8000-000000000005", nil)
	firstDraft := reviewQuestionFixture(t, first, room, true)
	secondDraft := reviewQuestionFixture(t, second, room, true)
	stage := "/api/practice/rooms/" + room.room.ID + "/coach/stage"
	body := firstDraft.ask(t, questionFixtureTopic)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- sendRequest(first, "POST", stage+"/question", body, room.seat) }()
	select {
	case <-started:
	case response := <-done:
		t.Fatalf("question failed before simulated provider: status %d", response.Code)
	case <-time.After(4 * time.Second):
		t.Fatal("provider did not receive the explicit question")
	}
	practiceCheck(t, second, "POST", stage+"/question", secondDraft.ask(t, questionFixtureTopic), room.seat, 409, 429)
	kept := readGameRoom(t, practiceCheck(t, second, "POST", stage+"/keep", practiceJSON(t, secondDraft), room.seat, 200))
	unblock()
	response := <-done
	if response.Code != 409 || strings.Contains(response.Body.String(), `"statements"`) || calls.Load() != 1 {
		t.Fatalf("stale answer escaped or second replica dispatched: status=%d calls=%d", response.Code, calls.Load())
	}
	restored := readGameRoom(t, practiceCheck(t, second, "POST", "/api/practice/rooms/"+room.room.ID+"/undo", practiceJSON(t, coachTurn{kept.Game.MatchID, kept.Game.Revision}), room.seat, 200))
	if !restored.Game.UndoUsedThisRound {
		t.Fatal("normal Undo did not work after the pending question")
	}
}

func TestPracticeQuestionFailedOrMissingLedger(t *testing.T) {
	for _, test := range []struct {
		name                              string
		missing, uncertain, invalidAnswer bool
	}{
		{name: "definitive provider error"}, {name: "unknown dispatch", uncertain: true}, {name: "ungrounded model selection", invalidAnswer: true}, {name: "ledger unavailable", missing: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			pool := openTestDB(t, dbtest.IsolatedDSN(t))
			accounts, _, key := practiceTestAuth(t)
			const subject = "user_PilotFailure"
			var calls atomic.Int32
			q, err := NewPracticeQuestions(subject, questionTestProvider(func(context.Context, string, []coachchat.Fact) (coachchat.Selection, error) {
				calls.Add(1)
				if test.uncertain {
					return coachchat.Selection{}, coachchat.ErrProviderUncertain
				}
				if test.invalidAnswer {
					return coachchat.Selection{FactIDs: []string{"invented.bonus"}}, nil
				}
				return coachchat.Selection{}, errors.New("fixture rejection")
			}), database.PracticeQuestionLimits{Global: 4, PerAccount: 3})
			if err != nil {
				t.Fatal(err)
			}
			h := WithPracticeQuestions(pool, t.TempDir(), true, nil, nil, accounts, nil, true, q)
			owner := withCoachBearer(withBrowserStageDeal(t, pool, h, "/api/practice/solo-games", 2), signLabsTestToken(t, key, jwt.MapClaims{"sub": subject}))
			g := startTestPractice(t, owner, "72000000-0000-4000-8000-000000000006", nil)
			d := reviewQuestionFixture(t, owner, g, true)
			if test.missing {
				// Simulate an interrupted rollout AFTER the server offered a question.
				if _, err := pool.Exec(t.Context(), "ALTER TABLE practice_question_attempts RENAME TO offline_paid_attempts"); err != nil {
					t.Fatal(err)
				}
			}
			stage := "/api/practice/rooms/" + g.room.ID + "/coach/stage"
			practiceCheck(t, owner, "POST", stage+"/question", d.ask(t, questionFixtureTopic), g.seat, 500, 503)
			practiceCheck(t, owner, "POST", stage+"/question", d.ask(t, questionFixtureTopic), g.seat, 409, 429, 500, 503)
			fresh := startTestPractice(t, owner, "72000000-0000-4000-8000-000000000007", nil)
			reviewQuestionFixture(t, owner, fresh, !test.missing && !test.uncertain)
			expected := int32(1)
			if test.missing {
				expected = 0
			}
			if calls.Load() != expected {
				t.Fatalf("dispatched %d, expected %d", calls.Load(), expected)
			}
			r := practiceCheck(t, owner, "POST", stage+"/keep", practiceJSON(t, d), g.seat, 200)
			kept := readGameRoom(t, r)
			if !kept.Game.CanUndo {
				t.Fatal("paid failure interfered with normal Keep or Undo")
			}
		})
	}
}
