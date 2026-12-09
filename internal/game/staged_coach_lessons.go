package game

import (
	"fmt"
	"strings"
)

// Each optional explanation teaches a different consequence of the already
// staged move. The game screen uses the first eligible lesson for its free
// explanation, in floor, wall, then score order.
func stagedLessons(played StagedDraftChoice, other *StagedDraftChoice) []StagedCoachFact {
	p := played.Branch
	if p.GameEnded && !p.RoundEnded || other != nil && (p.RoundEnded != other.Branch.RoundEnded || p.GameEnded != other.Branch.GameEnded) {
		return nil
	}
	var lessons []StagedCoachFact
	if text := stagedFloorLesson(played, other); text != "" {
		lessons = append(lessons, StagedCoachFact{"lesson.floor", text})
	}
	if text := stagedWallLesson(played, other); text != "" {
		lessons = append(lessons, StagedCoachFact{"lesson.wall", text})
	}
	if text := stagedScoreLesson(played, other); text != "" {
		lessons = append(lessons, StagedCoachFact{"lesson.score", text})
	}
	return lessons
}

func lessonHorizon(b DraftBranch) string {
	if b.GameEnded {
		return "Before final bonuses"
	}
	if b.RoundEnded {
		return "At round end"
	}
	return "If the round scored now"
}

func stagedFloorLesson(played StagedDraftChoice, other *StagedDraftChoice) string {
	p := played.Branch
	if other != nil && len(played.Preview.Floor) > len(other.Preview.Floor) {
		a := other.Branch
		pCost, aCost := p.IfScoredNow.Penalty, a.IfScoredNow.Penalty
		if pCost > aCost {
			first, second := "your move", "the alternative"
			if p.Move.Row > 0 && p.Move.Row != a.Move.Row {
				first, second = fmt.Sprintf("line %d", p.Move.Row), fmt.Sprintf("line %d", a.Move.Row)
			}
			return fmt.Sprintf("%s, the floor would cost %s with %s and %d with %s.", lessonHorizon(p), tipCount(pCost, "point"), first, aCost, second)
		}
		if pCost == aCost {
			// Fewer occupied slots have a strictly lower printed cost. Equal
			// applied costs reconcile only because the larger floor is capped.
			return fmt.Sprintf("%s, both floors would cost %s because your move already reaches the zero-score minimum.", lessonHorizon(p), tipCount(pCost, "point"))
		}
	}
	if p.Discarded > 0 && len(played.Preview.Floor) == len(floorCosts) {
		return "Once all seven floor spaces are occupied, further overflow goes to the discard pile without adding another floor penalty."
	}
	return ""
}

func stagedWallLesson(played StagedDraftChoice, other *StagedDraftChoice) string {
	p := played.Branch
	label := "With your move"
	if other != nil {
		a := other.Branch
		if p.CompletedLine && !a.CompletedLine && a.Move.Row > 0 {
			switch {
			case a.GameEnded:
				return fmt.Sprintf("Line %d would still be incomplete when the game ends, so none of its tiles would score on the wall.", a.Move.Row)
			case a.RoundEnded:
				return fmt.Sprintf("The unfinished tiles on line %d would carry into the next round without scoring on the wall this round.", a.Move.Row)
			default:
				return fmt.Sprintf("If the round scored now, the alternative's tiles would stay on unfinished line %d and earn no wall points.", a.Move.Row)
			}
		}
		if p.CompletedLine && a.CompletedLine && p.Move.Color == a.Move.Color && p.Move.Row != a.Move.Row {
			longer := max(p.Move.Row, a.Move.Row)
			return fmt.Sprintf("Either choice would send one %s tile from its line to the wall at scoring. %s on line %d would go to the discard pile.", p.Move.Color, otherLineTiles(longer, p.Move.Color), longer)
		}
		if !p.CompletedLine || p.Move.Row == 1 {
			p = a
			label = "With the alternative"
		}
	}
	if p.CompletedLine && p.Move.Row > 1 {
		return fmt.Sprintf("%s, one %s tile from line %d would move to the wall at scoring. %s would go to the discard pile.", label, p.Move.Color, p.Move.Row, otherLineTiles(p.Move.Row, p.Move.Color))
	}
	return ""
}

func otherLineTiles(row int, color string) string {
	if row == 2 {
		return "The other " + color + " tile"
	}
	return fmt.Sprintf("The other %d %s tiles", row-1, color)
}

func stagedScoreLesson(played StagedDraftChoice, other *StagedDraftChoice) string {
	// Only final awards count here. A bonus on a projected mid-round wall
	// cannot establish that the game ends with that bonus.
	if played.Branch.GameEnded {
		if text := bonusLesson("Your final bonuses", played.Branch.AwardedBonus); text != "" {
			return text
		}
		if other != nil {
			if text := bonusLesson("With the alternative, your final bonuses", other.Branch.AwardedBonus); text != "" {
				return text
			}
		}
	}
	if other != nil {
		if text := connectionLesson("the alternative's", *other); text != "" {
			return text
		}
	}
	return connectionLesson("your", played)
}

func bonusLesson(label string, b Bonus) string {
	var parts []string
	for _, category := range []struct {
		points int
		name   string
	}{{b.Rows, "rows"}, {b.Columns, "columns"}, {b.Colors, "color sets"}} {
		if category.points > 0 {
			parts = append(parts, fmt.Sprintf("%s for completed %s", tipCount(category.points, "point"), category.name))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	breakdown := parts[0]
	if len(parts) > 1 {
		breakdown = strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
	}
	return fmt.Sprintf("%s would include %s.", label, breakdown)
}

// A wall transfer can connect to a tile moved from an earlier pattern line
// in the same scoring step. Use the scorer's top-to-bottom order and its
// placementScore before describing the run at the selected destination.
func connectionLesson(owner string, choice StagedDraftChoice) string {
	b := choice.Branch
	if !b.CompletedLine {
		return ""
	}
	target := b.Move.Row - 1
	wall := cloneWall(choice.Preview.Wall)
	for row := 0; row <= target; row++ {
		line := choice.Preview.Lines[row]
		if line.Count != row+1 {
			continue
		}
		col := wallColumn(row, colorIndex(line.Color), len(wall))
		wall[row][col] = true
		if row != target {
			continue
		}
		points := placementScore(wall, row, col)
		if points <= 1 {
			return ""
		}
		horizontal := col > 0 && wall[row][col-1] || col+1 < len(wall) && wall[row][col+1]
		vertical := row > 0 && wall[row-1][col] || row+1 < len(wall) && wall[row+1][col]
		if horizontal && vertical {
			return fmt.Sprintf("%s, %s %s tile from line %d would count in both its row and column for %d points.", lessonHorizon(b), owner, b.Move.Color, b.Move.Row, points)
		}
		axis := "vertical"
		if horizontal {
			axis = "horizontal"
		}
		return fmt.Sprintf("%s, %s %s tile from line %d would join a %s run worth %d points.", lessonHorizon(b), owner, b.Move.Color, b.Move.Row, axis, points)
	}
	return ""
}
