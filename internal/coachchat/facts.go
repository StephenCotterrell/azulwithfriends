package coachchat

import (
	"errors"
	"slices"
	"strings"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

const (
	MaxFacts         = 9 // Five base facts plus optional marker and up to three lessons.
	MaxSelectedFacts = 3
	MaxFactBytes     = 512
)

type Fact struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Selection struct {
	FactIDs []string `json:"factIds"`
}

var errEvidence = errors.New("invalid staged coaching facts")

// BuildFacts accepts the server's fresh analysis of the verified move, never a
// client-submitted report. Project just the authored public statements.
func BuildFacts(report game.StagedDraftAnalysis) ([]Fact, error) {
	if report.Round < 1 || len(report.Facts) < 2 || len(report.Facts) > 6 || len(report.Lessons) > 3 {
		return nil, errEvidence
	}
	facts := make([]Fact, 0, len(report.Facts)+len(report.Lessons))
	for _, f := range report.Facts {
		if game.IsStagedLessonID(f.ID) {
			return nil, errEvidence
		}
		facts = append(facts, Fact{f.ID, f.Text})
	}
	for _, f := range report.Lessons {
		if !game.IsStagedLessonID(f.ID) {
			return nil, errEvidence
		}
		facts = append(facts, Fact{f.ID, f.Text})
	}
	if !validFacts(facts) {
		return nil, errEvidence
	}
	has := func(id string) bool { return slices.ContainsFunc(facts, func(f Fact) bool { return f.ID == id }) }
	if !has("played.placement") || !has("played.score") || has("played.marker") != report.Played.Branch.TookMarker {
		return nil, errEvidence
	}
	for _, id := range []string{"alternative.placement", "alternative.score", "comparison"} {
		if has(id) != (report.Alternative != nil) {
			return nil, errEvidence
		}
	}
	return facts, nil
}

func validFacts(facts []Fact) bool {
	if len(facts) == 0 || len(facts) > MaxFacts {
		return false
	}
	for i, f := range facts {
		switch f.ID {
		case "played.placement", "played.score", "played.marker", "alternative.placement", "alternative.score", "comparison":
		default:
			if !game.IsStagedLessonID(f.ID) {
				return false
			}
		}
		if slices.ContainsFunc(facts[:i], func(previous Fact) bool { return previous.ID == f.ID }) ||
			len(f.Text) == 0 || len(f.Text) > MaxFactBytes || strings.TrimSpace(f.Text) != f.Text {
			return false
		}
		// Engine sentences use only ordinary game prose. Bound punctuation as
		// defense in depth against accidentally including a URL or identifier.
		for j := range len(f.Text) {
			ch := f.Text[j]
			if ch == '.' {
				if j+1 < len(f.Text) && f.Text[j+1] != ' ' {
					return false
				}
			} else if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.IndexByte(" ,-'()", ch) >= 0) {
				return false
			}
		}
	}
	return true
}

// QuestionFacts limits both the outbound information and the displayable
// answer to the recognized question. A missing alternative or marker can be
// answered as insufficient evidence locally, without a paid attempt.
func QuestionFacts(question string, facts []Fact) []Fact {
	var ids []string
	switch question {
	case scoreQuestion:
		ids = []string{"played.score", "lesson.score"}
	case floorQuestion:
		ids = []string{"played.placement", "played.score", "lesson.floor", "played.marker"}
	case wallQuestion:
		ids = []string{"played.placement", "played.score", "lesson.wall", "lesson.score"}
	case lineQuestion:
		ids = []string{"played.placement", "lesson.wall"}
	case markerQuestion:
		ids = []string{"played.marker"}
	case compareQuestion, compareFloorQuestion, compareScoreQuestion, compareWallQuestion, compareLineQuestion:
		if !slices.ContainsFunc(facts, func(f Fact) bool { return f.ID == "comparison" }) {
			return nil
		}
		switch question {
		case compareFloorQuestion:
			ids = []string{"comparison", "played.placement", "alternative.placement", "played.score", "alternative.score", "lesson.floor"}
		case compareScoreQuestion:
			ids = []string{"comparison", "played.score", "alternative.score", "lesson.score"}
		case compareWallQuestion:
			ids = []string{"comparison", "played.placement", "alternative.placement", "lesson.wall", "lesson.score"}
		case compareLineQuestion:
			ids = []string{"comparison", "played.placement", "alternative.placement", "lesson.wall"}
		default:
			return slices.Clone(facts)
		}
	default:
		return nil
	}
	var result []Fact
	for _, fact := range facts {
		if slices.Contains(ids, fact.ID) {
			result = append(result, fact)
		}
	}
	return result
}

// RenderAnswer resolves exact IDs back to statements from the original report.
// Explicit [] is a supported "not enough evidence" answer.
func RenderAnswer(facts []Fact, selection Selection) ([]string, error) {
	if !validFacts(facts) || selection.FactIDs == nil || len(selection.FactIDs) > MaxSelectedFacts {
		return nil, errEvidence
	}
	answer := make([]string, 0, len(selection.FactIDs))
	for i, id := range selection.FactIDs {
		index := slices.IndexFunc(facts, func(f Fact) bool { return f.ID == id })
		if index < 0 || slices.Contains(selection.FactIDs[:i], id) {
			return nil, errEvidence
		}
		answer = append(answer, facts[index].Text)
	}
	return answer, nil
}
