package game

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestVariantGames(t *testing.T) {
	for _, size := range []int{0, 3, 8} {
		if _, err := NewWithVariant(size); err == nil {
			t.Errorf("started invalid size %d", size)
		}
	}
	for _, size := range []int{4, 5, 6, 7} {
		t.Run(fmt.Sprintf("%dx%d", size, size), func(t *testing.T) {
			s, err := NewWithVariant(size)
			if err != nil || s.Variant != size || len(s.Factories) != size || len(s.Bag) != 16*size {
				t.Fatalf("wrong opening deal for size %d: %v, %+v", size, err, s)
			}
			for _, f := range s.Factories {
				if len(f) != 4 {
					t.Fatal("a factory did not receive four tiles")
				}
			}
			for _, p := range s.Players {
				if len(p.Lines) != size || len(p.Wall) != size {
					t.Fatal("wrong player board size")
				}
				for _, r := range p.Wall {
					if len(r) != size {
						t.Fatal("wrong wall row length")
					}
				}
			}

			// Play through at least one bag refill and restore every round opener.
			s = newVariantWithSeed(size, [32]byte{7})
			initialSeed := s.ShuffleSeed
			for turn := 0; !s.Finished; turn++ {
				if turn > 400 {
					t.Fatal("game never ended")
				}
				checkTotal(t, s)
				move, ok := s.BotMoveAtLevel(BotNoob)
				if !ok {
					t.Fatal("no legal move")
				}
				round := s.Round
				events, err := s.ApplyRecorded(s.Turn, move)
				if err != nil {
					t.Fatal(err)
				}
				for _, event := range events {
					if event.Table.Variant != size || !event.Table.validBoard() {
						t.Fatalf("bad %s board in event", event.Kind)
					}
				}
				if s.Round != round {
					var restored State
					if err := json.Unmarshal([]byte(encoded(t, s)), &restored); err != nil || !reflect.DeepEqual(s, restored) {
						t.Fatalf("round opener did not survive restore: %v", err)
					}
					s = restored
				}
			}
			checkTotal(t, s)
			if len(s.Winners) == 0 || s.Round < size || (size >= 6 && s.ShuffleSeed == initialSeed) {
				t.Fatalf("incomplete result or unexercised refill at size %d, round %d", size, s.Round)
			}
		})
	}
}

func TestVariantLastColorAndFinalBonuses(t *testing.T) {
	for _, size := range []int{4, 6, 7} {
		s := State{Table: newTable(size), FirstSeat: 1}
		s.Round, s.Turn = 6, 1
		p := &s.Players[0]
		last := size - 1
		color := colors[last]
		column := (last + last) % size
		for i := range size {
			p.Wall[last][i] = true
			p.Wall[i][column] = true
			p.Wall[i][(i+last)%size] = true
		}
		p.Wall[last][column] = false
		p.Lines[last] = Line{color, size - 1}
		s.Factories[last] = []string{color}
		move := Move{Source: size, Color: color, Row: size}
		if !slices.Contains(s.View().LegalMoves, move) {
			t.Fatalf("missing last-factory to last-line move: %+v", move)
		}
		events, err := s.ApplyRecorded(1, move)
		if err != nil || len(events) != 3 || events[2].Kind != "final" || !s.Finished || !p.Wall[last][column] {
			t.Fatalf("size %d failed to score last tile: %v", size, err)
		}
		if p.Bonus != (Bonus{Rows: 2, Columns: 7, Colors: 10}) || s.LastRound.Players[0].Wall != 2*size || p.Score != 2*size+19 {
			t.Fatalf("size %d incorrect crossing or bonuses: %+v", size, p)
		}
	}
}

func TestVariantReadsLegacyAndRejectsMalformedBoards(t *testing.T) {
	original := newWithSeed([32]byte{7})
	withoutSize := func(s string) []byte {
		return []byte(strings.Replace(s, `"variant":5,`, "", 1))
	}
	var restored State
	if err := json.Unmarshal(withoutSize(encoded(t, original)), &restored); err != nil || !reflect.DeepEqual(restored, original) {
		t.Fatalf("legacy Classic save did not resume identically: %v", err)
	}
	var e HistoryEvent
	opening := HistoryEvent{Kind: "opening", Table: original.PublicTable()}
	if err := json.Unmarshal(withoutSize(encoded(t, opening)), &e); err != nil || !reflect.DeepEqual(e, opening) {
		t.Fatalf("legacy Classic history did not decode identically: %v", err)
	}
	for _, value := range []string{"null", "0", "3", "8"} {
		invalid := strings.Replace(encoded(t, original), `"variant":5`, `"variant":`+value, 1)
		if err := json.Unmarshal([]byte(invalid), &restored); err == nil {
			t.Errorf("accepted explicit saved variant %s", value)
		}
		invalid = strings.Replace(encoded(t, opening), `"variant":5`, `"variant":`+value, 1)
		if err := json.Unmarshal([]byte(invalid), &e); err == nil {
			t.Errorf("accepted explicit history variant %s", value)
		}
	}
	for _, corrupt := range []func(*State){
		func(s *State) { s.Variant = 0 },
		func(s *State) { s.Variant = 6 },
		func(s *State) { s.Players[0].Wall[3] = nil },
		func(s *State) { s.Players[1].Lines = nil },
		func(s *State) { s.Players[1].Floor = make([]string, 8) },
		func(s *State) { s.Players[0].Lines[0] = Line{"green", 1} },
		func(s *State) { s.Factories[2][0] = "purple" },
	} {
		s := newWithSeed([32]byte{7})
		corrupt(&s)
		before := encoded(t, s)
		if err := json.Unmarshal([]byte(before), &restored); err == nil || !reflect.DeepEqual(restored, original) {
			t.Fatal("invalid saved state accepted or changed destination")
		}
		if s.Apply(1, Move{1, "red", 1}) == nil || len(s.View().LegalMoves) != 0 || before != encoded(t, s) {
			t.Fatal("malformed state was playable or changed")
		}
	}
}

func TestWallColorMatchesPlacements(t *testing.T) {
	for size := 4; size <= 7; size++ {
		board := newTable(size)
		for row := range size {
			for i, color := range colors[:size] {
				column := wallColumn(row, i, size)
				if got := board.WallColor(row, column); got != color {
					t.Errorf("size %d row %d column %d: got %q, want %q", size, row, column, got, color)
				}
			}
		}
		if board.WallColor(-1, 0) != "" || board.WallColor(0, size) != "" {
			t.Error("out-of-bounds wall coordinate returned a color")
		}
	}
	if (Table{}).WallColor(0, 0) != "" {
		t.Error("unsupported board size returned a color")
	}
}
