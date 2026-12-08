package coachchat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func decision(t *testing.T, name string) (game.Table, game.Move) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../cmd/coach/testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Table  game.Table
		Actual game.Move
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f.Table, f.Actual
}

func evidence(t *testing.T, table game.Table, move *game.Move) (game.TurnAdvice, []Fact) {
	t.Helper()
	advice, err := game.CoachClassicTurn(table, move)
	if err != nil {
		t.Fatal(err)
	}
	byMove, err := BuildFacts(advice)
	if err != nil {
		t.Fatal(err)
	}
	choice := advice.Pick.Move
	if move != nil {
		choice = *move
	}
	return advice, byMove[choice]
}

func checkText(t *testing.T, facts []Fact, id string, parts ...string) {
	t.Helper()
	lines, err := RenderAnswer(facts, Selection{FactIDs: []string{id}})
	if err != nil || len(lines) != 1 {
		t.Fatalf("missing %s", id)
	}
	for _, p := range parts {
		if !strings.Contains(lines[0], p) {
			t.Fatalf("%s missing %q in %q", id, p, lines[0])
		}
	}
}

func TestFactsDistinguishScoreHorizons(t *testing.T) {
	for _, tc := range []struct {
		fixture, score, wall, floor, bonus string
	}{
		{"earlier-turn", "leave your score at 0. If the round scored immediately", "3 wall points", "whole floor would cost 1. Your score would then be 2.", "no endgame bonus"},
		{"round-end", "end the round and take your score from 9 to 21", "14 wall points", "total floor deduction of 2", "no endgame bonus"},
		{"final-scoring", "end the game and take your score from 26 to 65", "28 wall points", "total floor deduction of 0", "4 endgame bonus points for rows, 7 for columns and 0 for color sets"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			table, move := decision(t, tc.fixture)
			advice, facts := evidence(t, table, &move)
			id := "prediction"
			if move == advice.Pick.Move {
				id = "pick"
				checkText(t, facts, "prediction.match", "matches the coach")
			}
			checkText(t, facts, id+".score", tc.score, tc.wall, tc.floor)
			checkText(t, facts, id+".bonus", tc.bonus)
			if advice.Prediction.RoundEnded {
				if _, err := RenderAnswer(facts, Selection{[]string{id + ".reply"}}); err == nil {
					t.Fatal("invented a modeled reply after visible offers ran out")
				}
			} else {
				checkText(t, facts, id+".reply", "one possible bot reply", "from")
				checkText(t, facts, id+".move", "yellow tile from the center", "first-player marker takes a floor space")
			}
		})
	}
	table, move := decision(t, "final-scoring")
	table.Factories[0] = []string{"blue"}
	advice, facts := evidence(t, table, &move)
	id := "prediction"
	if move == advice.Pick.Move {
		id = "pick"
	}
	checkText(t, facts, id+".score", "leave your score at 26", "If the round scored immediately", "Your score would then be 54.")
	checkText(t, facts, id+".bonus", "no endgame bonus yet", "4 row, 7 column and 0 color-set", "if the game ended there")
}

func TestChoiceFactsMirrorThePreviewComparison(t *testing.T) {
	branch := func(row, wall, penalty int) game.DraftBranch {
		return game.DraftBranch{
			Move: game.Move{Source: 1, Color: "blue", Row: row}, Taken: 1, Placed: 1,
			ScoreBefore: 8, ScoreAfter: 8, IfScoredNow: game.RoundPoints{Wall: wall, Penalty: penalty},
		}
	}
	pick, pred, alt := branch(1, 6, 1), branch(2, 1, 3), branch(3, 4, 0)
	advice := game.TurnAdvice{Round: 2, Pick: pick, Prediction: &pred, Alternatives: []game.DraftBranch{alt}}
	choices, err := BuildFacts(advice)
	if err != nil || len(choices) != 3 {
		t.Fatal("expected three distinct offered choices", err)
	}
	for _, tc := range []struct {
		move                            game.Move
		id, change, baseline, unrelated string
	}{
		{pick.Move, "pick", "+5", "-2 for your prediction", "prediction.score"},
		{pred.Move, "prediction", "-2", "+5 for the coach’s pick", "pick.score"},
		{alt.Move, "alternative1", "+4", "+5 for the coach’s pick", "prediction.score"},
	} {
		facts := choices[tc.move]
		checkText(t, facts, tc.id+".compare", "by "+tc.change, "compared with "+tc.baseline)
		if _, err := RenderAnswer(facts, Selection{[]string{tc.id + ".score", tc.unrelated}}); err == nil {
			t.Fatalf("accepted unrelated score %q for %v", tc.unrelated, tc.move)
		}
	}
	advice.Prediction = &pick
	choices, err = BuildFacts(advice)
	if err != nil || len(choices) != 2 {
		t.Fatal("matching prediction must share the pick’s evidence", err)
	}
	checkText(t, choices[pick.Move], "prediction.match", "matches the coach")
	checkText(t, choices[alt.Move], "alternative1.compare", "compared with +5 for the coach’s pick")
	if _, err := RenderAnswer(choices[pick.Move], Selection{[]string{"pick.compare"}}); err == nil {
		t.Fatal("matching picks should not produce a second, artificial comparison")
	}
	if _, err := RenderAnswer(choices[alt.Move], Selection{[]string{"prediction.match"}}); err == nil {
		t.Fatal("pick-only match statement was available for an alternative")
	}
}

func TestCanonicalAnswerSelection(t *testing.T) {
	table, _ := decision(t, "earlier-turn")
	_, facts := evidence(t, table, nil)
	id := []string{"pick.score", "method", "pick.move"}
	answer, err := RenderAnswer(facts, Selection{id})
	if err != nil || len(answer) != len(id) {
		t.Fatal(answer, err)
	}
	for i, key := range id {
		checkText(t, facts, key, answer[i])
	}
	for _, invalid := range [][]string{
		nil, {""}, {"pick.score", "pick.score"}, {"prediction.score"}, {"alternative3.score"},
		{"method", "pick.move", "pick.score", "pick.bonus"}, {"Next round you will win."}, {strings.Repeat("x", 10000)},
	} {
		if result, err := RenderAnswer(facts, Selection{invalid}); err == nil || result != nil {
			t.Fatal("invalid selection returned an answer")
		}
	}
	unknown, err := RenderAnswer(facts, Selection{[]string{}})
	if err != nil || unknown == nil || len(unknown) != 0 {
		t.Fatalf("unanswerable question should yield an explicit empty list: %v %v", unknown, err)
	}
}

func TestFullFloorKeepsMarkerAndDiscardsOverflow(t *testing.T) {
	table, move := decision(t, "earlier-turn")
	table.Players[0].Floor = []string{"blue", "blue", "blue", "blue", "blue", "blue", "blue"}
	move.Row = 0
	advice, facts := evidence(t, table, &move)
	id := "prediction"
	if move == advice.Pick.Move {
		id = "pick"
	}
	checkText(t, facts, id+".move", "for the floor", "discard 1 tile", "first-player marker with a full floor", "start the next round if play continues")
	if advice.Prediction.ToFloor != 0 || advice.Prediction.MarkerToFloor {
		t.Fatal("full-floor fixture unexpectedly added a floor tile")
	}
}

func TestFactsAreBoundedPublicData(t *testing.T) {
	table, move := decision(t, "earlier-turn")
	advice, facts := evidence(t, table, &move)
	const private = "private-player-room-session-identifier"
	// The engine only needs the current visible position. Unrelated recap
	// text must not become provider input just because it is in the room view.
	table.LastMove = &game.Draft{Move: game.Move{Color: private}}
	_, again := evidence(t, table, &move)
	if !reflect.DeepEqual(facts, again) {
		t.Fatal("previous move metadata changed the provider facts")
	}
	wire, err := json.Marshal(facts)
	if err != nil || len(wire) > MaxFactsJSONBytes || len(facts) > MaxFacts || strings.Contains(string(wire), private) {
		t.Fatal("unexpected evidence payload")
	}
	var payload []map[string]string
	if err := json.Unmarshal(wire, &payload); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, f := range payload {
		if len(f) != 2 || f["text"] == "" || len(f["text"]) > MaxFactBytes || f["id"] == "" || ids[f["id"]] {
			t.Fatal("payload contains extra fields, duplicate IDs or oversized evidence")
		}
		ids[f["id"]] = true
	}
	for _, mutate := range []func(*game.TurnAdvice){
		func(a *game.TurnAdvice) { a.Pick.Move.Color = strings.Repeat(private, 400) },
		func(a *game.TurnAdvice) { a.Pick.Move.Row = 25 },
		func(a *game.TurnAdvice) { a.Pick.IfScoredNow.Penalty = -1 },
		func(a *game.TurnAdvice) { a.Alternatives = []game.DraftBranch{a.Pick} },
		func(a *game.TurnAdvice) { a.Alternatives = make([]game.DraftBranch, 100) },
		func(a *game.TurnAdvice) { a.ReplyToPick = &game.CoachReply{Move: game.Move{Color: private}} },
		func(a *game.TurnAdvice) { a.Pick.GameEnded = true },
	} {
		invalid := advice
		mutate(&invalid)
		if result, err := BuildFacts(invalid); err == nil || result != nil || strings.Contains(err.Error(), private) {
			t.Fatal("malformed evidence should fail without exposing raw input")
		}
	}
}
