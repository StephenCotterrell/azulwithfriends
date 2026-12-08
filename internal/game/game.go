// Package game implements a two-player game on Azul's cyclic colored wall.
package game

import (
	"crypto/rand"
	"errors"
	mathrand "math/rand/v2"
	"slices"
)

const firstMarker = "first"

// Source zero selects the center, and positive sources select a factory.
// Row zero selects the floor, and positive rows select a pattern line.
type Move struct {
	Source int    `json:"source"`
	Color  string `json:"color"`
	Row    int    `json:"row"`
}

type Draft struct {
	Move
	Seat  int `json:"seat"`
	Count int `json:"count"`
}

type Line struct {
	Color string `json:"color"`
	Count int    `json:"count"`
}

type Player struct {
	Score int      `json:"score"`
	Lines []Line   `json:"lines"`
	Wall  [][]bool `json:"wall"`
	Floor []string `json:"floor"`
	Bonus Bonus    `json:"bonus"`
}

// Bonuses are points already awarded at the end of the game.
type Bonus struct {
	Rows    int `json:"rows"`
	Columns int `json:"columns"`
	Colors  int `json:"colors"`
}

type RoundPoints struct {
	Wall    int `json:"wall"`
	Penalty int `json:"penalty"` // Actual deduction after applying the zero-point minimum.
}

type RoundResult struct {
	Round   int            `json:"round"`
	Players [2]RoundPoints `json:"players"`
}

type Table struct {
	Variant        int          `json:"variant"`
	Round          int          `json:"round"`
	Turn           int          `json:"turn"`
	Finished       bool         `json:"finished"`
	TimedOutSeat   int          `json:"timedOutSeat,omitempty"`
	Factories      [][]string   `json:"factories"`
	Center         []string     `json:"center"`
	MarkerInCenter bool         `json:"markerInCenter"`
	Players        [2]Player    `json:"players"`
	Winners        []int        `json:"winners"`
	LastMove       *Draft       `json:"lastMove,omitempty"`
	LastRound      *RoundResult `json:"lastRound,omitempty"`
}

// State is the server's durable JSON snapshot. View is the browser projection.
type State struct {
	Table
	Bag         []string `json:"bag"`
	Discard     []string `json:"discard"`
	ShuffleSeed [32]byte `json:"shuffleSeed"`
	FirstSeat   int      `json:"firstSeat"` // Starts the next round, even if nobody ever drafted from the center.
}

type View struct {
	Table
	LegalMoves        []Move `json:"legalMoves"`
	AnticipatedScores [2]int `json:"anticipatedScores"` // Seat order; includes only bonuses on the current wall.
}

// HistoryEvent captures the public board immediately after one step of play.
type HistoryEvent struct {
	Kind  string `json:"kind"`
	Table Table  `json:"table"`
}

func New() State {
	return newRandomGame(ClassicSize)
}

func NewWithVariant(size int) (State, error) {
	if !ValidVariant(size) {
		return State{}, errors.New("choose a board size from four through seven")
	}
	return newRandomGame(size), nil
}

func newRandomGame(size int) State {
	var seed [32]byte
	rand.Read(seed[:])
	return newVariantWithSeed(size, seed)
}

func newWithSeed(seed [32]byte) State {
	return newVariantWithSeed(ClassicSize, seed)
}

func newVariantWithSeed(size int, seed [32]byte) State {
	s := State{Table: newTable(size), ShuffleSeed: seed}
	for _, color := range colors[:size] {
		for range 20 {
			s.Bag = append(s.Bag, color)
		}
	}
	shuffle := s.nextRandom()
	s.FirstSeat = shuffle.IntN(2) + 1
	shuffle.Shuffle(len(s.Bag), func(i, j int) { s.Bag[i], s.Bag[j] = s.Bag[j], s.Bag[i] })
	s.startRound()
	return s
}

// Advance a secret seed once per shuffle so a restored position plays out
// identically. The seed and bag order never enter the public projection.
func (s *State) nextRandom() *mathrand.Rand {
	stream := mathrand.NewChaCha8(s.ShuffleSeed)
	stream.Read(s.ShuffleSeed[:])
	return mathrand.New(stream)
}

func (s *State) startRound() {
	s.Round++
	s.Turn = s.FirstSeat
	s.MarkerInCenter = true
	for i := range s.Factories {
		for len(s.Factories[i]) < 4 {
			if len(s.Bag) == 0 {
				if len(s.Discard) == 0 {
					return // Remaining factories can be partly filled or empty.
				}
				s.Bag, s.Discard = s.Discard, nil
				s.nextRandom().Shuffle(len(s.Bag), func(i, j int) { s.Bag[i], s.Bag[j] = s.Bag[j], s.Bag[i] })
			}
			last := len(s.Bag) - 1
			s.Factories[i] = append(s.Factories[i], s.Bag[last])
			s.Bag = s.Bag[:last]
		}
	}
}

// PublicTable copies the visible board, including its tile lists and recaps.
func (s *State) PublicTable() Table {
	t := s.Table
	t.Center = append([]string{}, t.Center...)
	t.Winners = append([]int{}, t.Winners...)
	t.Factories = slices.Clone(t.Factories)
	for i, factory := range t.Factories {
		t.Factories[i] = append([]string{}, factory...)
	}
	for i, p := range t.Players {
		t.Players[i].Lines = slices.Clone(p.Lines)
		t.Players[i].Wall = cloneWall(p.Wall)
		t.Players[i].Floor = append([]string{}, p.Floor...)
	}
	if t.LastRound != nil {
		result := *t.LastRound
		t.LastRound = &result
	}
	if t.LastMove != nil {
		last := *t.LastMove
		t.LastMove = &last
	}
	return t
}

func (s State) View() View {
	view := View{Table: s.PublicTable(), LegalMoves: []Move{}}
	if !s.Table.validBoard() {
		return view
	}
	view.LegalMoves = s.legalMoves()
	for i, p := range s.Players {
		view.AnticipatedScores[i] = p.Score
		if !s.Finished {
			view.AnticipatedScores[i] += p.wallBonus().total()
		}
	}
	return view
}

func (s *State) source(n int) []string {
	if n == 0 {
		return s.Center
	}
	return s.Factories[n-1]
}

func (s *State) legalMoves() []Move {
	moves := []Move{}
	if s.Finished || s.Turn < 1 || s.Turn > 2 || !ValidVariant(s.Variant) {
		return moves
	}
	p := &s.Players[s.Turn-1]
	for source := 0; source <= len(s.Factories); source++ {
		tiles := s.source(source)
		for index, color := range colors[:s.Variant] {
			if !slices.Contains(tiles, color) {
				continue
			}
			for row := 0; row <= len(p.Lines); row++ {
				if p.canPlace(index, row) {
					moves = append(moves, Move{Source: source, Color: color, Row: row})
				}
			}
		}
	}
	return moves
}

func (p *Player) canPlace(color, row int) bool {
	if row == 0 {
		return true
	}
	line := p.Lines[row-1]
	return line.Count < row && (line.Count == 0 || line.Color == colors[color]) && !p.Wall[row-1][wallColumn(row-1, color, len(p.Wall))]
}

func wallColumn(row, color, size int) int      { return (row + color) % size }
func wallColorIndex(row, column, size int) int { return (column - row + size) % size }

// WallColor returns the color at zero-based wall coordinates, or an empty
// string for an unsupported board size or coordinates outside the wall.
func (t Table) WallColor(row, column int) string {
	size := t.Variant
	if !ValidVariant(size) || row < 0 || row >= size || column < 0 || column >= size {
		return ""
	}
	return colors[wallColorIndex(row, column, size)]
}

// Apply validates the entire draft before changing any part of the state.
func (s *State) Apply(seat int, m Move) error {
	return s.apply(seat, m, nil)
}

// ApplyRecorded applies a draft and returns each board in chronological order.
// A round's last draft also records scoring, followed by a refill or final bonuses.
func (s *State) ApplyRecorded(seat int, m Move) ([]HistoryEvent, error) {
	var events []HistoryEvent
	err := s.apply(seat, m, &events)
	return events, err
}

func (s *State) record(events *[]HistoryEvent, kind string) {
	if events != nil {
		*events = append(*events, HistoryEvent{Kind: kind, Table: s.PublicTable()})
	}
}

func (s *State) apply(seat int, m Move, events *[]HistoryEvent) error {
	if !s.Table.validBoard() {
		return errors.New("invalid game board")
	}
	if s.Finished {
		return errors.New("the game has finished")
	}
	if seat < 1 || seat > 2 || s.Turn != seat {
		return errors.New("wait for your turn")
	}
	p := &s.Players[seat-1]
	if m.Source < 0 || m.Source > len(s.Factories) || m.Row < 0 || m.Row > len(p.Lines) {
		return errors.New("choose a valid source and destination")
	}
	index := slices.Index(colors[:s.Variant], m.Color)
	if index < 0 || !slices.Contains(s.source(m.Source), m.Color) {
		return errors.New("that source has no tiles of this color")
	}
	if !p.canPlace(index, m.Row) {
		return errors.New("these tiles cannot go on that pattern line")
	}

	s.applyDraft(m)
	s.record(events, "draft")
	if s.offersEmpty() {
		s.finishRound(events)
	}
	return nil
}

// applyDraft plays a known legal move. The caller controls when to score and
// refill so a simulated draft can stop at the end of the visible offers.
func (s *State) applyDraft(m Move) {
	seat := s.Turn
	p := &s.Players[seat-1]
	picked := s.take(m.Source, m.Color)
	s.LastMove = &Draft{Move: m, Seat: seat, Count: picked}
	if m.Source == 0 && s.MarkerInCenter {
		s.MarkerInCenter = false
		s.FirstSeat = seat
		if len(p.Floor) < len(floorCosts) {
			p.Floor = append(p.Floor, firstMarker)
		}
	}
	if m.Row != 0 {
		line := &p.Lines[m.Row-1]
		count := min(picked, m.Row-line.Count)
		line.Color = m.Color
		line.Count += count
		picked -= count
	}
	for range picked {
		if len(p.Floor) < len(floorCosts) {
			p.Floor = append(p.Floor, m.Color)
		} else {
			s.Discard = append(s.Discard, m.Color)
		}
	}
	s.Turn = 3 - seat
}

func (s *State) take(source int, color string) int {
	tiles := s.source(source)
	remaining := make([]string, 0, len(tiles))
	for _, tile := range tiles {
		if tile != color {
			remaining = append(remaining, tile)
		}
	}
	if source == 0 {
		s.Center = remaining
	} else {
		s.Factories[source-1] = nil
		s.Center = append(s.Center, remaining...)
	}
	return len(tiles) - len(remaining)
}

func (s *State) offersEmpty() bool {
	for _, factory := range s.Factories {
		if len(factory) > 0 {
			return false
		}
	}
	return len(s.Center) == 0
}
