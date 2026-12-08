package game

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

func TestLiveCoachPreviewsEveryDisplayedDraft(t *testing.T) {
	s := State{Table: classicTable(2, 1, true)}
	s.Factories[0], s.Factories[1] = []string{"blue", "blue"}, []string{"red"}
	s.Players[0].Floor = []string{"yellow"}
	s.Players[0].Wall[1][0] = true
	before := encoded(t, s)
	pick, _ := s.BotMoveAtLevel(BotCompetitive)
	different := Move{1, "blue", 0}
	if different == pick {
		different.Row = 1
	}
	for _, prediction := range []*Move{nil, &pick, &different} {
		advice, err := CoachClassicTurn(s.Table, prediction)
		if err != nil {
			t.Fatal(err)
		}
		moves := []Move{advice.Pick.Move}
		if prediction != nil && *prediction != pick {
			moves = append(moves, *prediction)
		}
		for _, alt := range advice.Alternatives {
			moves = append(moves, alt.Move)
		}
		if len(advice.Previews) != len(moves) {
			t.Fatalf("got %d previews for moves %v", len(advice.Previews), moves)
		}
		for i, preview := range advice.Previews {
			if preview.Move != moves[i] || slices.Contains(moves[:i], preview.Move) {
				t.Fatalf("unexpected preview %v at index %d for moves %v", preview.Move, i, moves)
			}
			played := State{Table: s.PublicTable(), FirstSeat: 1}
			events, err := played.ApplyRecorded(1, moves[i])
			if err != nil {
				t.Fatal(err)
			}
			human := events[0].Table.Players[0]
			if events[0].Kind != "draft" || !slices.Equal(preview.Lines, human.Lines) ||
				!slices.Equal(preview.Floor, human.Floor) || !reflect.DeepEqual(preview.Wall, human.Wall) {
				t.Fatalf("preview differs from the public draft checkpoint for %v", moves[i])
			}
		}
		others := encoded(t, advice.Previews[1:])
		first := advice.Previews[0]
		first.Wall[1][0] = false
		first.Lines[0] = Line{"black", 1}
		first.Floor[0] = "white"
		if encoded(t, s) != before || encoded(t, advice.Previews[1:]) != others {
			t.Fatal("editing a preview changed the source board or another preview")
		}
	}
}

func TestLiveCoachPreviewPatternLinesAndFloor(t *testing.T) {
	five := []string{"blue", "black", "blue", "white", "blue"}
	full := []string{"blue", "black", "blue", "white", "blue", "yellow", "white"}
	for _, tc := range []struct {
		name        string
		move        Move
		priorLine   Line
		floor       []string
		wantFloor   []string
		wantCount   int
		discarded   int
		markerLands bool
	}{
		{"empty line", Move{1, "red", 4}, Line{}, nil, []string{}, 3, 0, false},
		{"partial line", Move{1, "red", 5}, Line{"red", 1}, nil, []string{}, 4, 0, false},
		{"complete line and spill", Move{0, "red", 2}, Line{"red", 1}, five, append(slices.Clone(five), "first", "red"), 2, 1, true},
		{"floor destination", Move{0, "red", 0}, Line{}, nil, []string{"first", "red", "red", "red"}, 0, 0, true},
		{"full floor keeps marker privilege", Move{0, "red", 0}, Line{}, full, full, 0, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := classicTable(2, 1, true)
			before.Factories[4] = []string{"white"}
			group := []string{"red", "red", "red"}
			if tc.move.Source == 0 {
				before.Center = group
			} else {
				before.Factories[tc.move.Source-1] = group
			}
			human := &before.Players[0]
			human.Floor = slices.Clone(tc.floor)
			wantLines := slices.Clone(human.Lines)
			if row := tc.move.Row; row > 0 {
				human.Lines[row-1] = tc.priorLine
				wantLines[row-1] = Line{"red", tc.wantCount}
			}
			advice, err := CoachClassicTurn(before, &tc.move)
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(advice.Previews, func(p DraftPreview) bool { return p.Move == tc.move })
			if i < 0 {
				t.Fatalf("no preview for %v", tc.move)
			}
			p := advice.Previews[i]
			if !slices.Equal(p.Lines, wantLines) || !reflect.DeepEqual(p.Floor, tc.wantFloor) || !reflect.DeepEqual(p.Wall, human.Wall) {
				t.Fatalf("wrong board after %v: %+v", tc.move, p)
			}
			b := advice.Prediction
			if b == nil || b.Discarded != tc.discarded || b.TookMarker != (tc.move.Source == 0) || b.MarkerToFloor != tc.markerLands {
				t.Fatalf("wrong overflow or marker outcome: %+v", b)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(encoded(t, p)), &fields); err != nil {
				t.Fatal(err)
			}
			if len(fields) != 4 || fields["move"] == nil || fields["lines"] == nil || fields["wall"] == nil || fields["floor"] == nil {
				t.Fatalf("unexpected public preview fields: %v", fields)
			}
		})
	}
}

func TestLiveCoachLastDraftPreviewPrecedesFinalScoring(t *testing.T) {
	s := State{Table: classicTable(6, 1, true), FirstSeat: 1}
	s.Center = []string{"blue"}
	s.Players[0].Wall[0] = []bool{false, true, true, true, true}
	move := Move{0, "blue", 1}
	advice, err := CoachClassicTurn(s.Table, &move)
	if err != nil {
		t.Fatal(err)
	}
	if advice.Prediction == nil || !advice.Prediction.GameEnded || advice.Prediction.AwardedBonus.Rows == 0 {
		t.Fatalf("expected final-round awards for %v", move)
	}
	played := State{Table: s.PublicTable(), FirstSeat: 1}
	events, err := played.ApplyRecorded(1, move)
	if err != nil || len(events) != 3 || events[0].Kind != "draft" || events[2].Kind != "final" {
		t.Fatalf("expected a draft, scoring and final checkpoint: %v, %v", events, err)
	}
	for _, p := range advice.Previews {
		if p.Move == move {
			if p.Lines[0] != (Line{"blue", 1}) || p.Wall[0][0] || !slices.Equal(p.Floor, []string{"first"}) || !played.Players[0].Wall[0][0] {
				t.Fatalf("last draft preview must retain the full line and marker before wall scoring: %+v", p)
			}
			return
		}
	}
	t.Fatal("missing preview for the final draft")
}
