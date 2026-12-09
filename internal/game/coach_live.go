package game

import (
	"errors"
	"math"
	"slices"
)

// TurnAdvice uses the Competitive bot's two-draft search to choose a move.
// Each branch's scores still stop at the human draft and its automatic awards.
type TurnAdvice struct {
	Round             int            `json:"round"`
	Pick              DraftBranch    `json:"pick"`
	Prediction        *DraftBranch   `json:"prediction,omitempty"`
	Alternatives      []DraftBranch  `json:"alternatives"`
	Previews          []DraftPreview `json:"previews"`
	ReplyToPick       *CoachReply    `json:"replyToPick,omitempty"`
	ReplyToPrediction *CoachReply    `json:"replyToPrediction,omitempty"`
}

// DraftPreview is the human board at the public draft checkpoint, before
// automatic wall tiling, floor penalties or a possible opponent reply.
type DraftPreview struct {
	Move  Move     `json:"move"`
	Lines []Line   `json:"lines"`
	Floor []string `json:"floor"`
	Wall  [][]bool `json:"wall"`
}

// CoachReply describes one modeled opponent draft from the offers still on
// the table. The opponent in the room may choose differently.
type CoachReply struct {
	Move          Move `json:"move"`
	Taken         int  `json:"taken"`
	Placed        int  `json:"placed"`
	CompletedLine bool `json:"completedLine"`
}

// CoachClassicTurn analyzes the human's current public position in isolation.
// A supplied prediction occupies one of the two comparison slots if it differs
// from the coach's pick. Solo status and room revision belong to the caller.
func CoachClassicTurn(before Table, prediction *Move) (TurnAdvice, error) {
	if err := validateCoachTable(before); err != nil {
		return TurnAdvice{}, err
	}
	position := State{Table: before}
	moves := position.legalMoves()
	if prediction != nil && !slices.Contains(moves, *prediction) {
		return TurnAdvice{}, errors.New("prediction is not legal in this position")
	}
	pick, ok := position.BotMoveAtLevel(BotCompetitive)
	if !ok {
		return TurnAdvice{}, errors.New("no legal draft on this board")
	}
	comparison := compareDrafts(&position, moves, pick)
	advice := TurnAdvice{
		Round: before.Round, Pick: comparison.Actual, Alternatives: comparison.Alternatives,
		Previews:    []DraftPreview{previewDraft(&position, pick)},
		ReplyToPick: modeledReply(&position, pick),
	}
	if prediction != nil && *prediction != pick {
		predicted := analyzeBranch(&position, *prediction)
		advice.Prediction = &predicted
		advice.Previews = append(advice.Previews, previewDraft(&position, *prediction))
		advice.ReplyToPrediction = modeledReply(&position, *prediction)
		advice.Alternatives = []DraftBranch{}
		for _, alternative := range comparison.Alternatives {
			if alternative.Move != *prediction {
				advice.Alternatives = append(advice.Alternatives, alternative)
				break
			}
		}
	} else if prediction != nil {
		advice.Prediction = &comparison.Actual
	}
	for _, alternative := range advice.Alternatives {
		advice.Previews = append(advice.Previews, previewDraft(&position, alternative.Move))
	}
	return advice, nil
}

func previewDraft(position *State, move Move) DraftPreview {
	after := position.simulateDraft(move)
	return humanDraftPreview(move, after.Players[0])
}

func humanDraftPreview(move Move, player Player) DraftPreview {
	return DraftPreview{
		Move: move, Lines: slices.Clone(player.Lines),
		Floor: append([]string{}, player.Floor...), Wall: cloneWall(player.Wall),
	}
}

func modeledReply(position *State, move Move) *CoachReply {
	after := position.simulateDraft(move)
	moves := after.legalMoves()
	if len(moves) == 0 {
		return nil // The visible offers are exhausted. A refill is private.
	}
	// This is the remaining opponent ply of the same Competitive search. Keep
	// the root perspective and the privilege earned by taking the marker.
	boards := [2]boardProjection{projectBoard(after.Players[0]), projectBoard(after.Players[1])}
	search := draftSearch{seat: position.Turn, remaining: len(moves)}
	reply, _, _ := search.visit(&after, boards, moves, 1, math.Inf(-1), math.Inf(1))
	result := after.simulateDraft(reply)
	placed, complete := linePlacement(&after.Players[1], &result.Players[1], reply.Row)
	return &CoachReply{Move: reply, Taken: result.LastMove.Count, Placed: placed, CompletedLine: complete}
}
