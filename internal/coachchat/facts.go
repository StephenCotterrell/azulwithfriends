// Package coachchat turns an already-revealed engine comparison into facts
// that a question-answering model can select but cannot rewrite.
package coachchat

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

const (
	MaxFacts          = 16
	MaxSelectedFacts  = 3
	MaxFactBytes      = 320
	MaxFactsJSONBytes = 4096
)

type Fact struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Selection struct {
	FactIDs []string `json:"factIds"`
}

var errEvidence = errors.New("invalid revealed coaching evidence")
var errSelection = errors.New("invalid coaching fact selection")

// BuildFacts groups evidence by the exact move offered in the preview. Each
// group can be sent independently, without a room ID, board or private supply.
func BuildFacts(advice game.TurnAdvice) (map[game.Move][]Fact, error) {
	if advice.Round < 1 || len(advice.Alternatives) > 2 {
		return nil, errEvidence
	}
	method := Fact{"method", fmt.Sprintf("In round %d the Competitive coach considers your draft and up to one possible reply from the visible tiles. Beginner may choose a different reply.", advice.Round)}
	byMove := make(map[game.Move][]Fact, 3)
	add := func(id, label string, branch game.DraftBranch, reply *game.CoachReply) error {
		if len(byMove) == 3 || byMove[branch.Move] != nil || !validDraft(branch.Move, branch.Taken, branch.Placed) ||
			branch.ToFloor < 0 || branch.ToFloor > 7 || branch.Discarded != branch.Taken-branch.Placed-branch.ToFloor || branch.Discarded < 0 ||
			!consistentScores(branch) || branch.ScoreBefore != advice.Pick.ScoreBefore || branch.RoundEnded != advice.Pick.RoundEnded ||
			branch.MarkerToFloor && !branch.TookMarker || branch.TookMarker && branch.Move.Source != 0 {
			return errEvidence
		}
		facts := []Fact{
			method,
			{id + ".move", moveFact(label, branch)},
			{id + ".score", scoreFact(label, branch)},
			{id + ".bonus", bonusFact(label, branch)},
		}
		if reply != nil {
			if branch.RoundEnded || !validDraft(reply.Move, reply.Taken, reply.Placed) {
				return errEvidence
			}
			text := fmt.Sprintf("After %s, one possible bot reply is to take %s.", strings.ToLower(label), describeMove(reply.Move, reply.Taken))
			if reply.Move.Row > 0 {
				text += fmt.Sprintf(" The bot would place %d there", reply.Placed)
				if reply.CompletedLine {
					text += " and fill the line"
				}
				text += "."
			}
			facts = append(facts, Fact{id + ".reply", text})
		}
		byMove[branch.Move] = facts
		return nil
	}

	pick := advice.Pick
	if err := add("pick", "The coach’s pick", pick, advice.ReplyToPick); err != nil {
		return nil, err
	}
	if p := advice.Prediction; p != nil {
		if p.Move == pick.Move {
			if *p != pick || advice.ReplyToPrediction != nil {
				return nil, errEvidence
			}
			byMove[pick.Move] = append(byMove[pick.Move], Fact{"prediction.match", "Your prediction matches the coach’s pick exactly."})
		} else {
			if err := add("prediction", "Your prediction", *p, advice.ReplyToPrediction); err != nil {
				return nil, err
			}
			byMove[p.Move] = append(byMove[p.Move], Fact{"prediction.compare", comparison("Your prediction", *p, "the coach’s pick", pick)})
			byMove[pick.Move] = append(byMove[pick.Move], Fact{"pick.compare", comparison("The coach’s pick", pick, "your prediction", *p)})
		}
	} else if advice.ReplyToPrediction != nil {
		return nil, errEvidence
	}
	for i, b := range advice.Alternatives {
		id, label := fmt.Sprintf("alternative%d", i+1), fmt.Sprintf("Alternative %d", i+1)
		if err := add(id, label, b, nil); err != nil {
			return nil, err
		}
		byMove[b.Move] = append(byMove[b.Move], Fact{id + ".compare", comparison(label, b, "the coach’s pick", pick)})
	}
	for _, facts := range byMove {
		for _, f := range facts {
			if len(f.Text) > MaxFactBytes {
				return nil, errEvidence
			}
		}
		encoded, err := json.Marshal(facts)
		if err != nil || len(facts) > MaxFacts || len(encoded) > MaxFactsJSONBytes {
			return nil, errEvidence
		}
	}
	return byMove, nil
}

func validDraft(m game.Move, taken, placed int) bool {
	switch m.Color {
	case "blue", "yellow", "red", "black", "white":
	default:
		return false
	}
	return m.Source >= 0 && m.Source <= game.ClassicSize && m.Row >= 0 && m.Row <= game.ClassicSize &&
		taken > 0 && taken <= 4*game.ClassicSize && placed >= 0 && placed <= taken && placed <= m.Row
}

// These are bounds and consistency checks on the engine's recorded totals.
// Placement, adjacency, floor deductions and bonuses are computed by the engine.
func consistentScores(b game.DraftBranch) bool {
	p, bonus := b.IfScoredNow, b.BonusOnProjectedWall
	if p.Wall < 0 || p.Wall > 50 || p.Penalty < 0 || p.Penalty > 14 ||
		bonus.Rows < 0 || bonus.Rows > 10 || bonus.Columns < 0 || bonus.Columns > 35 || bonus.Colors < 0 || bonus.Colors > 50 ||
		b.ScoreBefore < 0 || b.ScoreBefore > math.MaxInt-145 || p.Penalty > b.ScoreBefore+p.Wall {
		return false
	}
	if !b.RoundEnded {
		return !b.GameEnded && b.ScoreAfter == b.ScoreBefore && b.Awarded == (game.RoundPoints{}) && b.AwardedBonus == (game.Bonus{})
	}
	if b.Awarded != p || b.GameEnded && b.AwardedBonus != bonus || !b.GameEnded && b.AwardedBonus != (game.Bonus{}) {
		return false
	}
	return b.ScoreAfter == b.ScoreBefore+p.Wall-p.Penalty+b.AwardedBonus.Rows+b.AwardedBonus.Columns+b.AwardedBonus.Colors
}

func describeMove(m game.Move, n int) string {
	source := "the center"
	if m.Source != 0 {
		source = fmt.Sprintf("factory %d", m.Source)
	}
	dest := "the floor"
	if m.Row != 0 {
		dest = fmt.Sprintf("pattern line %d", m.Row)
	}
	return fmt.Sprintf("%d %s %s from %s for %s", n, m.Color, tileNoun(n), source, dest)
}

func tileNoun(n int) string {
	if n == 1 {
		return "tile"
	}
	return "tiles"
}

func moveFact(label string, b game.DraftBranch) string {
	text := label + " takes " + describeMove(b.Move, b.Taken) + "."
	if b.Move.Row != 0 {
		text += fmt.Sprintf(" You would place %d there", b.Placed)
		if b.CompletedLine {
			text += " and fill the line"
		}
		text += "."
	}
	if b.ToFloor > 0 {
		text += fmt.Sprintf(" Your floor would gain %d colored %s.", b.ToFloor, tileNoun(b.ToFloor))
	}
	if b.Discarded > 0 {
		text += fmt.Sprintf(" A full floor would discard %d %s.", b.Discarded, tileNoun(b.Discarded))
	}
	if b.TookMarker {
		if b.MarkerToFloor {
			text += " The first-player marker takes a floor space."
		} else {
			text += " You take the first-player marker with a full floor."
		}
		if !b.GameEnded {
			text += " You would start the next round if play continues."
		}
	}
	return text
}

func scoreFact(label string, b game.DraftBranch) string {
	if !b.RoundEnded {
		total := b.ScoreBefore + b.IfScoredNow.Wall - b.IfScoredNow.Penalty
		return fmt.Sprintf("%s would leave your score at %d. If the round scored immediately, completed lines would earn %d wall points and the whole floor would cost %d. Your score would then be %d.", label, b.ScoreBefore, b.IfScoredNow.Wall, b.IfScoredNow.Penalty, total)
	}
	end := "round"
	if b.GameEnded {
		end = "game"
	}
	return fmt.Sprintf("%s would end the %s and take your score from %d to %d, with %d wall points and a total floor deduction of %d.", label, end, b.ScoreBefore, b.ScoreAfter, b.Awarded.Wall, b.Awarded.Penalty)
}

func bonusFact(label string, b game.DraftBranch) string {
	bonus := b.BonusOnProjectedWall
	if b.GameEnded {
		bonus = b.AwardedBonus
		return fmt.Sprintf("%s would add %d endgame bonus points for rows, %d for columns and %d for color sets. Those points are included in the final score.", label, bonus.Rows, bonus.Columns, bonus.Colors)
	}
	if bonus == (game.Bonus{}) {
		return label + " would award no endgame bonus. The wall from scoring the currently filled lines would have no bonus value yet."
	}
	return fmt.Sprintf("%s would award no endgame bonus yet. The wall from scoring the currently filled lines would be worth %d row, %d column and %d color-set bonus points if the game ended there.", label, bonus.Rows, bonus.Columns, bonus.Colors)
}

func comparison(label string, b game.DraftBranch, baselineLabel string, baseline game.DraftBranch) string {
	if b.RoundEnded && baseline.RoundEnded {
		return fmt.Sprintf("%s would leave you on %d points after scoring, compared with %d for %s. The floor would cost %d versus %d.", label, b.ScoreAfter, baseline.ScoreAfter, baselineLabel, b.Awarded.Penalty, baseline.Awarded.Penalty)
	}
	return fmt.Sprintf("If scored now, %s would change your score by %+d, compared with %+d for %s. The whole floor would cost %d versus %d.", strings.ToLower(label), b.IfScoredNow.Wall-b.IfScoredNow.Penalty, baseline.IfScoredNow.Wall-baseline.IfScoredNow.Penalty, baselineLabel, b.IfScoredNow.Penalty, baseline.IfScoredNow.Penalty)
}

// RenderAnswer resolves only exact IDs from the original server-built facts.
// An explicit empty array means the question is unanswerable from this turn.
func RenderAnswer(facts []Fact, selected Selection) ([]string, error) {
	if len(facts) == 0 || len(facts) > MaxFacts || selected.FactIDs == nil || len(selected.FactIDs) > MaxSelectedFacts {
		return nil, errSelection
	}
	answer := make([]string, 0, len(selected.FactIDs))
	for i, id := range selected.FactIDs {
		if id == "" || len(id) > 32 || slices.Contains(selected.FactIDs[:i], id) {
			return nil, errSelection
		}
		found := slices.IndexFunc(facts, func(f Fact) bool { return f.ID == id })
		if found < 0 {
			return nil, errSelection
		}
		answer = append(answer, facts[found].Text)
	}
	return answer, nil
}
