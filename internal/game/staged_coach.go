package game

import (
	"errors"
	"fmt"
	"slices"
)

type StagedCoachFact struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// IsStagedLessonID distinguishes optional teaching choices from the base
// facts already presented with the move.
func IsStagedLessonID(id string) bool {
	return id == "lesson.floor" || id == "lesson.wall" || id == "lesson.score"
}

type StagedDraftChoice struct {
	Branch  DraftBranch  `json:"branch"`
	Preview DraftPreview `json:"preview"`
}

// StagedDraftSupply is the visible offering after placement and before any
// round-end scoring or private refill.
type StagedDraftSupply struct {
	Factories      [][]string `json:"factories"`
	Center         []string   `json:"center"`
	MarkerInCenter bool       `json:"markerInCenter"`
}

type StagedPlayedDraft struct {
	StagedDraftChoice
	Supply StagedDraftSupply `json:"supply"`
}

type StagedDraftAnalysis struct {
	Round       int                `json:"round"`
	Played      StagedPlayedDraft  `json:"played"`
	Alternative *StagedDraftChoice `json:"alternative,omitempty"`
	Facts       []StagedCoachFact  `json:"facts"`
	Lessons     []StagedCoachFact  `json:"lessons,omitempty"`
}

// AnalyzeStagedClassicDraft reviews a proposed human draft from the current
// public board. Nothing is committed. Both previews stop at placement, even
// when that move would close the game. The scorer can evaluate the automatic
// awards separately without drawing a new supply or simulating an opponent.
func AnalyzeStagedClassicDraft(before Table, move Move) (StagedDraftAnalysis, error) {
	if err := validateCoachTable(before); err != nil {
		return StagedDraftAnalysis{}, err
	}
	position := State{Table: before}
	moves := position.legalMoves()
	if !slices.Contains(moves, move) {
		return StagedDraftAnalysis{}, errors.New("staged draft is not legal in this position")
	}
	actual := analyzeBranch(&position, move)
	after := position.simulateDraft(move)
	factories := make([][]string, len(after.Factories))
	for i, factory := range after.Factories {
		factories[i] = append([]string{}, factory...)
	}
	played := StagedDraftChoice{Branch: actual, Preview: humanDraftPreview(move, after.Players[0])}
	report := StagedDraftAnalysis{
		Round: before.Round,
		Played: StagedPlayedDraft{
			StagedDraftChoice: played,
			Supply:            StagedDraftSupply{Factories: factories, Center: append([]string{}, after.Center...), MarkerInCenter: after.MarkerInCenter},
		},
		Facts: []StagedCoachFact{
			{"played.placement", stagedPlacement("Your move", actual)},
			{"played.score", stagedScore("Your move", played)},
		},
	}
	if actual.TookMarker {
		marker := "Taking the first-player marker would use one floor space."
		if !actual.MarkerToFloor {
			marker = "You would take the first-player marker even though your floor is full."
		}
		if !actual.GameEnded {
			marker += " You would start the next round if play continues."
		}
		report.Facts = append(report.Facts, StagedCoachFact{"played.marker", marker})
	}
	alternative, rank := bestPlacementAlternative(&position, actual)
	if rank == [4]int{} {
		alternative, rank = stagedGroupAlternative(&position, actual, moves)
	}
	if rank != [4]int{} {
		report.Alternative = &StagedDraftChoice{Branch: alternative, Preview: previewDraft(&position, alternative.Move)}
		report.Facts = append(report.Facts,
			StagedCoachFact{"alternative.placement", stagedPlacement("The alternative", alternative)},
			StagedCoachFact{"alternative.score", stagedScore("The alternative", *report.Alternative)},
			StagedCoachFact{"comparison", stagedComparison(actual, alternative)})
	}
	report.Lessons = stagedLessons(played, report.Alternative)
	return report, nil
}

// Compare another visible group only when changing just the destination
// teaches nothing. A Classic deal exposes at most 20 groups and six possible
// destinations per group, so this remains a single bounded draft.
func stagedGroupAlternative(s *State, actual DraftBranch, moves []Move) (DraftBranch, [4]int) {
	var best DraftBranch
	var bestRank [4]int
	for _, m := range moves {
		if m.Row == 0 || m.Source == actual.Move.Source && m.Color == actual.Move.Color ||
			(m.Source == 0 && s.MarkerInCenter) != actual.TookMarker {
			continue
		}
		b := analyzeBranch(s, m)
		gain := tipScore(b) - tipScore(actual)
		if gain < 0 || b.RoundEnded != actual.RoundEnded || b.GameEnded != actual.GameEnded || b.MarkerToFloor != actual.MarkerToFloor ||
			b.ToFloor > actual.ToFloor || b.Discarded > actual.Discarded || actual.CompletedLine && !b.CompletedLine {
			continue
		}
		// Different-sized groups can place more tiles without preventing any
		// spill. Count the actual floor additions and discarded tiles.
		saved := (actual.ToFloor + actual.Discarded) - (b.ToFloor + b.Discarded)
		fills := b.CompletedLine && !actual.CompletedLine
		var kind int
		switch {
		case saved > 0 && fills:
			kind = 4
		case saved > 0 && b.Placed >= actual.Placed:
			kind = 3
		case fills:
			kind = 2
		case gain > 0:
			kind = 1
		default:
			continue
		}
		rank := [4]int{kind, saved, gain, b.Placed}
		if slices.Compare(rank[:], bestRank[:]) > 0 {
			best, bestRank = b, rank
		}
	}
	return best, bestRank
}

func stagedSource(source int) string {
	if source == 0 {
		return "the center"
	}
	return fmt.Sprintf("factory %d", source)
}

func stagedPlacement(label string, b DraftBranch) string {
	text := fmt.Sprintf("%s would take %s from %s.", label, tipCount(b.Taken, b.Move.Color+" tile"), stagedSource(b.Move.Source))
	if b.Move.Row > 0 {
		text += fmt.Sprintf(" It would place %d on line %d", b.Placed, b.Move.Row)
		if b.CompletedLine {
			text += ", filling the line"
		}
		text += "."
	}
	if b.ToFloor > 0 {
		text += fmt.Sprintf(" %s would go on the floor.", tipCount(b.ToFloor, "colored tile"))
	}
	if b.Discarded > 0 {
		text += fmt.Sprintf(" A full floor would discard %s.", tipCount(b.Discarded, "tile"))
	}
	return text
}

func stagedScore(label string, choice StagedDraftChoice) string {
	b := choice.Branch
	printed := 0
	for _, cost := range floorCosts[:len(choice.Preview.Floor)] {
		printed += cost
	}
	floor := fmt.Sprintf("a floor deduction of %d", b.IfScoredNow.Penalty)
	if printed > b.IfScoredNow.Penalty {
		floor = fmt.Sprintf("a %d-point floor penalty capped at %d (scores cannot go below zero)", printed, b.IfScoredNow.Penalty)
	}
	if !b.RoundEnded {
		return fmt.Sprintf("%s would leave your score at %d. If the round scored now, you would have %d after %s on the wall and %s.",
			label, b.ScoreBefore, tipScore(b), tipCount(b.IfScoredNow.Wall, "point"), floor)
	}
	if b.GameEnded {
		return fmt.Sprintf("%s would end the game and take your score from %d to %d, with %s on the wall, %s and %s in endgame bonuses.",
			label, b.ScoreBefore, b.ScoreAfter, tipCount(b.Awarded.Wall, "point"), floor, tipCount(b.AwardedBonus.total(), "point"))
	}
	return fmt.Sprintf("%s would end the round and take your score from %d to %d, with %s on the wall and %s.",
		label, b.ScoreBefore, b.ScoreAfter, tipCount(b.Awarded.Wall, "point"), floor)
}

func stagedComparison(played, alt DraftBranch) string {
	if alt.Move.Source != played.Move.Source || alt.Move.Color != played.Move.Color {
		group := fmt.Sprintf("%s from %s for line %d", tipCount(alt.Taken, alt.Move.Color+" tile"), stagedSource(alt.Move.Source), alt.Move.Row)
		if tipScore(alt) > tipScore(played) {
			return fmt.Sprintf("Taking %s would give you %d instead of %d if the round scored now.", group, tipScore(alt), tipScore(played))
		}
		if alt.CompletedLine && !played.CompletedLine {
			return fmt.Sprintf("Taking %s would complete that line at the same projected score as your move.", group)
		}
		saved := (played.ToFloor + played.Discarded) - (alt.ToFloor + alt.Discarded)
		return fmt.Sprintf("Taking %s would leave %s unplaced than your move.", group, tipCount(saved, "fewer colored tile"))
	}
	if extra := alt.Placed - played.Placed; extra > 0 {
		if alt.Taken == 1 {
			benefit := "keep it off the floor"
			if played.Discarded == 1 {
				benefit = "save it from being discarded"
			}
			if alt.CompletedLine {
				return fmt.Sprintf("Placing the %s tile on line %d would finish the line and %s.", alt.Move.Color, alt.Move.Row, benefit)
			}
			return fmt.Sprintf("Placing the %s tile on line %d would %s.", alt.Move.Color, alt.Move.Row, benefit)
		}
		finish := ""
		if alt.CompletedLine && !played.CompletedLine {
			finish = " and finish the line"
		}
		return fmt.Sprintf("Line %d would fit %s from the same group%s.", alt.Move.Row, tipCount(extra, "more "+alt.Move.Color+" tile"), finish)
	}
	if !played.CompletedLine {
		return fmt.Sprintf("The same group would finish line %d, while line %d would still need more tiles.", alt.Move.Row, played.Move.Row)
	}
	when := "If the round scored now"
	if played.RoundEnded {
		when = "At round end"
	}
	return fmt.Sprintf("%s, your completed lines would earn %s with line %d instead of %d with line %d.", when, tipCount(alt.IfScoredNow.Wall, "wall point"), alt.Move.Row, played.IfScoredNow.Wall, played.Move.Row)
}
