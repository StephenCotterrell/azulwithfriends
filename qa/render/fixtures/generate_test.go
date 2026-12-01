// Package fixtures generates synthetic public API responses for the render audit.
package fixtures

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/cryptotest"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

var output = flag.String("output", "", "write render fixtures to this JSON file")

type soloOpening struct {
	Game    database.RoomGame     `json:"game"`
	History database.MatchHistory `json:"history"`
}

type variantFixture struct {
	SoloOpenings      map[game.BotLevel]soloOpening `json:"soloOpenings"`
	Rooms             map[string]database.Room      `json:"rooms"`
	History           database.MatchHistory         `json:"history"`
	HistoryAfterFloor database.MatchHistory         `json:"historyAfterFloor"`
	Explanation       *game.DraftAnalysis           `json:"explanation,omitempty"`
	LiveAdvice        *game.TurnAdvice              `json:"liveAdvice,omitempty"`
	EventCounts       map[string]int                `json:"eventCounts"`
	Picks             map[string]game.Move          `json:"picks"`
	Landmarks         map[string]int                `json:"landmarks"`
}

// Run as a Go test to seed the actual game constructor through Go's test-only
// randomness API. The game never sees a different shuffle or scoring path.
func TestRenderFixtures(t *testing.T) {
	if *output == "" {
		t.Skip("pass -output to generate the manual render fixtures")
	}
	variants := make(map[int]variantFixture)
	for _, config := range []struct {
		size int
		word string
		seed uint64
	}{
		{4, "four", 4004},
		{5, "five", 5006},
		{6, "six", 6006},
		{7, "seven", 7007},
	} {
		t.Run(config.word, func(t *testing.T) {
			cryptotest.SetGlobalRandom(t, config.seed)
			variants[config.size] = playFixture(t, config.size, config.word)
		})
	}
	if t.Failed() {
		return
	}
	data, err := json.Marshal(struct {
		Version  int                    `json:"version"`
		Variants map[int]variantFixture `json:"variants"`
	}{1, variants})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(*output), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(*output, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func playFixture(t *testing.T, size int, word string) variantFixture {
	t.Helper()
	s, err := game.NewWithVariant(size)
	if err != nil {
		t.Fatal(err)
	}
	host := database.Seat{Number: 1, DisplayName: "Alex Rivera"}
	room := database.Room{
		ID:       fmt.Sprintf("a2100000-0000-4000-8000-%012d", size),
		Slug:     "amber-" + word + "-tile-table",
		YourSeat: 1, Variant: size, Seats: []database.Seat{host},
	}
	matchID := room.ID + ":1"
	f := variantFixture{
		Rooms:       map[string]database.Room{"waiting": room},
		EventCounts: map[string]int{},
		Picks:       map[string]game.Move{},
		Landmarks:   map[string]int{},
		History: database.MatchHistory{
			MatchID: matchID, Complete: true,
			Events: []game.HistoryEvent{{Kind: "opening", Table: s.PublicTable()}},
		},
	}
	room.Seats = []database.Seat{host, {Number: 2, DisplayName: "Morgan Lee"}}
	revision := 1
	capture := func(stage string) {
		room.Game = &database.RoomGame{Revision: revision, MatchID: matchID, View: s.View()}
		f.Rooms[stage] = room
		f.EventCounts[stage] = len(f.History.Events)
	}
	capture("opening")
	f.captureSoloOpenings(t, s, size)
	for !s.Finished {
		if revision > 1000 {
			t.Fatal("fixture match exceeded 1000 drafts")
		}
		level := game.BotIntermediate
		if s.Turn == 2 {
			level = game.BotBeginner
		}
		move, ok := s.BotMoveAtLevel(level)
		if !ok {
			t.Fatalf("no move in round %d, revision %d", s.Round, revision)
		}
		// A middle round shows the walls and pattern lines already in use.
		// Keep the last factory and the center marker available for interaction.
		active := s.Round >= 3 && s.Turn == 1 && s.MarkerInCenter && len(s.Center) > 0 &&
			len(s.Factories[size-1]) > 0 && move.Row > 0 && f.Rooms["active"].Game == nil
		if active {
			capture("active")
			f.Picks["active"] = move
			f.captureFloorBranch(t, s, room, revision, move)
		}
		if s.Round >= 3 && s.Turn == 2 && len(s.Center) > 0 && f.Rooms["opponent"].Game == nil {
			capture("opponent")
		}
		if s.Round >= 2 && s.Turn == 1 && s.MarkerInCenter && f.Rooms["pressure"].Game == nil {
			if pick, found := centerOverflow(s); found {
				capture("pressure")
				f.Picks["pressure"] = pick
			}
		}
		events, err := s.ApplyRecorded(s.Turn, move)
		if err != nil {
			t.Fatalf("record draft %d: %v", revision, err)
		}
		f.History.Events = append(f.History.Events, events...)
		revision++
		if active {
			capture("afterActive")
		}
	}
	capture("final")
	f.History.Revision = revision
	for index, event := range f.History.Events {
		switch {
		case event.Table.Round == 2 && event.Kind == "draft" && event.Table.LastMove.Source == 0:
			if _, exists := f.Landmarks["pastDraft"]; !exists {
				f.Landmarks["pastDraft"] = index
			}
			if size == game.ClassicSize && event.Table.LastMove.Seat == 1 && f.Explanation == nil {
				report, err := game.AnalyzeRecordedClassicDraft(f.History.Events[index-1], event)
				if err != nil {
					t.Fatal(err)
				}
				f.Explanation = &report
				f.Landmarks["explainedDraft"] = index
			}
		case event.Table.Round == 2 && event.Kind == "scoring":
			f.Landmarks["scoring"] = index
		case event.Kind == "final":
			f.Landmarks["final"] = index
		}
	}
	if size == game.ClassicSize && (f.Explanation == nil || len(f.Explanation.Alternatives) != 2) {
		t.Fatal("expected a Classic human draft with two alternatives")
	}
	checkFixture(t, f)
	if size == game.ClassicSize {
		advice, err := game.CoachClassicTurn(f.Rooms["active"].Game.Table, nil)
		if err != nil {
			t.Fatal(err)
		}
		f.LiveAdvice = &advice
		active := game.State{Table: f.Rooms["active"].Game.Table}
		pick, ok := active.BotMoveAtLevel(game.BotBeginner)
		if !ok {
			t.Fatal("expected a Beginner move on the visible active position")
		}
		f.Picks["beginnerPreview"] = pick
	}
	return f
}

// A solo start commits the bot's opening draft before returning control to its host.
func (f *variantFixture) captureSoloOpenings(t *testing.T, opening game.State, size int) {
	t.Helper()
	f.SoloOpenings = make(map[game.BotLevel]soloOpening)
	for _, level := range []game.BotLevel{game.BotNoob, game.BotBeginner, game.BotIntermediate,
		game.BotCompetitive, game.BotTactical, game.BotAdvanced, game.BotMaster} {
		if !level.AvailableForVariant(size) {
			continue
		}
		state := cloneState(t, opening)
		history := f.History
		history.Events = slices.Clone(history.Events)
		history.Revision = 1
		if state.Turn == 2 {
			move, ok := state.BotMoveAtLevel(level)
			if !ok {
				t.Fatalf("%s has no opening draft", level)
			}
			events, err := state.ApplyRecorded(2, move)
			if err != nil {
				t.Fatal(err)
			}
			history.Events = append(history.Events, events...)
			history.Revision++
		}
		g := database.RoomGame{Revision: history.Revision, MatchID: history.MatchID, View: state.View()}
		if g.Turn != 1 || len(g.LegalMoves) == 0 || !reflect.DeepEqual(g.Table, history.Events[len(history.Events)-1].Table) {
			t.Fatalf("invalid host position or history after %s opening", level)
		}
		f.SoloOpenings[level] = soloOpening{Game: g, History: history}
	}
}

// Preserve the active game and replay while taking the same group to the floor
// in a second, legal timeline. Load the fork like a saved game to detach all
// its mutable slices from the match that will continue to the final screen.
func (f *variantFixture) captureFloorBranch(t *testing.T, state game.State, room database.Room, revision int, move game.Move) {
	t.Helper()
	branch := cloneState(t, state)
	move.Row = 0
	f.Picks["floor"] = move
	events, err := branch.ApplyRecorded(branch.Turn, move)
	if err != nil {
		t.Fatalf("floor branch: %v", err)
	}
	history := f.History
	history.Revision = revision + 1
	history.Events = append(slices.Clone(history.Events), events...)
	f.HistoryAfterFloor = history
	room.Game = &database.RoomGame{Revision: history.Revision, MatchID: history.MatchID, View: branch.View()}
	f.Rooms["afterFloor"] = room
}

func cloneState(t *testing.T, state game.State) game.State {
	t.Helper()
	saved, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var branch game.State
	if err := json.Unmarshal(saved, &branch); err != nil {
		t.Fatal(err)
	}
	return branch
}

// Choose a marker-bearing center draft that both fills a pattern line and
// spills colored tiles onto the floor. The UI previews both consequences.
func centerOverflow(s game.State) (game.Move, bool) {
	for _, m := range s.View().LegalMoves {
		if m.Source != 0 || m.Row == 0 {
			continue
		}
		count := 0
		for _, color := range s.Center {
			if color == m.Color {
				count++
			}
		}
		if count > m.Row-s.Players[s.Turn-1].Lines[m.Row-1].Count {
			return m, true
		}
	}
	return game.Move{}, false
}

func checkFixture(t *testing.T, f variantFixture) {
	t.Helper()
	for _, stage := range []string{"opening", "active", "afterActive", "opponent", "pressure", "final"} {
		g := f.Rooms[stage].Game
		if g == nil {
			t.Fatalf("fixture seed produced no %s stage", stage)
		}
		last := f.History.Events[f.EventCounts[stage]-1]
		if !reflect.DeepEqual(g.Table, last.Table) {
			t.Fatalf("%s board differs from its replay", stage)
		}
		if pick, exists := f.Picks[stage]; exists && !slices.Contains(g.LegalMoves, pick) {
			t.Fatalf("illegal %s fixture pick: %+v", stage, pick)
		}
	}
	floor := f.Rooms["afterFloor"].Game
	history := f.HistoryAfterFloor
	if !slices.Contains(f.Rooms["active"].Game.LegalMoves, f.Picks["floor"]) || floor.Revision != history.Revision ||
		!reflect.DeepEqual(floor.Table, history.Events[len(history.Events)-1].Table) {
		t.Fatal("floor branch does not agree with its legal pick and replay")
	}
	for label, kind := range map[string]string{"pastDraft": "draft", "scoring": "scoring", "final": "final"} {
		index, exists := f.Landmarks[label]
		if !exists || f.History.Events[index].Kind != kind {
			t.Fatalf("fixture is missing %s replay event", label)
		}
	}
}
