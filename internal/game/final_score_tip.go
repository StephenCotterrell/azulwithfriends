package game

import (
	"context"
	"fmt"
	"reflect"
	"slices"
)

// MaxFinalScoreTipEvents bounds both archive loading and synchronous analysis.
const MaxFinalScoreTipEvents = 256

type FinalScoreTipBranch struct {
	Move          Move `json:"move"`
	Taken         int  `json:"taken"`
	Placed        int  `json:"placed"`
	ToFloor       int  `json:"toFloor"`   // Colored tiles only.
	Discarded     int  `json:"discarded"` // Colored overflow beyond the floor.
	CompletedLine bool `json:"completedLine"`
	Score         int  `json:"score"` // Absolute score at the stated horizon.
}

type FinalScoreTip struct {
	PreEventIndex   int                 `json:"preEventIndex"`
	DraftEventIndex int                 `json:"draftEventIndex"`
	Round           int                 `json:"round"`
	Actual          FinalScoreTipBranch `json:"actual"`
	Alternative     FinalScoreTipBranch `json:"alternative"`
	Reason          string              `json:"reason"`
	Horizon         string              `json:"horizon"`
}

// BuildFinalScoreTip returns one placement lesson from a complete Classic
// replay. The caller pins the match ID, complete flag, viewer and private game
// eligibility. A corrupt, unsupported or uninformative replay yields no tip.
func BuildFinalScoreTip(ctx context.Context, events []HistoryEvent, seat int) *FinalScoreTip {
	if ctx.Err() != nil || seat != 1 || len(events) < 4 || len(events) > MaxFinalScoreTipEvents || events[0].Kind != "opening" || events[len(events)-1].Kind != "final" {
		return nil
	}
	opening := events[0].Table
	if opening.Turn < 1 || opening.Turn > 2 || !validTipDeal(opening, true) {
		return nil
	}
	// Construct the expected empty board. Only the visible first deal and
	// starter come from the archive, so a fabricated opening score cannot pass.
	position := State{Table: newTable(ClassicSize), FirstSeat: opening.Turn}
	position.Round, position.Turn, position.MarkerInCenter = 1, opening.Turn, true
	position.Factories = opening.Factories
	if !matchesTipTable(&position, opening) {
		return nil
	}
	position.Table = position.PublicTable()

	var best *FinalScoreTip
	var bestRank [4]int
	for i := 1; i < len(events); {
		if ctx.Err() != nil {
			return nil
		}
		event := events[i]
		draft := event.Table.LastMove
		if event.Kind != "draft" || draft == nil || draft.Seat != position.Turn || !slices.Contains(position.legalMoves(), draft.Move) {
			return nil
		}
		if position.Turn == seat {
			best, bestRank = chooseTipPlacement(&position, draft.Move, i, best, bestRank)
		}
		position.applyDraft(draft.Move)
		if !matchesTipTable(&position, event.Table) {
			return nil
		}
		i++
		if !position.offersEmpty() {
			continue
		}

		// scoreRound uses the normal wall, floor, bonus and tiebreak rules. It
		// stops before any refill. Verify every generated checkpoint, including
		// the opponent's score and the actual final winners.
		var awards []HistoryEvent
		position.scoreRound(&awards)
		for _, award := range awards {
			if i >= len(events) || events[i].Kind != award.Kind || !matchesTipTable(&State{Table: award.Table}, events[i].Table) {
				return nil
			}
			i++
		}
		if position.Finished {
			if i == len(events) && ctx.Err() == nil {
				return best
			}
			return nil
		}
		if i >= len(events) || events[i].Kind != "refill" || !validTipDeal(events[i].Table, false) {
			return nil
		}
		// The new offers are observed public evidence. Never draw from a bag
		// or run a shuffle to predict or reconstruct them.
		position.Round++
		position.Turn, position.MarkerInCenter = position.FirstSeat, true
		position.Factories = events[i].Table.Factories
		if !matchesTipTable(&position, events[i].Table) {
			return nil
		}
		position.Table = position.PublicTable()
		i++
	}
	return nil
}

func validTipDeal(t Table, opening bool) bool {
	if t.Variant != ClassicSize || len(t.Center) != 0 || !t.validBoard() {
		return false
	}
	var visible [ClassicSize]int
	partial := false
	for _, f := range t.Factories {
		if opening && len(f) != 4 || partial && len(f) != 0 {
			return false
		}
		partial = len(f) < 4
		for _, tile := range f {
			visible[colorIndex(tile)]++
		}
	}
	// The unknown bag order need not be reconstructed to reject a deal
	// showing more than the twenty physical tiles of a Classic color.
	for _, player := range t.Players {
		if len(player.Floor) != 0 {
			return false // The opening or preceding scoring checkpoint clears the floor.
		}
		for row, line := range player.Lines {
			if line.Count > 0 {
				visible[colorIndex(line.Color)] += line.Count
			}
			for col, filled := range player.Wall[row] {
				if filled {
					visible[wallColorIndex(row, col, ClassicSize)]++
				}
			}
		}
	}
	return slices.Max(visible[:]) <= 20
}

func matchesTipTable(expected *State, recorded Table) bool {
	if recorded.Variant != ClassicSize || len(recorded.Center) > 4*ClassicSize || len(recorded.Winners) > 2 || !recorded.validBoard() {
		return false
	}
	actual := State{Table: recorded}
	// PublicTable normalizes empty arrays in both current and legacy records.
	return reflect.DeepEqual(expected.PublicTable(), actual.PublicTable())
}

func chooseTipPlacement(s *State, move Move, index int, best *FinalScoreTip, bestRank [4]int) (*FinalScoreTip, [4]int) {
	actual := analyzeBranch(s, move)
	alternative, rank := bestPlacementAlternative(s, actual)
	if slices.Compare(rank[:], bestRank[:]) <= 0 {
		return best, bestRank
	}
	horizon := "if-scored-now"
	if actual.RoundEnded {
		horizon = "round-end"
	}
	reason := tipPlacementReason(s, actual, alternative)
	if actual.GameEnded {
		reason += " Both moves would end the game here, so the scores include their endgame bonuses."
	}
	return &FinalScoreTip{
		PreEventIndex: index - 1, DraftEventIndex: index, Round: s.Round,
		Actual: tipBranch(actual), Alternative: tipBranch(alternative), Reason: reason, Horizon: horizon,
	}, rank
}

// bestPlacementAlternative returns a nonzero rank only for a demonstrable
// placement benefit without a worse score at the same horizon.
func bestPlacementAlternative(s *State, actual DraftBranch) (DraftBranch, [4]int) {
	move := actual.Move
	color := colorIndex(move.Color) // Callers have checked this move against legalMoves.
	var best DraftBranch
	var bestRank [4]int
	// Keep the source, color, marker and opponent's remaining offers fixed.
	// At most five other legal pattern lines need the one-draft scorer.
	for row := 1; row <= ClassicSize; row++ {
		if row == move.Row || !s.Players[0].canPlace(color, row) {
			continue
		}
		alternative := analyzeBranch(s, Move{Source: move.Source, Color: move.Color, Row: row})
		rank := tipPlacementRank(actual, alternative)
		if slices.Compare(rank[:], bestRank[:]) <= 0 {
			continue
		}
		best, bestRank = alternative, rank
	}
	return best, bestRank
}

func tipScore(b DraftBranch) int {
	if b.RoundEnded {
		return b.ScoreAfter
	}
	return b.ScoreBefore + b.IfScoredNow.Wall - b.IfScoredNow.Penalty
}

func tipBranch(b DraftBranch) FinalScoreTipBranch {
	return FinalScoreTipBranch{
		Move: b.Move, Taken: b.Taken, Placed: b.Placed, ToFloor: b.ToFloor, Discarded: b.Discarded,
		CompletedLine: b.CompletedLine, Score: tipScore(b),
	}
}

// Same-group placements have the same marker and tile count. Prefer reducing
// overflow and completing a line, then either benefit alone, then scoring a
// stronger wall placement. Equal ranks keep the earlier draft and lower row.
func tipPlacementRank(a, b DraftBranch) [4]int {
	gain := tipScore(b) - tipScore(a)
	if a.RoundEnded != b.RoundEnded || a.GameEnded != b.GameEnded || gain < 0 || b.ToFloor > a.ToFloor || b.Discarded > a.Discarded {
		return [4]int{}
	}
	saved := b.Placed - a.Placed
	completed := b.CompletedLine && !a.CompletedLine
	kind := 0
	switch {
	case saved > 0 && completed:
		kind = 4
	case saved > 0:
		kind = 3
	case completed:
		kind = 2
	case a.CompletedLine && b.CompletedLine && gain > 0 && b.IfScoredNow.Wall > a.IfScoredNow.Wall:
		kind = 1
	default:
		return [4]int{}
	}
	exact := 0
	if a.RoundEnded {
		exact = 1
	}
	return [4]int{kind, saved, exact, gain}
}

func tipPlacementReason(s *State, a, b DraftBranch) string {
	row := b.Move.Row
	prior := s.Players[0].Lines[row-1]
	spaces := row - prior.Count
	line := fmt.Sprintf("Line %d had %s for the %s group.", row, tipCount(spaces, "empty space"), b.Move.Color)
	if b.Placed > a.Placed {
		if b.Taken == 1 {
			benefit := "keep the tile off the floor"
			if a.Discarded == 1 {
				benefit = "save the tile from being discarded"
			}
			if b.CompletedLine {
				return fmt.Sprintf("Line %d needed one %s tile. Placing it there would finish the line and %s.", row, b.Move.Color, benefit)
			}
			return fmt.Sprintf("Line %d had room for the %s tile. Placing it there would %s and leave %s open.", row, b.Move.Color, benefit, tipCount(spaces-1, "space"))
		}
		return fmt.Sprintf("Count the empty spaces before placing a group. %s It would fit %d of %d tiles, compared with %d in your draft.", line, b.Placed, b.Taken, a.Placed)
	}
	if !a.CompletedLine {
		return fmt.Sprintf("When both placements fit the same number of tiles, check whether one line would finish. %s Placing %s there would complete it for wall scoring.", line, tipCount(b.Placed, "tile"))
	}
	actualSpaces := a.Move.Row - s.Players[0].Lines[a.Move.Row-1].Count
	if prior.Count > 0 && spaces == actualSpaces {
		line = fmt.Sprintf("Line %d already held %s, and both lines needed %s.", row, tipCount(prior.Count, b.Move.Color+" tile"), tipCount(spaces, "more tile"))
	}
	when := "If the round scored now"
	if a.RoundEnded {
		when = "At round end"
	}
	return fmt.Sprintf("Check the wall before choosing which line to finish. %s %s, your completed lines would earn %d wall points with line %d instead of %d with line %d.",
		line, when, b.IfScoredNow.Wall, row, a.IfScoredNow.Wall, a.Move.Row)
}

func tipCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
