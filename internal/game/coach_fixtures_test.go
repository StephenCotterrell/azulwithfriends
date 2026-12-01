package game

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Reproduce the CLI examples from a full shuffled deal. Noob supplies the
// preceding seat-one decisions in place of a human; seat two plays Beginner.
// At the selected turn, seat one plays the specific move saved in the example.
func TestClassicCoachFixturesAreReachable(t *testing.T) {
	for _, tc := range []struct {
		file      string
		seedByte  byte
		draft     int
		actual    Move
		lastEvent string
		score     int // Seat one's score after the draft and any ensuing scoring.
	}{
		{"earlier-turn.json", 103, 3, Move{0, "yellow", 1}, "draft", 0},
		{"round-end.json", 103, 34, Move{0, "white", 4}, "refill", 21},
		{"final-scoring.json", 90, 60, Move{0, "black", 4}, "final", 65},
	} {
		t.Run(tc.file, func(t *testing.T) {
			state := newWithSeed([32]byte{tc.seedByte})
			for draft := 1; draft < tc.draft; draft++ {
				level := BotNoob
				if state.Turn == 2 {
					level = BotBeginner
				}
				move, ok := state.BotMoveAtLevel(level)
				if !ok {
					t.Fatalf("no move on draft %d", draft)
				}
				if err := state.Apply(state.Turn, move); err != nil {
					t.Fatalf("draft %d: %v", draft, err)
				}
			}

			file, err := os.Open(filepath.Join("../../cmd/coach/testdata", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			var fixture struct {
				Table  Table `json:"table"`
				Actual Move  `json:"actual"`
			}
			decoder := json.NewDecoder(file)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&fixture); err != nil {
				t.Fatal(err)
			}
			if state.Turn != 1 || !reflect.DeepEqual(fixture.Table, state.PublicTable()) || fixture.Actual != tc.actual {
				t.Fatalf("example differs from the seat-one decision at draft %d", tc.draft)
			}
			events, err := state.ApplyRecorded(1, fixture.Actual)
			if err != nil {
				t.Fatal(err)
			}
			if got := events[len(events)-1].Kind; got != tc.lastEvent || state.Players[0].Score != tc.score {
				t.Errorf("got %s, score %d; want %s, score %d", got, state.Players[0].Score, tc.lastEvent, tc.score)
			}
		})
	}
}
