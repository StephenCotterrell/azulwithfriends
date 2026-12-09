// Package coachchat answers questions about one staged Azul draft using only
// public statements produced by the game engine.
package coachchat

import (
	"strings"
	"unicode/utf8"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

const (
	scoreQuestion        = "How would my staged move affect my score at the stated scoring horizon?"
	floorQuestion        = "How would my staged move affect floor penalties and overflow?"
	wallQuestion         = "How would my staged move put tiles on the wall and score connections?"
	lineQuestion         = "What would my staged move place on its pattern line?"
	markerQuestion       = "How would my staged move affect the first-player marker?"
	compareQuestion      = "How does my staged move compare with the legal alternative?"
	compareScoreQuestion = "How do the scores of my staged move and the legal alternative compare?"
	compareFloorQuestion = "How do floor penalties and overflow compare for my staged move and the legal alternative?"
	compareWallQuestion  = "How do wall placements compare for my staged move and the legal alternative?"
	compareLineQuestion  = "How do the pattern lines compare for my staged move and the legal alternative?"
)

func wordSet(words string) map[string]bool {
	set := make(map[string]bool)
	for word := range strings.FieldsSeq(words) {
		set[word] = true
	}
	return set
}

var (
	floorWords     = wordSet("floor floors penalty penalties deduction deductions spill spills spilled overflowing overflow discard discards discarded wasted waste")
	wallWords      = wordSet("wall walls connect connects connected connection connections adjacent adjacency neighbors neighbours horizontal vertical")
	scoreWords     = wordSet("point points score scores scoring scored earn earns earned gain gains gained bonus bonuses endgame cost costs total totals zero")
	placementWords = wordSet("line lines row rows fit fits fill fills filling full finish finishes finished complete completes completed incomplete placed place placement pattern destination group factory center centre")
	markerWords    = wordSet("marker")
	compareWords   = wordSet("alternative alternatives compare compared comparing comparison versus vs instead better worse difference differences preferable other")
	gameWords      = wordSet("a about actually add affect affects after again all also am amount an and another any are as at avoid awarded be because before by can change changes choice choices choose choosing could current currently decision did different do does draft drafting during each effect effects end ended ending ends exactly explain extra fewer first for from get gets give gives go goes happen happens have here higher how i if impact in include into is it its keep last leave leaves legal less lose lower make many matter me more most move moves much my need next no not now of off on only option or our out pattern player possible previously proposed put puts reach reason receive remaining result results right round rounds same save select selected send should show stage staged still take taken taking tell than that the them then there these they this those tile tiles to turn use using was what when where which while why will with without would you your")
)

var contractions = strings.NewReplacer("what's", "what is", "why's", "why is", "doesn't", "does not",
	"don't", "do not", "can't", "can not", "isn't", "is not", "it's", "it is", "first-player", "first player", "round-end", "round end")

// NormalizeQuestion recognizes game vocabulary locally. It returns a fixed
// topic, never any part of the original word stream. An explicit color, number,
// or unsupported subject can identify a different move: ask for a rephrase.
func NormalizeQuestion(raw string) (string, bool) {
	return normalizeQuestion(raw, nil)
}

// NormalizeStagedQuestion additionally resolves named pattern lines against
// only the two engine-verified choices. No raw references enter the topic.
func NormalizeStagedQuestion(raw string, report game.StagedDraftAnalysis) (string, bool) {
	return normalizeQuestion(raw, &report)
}

func normalizeQuestion(raw string, report *game.StagedDraftAnalysis) (string, bool) {
	if len(raw) > 1280 || !utf8.ValidString(raw) || utf8.RuneCountInString(raw) > 320 {
		return "", false
	}
	input := strings.ToLower(strings.TrimSpace(raw))
	input = contractions.Replace(strings.ReplaceAll(input, "’", "'"))
	words := strings.Fields(strings.TrimRight(input, "?!.,"))
	var floor, wall, score, line, marker, compare bool
	var namedLines [6]bool
	lastReference := -3
	for i, word := range words {
		word = strings.TrimSuffix(word, ",")
		if len(word) == 1 && word[0] >= '1' && word[0] <= '5' {
			if report == nil || i == 0 {
				return "", false
			}
			previous := words[i-1]
			explicit := previous == "line" || previous == "row" || previous == "lines" || previous == "rows"
			paired := i == lastReference+2 && (previous == "and" || previous == "or" || previous == "versus" || previous == "vs")
			row := int(word[0] - '0')
			if !explicit && !paired || namedLines[row] {
				return "", false
			}
			if row != report.Played.Branch.Move.Row {
				if report.Alternative == nil || row != report.Alternative.Branch.Move.Row {
					return "", false
				}
				compare = true
			}
			namedLines[row] = true
			lastReference = i
			continue
		}
		switch {
		case floorWords[word]:
			floor = true
		case wallWords[word]:
			wall = true
		case scoreWords[word]:
			score = true
		case placementWords[word]:
			line = true
		case markerWords[word]:
			marker = true
		case compareWords[word]:
			compare = true
		case !gameWords[word]:
			return "", false
		}
	}
	if marker {
		// Only the played marker has a verified statement.
		if compare {
			return "", false
		}
		return markerQuestion, true
	}
	switch {
	case floor && compare:
		return compareFloorQuestion, true
	case floor:
		return floorQuestion, true
	case wall && compare:
		return compareWallQuestion, true
	case wall:
		return wallQuestion, true
	case score && compare:
		return compareScoreQuestion, true
	case score:
		return scoreQuestion, true
	case line && compare:
		return compareLineQuestion, true
	case line:
		return lineQuestion, true
	case compare:
		return compareQuestion, true
	case input == "why this move" || input == "why this move?" || input == "why this draft?" || input == "why this draft":
		return lineQuestion, true
	default:
		return "", false
	}
}
