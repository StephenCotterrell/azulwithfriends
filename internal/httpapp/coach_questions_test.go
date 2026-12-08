package httpapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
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

type questionProviderFunc func(context.Context, string, []coachchat.Fact) (coachchat.Selection, error)

func (fn questionProviderFunc) Select(ctx context.Context, question string, facts []coachchat.Fact) (coachchat.Selection, error) {
	return fn(ctx, question, facts)
}

type questionPost struct {
	MatchID    string     `json:"matchId"`
	Revision   int        `json:"revision"`
	Prediction *game.Move `json:"prediction,omitempty"`
	Choice     *game.Move `json:"choice,omitempty"`
	ChatToken  string     `json:"chatToken,omitempty"`
	Question   string     `json:"question"`
}

func (q questionPost) body(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type questionSite struct {
	site, invited, uninvited http.Handler
	budgetPath               string
}

func newQuestionSite(t *testing.T, provider questionProviderFunc) questionSite {
	t.Helper()
	key := newLabsTestKey(t)
	labs, err := NewLabs(labsTestConfig(t, key))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "budget")
	if err := os.WriteFile(path, []byte("azul-coach-budget-v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	budget, err := coachchat.NewBudget(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := labs.EnableQuestions(provider, budget); err != nil {
		t.Fatal(err)
	}
	site := WithWorkersAndLabs(openTestDB(t, dbtest.IsolatedDSN(t)), t.TempDir(), true, nil, nil, labs)
	return questionSite{
		site: site, invited: withCoachBearer(site, signLabsTestToken(t, key, nil)),
		uninvited: withCoachBearer(site, signLabsTestToken(t, key, jwt.MapClaims{"sub": "user_UninvitedTester"})), budgetPath: path,
	}
}

func (s questionSite) reveal(t *testing.T, room database.Room, seat *http.Cookie, prediction *game.Move) (questionPost, map[game.Move][]coachchat.Fact) {
	t.Helper()
	path := labsCoachRoomPath("/api/rooms/"+room.Slug) + "/coach"
	got := sendRequest(s.invited, "POST", path, liveCoachBody(t, room.Game, prediction), seat)
	var reveal struct {
		database.LiveCoach
		ChatToken string `json:"chatToken"`
	}
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &reveal) != nil || reveal.ChatToken == "" ||
		reveal.MatchID != room.Game.MatchID || reveal.Revision != room.Game.Revision {
		t.Fatalf("reveal did not issue an owner receipt: HTTP %d", got.Code)
	}
	facts, err := coachchat.BuildFacts(reveal.TurnAdvice)
	if err != nil {
		t.Fatal(err)
	}
	return questionPost{MatchID: reveal.MatchID, Revision: reveal.Revision, Prediction: prediction, Choice: &reveal.Pick.Move,
		ChatToken: reveal.ChatToken, Question: "How many points would I score?"}, facts
}

func (s questionSite) checkBudget(t *testing.T, attempts string) {
	t.Helper()
	b, err := os.ReadFile(s.budgetPath)
	if err != nil || string(b) != "azul-coach-budget-v1\n"+attempts {
		t.Fatalf("unexpected durable attempt count or completion state: %q, %v", b, err)
	}
}

func TestCoachQuestionsRequireRevealedOwnerPosition(t *testing.T) {
	var calls int
	var factsSent []coachchat.Fact
	var tamper bool
	var next = coachchat.Selection{FactIDs: []string{"pick.score", "pick.move"}}
	site := newQuestionSite(t, func(_ context.Context, question string, facts []coachchat.Fact) (coachchat.Selection, error) {
		calls++
		if question != "how many points would i score" {
			t.Fatal("provider received a different question")
		}
		factsSent = facts
		if tamper {
			facts[0] = coachchat.Fact{ID: "pick.score", Text: "Unrelated score"}
		}
		return next, nil
	})
	created := sendRequest(site.site, "POST", "/api/solo-games", `{"id":"459df9c4-564d-40f4-97c6-6649722d3568","level":"beginner"}`, nil)
	room := readGameRoom(t, created)
	host := created.Result().Cookies()[0]
	visitor := sendRequest(site.site, "POST", "/api/session/guest", "{}", nil).Result().Cookies()[0]
	base := "/api/rooms/" + room.Slug
	endpoint := labsCoachRoomPath(base) + "/coach/questions"
	other := readGameRoom(t, sendRequest(site.site, "POST", "/api/solo-games", `{"id":"b7e531c3-6629-432f-b6be-d2431948d85f","level":"beginner"}`, host))
	first, second := room.Game.LegalMoves[0], room.Game.LegalMoves[1]
	q, choices := site.reveal(t, room, host, &first)
	var unoffered game.Move
	for _, legal := range room.Game.LegalMoves {
		if choices[legal] == nil {
			unoffered = legal
			break
		}
	}
	if unoffered.Color == "" {
		t.Fatal("expected a legal move outside the revealed comparison")
	}
	for _, tc := range []struct {
		name, path string
		handler    http.Handler
		seat       *http.Cookie
		change     func(*questionPost)
		want       int
	}{
		{"missing account", endpoint, site.site, host, nil, 401},
		{"uninvited account", endpoint, site.uninvited, host, nil, 403},
		{"missing seat", endpoint, site.invited, nil, nil, 403},
		{"other browser seat", endpoint, site.invited, visitor, nil, 403},
		{"other owned room and its valid turn", labsCoachRoomPath("/api/rooms/"+other.Slug) + "/coach/questions", site.invited, host,
			func(q *questionPost) { q.MatchID, q.Revision = other.Game.MatchID, other.Game.Revision }, 409},
		{"missing reveal", endpoint, site.invited, host, func(q *questionPost) { q.ChatToken = "" }, 409},
		{"unissued reveal", endpoint, site.invited, host, func(q *questionPost) { q.ChatToken = "unissued-fixture" }, 409},
		{"different prediction", endpoint, site.invited, host, func(q *questionPost) { q.Prediction = &second }, 409},
		{"omitted prediction", endpoint, site.invited, host, func(q *questionPost) { q.Prediction = nil }, 409},
		{"missing choice", endpoint, site.invited, host, func(q *questionPost) { q.Choice = nil }, 400},
		{"legal but unoffered choice", endpoint, site.invited, host, func(q *questionPost) { q.Choice = &unoffered }, 409},
		{"forged choice", endpoint, site.invited, host, func(q *questionPost) { q.Choice = &game.Move{Source: 7, Color: "blue", Row: 9} }, 409},
		{"incorrect revision", endpoint, site.invited, host, func(q *questionPost) { q.Revision++ }, 409},
		{"oversized question", endpoint, site.invited, host, func(q *questionPost) { q.Question = strings.Repeat("tile ", 80) }, 400},
		{"personal identifier", endpoint, site.invited, host, func(q *questionPost) { q.Question = "Which tile should player@example.test take?" }, 400},
		{"public route absent", base + "/coach/questions", site.invited, host, nil, 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := q
			if tc.change != nil {
				tc.change(&input)
			}
			got := sendRequest(tc.handler, "POST", tc.path, input.body(t), tc.seat)
			if got.Code != tc.want {
				t.Fatalf("got HTTP %d, want %d: %s", got.Code, tc.want, got.Body)
			}
		})
	}
	var incomplete map[string]any
	if err := json.Unmarshal([]byte(q.body(t)), &incomplete); err != nil {
		t.Fatal(err)
	}
	for _, choice := range []any{nil, map[string]any{"source": 0, "color": "blue"}, map[string]any{"color": "blue", "row": 0}} {
		incomplete["choice"] = choice
		body, err := json.Marshal(incomplete)
		if err != nil {
			t.Fatal(err)
		}
		if got := sendRequest(site.invited, "POST", endpoint, string(body), host); got.Code != 400 {
			t.Fatalf("incomplete choice %v returned %d", choice, got.Code)
		}
	}
	if calls != 0 {
		t.Fatal("a reveal or rejected question invoked the provider")
	}
	site.checkBudget(t, "")

	success := sendRequest(site.invited, "POST", endpoint, q.body(t), host)
	expectedFacts := choices[*q.Choice]
	want, err := coachchat.RenderAnswer(expectedFacts, next)
	var answer struct {
		coachTurn
		Choice     game.Move `json:"choice"`
		Statements []string  `json:"statements"`
	}
	decoder := json.NewDecoder(success.Body)
	decoder.DisallowUnknownFields()
	if success.Code != 200 || success.Header().Get("Cache-Control") != "no-store" || err != nil || decoder.Decode(&answer) != nil ||
		answer.MatchID != q.MatchID || answer.Revision != q.Revision || answer.Choice != *q.Choice || !reflect.DeepEqual(answer.Statements, want) ||
		!reflect.DeepEqual(factsSent, expectedFacts) || calls != 1 {
		t.Fatalf("owner did not get exactly the selected server statements for the revealed turn: HTTP %d", success.Code)
	}
	next = coachchat.Selection{FactIDs: []string{}}
	unknown := sendRequest(site.invited, "POST", endpoint, q.body(t), host)
	if unknown.Code != 200 || !strings.Contains(unknown.Body.String(), `"statements":[]`) {
		t.Fatal("explicitly unanswerable question returned something other than an empty list")
	}
	// The same receipt can explain another advertised preview. A score ID
	// valid for the original pick cannot be used to answer for the alternative.
	var alternative game.Move
	for move, facts := range choices {
		for _, f := range facts {
			if f.ID == "alternative1.score" {
				alternative = move
			}
		}
	}
	if alternative.Color == "" {
		t.Fatal("expected a revealed alternative")
	}
	q.Choice = &alternative
	next = coachchat.Selection{FactIDs: []string{"alternative1.score", "alternative1.compare"}}
	success = sendRequest(site.invited, "POST", endpoint, q.body(t), host)
	want, err = coachchat.RenderAnswer(choices[alternative], next)
	if success.Code != 200 || json.Unmarshal(success.Body.Bytes(), &answer) != nil || err != nil || answer.Choice != alternative ||
		!reflect.DeepEqual(answer.Statements, want) || !reflect.DeepEqual(factsSent, choices[alternative]) {
		t.Fatalf("alternative question received facts for another choice: %s", success.Body)
	}
	next = coachchat.Selection{FactIDs: []string{"pick.score"}}
	tamper = true
	bad := sendRequest(site.invited, "POST", endpoint, q.body(t), host)
	if bad.Code != http.StatusBadGateway || strings.Contains(bad.Body.String(), "pick.score") || strings.Contains(bad.Body.String(), "statements") {
		t.Fatal("unrelated provider reference was returned to the browser")
	}
	site.checkBudget(t, "RDRDRDRD")
	if calls != 4 {
		t.Fatalf("expected one provider call per accepted request, got %d", calls)
	}
}

func TestCoachQuestionsRejectConcurrentAndStaleAnswers(t *testing.T) {
	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	t.Cleanup(finish)
	var calls atomic.Int32
	site := newQuestionSite(t, func(ctx context.Context, _ string, _ []coachchat.Fact) (coachchat.Selection, error) {
		calls.Add(1)
		select {
		case arrived <- struct{}{}:
		case <-ctx.Done():
			return coachchat.Selection{}, ctx.Err()
		}
		select {
		case <-release:
			return coachchat.Selection{FactIDs: []string{"pick.score"}}, nil
		case <-ctx.Done():
			return coachchat.Selection{}, ctx.Err()
		}
	})
	created := sendRequest(site.site, "POST", "/api/solo-games", `{"id":"898a0239-1506-49c7-8bf9-51e77b8c0e31","level":"beginner","undoMode":"once"}`, nil)
	room := readGameRoom(t, created)
	host := created.Result().Cookies()[0]
	base := "/api/rooms/" + room.Slug
	endpoint := labsCoachRoomPath(base) + "/coach/questions"
	q, _ := site.reveal(t, room, host, nil)
	body := q.body(t)
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- sendRequest(site.invited, "POST", endpoint, body, host) }()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("question did not reach the test provider")
	}

	if duplicate := sendRequest(site.invited, "POST", endpoint, body, host); duplicate.Code != 429 {
		t.Fatalf("duplicate while first question was running returned %d", duplicate.Code)
	}
	site.checkBudget(t, "R")
	played := readGameRoom(t, sendRequest(site.site, "POST", base+"/moves", moveBody(t, room.Game.Revision, shortRowMove(room.Game.LegalMoves)), host))
	if played.Game.Revision <= q.Revision {
		t.Fatal("normal draft did not advance while the provider was blocked")
	}
	finish()
	select {
	case got := <-result:
		if got.Code != 409 || strings.Contains(got.Body.String(), "statements") {
			t.Fatalf("an answer escaped for the abandoned turn: HTTP %d", got.Code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("question did not return after the provider completed")
	}
	undone := readGameRoom(t, sendRequest(site.site, "POST", base+"/undo", fmt.Sprintf(`{"revision":%d}`, played.Game.Revision), host))
	if !reflect.DeepEqual(undone.Game.View, room.Game.View) || undone.Game.Revision == q.Revision {
		t.Fatal("expected undo to restore the public board at a new revision")
	}
	if stale := sendRequest(site.invited, "POST", endpoint, body, host); stale.Code != 409 {
		t.Fatalf("old receipt returned %d after undo", stale.Code)
	}
	q.Revision = undone.Game.Revision
	if reused := sendRequest(site.invited, "POST", endpoint, q.body(t), host); reused.Code != 409 {
		t.Fatalf("old receipt accepted a replacement revision: HTTP %d", reused.Code)
	}
	if calls.Load() != 1 {
		t.Fatalf("duplicate or stale question invoked the provider, calls=%d", calls.Load())
	}
	site.checkBudget(t, "RD")
}
