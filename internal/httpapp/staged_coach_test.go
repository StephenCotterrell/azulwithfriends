package httpapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachexplain"
	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type stagedSelectorFixture struct {
	facts       []game.StagedCoachFact
	selectFacts func() ([]string, error)
	calls       int
	spent       bool
}

func (s *stagedSelectorFixture) Explain(_ context.Context, facts []game.StagedCoachFact) ([]string, error) {
	s.calls++
	s.facts = facts
	return s.selectFacts()
}
func (s *stagedSelectorFixture) Available() bool { return !s.spent }

func TestStagedCoachVerifiedReviewKeepAndExplanation(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	key := newLabsTestKey(t)
	cfg := labsTestConfig(t, key)
	labs, err := NewLabs(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mock := &stagedSelectorFixture{selectFacts: func() ([]string, error) { return []string{"lesson.floor"}, nil }}
	if err := labs.EnableStagedExplanations(mock); err != nil {
		t.Fatal(err)
	}
	site := WithWorkersAndLabs(pool, t.TempDir(), true, nil, nil, labs)
	owner := withCoachBearer(site, signLabsTestToken(t, key, nil))
	otherCfg := cfg
	otherCfg.AllowedUserIDs = "user_SecondInvited"
	otherLabs, err := NewLabs(otherCfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := otherLabs.EnableStagedExplanations(mock); err != nil {
		t.Fatal(err)
	}
	other := withCoachBearer(WithWorkersAndLabs(pool, t.TempDir(), true, nil, nil, otherLabs), signLabsTestToken(t, key, jwt.MapClaims{"sub": "user_SecondInvited"}))
	created := sendRequest(owner, "POST", "/api/labs/solo-games", `{"id":"5b5c5792-7b0c-47e2-986f-d318392def11"}`, nil)
	room := readGameRoom(t, created)
	seat := created.Result().Cookies()[0]
	seedStagedOpening(t, pool, room.ID)
	room = readGameRoom(t, sendRequest(owner, "GET", "/api/rooms/"+room.Slug, "", seat))
	path := "/api/labs/rooms/" + room.Slug + "/coach/stage"
	publicPath := "/api/rooms/" + room.Slug
	var turn = coachTurn{room.Game.MatchID, room.Game.Revision}
	before := storedRoomAndHistory(t, pool, room.ID)
	body := func(m game.Move, receipt string) string {
		b, e := json.Marshal(struct {
			coachTurn
			Move    game.Move `json:"move"`
			Receipt string    `json:"receipt,omitempty"`
		}{turn, m, receipt})
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	check := func(handler http.Handler, method, endpoint, payload string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		got := sendRequest(handler, method, endpoint, payload, cookie)
		if got.Code != status || got.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s returned %d, want %d: %s", method, endpoint, got.Code, status, got.Body)
		}
		return got
	}
	capability := func() string { return fmt.Sprintf("%s?matchId=%s&revision=%d", path, turn.MatchID, turn.Revision) }
	type review struct {
		coachTurn
		game.StagedDraftAnalysis
		Receipt              string
		ExplanationAvailable bool
	}
	stage := func(m game.Move) review {
		t.Helper()
		got := check(owner, "POST", path, body(m, ""), seat, 200)
		var result review
		if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil || result.Receipt == "" || result.coachTurn != turn || result.Played.Branch.Move != m {
			t.Fatal("stage did not echo the exact public move and turn")
		}
		for _, private := range []string{"privateCoachOwnerV1", labsTestUser, `"bag"`, `"discard"`, `"seed"`} {
			if strings.Contains(got.Body.String(), private) {
				t.Fatal("stage leaked private fields")
			}
		}
		return result
	}
	m := game.Move{Source: 1, Color: "blue", Row: 1}
	alternative := game.Move{Source: 2, Color: "black", Row: 1}
	check(owner, "GET", capability(), "", seat, 200)
	for _, endpoint := range []string{path, path + "/explain", path + "/keep"} {
		check(site, "POST", endpoint, body(m, "bad"), seat, 401)
		check(owner, "POST", endpoint, body(m, "bad"), nil, 403)
		check(other, "POST", endpoint, body(m, "bad"), seat, 404)
	}
	check(owner, "POST", path, body(game.Move{Color: "unavailable"}, ""), seat, 409)
	check(owner, "POST", path, fmt.Sprintf(`{"matchId":%q,"revision":%d,"move":{"color":"blue","row":0}}`, turn.MatchID, turn.Revision), seat, 400)
	check(owner, "POST", path+"/explain", body(m, ""), seat, 409)
	// Zero or one genuine lesson needs no provider. Direct requests cannot
	// use up the receipt or the one-shot grant for these moves.
	for wantCount, localMove := range []game.Move{{Source: 1, Color: "red", Row: 1}, {Source: 1, Color: "blue", Row: 3}} {
		local := stage(localMove)
		if local.ExplanationAvailable || len(local.Lessons) != wantCount {
			t.Fatalf("expected %d local lessons for %+v, got %+v", wantCount, localMove, local.Lessons)
		}
		for range 2 {
			check(owner, "POST", path+"/explain", body(localMove, local.Receipt), seat, 409)
		}
		if mock.calls != 0 || labs.stages.entries[local.Receipt].asked {
			t.Fatal("local-only lesson consumed a receipt or provider grant")
		}
	}
	// A provider cannot substitute a base statement, free text, or multiple
	// lesson IDs. Each fresh receipt permits exactly one attempted dispatch.
	invalidSelections := [][]string{
		nil, {"played.placement"}, {"comparison"}, {"lesson.unknown"}, {"untrusted text"},
		{"lesson.floor", "lesson.wall"}, {"lesson.floor", "lesson.floor"}, {"lesson.floor", "extra text"},
	}
	for _, ids := range invalidSelections {
		review := stage(alternative)
		if !review.ExplanationAvailable {
			t.Fatalf("expected multiple choices: %+v", review.Lessons)
		}
		mock.selectFacts = func() ([]string, error) { return ids, nil }
		got := check(owner, "POST", path+"/explain", body(alternative, review.Receipt), seat, 503)
		if strings.Contains(got.Body.String(), "statements") || strings.Contains(got.Body.String(), "untrusted") {
			t.Fatal("invalid provider output reached the client")
		}
		check(owner, "POST", path+"/explain", body(alternative, review.Receipt), seat, 409)
	}
	if mock.calls != len(invalidSelections) {
		t.Fatalf("wrong number of explicit dispatches: %d", mock.calls)
	}
	invalidCalls := len(invalidSelections)
	mock.selectFacts = func() ([]string, error) { return []string{"lesson.floor"}, nil }
	first := stage(m)
	second := stage(alternative)
	check(owner, "POST", path+"/keep", body(m, first.Receipt), seat, 409)
	check(owner, "POST", path+"/explain", body(m, second.Receipt), seat, 409)
	if mock.calls != invalidCalls || !first.ExplanationAvailable || !second.ExplanationAvailable {
		t.Fatal("implicit provider dispatch or missing grant")
	}
	out := check(owner, "POST", path+"/explain", body(alternative, second.Receipt), seat, 200)
	var answer struct {
		coachTurn
		Move       game.Move
		Statements []string
	}
	if json.Unmarshal(out.Body.Bytes(), &answer) != nil || answer.coachTurn != turn || answer.Move != alternative ||
		!slices.Equal(mock.facts, second.Lessons) || len(answer.Statements) != 1 || !slices.Equal(answer.Statements, selectedStageLesson(second.Lessons, []string{"lesson.floor"})) {
		t.Fatal("explanation did not render canonical facts for the exact move")
	}
	check(owner, "POST", path+"/explain", body(alternative, second.Receipt), seat, 409)
	if mock.calls != invalidCalls+1 || before != storedRoomAndHistory(t, pool, room.ID) {
		t.Fatal("analysis or explanation changed the game or dispatched twice")
	}

	// Race identical Keeps after Ask. Only one draft and its normal bot reply
	// are recorded; recovery reads the committed room even if the reply was lost.
	keepBody := body(alternative, second.Receipt)
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- sendRequest(owner, "POST", path+"/keep", keepBody, seat) }()
	}
	var codes []int
	for range 2 {
		codes = append(codes, (<-results).Code)
	}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 409}) {
		t.Fatalf("duplicate Keep: %v", codes)
	}
	kept := readGameRoom(t, sendRequest(site, "GET", publicPath, "", seat))
	if kept.Game.Revision != turn.Revision+2 || !kept.Game.CanUndo {
		t.Fatal("Keep did not create exactly one normal turn and Undo checkpoint")
	}
	history := getHistory(t, site, publicPath, seat, kept.Game)
	var humanDrafts int
	for _, event := range history.Events {
		if event.Kind == "draft" && event.Table.LastMove.Seat == 1 {
			humanDrafts++
			if event.Table.LastMove.Move != alternative {
				t.Fatal("wrong move committed")
			}
		}
	}
	if humanDrafts != 1 {
		t.Fatal("Keep duplicated the human draft")
	}
	check(owner, "POST", path+"/explain", keepBody, seat, 409)
	undo := readGameRoom(t, sendRequest(site, "POST", publicPath+"/undo", fmt.Sprintf(`{"revision":%d}`, kept.Game.Revision), seat))
	check(owner, "POST", path+"/keep", keepBody, seat, 409)
	turn.Revision = undo.Game.Revision
	third := stage(m)
	check(owner, "POST", path+"/explain", body(m, second.Receipt), seat, 409)

	// A genuine authorized move while the fake provider is in flight makes
	// the finished response stale, including after Undo restored similar tiles.
	mock.selectFacts = func() ([]string, error) {
		readGameRoom(t, sendRequest(site, "POST", publicPath+"/moves", moveBody(t, turn.Revision, m), seat))
		return []string{"lesson.floor"}, nil
	}
	stale := check(owner, "POST", path+"/explain", body(m, third.Receipt), seat, 409)
	if strings.Contains(stale.Body.String(), "statements") || mock.calls != invalidCalls+2 {
		t.Fatal("stale provider result exposed")
	}
	next := readGameRoom(t, sendRequest(site, "GET", publicPath, "", seat))
	turn.Revision = next.Game.Revision
	mock.spent = true
	nextMove := game.Move{Source: 2, Color: "black", Row: 2}
	fourth := stage(nextMove)
	if fourth.ExplanationAvailable {
		t.Fatal("stage advertised an exhausted grant")
	}
	mock.selectFacts = func() ([]string, error) { return nil, coachexplain.ErrSpent }
	check(owner, "POST", path+"/explain", body(nextMove, fourth.Receipt), seat, 429)
	mock.spent = false
	fifth := stage(nextMove)
	mock.selectFacts = func() ([]string, error) { return []string{"untrusted text"}, errors.New("secret upstream response") }
	failed := check(owner, "POST", path+"/explain", body(nextMove, fifth.Receipt), seat, 503)
	if strings.Contains(failed.Body.String(), "untrusted") || strings.Contains(failed.Body.String(), "secret") {
		t.Fatal("provider error reflected")
	}
	final := finishBotGame(t, site, publicPath, seat, next.Game)
	check(owner, "GET", fmt.Sprintf("%s?matchId=%s&revision=%d", path, final.MatchID, final.Revision), "", seat, 409)
	rematch := readGameRoom(t, sendRequest(site, "POST", publicPath+"/rematch", fmt.Sprintf(`{"revision":%d}`, final.Revision), seat))
	turn = coachTurn{rematch.Game.MatchID, rematch.Game.Revision}
	check(owner, "GET", capability(), "", seat, 404)
	for _, suffix := range []string{"", "/keep", "/explain"} {
		check(owner, "POST", path+suffix, body(rematch.Game.LegalMoves[0], fifth.Receipt), seat, 404)
	}
	check(owner, "POST", strings.TrimSuffix(path, "/stage"), liveCoachBody(t, rematch.Game, nil), seat, 200)
}

func TestStageReceiptExpiryAndBound(t *testing.T) {
	var store stageReceipts
	draft := stagedDraft{coachTurn: coachTurn{"private", 1}, owner: database.VerifiedHistoryIdentity{Issuer: "issuer", Subject: "subject"}, sessionHash: "seat"}
	token := store.issue(draft)
	entry := store.entries[token]
	entry.expires = time.Now().Add(-time.Second)
	store.entries[token] = entry
	if store.accepts(token, draft, true) {
		t.Fatal("expired receipt accepted")
	}
	for i := range maxStages + 2 {
		draft.MatchID = fmt.Sprint(i)
		store.issue(draft)
	}
	if len(store.entries) != maxStages {
		t.Fatal("unbounded stage receipts")
	}

}

func TestDistinctStageLessonsExcludeBaseAndAmbiguousIDs(t *testing.T) {
	base := []game.StagedCoachFact{{ID: "comparison", Text: "Line 1 spills two tiles."}, {ID: "played.placement", Text: "You placed one tile."}}
	valid := game.StagedCoachFact{ID: "lesson.floor", Text: "The second occupied space costs one more point."}
	for _, other := range []game.StagedCoachFact{
		{ID: "played.placement", Text: "A base ID is never an option."},
		{ID: "lesson.new", Text: "Another topic."},
		{ID: "lesson.score", Text: "Line 1 SPILLS two tiles!"},
		{ID: "lesson.wall", Text: "Look at the board. You placed one tile."},
		{ID: "lesson.wall", Text: "  "},
		{ID: "lesson.score", Text: "The second occupied space costs one more POINT!"},
	} {
		report := game.StagedDraftAnalysis{Facts: base, Lessons: []game.StagedCoachFact{valid, other}}
		if got := distinctStageLessons(report); !slices.Equal(got, []game.StagedCoachFact{valid}) {
			t.Fatalf("allowed invalid or repeated lesson: %#v", got)
		}
	}
	ambiguous := game.StagedDraftAnalysis{Lessons: []game.StagedCoachFact{valid, {ID: valid.ID, Text: "A different claim."}}}
	if len(distinctStageLessons(ambiguous)) != 0 {
		t.Fatal("conflicting meanings for the same lesson ID")
	}
	if got := selectedStageLesson([]game.StagedCoachFact{valid}, []string{"lesson.wall"}); got != nil {
		t.Fatal("lesson from another board accepted")
	}
}

func TestStagedCoachRequiresEnrolledGameAndExplicitProvider(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	key := newLabsTestKey(t)
	cfg := labsTestConfig(t, key)
	labs, err := NewLabs(cfg)
	if err != nil {
		t.Fatal(err)
	}
	site := WithWorkersAndLabs(pool, t.TempDir(), true, nil, nil, labs)
	owner := withCoachBearer(site, signLabsTestToken(t, key, nil))
	created := sendRequest(owner, "POST", "/api/labs/solo-games", `{"id":"c38d40c1-bad8-4438-bc11-72d046184a0a"}`, nil)
	room := readGameRoom(t, created)
	seat := created.Result().Cookies()[0]
	turn := room.Game
	move, err := json.Marshal(turn.LegalMoves[0])
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"matchId":%q,"revision":%d,"move":%s}`, turn.MatchID, turn.Revision, move)
	path := "/api/labs/rooms/" + room.Slug + "/coach/stage"
	got := sendRequest(owner, "POST", path, body, seat)
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"explanationAvailable":false`) || !strings.Contains(got.Body.String(), `"receipt":"`) {
		t.Fatal("deterministic review unavailable without an explainer")
	}
	if got := sendRequest(owner, "POST", path+"/explain", body, seat); got.Code != 404 {
		t.Fatal("unarmed explanation route dispatched")
	}
	pub := sendRequest(owner, "POST", "/api/solo-games", `{"id":"af7f0d31-c44d-4011-9ec7-190f23306587","level":"beginner"}`, seat)
	ordinary := readGameRoom(t, pub)
	ordinaryPath := "/api/labs/rooms/" + ordinary.Slug + "/coach/stage"
	lookup := func(path string, g *database.RoomGame) string {
		return fmt.Sprintf("%s?matchId=%s&revision=%d", path, g.MatchID, g.Revision)
	}
	if got := sendRequest(owner, "GET", lookup(ordinaryPath, ordinary.Game), "", seat); got.Code != 404 {
		t.Fatal("ordinary private game became enrolled")
	}
	if got := sendRequest(owner, "GET", lookup(strings.Replace(path, "/labs/", "/", 1), turn), "", seat); got.Code != 404 {
		t.Fatal("public stage route exposed")
	}
	// Even genuine opening proof cannot turn a listed room or another bot into
	// a private Beginner training game.
	for _, q := range []string{`UPDATE rooms SET listed_at=now() WHERE id=$1`, `UPDATE room_seats SET bot_level='advanced' WHERE room_id=$1 AND number=2`} {
		if _, err := pool.Exec(t.Context(), q, room.ID); err != nil {
			t.Fatal(err)
		}
		if got := sendRequest(owner, "GET", lookup(path, turn), "", seat); got.Code != 409 {
			t.Fatalf("unsupported game exposed stage: %d", got.Code)
		}
		if _, err := pool.Exec(t.Context(), `UPDATE rooms SET listed_at=NULL WHERE id=$1`, room.ID); err != nil {
			t.Fatal(err)
		}
	}
	mock := new(stagedSelectorFixture)
	tooMany := cfg
	tooMany.AllowedUserIDs += ",user_Second"
	multi, err := NewLabs(tooMany)
	if err != nil {
		t.Fatal(err)
	}
	if (*Labs)(nil).EnableStagedExplanations(mock) == nil || multi.EnableStagedExplanations(mock) == nil || labs.EnableStagedExplanations(nil) == nil {
		t.Fatal("provider enabled outside configured single-user development Labs")
	}
}

// stagedFixtureDeal fixes the visible opening and the ordered private bag
// so ordinary play and staged play can exercise the same legal 100-tile deal.
func stagedFixtureDeal(factories [][]string) game.State {
	deal := game.New()
	deal.Turn, deal.FirstSeat, deal.ShuffleSeed = 1, 1, [32]byte{1}
	deal.Factories = factories
	deal.Bag = nil
	for _, color := range []string{"blue", "yellow", "red", "black", "white"} {
		remaining := 20
		for _, factory := range deal.Factories {
			for _, tile := range factory {
				if tile == color {
					remaining--
				}
			}
		}
		deal.Bag = append(deal.Bag, slices.Repeat([]string{color}, remaining)...)
	}
	return deal
}

func seedStagedOpening(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	// Beginner takes the marker before the last human draft and opens round two.
	deal := stagedFixtureDeal([][]string{
		{"red", "blue", "blue", "blue"}, {"yellow", "black", "black", "black"},
		{"white", "white", "white", "white"}, {"red", "red", "red", "red"}, {"yellow", "yellow", "yellow", "yellow"},
	})
	encoded, err := json.Marshal(deal)
	if err != nil {
		t.Fatal(err)
	}
	opening, err := json.Marshal(deal.PublicTable())
	if err != nil {
		t.Fatal(err)
	}
	// Replace only the random opening deal. Retain its server-created proof.
	_, err = pool.Exec(t.Context(), `WITH fixture AS (
			UPDATE rooms SET game_state=$2::jsonb, game_revision=1 WHERE id=$1 RETURNING id
		) UPDATE room_history SET revision=1,
			events=jsonb_build_array(jsonb_set(events->0,'{table}',$3::jsonb))
			FROM fixture WHERE room_id=fixture.id`, id, string(encoded), string(opening))
	if err != nil {
		t.Fatal(err)
	}
}

func TestStagedCoachRoundEndingKeepMatchesOrdinaryMove(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	owner := newCoachTestHandler(t, pool)
	type seat struct {
		room   database.Room
		cookie *http.Cookie
		path   string
	}
	start := func(id string) seat {
		t.Helper()
		got := sendRequest(owner, "POST", "/api/labs/solo-games", fmt.Sprintf(`{"id":%q}`, id), nil)
		room := readGameRoom(t, got)
		host := got.Result().Cookies()[0]
		seedStagedOpening(t, pool, id)
		path := "/api/rooms/" + room.Slug
		room = readGameRoom(t, sendRequest(owner, "GET", path, "", host))
		for _, m := range []game.Move{{Source: 1, Color: "red", Row: 1}, {Source: 2, Color: "yellow", Row: 2}, {Source: 5, Color: "yellow", Row: 4}} {
			room = readGameRoom(t, sendRequest(owner, "POST", path+"/moves", moveBody(t, room.Game.Revision, m), host))
		}
		return seat{room, host, path}
	}
	reviewed := start("eefe0c11-68ad-47ac-8000-000000000001")
	control := start("eefe0c11-68ad-47ac-8000-000000000002")
	turn := reviewed.room.Game
	if !reflect.DeepEqual(turn.View, control.room.Game.View) || !turn.CanUndo || turn.UndoUsedThisRound ||
		len(turn.Center) != 3 || turn.Center[0] != turn.Center[1] || turn.Center[1] != turn.Center[2] || !slices.Contains(turn.Players[1].Floor, "first") {
		t.Fatal("expected identical last-human-draft positions and an unused, available Undo")
	}
	before := storedRoomAndHistory(t, pool, reviewed.room.ID)
	history := getHistory(t, owner, reviewed.path, reviewed.cookie, turn)
	move := game.Move{Source: 0, Color: turn.Center[0], Row: 3}
	body := func(m game.Move, receipt string) string {
		b, err := json.Marshal(map[string]any{"matchId": turn.MatchID, "revision": turn.Revision, "move": m, "receipt": receipt})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	stage := labsCoachRoomPath(reviewed.path) + "/coach/stage"
	// Try the floor first, discard that review, and choose a completed line.
	var receipt string
	for _, m := range []game.Move{{Source: 0, Color: move.Color, Row: 0}, move} {
		got := sendRequest(owner, "POST", stage, body(m, ""), reviewed.cookie)
		var result struct {
			game.StagedDraftAnalysis
			Receipt string
		}
		if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &result) != nil || result.Receipt == "" || result.Receipt == receipt ||
			result.Round != turn.Round || !result.Played.Branch.RoundEnded || result.Played.Branch.Move != m || len(result.Played.Supply.Center) != 0 ||
			slices.ContainsFunc(result.Played.Supply.Factories, func(f []string) bool { return len(f) != 0 }) {
			t.Fatalf("expected empty tentative supply before scoring/refill: %d %s", got.Code, got.Body)
		}
		receipt = result.Receipt
		if got := storedRoomAndHistory(t, pool, reviewed.room.ID); got != before {
			t.Fatal("stage changed stored game/Undo state, hidden supply or recorded history")
		}
	}
	ordinary := readGameRoom(t, sendRequest(owner, "POST", control.path+"/moves", moveBody(t, turn.Revision, move), control.cookie))
	keepBody := body(move, receipt)
	kept := readGameRoom(t, sendRequest(owner, "POST", stage+"/keep", keepBody, reviewed.cookie))
	committed := storedRoomAndHistory(t, pool, reviewed.room.ID)
	if again := sendRequest(owner, "POST", stage+"/keep", keepBody, reviewed.cookie); again.Code != 409 || storedRoomAndHistory(t, pool, reviewed.room.ID) != committed {
		t.Fatal("duplicate Keep changed the committed round")
	}
	actual := getHistory(t, owner, reviewed.path, reviewed.cookie, kept.Game)
	expected := getHistory(t, owner, control.path, control.cookie, ordinary.Game)
	if !reflect.DeepEqual(actual.Events, expected.Events) || !reflect.DeepEqual(kept.Game.View, ordinary.Game.View) ||
		actual.Revision != expected.Revision || kept.Game.Round != turn.Round+1 {
		t.Fatal("Keep diverged from normal play's scoring, refill, bot response or revision")
	}
	added := actual.Events[len(history.Events):]
	if len(added) != 4 || added[0].Kind != "draft" || added[0].Table.LastMove.Seat != 1 || added[0].Table.LastMove.Move != move ||
		added[1].Kind != "scoring" || added[1].Table.Players[0].Score <= turn.Players[0].Score ||
		added[2].Kind != "refill" || len(added[2].Table.Factories[0]) != 4 || added[3].Kind != "draft" || added[3].Table.LastMove.Seat != 2 {
		t.Fatal("expected one human draft, a score award, a new deal and one bot opening draft")
	}
}
