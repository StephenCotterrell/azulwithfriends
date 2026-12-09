package coachchat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func stagedFixture(t *testing.T, file string) game.StagedDraftAnalysis {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../cmd/coach/testdata", file+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Table  game.Table
		Actual game.Move
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	report, err := game.AnalyzeStagedClassicDraft(fixture.Table, fixture.Actual)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestStatementsMatchEngineScoringHorizon(t *testing.T) {
	for file, want := range map[string]string{
		"earlier-turn":  "If the round scored now, you would have 2",
		"round-end":     "end the round and take your score from 9 to 21",
		"final-scoring": "end the game and take your score from 26 to 65",
	} {
		t.Run(file, func(t *testing.T) {
			report := stagedFixture(t, file)
			facts, err := BuildFacts(report)
			if err != nil {
				t.Fatal(err)
			}
			score := QuestionFacts(scoreQuestion, facts)
			if !slices.Equal(score, QuestionFacts(scoreQuestion, score)) {
				t.Fatal("topic projection is not idempotent")
			}
			answer, err := RenderAnswer(score, Selection{[]string{"played.score"}})
			if err != nil || len(answer) != 1 || !strings.Contains(answer[0], want) {
				t.Fatalf("got %q, %v", answer, err)
			}
			if _, err := RenderAnswer(score, Selection{[]string{"alternative.score"}}); err == nil {
				t.Fatal("unoffered alternative answered a staged-move score question")
			}
			if report.Alternative != nil {
				compare := QuestionFacts(compareScoreQuestion, facts)
				answer, err := RenderAnswer(compare, Selection{[]string{"played.score", "alternative.score", "comparison"}})
				if err != nil || len(answer) != 3 || !strings.HasPrefix(answer[1], "The alternative") {
					t.Fatalf("unanswered legal score comparison: %v", err)
				}
			}
		})
	}
}

func TestMissingComparisonAndMarkerCanBeAnsweredLocally(t *testing.T) {
	report := game.StagedDraftAnalysis{Round: 1, Facts: []game.StagedCoachFact{
		{ID: "played.placement", Text: "Your move would take one tile."}, {ID: "played.score", Text: "Your move would leave your score at zero."},
	}}
	facts, err := BuildFacts(report)
	if err != nil || len(QuestionFacts(lineQuestion, facts)) != 1 || len(QuestionFacts(compareQuestion, facts)) != 0 || len(QuestionFacts(markerQuestion, facts)) != 0 {
		t.Fatal("base facts or missing evidence were handled incorrectly")
	}
	empty, err := RenderAnswer(facts, Selection{[]string{}})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatal("explicit insufficient evidence must be supported")
	}
	for _, ids := range [][]string{nil, {"comparison"}, {"played.score", "played.score"}, {"played.score", "played.placement", "played.score", "played.placement"}} {
		if _, err := RenderAnswer(facts, Selection{ids}); err == nil {
			t.Fatal("accepted malformed selection")
		}
	}
	for _, mutate := range []func(*game.StagedDraftAnalysis){
		func(r *game.StagedDraftAnalysis) { r.Round = 0 },
		func(r *game.StagedDraftAnalysis) { r.Facts[0].ID = "unknown" },
		func(r *game.StagedDraftAnalysis) { r.Facts[1].ID = "played.placement" },
		func(r *game.StagedDraftAnalysis) { r.Facts[1].Text = "www.example.test." },
		func(r *game.StagedDraftAnalysis) { r.Facts[1].Text = "Private@example.test" },
		func(r *game.StagedDraftAnalysis) { r.Facts[1].Text = strings.Repeat("a", 513) },
		func(r *game.StagedDraftAnalysis) { r.Played.Branch.TookMarker = true },
		func(r *game.StagedDraftAnalysis) { r.Alternative = &game.StagedDraftChoice{} },
		func(r *game.StagedDraftAnalysis) {
			r.Lessons = []game.StagedCoachFact{{ID: "comparison", Text: "A comparison."}}
		},
	} {
		bad := report
		bad.Facts = slices.Clone(report.Facts)
		mutate(&bad)
		if _, err := BuildFacts(bad); err == nil {
			t.Fatal("accepted invalid evidence")
		}
	}
}
