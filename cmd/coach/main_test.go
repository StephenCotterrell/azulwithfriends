package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestDefaultReviewMatchesFileAndStdin(t *testing.T) {
	const name = "testdata/round-end.json"
	saved, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var first string
	for _, args := range [][]string{nil, {name}, {"-"}} {
		var out strings.Builder
		if err := run(args, bytes.NewReader(saved), &out); err != nil {
			t.Fatal(err)
		}
		if first != "" && first != out.String() {
			t.Fatal("default, file and stdin should render identical coaching")
		}
		first = out.String()
	}
	// The five whites fit on line 5. Line 4 overflows one tile next to the marker.
	for _, want := range []string{"Played — 5 white from center → line 4", "9 → 21 (+12)",
		"Alternative 1 — 5 white from center → line 5", "9 → 22 (+13)",
		"Same wall points. The floor costs 1 instead of 2.", "Alternative 2 — 5 white from center → floor", "9 → 10 (+1)"} {
		if !strings.Contains(first, want) {
			t.Errorf("missing %q in:\n%s", want, first)
		}
	}
}

func TestOtherScoringHorizons(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"earlier-turn", []string{"Tiles remain", "Round points awarded now: 0", "If scored now:", "unawarded", "0 → 0 (+0)"}},
		{"final-scoring", []string{"Final bonuses awarded: +11 (rows +4, columns +7, colors +0)", "26 → 65 (+39)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if err := run([]string{"testdata/" + tc.name + ".json"}, nil, &out); err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("missing %q in:\n%s", want, out.String())
				}
			}
		})
	}
}
