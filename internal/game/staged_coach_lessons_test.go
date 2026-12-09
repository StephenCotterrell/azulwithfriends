package game

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func lessonText(report StagedDraftAnalysis, id string) string {
	for _, f := range report.Lessons {
		if f.ID == id {
			return f.Text
		}
	}
	return ""
}

func TestStagedCoachYellowLessonsAddTwoDifferentReasons(t *testing.T) {
	table := classicTable(1, 1, true)
	table.Factories[0] = []string{"red", "red", "blue", "black"}
	table.Factories[4] = []string{"yellow", "yellow", "black", "white"}
	report, err := AnalyzeStagedClassicDraft(table, Move{5, "yellow", 1})
	if err != nil || report.Alternative == nil || report.Alternative.Branch.Move.Row != 2 {
		t.Fatalf("expected second line as an alternative: %v", err)
	}
	base := stagedFactText(t, report, "comparison")
	if base != "Line 2 would fit 1 more yellow tile from the same group." {
		t.Fatalf("baseline changed: %s", base)
	}
	want := []StagedCoachFact{
		{"lesson.floor", "If the round scored now, the floor would cost 1 point with line 1 and 0 with line 2."},
		{"lesson.wall", "Either choice would send one yellow tile from its line to the wall at scoring. The other yellow tile on line 2 would go to the discard pile."},
	}
	if !reflect.DeepEqual(report.Lessons, want) {
		t.Fatalf("yellow lessons = %+v, want %+v", report.Lessons, want)
	}
	for _, f := range report.Facts {
		if IsStagedLessonID(f.ID) || slices.ContainsFunc(report.Lessons, func(l StagedCoachFact) bool { return l.Text == f.Text }) {
			t.Fatal("offered an existing summary as a new lesson")
		}
	}
	for _, f := range want {
		if !IsStagedLessonID(f.ID) {
			t.Fatalf("unknown canonical lesson %q", f.ID)
		}
	}
	if !IsStagedLessonID("lesson.score") || IsStagedLessonID("") || IsStagedLessonID("lesson.future") || IsStagedLessonID("comparison") {
		t.Fatal("unexpected lesson allowlist")
	}
	// With this same deal, the larger line teaches just the transfer rule;
	// an isolated single tile on line one adds nothing to its base facts.
	for _, tc := range []struct {
		move Move
		n    int
	}{{Move{5, "yellow", 2}, 1}, {Move{1, "blue", 1}, 0}} {
		r, err := AnalyzeStagedClassicDraft(table, tc.move)
		if err != nil || len(r.Lessons) != tc.n || tc.n == 1 && r.Lessons[0].ID != "lesson.wall" {
			t.Fatalf("unexpected lessons for %v: %+v, %v", tc.move, r.Lessons, err)
		}
		data, err := json.Marshal(r)
		if err != nil || strings.Contains(string(data), `"lessons"`) != (tc.n > 0) {
			t.Fatal("empty lessons must be omitted on the wire")
		}
	}
}

func TestStagedCoachIncompleteLineLessonsRespectTheHorizon(t *testing.T) {
	for _, tc := range []struct {
		roundEnd, final bool
		floor, wall     string
	}{
		{false, false, "If the round scored now", "If the round scored now, the alternative's tiles would stay on unfinished line 3 and earn no wall points."},
		{true, false, "At round end", "The unfinished tiles on line 3 would carry into the next round without scoring on the wall this round."},
		{true, true, "Before final bonuses", "Line 3 would still be incomplete when the game ends, so none of its tiles would score on the wall."},
	} {
		table := classicTable(3, 1, false)
		table.Factories[0] = []string{"red", "red"}
		if !tc.roundEnd {
			table.Factories[1] = []string{"white"}
		}
		table.Players[0].Score = 5
		table.Players[0].Lines[1] = Line{"blue", 1} // Red cannot use line 2.
		if tc.final {
			table.Players[1].Wall[0] = []bool{true, true, false, true, true}
			table.Players[1].Lines[0] = Line{"red", 1}
		}
		r, err := AnalyzeStagedClassicDraft(table, Move{1, "red", 1})
		if err != nil || r.Alternative == nil || r.Alternative.Branch.CompletedLine || r.Alternative.Branch.GameEnded != tc.final {
			t.Fatalf("expected an unfinished alternative: %+v, %v", r.Alternative, err)
		}
		if got := lessonText(r, "lesson.wall"); got != tc.wall {
			t.Fatalf("wrong wall lesson: %q", got)
		}
		if got := lessonText(r, "lesson.floor"); !strings.HasPrefix(got, tc.floor) {
			t.Fatalf("wrong floor horizon: %q", got)
		}
		bad := *r.Alternative
		bad.Branch.RoundEnded = !r.Played.Branch.RoundEnded
		if lessons := stagedLessons(r.Played.StagedDraftChoice, &bad); len(lessons) != 0 {
			t.Fatal("compared different round horizons")
		}
		bad = *r.Alternative
		bad.Branch.GameEnded = !r.Played.Branch.GameEnded
		if lessons := stagedLessons(r.Played.StagedDraftChoice, &bad); len(lessons) != 0 {
			t.Fatal("compared a nonfinal and a final outcome")
		}
	}
}

func TestStagedCoachFloorLessonUsesAppliedCost(t *testing.T) {
	table := classicTable(1, 1, false)
	table.Factories[0], table.Factories[1] = []string{"red", "red"}, []string{"white"}
	table.Players[0].Floor = []string{"blue", "blue"}
	r, err := AnalyzeStagedClassicDraft(table, Move{1, "red", 1})
	if err != nil || r.Alternative == nil || r.Played.Branch.IfScoredNow.Penalty != 1 || r.Alternative.Branch.IfScoredNow.Penalty != 1 {
		t.Fatal("expected deductions limited to the one wall point", err)
	}
	if got := lessonText(r, "lesson.floor"); got != "If the round scored now, both floors would cost 1 point because your move already reaches the zero-score minimum." {
		t.Fatalf("fewer occupied spaces did not actually save any points: %q", got)
	}
}

func TestStagedCoachWallConnectionUsesScoringOrder(t *testing.T) {
	table := classicTable(3, 1, false)
	table.Factories[0], table.Factories[1] = []string{"blue"}, []string{"black"}
	table.Players[0].Lines[0], table.Players[0].Lines[1] = Line{"yellow", 1}, Line{"blue", 1}
	r, err := AnalyzeStagedClassicDraft(table, Move{1, "blue", 2})
	if err != nil || r.Played.Branch.IfScoredNow.Wall != 3 || r.Played.Preview.Wall[0][1] {
		t.Fatal("expected a neighbor created by the earlier full line", err)
	}
	if got := lessonText(r, "lesson.score"); got != "If the round scored now, your blue tile from line 2 would join a vertical run worth 2 points." {
		t.Fatalf("wrong individual placement in scored board: %q", got)
	}
	table.Players[0].Wall[1][0] = true
	r, err = AnalyzeStagedClassicDraft(table, Move{1, "blue", 2})
	if err != nil || r.Played.Branch.IfScoredNow.Wall != 5 || !strings.Contains(lessonText(r, "lesson.score"), "both its row and column for 4 points") {
		t.Fatalf("expected the new tile to count in both axes: %+v, %v", r.Lessons, err)
	}
	table.Players[0].Wall[1][0] = false
	// Reverse the order. The later blue tile cannot become a neighbor while
	// the earlier yellow line is being scored, even though both will tile.
	table.Factories[0] = []string{"yellow"}
	table.Players[0].Lines[0], table.Players[0].Lines[1] = Line{}, Line{"blue", 2}
	r, err = AnalyzeStagedClassicDraft(table, Move{1, "yellow", 1})
	if err != nil || connectionLesson("your", r.Played.StagedDraftChoice) != "" {
		t.Fatal("credited an earlier placement with a later neighbor", err)
	}
}

func TestStagedCoachBonusLessonRequiresFinalAwards(t *testing.T) {
	var q struct {
		Table  Table
		Actual Move
	}
	data, err := os.ReadFile(filepath.Join("../../cmd/coach/testdata", "final-scoring.json"))
	if err != nil || json.Unmarshal(data, &q) != nil {
		t.Fatal("could not read final scoring fixture", err)
	}
	r, err := AnalyzeStagedClassicDraft(q.Table, q.Actual)
	if err != nil || !r.Played.Branch.GameEnded || lessonText(r, "lesson.score") != "Your final bonuses would include 4 points for completed rows and 7 points for completed columns." {
		t.Fatalf("wrong final awards: %+v, %v", r.Lessons, err)
	}
	q.Table.Factories[0] = []string{"blue"}
	r, err = AnalyzeStagedClassicDraft(q.Table, q.Actual)
	if err != nil || r.Played.Branch.GameEnded || r.Played.Branch.BonusOnProjectedWall.total() == 0 {
		t.Fatal("expected unawarded bonuses on a projected wall", err)
	}
	for _, lesson := range r.Lessons {
		if strings.Contains(lesson.Text, "final bonuses") || strings.Contains(lesson.Text, "game ends") {
			t.Fatalf("described future awards as earned: %q", lesson.Text)
		}
	}
}
