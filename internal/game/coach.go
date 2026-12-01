package game

import (
	"cmp"
	"errors"
	"math"
	"slices"
)

// DraftAnalysis compares the human's actual Classic solo draft with up to two
// other legal choices from the same public position.
type DraftAnalysis struct {
	Round        int           `json:"round"`
	Seat         int           `json:"seat"`
	Actual       DraftBranch   `json:"actual"`
	Alternatives []DraftBranch `json:"alternatives"`
}

// DraftBranch follows one draft through any automatic scoring it triggers.
// ToFloor counts colored tiles only. TookMarker also covers a full floor,
// where the first-player privilege survives but the marker adds no penalty.
type DraftBranch struct {
	Move          Move `json:"move"`
	Taken         int  `json:"taken"`
	Placed        int  `json:"placed"`
	ToFloor       int  `json:"toFloor"`
	Discarded     int  `json:"discarded"`
	TookMarker    bool `json:"tookMarker"`
	MarkerToFloor bool `json:"markerToFloor"`
	CompletedLine bool `json:"completedLine"`
	RoundEnded    bool `json:"roundEnded"`
	GameEnded     bool `json:"gameEnded"`

	ScoreBefore  int         `json:"scoreBefore"`
	ScoreAfter   int         `json:"scoreAfter"`
	Awarded      RoundPoints `json:"awarded"`
	AwardedBonus Bonus       `json:"awardedBonus"`

	// IfScoredNow settles just the lines already filled and the floor already
	// occupied. BonusOnProjectedWall is the endgame value of that resulting
	// wall, including earlier placements. Neither field predicts later drafts.
	IfScoredNow          RoundPoints `json:"ifScoredNow"`
	BonusOnProjectedWall Bonus       `json:"bonusOnProjectedWall"`
}

// AnalyzeClassicDraft uses only the pre-draft public board. The caller supplies
// solo match provenance, which a Table alone does not encode. Alternatives rank
// by the human's wall points less floor penalties if scored now, plus bonuses
// actually awarded. Ties favor fewer spilled colored tiles, then more placed,
// then the stable source/color/line order used by legalMoves.
func AnalyzeClassicDraft(before Table, actual Move) (DraftAnalysis, error) {
	if err := validateCoachTable(before); err != nil {
		return DraftAnalysis{}, err
	}
	position := State{Table: before}
	moves := position.legalMoves()
	if !slices.Contains(moves, actual) {
		return DraftAnalysis{}, errors.New("actual draft is not legal in this position")
	}
	analysis := DraftAnalysis{Round: before.Round, Seat: before.Turn, Alternatives: []DraftBranch{}}
	for _, move := range moves {
		branch := analyzeBranch(&position, move)
		if move == actual {
			analysis.Actual = branch
		} else {
			analysis.Alternatives = append(analysis.Alternatives, branch)
		}
	}
	slices.SortStableFunc(analysis.Alternatives, func(a, b DraftBranch) int {
		net := func(branch DraftBranch) int {
			return branch.IfScoredNow.Wall - branch.IfScoredNow.Penalty + branch.AwardedBonus.total()
		}
		return cmp.Or(
			cmp.Compare(net(b), net(a)),
			cmp.Compare(a.Taken-a.Placed, b.Taken-b.Placed),
			cmp.Compare(b.Placed, a.Placed),
		)
	})
	analysis.Alternatives = analysis.Alternatives[:min(2, len(analysis.Alternatives))]
	return analysis, nil
}

func validateCoachTable(t Table) error {
	// A Classic round opens with at most four tiles in each factory.
	if t.Variant != ClassicSize || len(t.Center) > 4*ClassicSize || !t.validBoard() {
		return errors.New("expected a valid Classic board")
	}
	if t.Round < 1 || t.Turn != 1 || t.Finished || len(t.Winners) != 0 {
		return errors.New("expected an active pre-draft board for human seat 1")
	}
	offered := len(t.Center)
	for _, factory := range t.Factories {
		offered += len(factory)
	}
	if offered > 4*ClassicSize {
		return errors.New("too many tiles in the visible offers")
	}
	markerSeen := t.MarkerInCenter
	for _, p := range t.Players {
		// One placement per line, up to two full axes each, then all possible
		// row, column and color bonuses. Leave room for these additions.
		const maxAdded = ClassicSize * (2*ClassicSize + 2 + 7 + 10)
		if p.Score < 0 || p.Score > math.MaxInt-maxAdded || p.Bonus != (Bonus{}) || p.wallBonus().Rows != 0 {
			return errors.New("invalid score or finished wall on an active board")
		}
		for row, line := range p.Lines {
			if line.Count == 0 && line.Color != "" {
				return errors.New("empty pattern line has a color")
			}
			if line.Count > 0 && p.Wall[row][wallColumn(row, colorIndex(line.Color), ClassicSize)] {
				return errors.New("pattern line targets an occupied wall space")
			}
		}
		for _, tile := range p.Floor {
			if tile == firstMarker {
				if markerSeen {
					return errors.New("multiple first-player markers on the board")
				}
				markerSeen = true
			}
		}
	}
	return nil
}

func analyzeBranch(position *State, move Move) DraftBranch {
	// The round scorer writes both players' lines, walls, floors and scores.
	// Detach every visible field before simulating a branch.
	next := State{Table: position.PublicTable()}
	next.applyDraft(move)
	before, after := &position.Players[0], &next.Players[0]
	b := DraftBranch{
		Move: move, Taken: next.LastMove.Count, TookMarker: move.Source == 0 && position.MarkerInCenter,
		RoundEnded: next.offersEmpty(), ScoreBefore: before.Score, ScoreAfter: before.Score,
	}
	if move.Row > 0 {
		row := move.Row - 1
		b.Placed = after.Lines[row].Count - before.Lines[row].Count
		b.CompletedLine = after.Lines[row].Count == move.Row
	}
	for _, tile := range after.Floor[len(before.Floor):] {
		if tile == firstMarker {
			b.MarkerToFloor = true
		} else {
			b.ToFloor++
		}
	}
	b.Discarded = b.Taken - b.Placed - b.ToFloor
	next.scoreRound(nil)
	b.IfScoredNow = next.LastRound.Players[0]
	b.BonusOnProjectedWall = after.wallBonus()
	if b.RoundEnded {
		b.GameEnded = next.Finished
		b.Awarded = b.IfScoredNow
		b.AwardedBonus = after.Bonus
		b.ScoreAfter = after.Score
	}
	return b
}
