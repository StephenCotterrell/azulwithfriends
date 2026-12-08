package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

func TestReadRecordedDecision(t *testing.T) {
	data, err := os.ReadFile("testdata/earlier-turn.json")
	if err != nil {
		t.Fatal(err)
	}
	var original struct {
		Table  game.Table `json:"table"`
		Actual game.Move  `json:"actual"`
	}
	if err := json.Unmarshal(data, &original); err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(string(data), `"variant": 5,`, "", 1)
	legacy = strings.Replace(legacy, `"actual": {`, `"actual": {"seat": 1, "count": 1, `, 1)
	table, move, err := readDecision(strings.NewReader(legacy))
	if err != nil || !reflect.DeepEqual(table, original.Table) || move != original.Actual {
		t.Fatalf("legacy board with replay draft did not round trip: move=%+v, err=%v", move, err)
	}
}

func TestReadDecisionRejectsMalformedInput(t *testing.T) {
	data, err := os.ReadFile("testdata/earlier-turn.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"invalid JSON", `"table": {`, `"table":`},
		{"missing table", `"table"`, `"position"`},
		{"explicit null variant", `"variant": 5`, `"variant": null`},
		{"missing marker", `"markerInCenter": true,`, ""},
		{"missing finished", `"finished": false,`, ""},
		{"missing score", `"score": 0,`, ""},
		{"null wall cell", `[false, false`, `[null, false`},
		{"missing line count", `"color": "", "count": 0`, `"color": ""`},
		{"missing floor", `"floor": [],`, ""},
		{"private state", `"table": {`, `"table": {"bag": [],`},
		{"missing source", `"actual": {"source": 0,`, `"actual": {`},
		{"null row", `"yellow", "row": 1`, `"yellow", "row": null`},
		{"wrong seat", `"actual": {`, `"actual": {"seat": 2,`},
		{"wrong count", `"actual": {`, `"actual": {"count": 2,`},
		{"null count", `"actual": {`, `"actual": {"count": null,`},
		{"source out of bounds", `"actual": {"source": 0`, `"actual": {"count": 1, "source": 6`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			altered := bytes.Replace(data, []byte(tc.old), []byte(tc.replacement), 1)
			if bytes.Equal(altered, data) {
				t.Fatalf("test fixture does not contain %q", tc.old)
			}
			if _, _, err := readDecision(bytes.NewReader(altered)); err == nil {
				t.Fatal("accepted malformed decision")
			}
		})
	}
	for _, trailing := range []string{"{}", "garbage"} {
		if _, _, err := readDecision(strings.NewReader(string(data) + trailing)); err == nil {
			t.Errorf("accepted trailing %q", trailing)
		}
	}
}
