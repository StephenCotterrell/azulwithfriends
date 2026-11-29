package game

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"slices"
	"testing"
)

// Refresh the browser fixture with:
// go test ./internal/game -run '^TestTutorialRound$' -update-tutorial
var updateTutorial = flag.Bool("update-tutorial", false, "regenerate the guided first round")

type tutorialTable struct {
	Factories      [][]string `json:"factories"`
	Center         []string   `json:"center"`
	MarkerInCenter bool       `json:"markerInCenter"`
	Player         Player     `json:"player"`
}

func tutorialSnapshot(table Table) tutorialTable {
	return tutorialTable{table.Factories, table.Center, table.MarkerInCenter, table.Players[0]}
}

type tutorialOutcome struct {
	BeforeScoring tutorialTable `json:"beforeScoring"`
	Scored        tutorialTable `json:"scored"`
	Points        RoundPoints   `json:"points"`
}

// Deal a fixed, physically possible opening using all 100 Classic tiles. Play
// the first three drafts offscreen so the learner can finish in just two turns.
func tutorialOpening(t *testing.T) State {
	t.Helper()
	deal := []string{
		"blue", "blue", "blue", "yellow",
		"red", "red", "red", "yellow",
		"black", "black", "black", "black",
		"white", "white", "white", "white",
		"red", "red", "red", "red",
	}
	s := State{Table: newTable(ClassicSize), FirstSeat: 2}
	for _, color := range colors[:ClassicSize] {
		count := 20
		for _, tile := range deal {
			if tile == color {
				count--
			}
		}
		for range count {
			s.Bag = append(s.Bag, color)
		}
	}
	slices.Reverse(deal) // startRound deals from the end of the bag.
	s.Bag = append(s.Bag, deal...)
	s.startRound()
	apply(t, &s, 2, Move{3, "black", 4})
	apply(t, &s, 1, Move{4, "white", 5})
	apply(t, &s, 2, Move{5, "red", 5})
	checkTotal(t, s)
	return s
}

func TestTutorialRound(t *testing.T) {
	var fixture struct {
		Opening tutorialTable   `json:"opening"`
		Choice  tutorialTable   `json:"choice"`
		Fit     tutorialOutcome `json:"fit"`
		Spill   tutorialOutcome `json:"spill"`
	}
	for _, path := range []struct {
		row       int
		wantFloor []string
		points    RoundPoints
		outcome   *tutorialOutcome
	}{
		{2, []string{firstMarker}, RoundPoints{Wall: 3, Penalty: 1}, &fixture.Fit},
		{1, []string{firstMarker, "yellow"}, RoundPoints{Wall: 2, Penalty: 2}, &fixture.Spill},
	} {
		s := tutorialOpening(t)
		fixture.Opening = tutorialSnapshot(s.PublicTable())
		apply(t, &s, 1, Move{1, "blue", 3})
		apply(t, &s, 2, Move{2, "red", 3})
		fixture.Choice = tutorialSnapshot(s.PublicTable())

		events, err := s.ApplyRecorded(1, Move{0, "yellow", path.row})
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 3 || events[0].Kind != "draft" || events[1].Kind != "scoring" || events[2].Kind != "refill" {
			t.Fatalf("line %d did not close the first round", path.row)
		}
		draft, scored := events[0].Table, events[1].Table
		points := scored.LastRound.Players[0]
		if !slices.Equal(draft.Players[0].Floor, path.wantFloor) || points != path.points || s.Round != 2 || s.Turn != 1 {
			t.Fatalf("line %d: floor %v, scored %+v, next round %d seat %d", path.row, draft.Players[0].Floor, points, s.Round, s.Turn)
		}
		*path.outcome = tutorialOutcome{tutorialSnapshot(draft), tutorialSnapshot(scored), points}
		checkTotal(t, s)
	}

	const file = "../../web/src/tutorialScenario.json"
	data, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if *updateTutorial {
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	saved, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, data) {
		t.Fatal("tutorial differs from Classic play. Review outcomes, then regenerate with -update-tutorial")
	}
}
