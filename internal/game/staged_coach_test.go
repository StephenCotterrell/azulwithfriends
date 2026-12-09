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

func stagedFactText(t *testing.T, report StagedDraftAnalysis, id string) string {
	t.Helper()
	for _, f := range report.Facts {
		if f.ID == id {
			return f.Text
		}
	}
	t.Fatalf("missing fact %q", id)
	return ""
}

func TestStagedCoachShowsTheMoveBeforeAnyCommit(t *testing.T) {
	s := State{Table: classicTable(2, 1, true), FirstSeat: 1}
	s.Factories[0], s.Factories[1] = []string{"red", "blue", "red"}, []string{"white"}
	s.Center = []string{"yellow"}
	s.Players[0].Score = 5
	s.Players[0].Wall[0][0] = true
	before := encoded(t, s)
	move := Move{1, "red", 0}
	report, err := AnalyzeStagedClassicDraft(s.Table, move)
	if err != nil {
		t.Fatal(err)
	}
	p := report.Played
	if p.Branch.Move != move || p.Branch.Taken != 2 || p.Branch.ToFloor != 2 || p.Branch.ScoreAfter != 5 ||
		!slices.Equal(p.Preview.Floor, []string{"red", "red"}) || len(p.Supply.Factories[0]) != 0 ||
		!slices.Equal(p.Supply.Center, []string{"yellow", "blue"}) || !p.Supply.MarkerInCenter {
		t.Fatalf("wrong tentative placement or supply: %+v", p)
	}
	alt := report.Alternative
	if alt == nil || alt.Branch.Move != (Move{1, "red", 2}) || !alt.Branch.CompletedLine ||
		alt.Preview.Lines[1] != (Line{"red", 2}) || alt.Branch.ToFloor != 0 || alt.Branch.ScoreAfter != 5 {
		t.Fatalf("expected one legal same-group alternative: %+v", alt)
	}
	if !strings.Contains(stagedFactText(t, report, "played.score"), "leave your score at 5. If the round scored now, you would have 3") ||
		!strings.Contains(stagedFactText(t, report, "comparison"), "2 more red tiles from the same group and finish the line") {
		t.Fatalf("wrong scoring horizon or comparison in %+v", report.Facts)
	}
	// Returned public arrays are safe for the board renderer to change.
	p.Preview.Floor[0], p.Preview.Wall[0][0], p.Preview.Lines[0] = "white", false, Line{"blue", 1}
	p.Supply.Center[0], p.Supply.Factories[1][0] = "red", "black"
	if encoded(t, s) != before || !alt.Preview.Wall[0][0] || alt.Preview.Lines[0].Count != 0 {
		t.Fatal("tentative rendering changed the original or the alternate board")
	}
}

func TestStagedCoachAgreesWithActualDraftAndScoreCheckpoints(t *testing.T) {
	for _, tc := range []struct {
		fixture, scoreSnippet string
		after, now            int
	}{
		{"earlier-turn", "If the round scored now, you would have 2", 0, 2},
		{"round-end", "end the round and take your score from 9 to 21", 21, 21},
		{"final-scoring", "end the game and take your score from 26 to 65", 65, 65},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			var input struct {
				Table  Table
				Actual Move
			}
			data, err := os.ReadFile(filepath.Join("../../cmd/coach/testdata", tc.fixture+".json"))
			if err != nil || json.Unmarshal(data, &input) != nil {
				t.Fatal("unable to load recorded test position", err)
			}
			report, err := AnalyzeStagedClassicDraft(input.Table, input.Actual)
			if err != nil {
				t.Fatal(err)
			}
			s := State{Table: input.Table, FirstSeat: 1}
			s.Table = s.PublicTable()
			frames, err := s.ApplyRecorded(1, input.Actual)
			if err != nil {
				t.Fatal(err)
			}
			draft := frames[0].Table
			played, human := report.Played, draft.Players[0]
			if !slices.Equal(played.Preview.Lines, human.Lines) || !slices.Equal(played.Preview.Floor, human.Floor) ||
				!reflect.DeepEqual(played.Preview.Wall, human.Wall) || played.Supply.MarkerInCenter != draft.MarkerInCenter ||
				!reflect.DeepEqual(played.Supply.Factories, draft.Factories) || !reflect.DeepEqual(played.Supply.Center, draft.Center) ||
				played.Branch.ScoreAfter != s.Players[0].Score || played.Branch.ScoreAfter != tc.after || tipScore(played.Branch) != tc.now {
				t.Fatal("staged geometry, visible offers or score differs from real engine checkpoints")
			}
			text := stagedFactText(t, report, "played.score")
			if !strings.Contains(text, tc.scoreSnippet) || played.Branch.GameEnded && !strings.Contains(text, "11 points in endgame bonuses") {
				t.Fatalf("wrong score explanation %q", text)
			}
			ids := make(map[string]bool)
			for _, f := range report.Facts {
				if f.ID == "" || ids[f.ID] || len(f.Text) == 0 || len(f.Text) > 320 {
					t.Fatalf("invalid or oversized fact %+v", f)
				}
				ids[f.ID] = true
			}
			if len(ids) > 6 || (report.Alternative != nil) != ids["comparison"] || ids["played.marker"] != played.Branch.TookMarker {
				t.Fatal("facts exceed the authorized visible branches")
			}
			wire := encoded(t, report)
			for _, key := range []string{"bag", "discard", "shuffleSeed", "firstSeat", "players", "reply", "opponent", "matchId"} {
				if strings.Contains(wire, `"`+key+`"`) {
					t.Fatalf("exposed unintended field %q", key)
				}
			}
		})
	}
}

func TestStagedCoachKeepsFullFloorAndMarkerPrivilegeDistinct(t *testing.T) {
	table := classicTable(2, 1, true)
	table.Center, table.Factories[0] = []string{"red"}, []string{"blue"}
	table.Players[0].Floor = []string{"blue", "red", "white", "blue", "blue", "red", "red"}
	report, err := AnalyzeStagedClassicDraft(table, Move{0, "red", 0})
	if err != nil {
		t.Fatal(err)
	}
	b := report.Played.Branch
	if report.Played.Supply.MarkerInCenter || !b.TookMarker || b.MarkerToFloor || b.ToFloor != 0 || b.Discarded != 1 ||
		b.IfScoredNow.Penalty != 0 || !strings.Contains(stagedFactText(t, report, "played.marker"), "your floor is full") ||
		!strings.Contains(stagedFactText(t, report, "comparison"), "save it from being discarded") {
		t.Fatalf("wrong marker, zero score floor, or overflow: %+v", report)
	}
}

func TestStagedScoreExplainsOnlyClippedFloorPenalties(t *testing.T) {
	table := classicTable(2, 1, true)
	table.Factories[0], table.Factories[1] = []string{"blue", "blue", "blue"}, []string{"red"}
	for _, tc := range []struct {
		score int
		want  string
	}{
		{0, "a 4-point floor penalty capped at 0 (scores cannot go below zero)"},
		{2, "a 4-point floor penalty capped at 2 (scores cannot go below zero)"},
		{4, "a floor deduction of 4."},
	} {
		table.Players[0].Score = tc.score
		report, err := AnalyzeStagedClassicDraft(table, Move{1, "blue", 0})
		if err != nil || report.Alternative == nil {
			t.Fatalf("expected both staged placements: %v", err)
		}
		got := stagedFactText(t, report, "played.score")
		if !strings.Contains(got, tc.want) || strings.Contains(got, "cannot go below zero") != (tc.score < 4) {
			t.Fatalf("score %d: got %q, want %q", tc.score, got, tc.want)
		}
		if alt := stagedFactText(t, report, "alternative.score"); strings.Contains(alt, "capped") {
			t.Fatalf("alternative used the played move's floor: %q", alt)
		}
	}
}

func TestStagedCoachOmitsWeakAlternativeAndRejectsInvalidInput(t *testing.T) {
	table := classicTable(1, 1, true)
	table.Factories[0], table.Factories[1] = []string{"blue"}, []string{"red"}
	report, err := AnalyzeStagedClassicDraft(table, Move{1, "blue", 1})
	if err != nil || report.Alternative != nil || len(report.Facts) != 2 {
		t.Fatalf("invented an improvement or failed a useful human placement: %+v, %v", report, err)
	}
	for _, m := range []Move{{1, "black", 1}, {0, "blue", 0}, {1, "blue", 6}} {
		if r, err := AnalyzeStagedClassicDraft(table, m); err == nil || len(r.Facts) != 0 {
			t.Fatalf("analyzed illegal move %+v", m)
		}
	}
	table.Turn = 2
	if _, err := AnalyzeStagedClassicDraft(table, Move{1, "blue", 1}); err == nil {
		t.Fatal("analyzed the opponent's turn")
	}
	table.Turn = 1
	table.Players[0].Wall = nil
	if _, err := AnalyzeStagedClassicDraft(table, Move{1, "blue", 1}); err == nil {
		t.Fatal("analyzed malformed board")
	}
}

func TestStagedCoachCanTeachChangingGroups(t *testing.T) {
	table := classicTable(2, 1, true)
	table.Factories[0], table.Factories[1] = []string{"blue"}, []string{"red"}
	// The red destination on the first wall row touches a tile immediately
	// below it. Blue lacks that neighbor, and another blue line would not fill.
	table.Players[0].Wall[1][2] = true
	actual, better := Move{1, "blue", 1}, Move{2, "red", 1}
	report, err := AnalyzeStagedClassicDraft(table, actual)
	if err != nil || report.Alternative == nil {
		t.Fatalf("missed the useful visible group: %+v, %v", report, err)
	}
	alt := report.Alternative
	if alt.Branch.Move != better || tipScore(alt.Branch) != 2 || tipScore(report.Played.Branch) != 1 ||
		alt.Preview.Lines[0] != (Line{"red", 1}) || report.Played.Preview.Lines[0] != (Line{"blue", 1}) {
		t.Fatalf("incorrect group or geometry: %+v", report)
	}
	if !slices.Equal(report.Played.Supply.Factories[1], []string{"red"}) || len(report.Played.Supply.Factories[0]) != 0 {
		t.Fatal("comparison replaced the actual staged move's remaining offers")
	}
	if got := stagedFactText(t, report, "comparison"); got != "Taking 1 red tile from factory 2 for line 1 would give you 2 instead of 1 if the round scored now." {
		t.Fatalf("cross-group explanation lost its source or horizon: %q", got)
	}
	// A different group that also changes first-player privilege is outside
	// this one-draft comparison even if the color would score better.
	table.Factories[1], table.Center = nil, []string{"red"}
	table.Players[0].Wall[0][3] = true
	report, err = AnalyzeStagedClassicDraft(table, actual)
	if err != nil || report.Alternative != nil {
		t.Fatalf("changed marker consequences: %+v, %v", report, err)
	}
}
