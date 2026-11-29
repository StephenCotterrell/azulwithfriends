package game

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"
)

var updatePractice = flag.Bool("update-practice", false, "regenerate the Beginner practice exchange")

type practiceTable struct {
	tutorialTable
	Opponent Player `json:"opponent"`
}

func practiceSnapshot(table Table) practiceTable {
	return practiceTable{tutorialSnapshot(table), table.Players[1]}
}

type practiceReply struct {
	Move        Draft          `json:"move"`
	AfterPlayer practiceTable  `json:"afterPlayer"`
	BotMove     Draft          `json:"botMove"`
	Scored      practiceTable  `json:"scored"`
	Points      [2]RoundPoints `json:"points"`
}

type practiceExchange struct {
	Opening     practiceTable   `json:"opening"`
	GuidedMove  Draft           `json:"guidedMove"`
	AfterGuided practiceTable   `json:"afterGuided"`
	BotMove     Draft           `json:"botMove"`
	AfterBot    practiceTable   `json:"afterBot"`
	Replies     []practiceReply `json:"replies"`
}

func beginnerDraft(t *testing.T, s *State) []HistoryEvent {
	t.Helper()
	move, ok := s.BotMoveAtLevel(BotBeginner)
	if !ok {
		t.Fatal("Beginner has no move")
	}
	events, err := s.ApplyRecorded(2, move)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// Prepare a full first-round deal, then play the earlier turns. Even the
// offscreen opponent turns are chosen by the real Beginner policy.
func practiceOpening(t *testing.T) State {
	t.Helper()
	s := State{Table: classicTable(1, 1, true), FirstSeat: 1}
	s.Factories = [][]string{
		{"red", "red", "blue", "yellow"},
		{"yellow", "yellow", "blue", "blue"},
		{"white", "white", "white", "white"},
		{"red", "red", "yellow", "white"},
		{"black", "black", "black", "black"},
	}
	dealt := map[string]int{}
	for _, factory := range s.Factories {
		for _, color := range factory {
			dealt[color]++
		}
	}
	for _, color := range colors[:ClassicSize] {
		for range 20 - dealt[color] {
			s.Bag = append(s.Bag, color)
		}
	}
	apply(t, &s, 1, Move{2, "yellow", 4})
	beginnerDraft(t, &s)
	apply(t, &s, 1, Move{4, "red", 5})
	beginnerDraft(t, &s)
	checkTotal(t, s)
	return s
}

// Refresh the bundled snapshots after reviewing changes to Beginner or the rules:
// go test ./internal/game -run '^TestPracticeExchange$' -update-practice
func TestPracticeExchange(t *testing.T) {
	s := practiceOpening(t)
	f := practiceExchange{Opening: practiceSnapshot(s.PublicTable())}
	apply(t, &s, 1, Move{1, "red", 2})
	f.GuidedMove = *s.LastMove
	f.AfterGuided = practiceSnapshot(s.PublicTable())
	beginnerDraft(t, &s)
	f.BotMove = *s.LastMove
	f.AfterBot = practiceSnapshot(s.PublicTable())
	if f.BotMove.Move != (Move{0, "blue", 3}) || f.BotMove.Count != 3 || s.MarkerInCenter || s.FirstSeat != 2 {
		t.Fatalf("review the changed Beginner reply before updating the exchange: %+v", f.BotMove)
	}

	// Branch from exactly the same table for every move the server offers.
	// Replaying a saved state keeps mutable boards and supplies independent.
	start := encoded(t, s)
	for _, move := range s.View().LegalMoves {
		var branch State
		if err := json.Unmarshal([]byte(start), &branch); err != nil {
			t.Fatal(err)
		}
		apply(t, &branch, 1, move)
		reply := practiceReply{Move: *branch.LastMove, AfterPlayer: practiceSnapshot(branch.PublicTable())}
		events := beginnerDraft(t, &branch)
		if len(events) != 3 || events[1].Kind != "scoring" || events[2].Kind != "refill" {
			t.Fatalf("expected Beginner's final reply to score round one after %+v", move)
		}
		reply.BotMove = *events[0].Table.LastMove
		reply.Scored = practiceSnapshot(events[1].Table)
		reply.Points = events[1].Table.LastRound.Players
		f.Replies = append(f.Replies, reply)
		checkTotal(t, branch)
	}
	if len(f.Replies) != 7 {
		t.Fatalf("expected seven legal independent drafts, got %d", len(f.Replies))
	}

	const path = "../../web/src/practiceScenario.json"
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if *updatePractice {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, saved) {
		t.Fatal("practice exchange differs from Beginner play. Review it, then regenerate with -update-practice")
	}
}
