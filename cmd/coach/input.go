package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

// The wire types distinguish a recorded zero/false from a missing score,
// marker, or wall cell. The engine checks tile colors, dimensions and legality.
type savedTable struct {
	game.Table
	Variant        *int          `json:"variant"`
	Finished       *bool         `json:"finished"`
	MarkerInCenter *bool         `json:"markerInCenter"`
	Players        []savedPlayer `json:"players"`
}

type savedPlayer struct {
	game.Player
	Score *int `json:"score"`
	Lines []struct {
		Color *string `json:"color"`
		Count *int    `json:"count"`
	} `json:"lines"`
	Wall [][]*bool `json:"wall"`
}

func (s savedTable) board() (game.Table, error) {
	t := s.Table
	if s.Variant == nil || s.Finished == nil || s.MarkerInCenter == nil || t.Round < 1 || t.Turn < 1 ||
		t.Center == nil || t.Factories == nil || len(s.Players) != len(t.Players) {
		return game.Table{}, errors.New("expected a public pre-draft table with two players")
	}
	t.Variant, t.Finished, t.MarkerInCenter = *s.Variant, *s.Finished, *s.MarkerInCenter
	for _, factory := range t.Factories {
		if factory == nil {
			return game.Table{}, errors.New("each factory must be a tile array")
		}
	}
	for i, player := range s.Players {
		if player.Score == nil || player.Floor == nil || player.Lines == nil || player.Wall == nil {
			return game.Table{}, fmt.Errorf("player %d needs a score, floor, lines and wall", i+1)
		}
		p := player.Player
		p.Score = *player.Score
		for _, line := range player.Lines {
			if line.Count == nil || line.Color == nil {
				return game.Table{}, fmt.Errorf("player %d has an incomplete pattern line", i+1)
			}
			p.Lines = append(p.Lines, game.Line{Color: *line.Color, Count: *line.Count})
		}
		for _, cells := range player.Wall {
			row := make([]bool, len(cells))
			for col, cell := range cells {
				if cell == nil {
					return game.Table{}, fmt.Errorf("player %d has a null wall cell", i+1)
				}
				row[col] = *cell
			}
			p.Wall = append(p.Wall, row)
		}
		t.Players[i] = p
	}
	return t, nil
}

func readDecision(r io.Reader) (game.Table, game.Move, error) {
	var input struct {
		Table  savedTable `json:"table"`
		Actual struct {
			Source *int            `json:"source"`
			Color  string          `json:"color"`
			Row    *int            `json:"row"`
			Seat   json.RawMessage `json:"seat"`
			Count  json.RawMessage `json:"count"`
		} `json:"actual"`
	}
	classic := game.ClassicSize // Public snapshots from before variants omit the field.
	input.Table.Variant = &classic
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return game.Table{}, game.Move{}, fmt.Errorf("invalid decision JSON: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return game.Table{}, game.Move{}, errors.New("expected one decision JSON object")
	}
	t, err := input.Table.board()
	if err != nil {
		return game.Table{}, game.Move{}, err
	}
	a := input.Actual
	if a.Source == nil || a.Color == "" || a.Row == nil {
		return game.Table{}, game.Move{}, errors.New("actual needs source, color and row")
	}
	move := game.Move{Source: *a.Source, Color: a.Color, Row: *a.Row}
	if move.Source < 0 || move.Source > len(t.Factories) {
		return game.Table{}, game.Move{}, errors.New("actual source is outside the table")
	}
	if !matchesRecordedInt(a.Seat, t.Turn) {
		return game.Table{}, game.Move{}, errors.New("actual seat does not match the pre-draft turn")
	}
	if a.Count != nil {
		tiles := t.Center
		if move.Source > 0 {
			tiles = t.Factories[move.Source-1]
		}
		count := 0
		for _, tile := range tiles {
			if tile == move.Color {
				count++
			}
		}
		if count == 0 || !matchesRecordedInt(a.Count, count) {
			return game.Table{}, game.Move{}, errors.New("actual count does not match the pre-draft source")
		}
	}
	return t, move, nil
}

func matchesRecordedInt(raw json.RawMessage, want int) bool {
	if raw == nil {
		return true
	}
	var got *int
	return json.Unmarshal(raw, &got) == nil && got != nil && *got == want
}
