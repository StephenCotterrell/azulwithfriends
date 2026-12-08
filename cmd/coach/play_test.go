package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func savedPlayPosition(t *testing.T, name string) game.State {
	t.Helper()
	file, err := os.Open("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	table, _, err := readDecision(file)
	if err != nil {
		t.Fatal(err)
	}
	return game.State{Table: table, FirstSeat: 1}
}

func TestPlayRevealLeavesDraftTentative(t *testing.T) {
	state := savedPlayPosition(t, "earlier-turn")
	before, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	err = playGame(&state, strings.NewReader("reveal\ncommit\npick 999 red 1\npick center yellow 1\nreveal\nboard\nquit\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(state)
	if err != nil || string(before) != string(after) {
		t.Fatal("selecting or revealing a move changed the saved position")
	}
	for _, want := range []string{"Choose your own move with pick", "Coach pick", "Pick a tentative move first.", "Choose a source", "Selected yellow from center", "Coach reveal", "Possible opponent reply", "score would stay at 0", "marker would occupy a penalty slot", "Line 1 would fill"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("terminal output missing %q", want)
		}
	}
}

func TestPlayReselectAndCommitEndsMatch(t *testing.T) {
	state := savedPlayPosition(t, "final-scoring")
	var out strings.Builder
	err := playGame(&state, strings.NewReader("pick center black floor\nreveal\npick 0 black 4\ncommit\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Finished || state.Players[0].Score != 65 || !strings.Contains(out.String(), "Final score · You 65") {
		t.Fatalf("match did not finish with reselected draft:\n%s", out.String())
	}
}

func TestPlayBeginnerRepliesAfterCommit(t *testing.T) {
	state := savedPlayPosition(t, "earlier-turn")
	var out strings.Builder
	err := playGame(&state, strings.NewReader("pick center yellow 1\ncommit\nquit\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if state.Turn != 1 || state.LastMove.Seat != 2 || !strings.Contains(out.String(), "Beginner took") {
		t.Fatalf("did not return the turn to the human:\n%s", out.String())
	}
}

func TestPlayCommandStartsLocalMatch(t *testing.T) {
	var out strings.Builder
	if err := run([]string{"play"}, strings.NewReader("quit\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Round 1 · Your turn") || strings.Contains(out.String(), "Coach reveal") {
		t.Fatal("opening should offer human play with coaching hidden")
	}
}
