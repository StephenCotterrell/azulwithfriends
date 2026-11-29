package game

import (
	"encoding/json"
	"errors"
	"slices"
)

const ClassicSize = 5

var colors = [...]string{"blue", "yellow", "red", "black", "white", "green", "purple"}

func ValidVariant(size int) bool {
	return size >= 4 && size <= len(colors)
}

func newTable(size int) Table {
	t := Table{Variant: size, Factories: make([][]string, size)}
	for i := range t.Players {
		p := &t.Players[i]
		p.Lines = make([]Line, size)
		p.Wall = make([][]bool, size)
		for row := range p.Wall {
			p.Wall[row] = make([]bool, size)
		}
	}
	return t
}

func cloneWall(wall [][]bool) [][]bool {
	cloned := slices.Clone(wall)
	for i, row := range wall {
		cloned[i] = slices.Clone(row)
	}
	return cloned
}

func validTiles(tiles, palette []string) bool {
	for _, tile := range tiles {
		if !slices.Contains(palette, tile) {
			return false
		}
	}
	return true
}

// Check dimensions and colors before a stored board can enter a game or a bot
// search. Replay scoring frames legitimately have no active seat.
func (t *Table) validBoard() bool {
	size := t.Variant
	if !ValidVariant(size) || len(t.Factories) != size || t.Turn < 0 || t.Turn > 2 {
		return false
	}
	palette := colors[:size]
	if !validTiles(t.Center, palette) {
		return false
	}
	for _, factory := range t.Factories {
		if len(factory) > 4 || !validTiles(factory, palette) {
			return false
		}
	}
	for _, p := range t.Players {
		if len(p.Lines) != size || len(p.Wall) != size || len(p.Floor) > len(floorCosts) {
			return false
		}
		for r, line := range p.Lines {
			if len(p.Wall[r]) != size || line.Count < 0 || line.Count > r+1 {
				return false
			}
			if line.Count > 0 && !slices.Contains(palette, line.Color) {
				return false
			}
		}
		for _, tile := range p.Floor {
			if tile != firstMarker && !slices.Contains(palette, tile) {
				return false
			}
		}
	}
	return true
}

// Before variants, the persisted board was always five-by-five and had no
// variant field. Leave incorrect explicit sizes or dimensions as read errors.
func (s *State) UnmarshalJSON(data []byte) error {
	type plain State
	next := plain{Table: Table{Variant: ClassicSize}}
	// Omission retains Classic. A JSON null clears the pointer, as distinct
	// from a present integer or a genuinely absent legacy field.
	wire := struct {
		*plain
		Variant *int `json:"variant"`
	}{&next, &next.Variant}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Variant == nil || !next.validBoard() || (!next.Finished && next.Turn == 0) || next.FirstSeat < 1 || next.FirstSeat > 2 {
		return errors.New("invalid saved game board")
	}
	palette := colors[:next.Variant]
	if !validTiles(next.Bag, palette) || !validTiles(next.Discard, palette) {
		return errors.New("invalid saved game supply")
	}
	*s = State(next)
	return nil
}

func (e *HistoryEvent) UnmarshalJSON(data []byte) error {
	var wire struct {
		Kind  string `json:"kind"`
		Table struct {
			*Table
			Variant *int `json:"variant"`
		} `json:"table"`
	}
	next := Table{Variant: ClassicSize}
	wire.Table.Table = &next
	wire.Table.Variant = &next.Variant
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Table.Variant == nil || !next.validBoard() {
		return errors.New("invalid game history board")
	}
	*e = HistoryEvent{Kind: wire.Kind, Table: next}
	return nil
}
