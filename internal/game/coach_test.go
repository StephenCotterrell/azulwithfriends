package game

import (
	"reflect"
	"slices"
	"testing"
)

func TestCoachUsesTheAdjacentRecordedDraft(t *testing.T) {
	s := tutorialOpening(t)
	apply(t, &s, 1, Move{1, "blue", 3})
	previous, err := s.ApplyRecorded(2, Move{2, "red", 3})
	if err != nil {
		t.Fatal(err)
	}
	move := Move{0, "yellow", 1}
	events, err := s.ApplyRecorded(1, move)
	if err != nil {
		t.Fatal(err)
	}
	before, draft := previous[0], events[0]
	got, err := AnalyzeRecordedClassicDraft(before, draft)
	if err != nil || got.Actual.Move != move || got.Actual.Awarded != (RoundPoints{Wall: 2, Penalty: 2}) {
		t.Fatalf("recorded last draft: %+v, %v", got.Actual, err)
	}
	if _, err := AnalyzeRecordedClassicDraft(before, events[1]); err == nil {
		t.Fatal("scoring frame retained the last move but is not a draft")
	}
	// A legal move with the same metadata still needs the right resulting board.
	draft.Table.Players[0].Score++
	if _, err := AnalyzeRecordedClassicDraft(before, draft); err == nil {
		t.Fatal("accepted a board that the recorded move did not produce")
	}
}

func TestLiveCoachComparesVisibleOpponentReplies(t *testing.T) {
	// Blue gives the human more wall points if scored now. Leaving red lets
	// the opponent finish a wall row on the only remaining draft.
	s := State{Table: classicTable(5, 1, true)}
	s.Factories[0], s.Factories[1] = []string{"blue"}, []string{"red"}
	s.Players[0].Wall[1][0] = true
	s.Players[1].Wall[0] = []bool{true, true, false, true, true}
	original := encoded(t, s)
	prediction := Move{1, "blue", 1}
	advice, err := CoachClassicTurn(s.Table, &prediction)
	if err != nil {
		t.Fatal(err)
	}
	if advice.Pick.Move.Color != "red" || advice.Prediction == nil || advice.Prediction.Move != prediction {
		t.Fatalf("expected a red coach pick compared with blue: %+v", advice)
	}
	for _, tc := range []struct {
		branch DraftBranch
		reply  *CoachReply
		color  string
	}{{advice.Pick, advice.ReplyToPick, "blue"}, {*advice.Prediction, advice.ReplyToPrediction, "red"}} {
		next := s.simulateDraft(tc.branch.Move)
		if tc.reply == nil || !slices.Contains(next.legalMoves(), tc.reply.Move) || tc.reply.Move.Color != tc.color || tc.reply.Taken != 1 {
			t.Fatalf("bad modeled reply to %+v: %+v", tc.branch.Move, tc.reply)
		}
	}
	if advice.ReplyToPrediction.Move.Row != 1 || !advice.ReplyToPrediction.CompletedLine {
		t.Fatalf("expected modeled red reply to complete line 1: %+v", advice.ReplyToPrediction)
	}
	if advice.Pick.ScoreAfter != s.Players[0].Score || advice.Prediction.ScoreAfter != s.Players[0].Score {
		t.Fatal("the human draft left a factory, so no points could be awarded yet")
	}
	if encoded(t, s) != original {
		t.Fatal("coaching mutated the saved position")
	}
}

func TestCoachDistinguishesProjectedAndAwardedPoints(t *testing.T) {
	for _, tc := range []struct {
		name      string
		roundEnds bool
	}{
		{"tiles remain", false},
		{"last draft", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := classicTable(3, 1, true)
			before.Center = []string{"red", "red", "red"}
			if !tc.roundEnds {
				before.Factories[1] = []string{"white"}
			}
			p := &before.Players[0]
			p.Score = 1
			p.Wall[0][1] = true // A red tile on row one will touch this yellow tile.
			p.Floor = []string{"blue", "black", "blue", "white", "blue"}
			original := encoded(t, before)
			move := Move{0, "red", 1}
			report, err := AnalyzeClassicDraft(before, move)
			if err != nil {
				t.Fatal(err)
			}
			if encoded(t, before) != original {
				t.Fatal("analysis mutated the input snapshot")
			}
			got := report.Actual
			if report.Round != 3 || report.Seat != 1 || got.Move != move || got.ScoreBefore != 1 ||
				got.Taken != 3 || got.Placed != 1 || got.ToFloor != 1 || got.Discarded != 1 ||
				!got.TookMarker || !got.MarkerToFloor || !got.CompletedLine {
				t.Fatalf("wrong draft or overflow: %+v", got)
			}
			// Seven floor spaces nominally cost 14. Only three points are available.
			want := RoundPoints{Wall: 2, Penalty: 3}
			if got.IfScoredNow != want || got.RoundEnded != tc.roundEnds || got.GameEnded {
				t.Fatalf("wrong score projection or boundary: %+v", got)
			}
			if tc.roundEnds {
				if got.Awarded != want || got.ScoreAfter != 0 {
					t.Fatalf("wrong awarded score after round resolution: %+v", got)
				}
			} else if got.Awarded != (RoundPoints{}) || got.ScoreAfter != 1 {
				t.Fatalf("unfinished round awarded projected points: %+v", got)
			}
		})
	}
}

func TestCoachOnlyAwardsBonusesAtGameEnd(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		otherFactory, otherRow bool
		wantRound, wantFinal   bool
		wantScore              int
	}{
		{"mid-round projection", true, true, false, false, 9},
		{"column on nonfinal round", false, false, true, false, 14},
		{"opponent completes a row", false, true, true, true, 21},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := classicTable(5, 1, false)
			before.Center = []string{"yellow"}
			if tc.otherFactory {
				before.Factories[0] = []string{"blue"}
			}
			p := &before.Players[0]
			p.Score = 9
			p.Lines[4] = Line{"yellow", 4}
			// The fifth yellow in this line completes the leftmost wall column.
			for r := range 4 {
				p.Wall[r][0] = true
			}
			if tc.otherRow {
				opponent := &before.Players[1]
				opponent.Wall[0] = []bool{true, true, false, true, true}
				opponent.Lines[0] = Line{"red", 1}
			}
			report, err := AnalyzeClassicDraft(before, Move{0, "yellow", 5})
			if err != nil {
				t.Fatal(err)
			}
			got := report.Actual
			column := Bonus{Columns: 7}
			if got.BonusOnProjectedWall != column || got.IfScoredNow != (RoundPoints{Wall: 5}) ||
				got.ScoreAfter != tc.wantScore || got.GameEnded != tc.wantFinal || got.RoundEnded != tc.wantRound {
				t.Fatalf("wrong scoring boundary: %+v", got)
			}
			var wantBonus Bonus
			if tc.wantFinal {
				wantBonus = column
			}
			if got.AwardedBonus != wantBonus {
				t.Fatalf("awarded bonus = %+v, want %+v", got.AwardedBonus, wantBonus)
			}
		})
	}
}

func TestCoachAlternatives(t *testing.T) {
	t.Run("projected score, quantity and stable legal order", func(t *testing.T) {
		before := classicTable(2, 1, false)
		before.Factories[0] = []string{"blue", "red", "red"}
		before.Factories[1] = []string{"yellow"}
		actual := Move{1, "red", 1}
		report, err := AnalyzeClassicDraft(before, actual)
		if err != nil {
			t.Fatal(err)
		}
		// Red on line two and blue or yellow on line one all project one point.
		// Red fits two tiles and blue comes before yellow in legal move order.
		want := []Move{{1, "red", 2}, {1, "blue", 1}}
		if len(report.Alternatives) != len(want) {
			t.Fatalf("got %d alternatives, want %d", len(report.Alternatives), len(want))
		}
		for i, alternative := range report.Alternatives {
			if alternative.Move != want[i] {
				t.Errorf("alternative %d = %+v, want %+v", i+1, alternative.Move, want[i])
			}
		}
		again, err := AnalyzeClassicDraft(before, actual)
		if err != nil || !reflect.DeepEqual(again, report) {
			t.Fatalf("same position gave a different analysis: %+v, %v", again, err)
		}
	})

	t.Run("lower spill wins a score tie before quantity", func(t *testing.T) {
		before := classicTable(3, 1, true)
		before.Center = []string{"red", "red", "red"}
		before.Factories[0] = []string{"blue"}
		p := &before.Players[0]
		p.Floor = []string{"yellow", "blue", "red", "yellow", "blue", "red", "white"}
		for row := 2; row < ClassicSize; row++ {
			p.Wall[row][wallColumn(row, colorIndex("red"), ClassicSize)] = true
		}
		report, err := AnalyzeClassicDraft(before, Move{0, "red", 0})
		if err != nil {
			t.Fatal(err)
		}
		if !report.Actual.TookMarker || report.Actual.MarkerToFloor || report.Actual.Discarded != 3 {
			t.Fatalf("incorrect full-floor center draft: %+v", report.Actual)
		}
		// The full floor absorbs all wall points. A single blue fits a line;
		// taking three reds spills at least one even when two reds fit.
		if len(report.Alternatives) != 2 || report.Alternatives[0].Move != (Move{1, "blue", 1}) ||
			report.Alternatives[1].Move != (Move{1, "blue", 2}) {
			t.Fatalf("expected two spill-free blue moves, got %+v", report.Alternatives)
		}
	})

	for _, tc := range []struct {
		name        string
		blockedRows int
		want        []Move
	}{
		{"one alternative", 4, []Move{{0, "blue", 5}}},
		{"forced floor", 5, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := classicTable(5, 1, false)
			before.Center = []string{"blue"}
			for row := range tc.blockedRows {
				before.Players[0].Wall[row][row] = true
			}
			report, err := AnalyzeClassicDraft(before, Move{0, "blue", 0})
			if err != nil {
				t.Fatal(err)
			}
			var got []Move
			for _, alt := range report.Alternatives {
				got = append(got, alt.Move)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("alternatives = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Cross-check every human turn of the seeded game used by TestRecordedMatch.
// Score each alternative through normal play with the real bag and seed, while
// the analysis receives just the public pre-draft snapshot.
func TestCoachAgainstRecordedMatch(t *testing.T) {
	var seed [32]byte
	copy(seed[:], "azul-with-friends-history-2026")
	live := newWithSeed(seed)
	var reviews, roundEnds int
	for drafts := 0; !live.Finished; drafts++ {
		if drafts >= 63 {
			t.Fatal("fixture did not finish in 63 drafts")
		}
		level := BotIntermediate
		if live.Turn == 2 {
			level = BotBeginner
		}
		move, ok := live.BotMoveAtLevel(level)
		if !ok {
			t.Fatalf("no move at draft %d", drafts+1)
		}
		if live.Turn == 1 {
			before := live.PublicTable()
			report, err := AnalyzeClassicDraft(before, move)
			if err != nil {
				t.Fatalf("draft %d: %v", drafts+1, err)
			}
			legal := live.View().LegalMoves
			if report.Actual.Move != move || len(report.Alternatives) != min(2, len(legal)-1) {
				t.Fatalf("draft %d: unexpected analyzed moves %+v", drafts+1, report)
			}
			seen := make(map[Move]bool)
			for _, branch := range append([]DraftBranch{report.Actual}, report.Alternatives...) {
				if seen[branch.Move] || !slices.Contains(legal, branch.Move) {
					t.Fatalf("draft %d: duplicate or illegal move %+v", drafts+1, branch.Move)
				}
				seen[branch.Move] = true
				next := live
				next.Table = live.PublicTable()
				next.Bag = slices.Clone(live.Bag)
				next.Discard = slices.Clone(live.Discard)
				events, err := next.ApplyRecorded(1, branch.Move)
				if err != nil {
					t.Fatalf("draft %d: normal play rejects %+v: %v", drafts+1, branch.Move, err)
				}
				ended := len(events) > 1
				var awarded RoundPoints
				if ended {
					awarded = next.LastRound.Players[0]
					roundEnds++
				}
				if branch.RoundEnded != ended || branch.GameEnded != next.Finished ||
					branch.ScoreBefore != before.Players[0].Score || branch.ScoreAfter != next.Players[0].Score ||
					branch.Awarded != awarded || branch.AwardedBonus != next.Players[0].Bonus ||
					branch.Taken != events[0].Table.LastMove.Count {
					t.Fatalf("draft %d: analysis %+v disagrees with normal play (score %d, round %+v, bonus %+v, final %v)",
						drafts+1, branch, next.Players[0].Score, awarded, next.Players[0].Bonus, next.Finished)
				}
			}
			reviews++
		}
		apply(t, &live, live.Turn, move)
	}
	if reviews == 0 || roundEnds == 0 || live.Players[0].Score != 30 || live.Players[1].Score != 56 {
		t.Fatalf("fixture diverged: %d reviews, %d round endings, final score %d–%d",
			reviews, roundEnds, live.Players[0].Score, live.Players[1].Score)
	}
}

func TestCoachRejectsInvalidInputs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Table)
		move   Move
	}{
		{"experimental board", func(p *Table) {
			*p = newTable(4)
			p.Turn, p.Round = 1, 1
			p.Center = []string{"red"}
		}, Move{0, "red", 1}},
		{"computer turn", func(p *Table) { p.Turn = 2 }, Move{0, "red", 1}},
		{"scoring frame", func(p *Table) { p.Turn = 0 }, Move{0, "red", 1}},
		{"finished match", func(p *Table) { p.Finished = true }, Move{0, "red", 1}},
		{"malformed board", func(p *Table) { p.Players[1].Wall[0] = nil }, Move{0, "red", 1}},
		{"duplicated marker", func(p *Table) { p.Players[1].Floor = []string{firstMarker} }, Move{0, "red", 1}},
		{"corrupt completed line", func(p *Table) {
			p.Players[1].Lines[0] = Line{"red", 1}
			p.Players[1].Wall[0][2] = true
		}, Move{0, "red", 1}},
		{"illegal color", nil, Move{0, "blue", 1}},
		{"illegal destination", nil, Move{0, "red", 7}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := classicTable(1, 1, true)
			before.Center = []string{"red"}
			if tc.change != nil {
				tc.change(&before)
			}
			original := encoded(t, before)
			if _, err := AnalyzeClassicDraft(before, tc.move); err == nil {
				t.Fatal("accepted unsupported review")
			}
			if encoded(t, before) != original {
				t.Fatal("rejected analysis mutated the input snapshot")
			}
		})
	}
}
