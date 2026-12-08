package game

import (
	"context"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/cryptotest"
)

// Play a genuine match using the same reproducible opening as the Classic
// render fixture. No production code has access to this seed or these choices.
func recordedTipMatch(t *testing.T, bestHuman bool) []HistoryEvent {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 5006)
	return playTipMatch(t, New(), bestHuman)
}

func playTipMatch(t testing.TB, s State, bestHuman bool) []HistoryEvent {
	t.Helper()
	events := []HistoryEvent{{Kind: "opening", Table: s.PublicTable()}}
	for !s.Finished {
		if len(events) > MaxFinalScoreTipEvents {
			t.Fatal("test game did not finish within the supported archive size")
		}
		level := BotBeginner
		if s.Turn == 1 {
			level = BotIntermediate
		}
		m, ok := s.BotMoveAtLevel(level)
		if !ok {
			t.Fatal("no legal draft")
		}
		if bestHuman && s.Turn == 1 {
			// Highest current score, then least spill, then completed line.
			// No same-group alternative can improve those outcomes together.
			var best []int
			for _, move := range s.legalMoves() {
				branch := analyzeBranch(&s, move)
				completed := 0
				if branch.CompletedLine {
					completed = 1
				}
				rank := []int{tipScore(branch), -branch.ToFloor - branch.Discarded, completed}
				if slices.Compare(rank, best) > 0 {
					m, best = move, rank
				}
			}
		}
		draft, err := s.ApplyRecorded(s.Turn, m)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, draft...)
	}
	return events
}

func TestFinalScoreTipAnchorsARealLegalAlternative(t *testing.T) {
	events := recordedTipMatch(t, false)
	original := encoded(t, events)
	tip := BuildFinalScoreTip(t.Context(), events, 1)
	if tip == nil || tip.PreEventIndex != 30 || tip.DraftEventIndex != 31 || tip.Round != 3 || tip.Horizon != "if-scored-now" {
		t.Fatalf("wrong archived moment %+v", tip)
	}
	before, draft := events[tip.PreEventIndex].Table, events[tip.DraftEventIndex]
	if before.Turn != 1 || before.Players[0].Score != 16 || before.Players[0].Lines[3] != (Line{"red", 3}) ||
		draft.Kind != "draft" || draft.Table.LastMove.Move != tip.Actual.Move {
		t.Fatal("tip is not anchored to the actual human decision")
	}
	for i, b := range []FinalScoreTipBranch{tip.Actual, tip.Alternative} {
		row := []int{1, 4}[i]
		if b.Move != (Move{2, "red", row}) || b.Taken != 1 || b.Placed != 1 || b.ToFloor != 0 || b.Discarded != 0 || !b.CompletedLine || b.Score != 19+i {
			t.Fatalf("incorrect comparison %+v", b)
		}
		s := State{Table: before}
		s.Table = s.PublicTable()
		played, err := s.ApplyRecorded(1, b.Move)
		if err != nil || len(played) != 1 || s.Players[0].Score != 16 || s.Players[0].Lines[row-1].Count != row {
			t.Fatalf("normal entry point did not produce the described placement: %v", err)
		}
		s.scoreRound(nil)
		if s.Players[0].Score != b.Score {
			t.Fatalf("conditional score %d differs from the scorer's %d", b.Score, s.Players[0].Score)
		}
	}
	for _, part := range []string{"Line 4 already held 3 red tiles", "both lines needed 1 more tile", "If the round scored now", "4 wall points with line 4 instead of 3 with line 1"} {
		if !strings.Contains(tip.Reason, part) {
			t.Errorf("concrete explanation %q omits %q", tip.Reason, part)
		}
	}
	if next := BuildFinalScoreTip(t.Context(), events, 1); !reflect.DeepEqual(next, tip) || encoded(t, events) != original {
		t.Fatal("selection was nondeterministic or changed the archived recording")
	}
}

func TestFinalScoreTipFailsClosedOnUnverifiedEvidence(t *testing.T) {
	original := recordedTipMatch(t, false)
	for _, tc := range []struct {
		name   string
		change func([]HistoryEvent) []HistoryEvent
	}{
		{"baseline", func(e []HistoryEvent) []HistoryEvent { e[0].Kind = "baseline"; return e }},
		{"clock finish", func(e []HistoryEvent) []HistoryEvent { e[len(e)-1].Kind = "timeout"; return e }},
		{"truncated", func(e []HistoryEvent) []HistoryEvent { return e[:len(e)-1] }},
		{"oversized", func(e []HistoryEvent) []HistoryEvent { return make([]HistoryEvent, MaxFinalScoreTipEvents+1) }},
		{"unsupported variant", func(e []HistoryEvent) []HistoryEvent { e[0].Table.Variant = 6; return e }},
		{"fabricated initial score", func(e []HistoryEvent) []HistoryEvent { e[0].Table.Players[0].Score = math.MaxInt; return e }},
		{"bad wall shape", func(e []HistoryEvent) []HistoryEvent { e[12].Table.Players[0].Wall = nil; return e }},
		{"missing actual drafts", func(e []HistoryEvent) []HistoryEvent { return slices.Delete(e, 15, 17) }},
		{"wrong count at tip", func(e []HistoryEvent) []HistoryEvent { e[31].Table.LastMove.Count++; return e }},
		{"refill seat", func(e []HistoryEvent) []HistoryEvent {
			i := slices.IndexFunc(e, func(e HistoryEvent) bool { return e.Kind == "refill" })
			e[i].Table.Turn = 3 - e[i].Table.Turn
			return e
		}},
		{"fabricated awards with correct net", func(e []HistoryEvent) []HistoryEvent {
			for _, event := range e[len(e)-2:] {
				event.Table.LastRound.Players[0].Wall++
				event.Table.LastRound.Players[0].Penalty++
			}
			return e
		}},
		{"wrong final bonus categories with correct score", func(e []HistoryEvent) []HistoryEvent {
			e[len(e)-1].Table.Players[1].Bonus = Bonus{Rows: 10}
			return e
		}},
		{"wrong archived winner", func(e []HistoryEvent) []HistoryEvent { e[len(e)-1].Table.Winners = []int{2}; return e }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := slices.Clone(original)
			for i, e := range events {
				s := State{Table: e.Table}
				events[i].Table = s.PublicTable()
			}
			if tip := BuildFinalScoreTip(t.Context(), tc.change(events), 1); tip != nil {
				t.Fatalf("unverified archive produced %+v", tip)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if BuildFinalScoreTip(ctx, original, 1) != nil || BuildFinalScoreTip(t.Context(), original, 2) != nil {
		t.Fatal("canceled request or wrong seat yielded a tip")
	}
}

func TestTipCanBeAbsentFromACompleteArchive(t *testing.T) {
	if tip := BuildFinalScoreTip(t.Context(), recordedTipMatch(t, true), 1); tip != nil {
		t.Fatalf("invented an improvement %+v", tip)
	}
}

func TestFinalScoreTipOpaqueRefillStillRequiresPhysicalTileCounts(t *testing.T) {
	table := classicTable(2, 1, true)
	for i := range table.Factories {
		table.Factories[i] = []string{"blue", "blue", "blue", "blue"}
	}
	if !validTipDeal(table, false) {
		t.Fatal("all twenty blue tiles can be present in a visible deal")
	}
	table.Players[0].Wall[0][0] = true
	if validTipDeal(table, false) {
		t.Fatal("accepted a twenty-first blue tile while one is already on the wall")
	}
}

func TestTipScoreHorizonAndCappedFloor(t *testing.T) {
	// This opening makes a round-ending and middle-round version of the same
	// overflowing center move, with only three points available for deductions.
	table := classicTable(3, 1, true)
	table.Center, table.Factories[0] = []string{"red", "red", "red"}, []string{"white"}
	p := &table.Players[0]
	p.Score, p.Wall[0][1] = 1, true
	p.Floor = []string{"blue", "black", "blue", "white", "blue"}
	move := Move{0, "red", 1}
	for _, closing := range []bool{false, true} {
		if closing {
			table.Factories[0] = nil
		}
		state := State{Table: table}
		b := analyzeBranch(&state, move)
		if b.RoundEnded != closing || !b.TookMarker || !b.MarkerToFloor || b.Discarded != 1 || b.ToFloor != 1 || b.IfScoredNow != (RoundPoints{Wall: 2, Penalty: 3}) || tipBranch(b).Score != 0 {
			t.Fatalf("marker, colored overflow or zero-floor horizon misstated: %+v", b)
		}
	}
	a := DraftBranch{RoundEnded: true, ScoreAfter: 12}
	b := DraftBranch{RoundEnded: true, GameEnded: true, ScoreAfter: 22, Placed: 1}
	if tipScore(b) != 22 || tipPlacementRank(a, b) != [4]int{} {
		t.Fatal("included an unpaid bonus or compared a final and nonfinal score")
	}
}

func TestTipExplainsWhereOneSpilledTileWouldGo(t *testing.T) {
	s := State{Table: classicTable(2, 1, true)}
	s.Factories[0], s.Factories[1] = []string{"red"}, []string{"blue"}
	for _, c := range []struct {
		row   int
		floor []string
		want  string
	}{
		{1, nil, "Line 1 needed one red tile. Placing it there would finish the line and keep the tile off the floor."},
		{1, []string{"blue", "blue", "blue", "blue", "red", "red", "red"}, "Line 1 needed one red tile. Placing it there would finish the line and save the tile from being discarded."},
		{3, nil, "Line 3 had room for the red tile. Placing it there would keep the tile off the floor and leave 2 spaces open."},
	} {
		s.Players[0].Floor = c.floor
		actual := analyzeBranch(&s, Move{1, "red", 0})
		alternative := analyzeBranch(&s, Move{1, "red", c.row})
		if got := tipPlacementReason(&s, actual, alternative); got != c.want {
			t.Fatalf("single-tile explanation = %q, want %q", got, c.want)
		}
	}
}

func BenchmarkFinalScoreTip(b *testing.B) {
	events := playTipMatch(b, newWithSeed([32]byte{15}), false)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		BuildFinalScoreTip(b.Context(), events, 1)
	}
}
