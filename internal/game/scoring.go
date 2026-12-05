package game

func (b Bonus) total() int {
	return b.Rows + b.Columns + b.Colors
}

var floorCosts = [...]int{1, 1, 2, 2, 2, 3, 3}

func (s *State) finishRound(events *[]HistoryEvent) {
	s.scoreRound(events)
	if !s.Finished {
		s.startRound()
		s.record(events, "refill")
	}
}

// scoreRound settles the two visible boards, including any game-ending bonuses.
// Dealing the next round is a separate step and requires the private supply.
func (s *State) scoreRound(events *[]HistoryEvent) {
	result := RoundResult{Round: s.Round}
	var bonuses [2]Bonus
	for i := range s.Players {
		p := &s.Players[i]
		result.Players[i] = s.tileWall(p)
		bonuses[i] = p.wallBonus()
	}
	s.LastRound = &result
	s.Turn = 0 // Neither player drafts while walls and floors are scored.
	s.record(events, "scoring")
	if bonuses[0].Rows == 0 && bonuses[1].Rows == 0 {
		return
	}
	for i, bonus := range bonuses {
		p := &s.Players[i]
		p.Bonus = bonus
		p.Score += bonus.total()
	}
	s.Finished = true
	s.MarkerInCenter = false
	s.Winners = winners(s.Players)
	s.record(events, "final")
}

func (s *State) tileWall(p *Player) RoundPoints {
	var points RoundPoints
	for row, line := range p.Lines {
		if line.Count != row+1 {
			continue
		}
		column := wallColumn(row, colorIndex(line.Color), len(p.Wall))
		p.Wall[row][column] = true
		points.Wall += placementScore(p.Wall, row, column)
		for range line.Count - 1 {
			s.Discard = append(s.Discard, line.Color)
		}
		p.Lines[row] = Line{}
	}
	p.Score += points.Wall
	for i, tile := range p.Floor {
		points.Penalty += floorCosts[i]
		if tile != firstMarker {
			s.Discard = append(s.Discard, tile)
		}
	}
	points.Penalty = min(p.Score, points.Penalty)
	p.Score -= points.Penalty
	p.Floor = nil
	return points
}

func colorIndex(color string) int {
	for i, c := range colors {
		if c == color {
			return i
		}
	}
	panic("invalid tile in a completed pattern line")
}

func placementScore(wall [][]bool, row, column int) int {
	count := func(dr, dc int) int {
		n := 0
		for r, c := row+dr, column+dc; r >= 0 && r < len(wall) && c >= 0 && c < len(wall[r]) && wall[r][c]; r, c = r+dr, c+dc {
			n++
		}
		return n
	}
	horizontal := count(0, -1) + count(0, 1)
	vertical := count(-1, 0) + count(1, 0)
	if horizontal == 0 || vertical == 0 {
		return 1 + horizontal + vertical
	}
	// The new tile counts in each connected axis.
	return 2 + horizontal + vertical
}

func (p *Player) wallBonus() Bonus {
	size := len(p.Wall)
	var rows, columns, sets [len(colors)]int
	for r, row := range p.Wall {
		for c, filled := range row {
			if filled {
				rows[r]++
				columns[c]++
				sets[wallColorIndex(r, c, size)]++
			}
		}
	}
	var bonus Bonus
	for i := range size {
		if rows[i] == size {
			bonus.Rows += 2
		}
		if columns[i] == size {
			bonus.Columns += 7
		}
		if sets[i] == size {
			bonus.Colors += 10
		}
	}
	return bonus
}

func winners(players [2]Player) []int {
	difference := players[0].Score - players[1].Score
	if difference == 0 {
		difference = players[0].Bonus.Rows - players[1].Bonus.Rows
	}
	switch {
	case difference > 0:
		return []int{1}
	case difference < 0:
		return []int{2}
	default:
		return []int{1, 2}
	}
}
