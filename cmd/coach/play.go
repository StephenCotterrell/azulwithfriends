package main

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

const commands = "pick SOURCE COLOR ROW (e.g. pick 1 red 2) | reveal | commit | board | quit"

func playGame(s *game.State, in io.Reader, dst io.Writer) error {
	out := bufio.NewWriter(dst)
	input := bufio.NewScanner(in)
	fmt.Fprintln(out, "Classic solo · You vs Beginner")
	fmt.Fprintln(out, "Pick a legal draft or reveal the coach’s pick first. Type commit to play your selected draft.")
	for !s.Finished {
		if s.Turn == 2 {
			move, ok := s.BotMoveAtLevel(game.BotBeginner)
			if !ok {
				return fmt.Errorf("Beginner has no legal move")
			}
			if err := playDraft(s, move, out); err != nil {
				return err
			}
			continue
		}
		view := s.View()
		showPosition(out, view)
		var prediction *game.Move
	turn:
		for {
			fmt.Fprint(out, "> ")
			if err := out.Flush(); err != nil {
				return err
			}
			if !input.Scan() {
				return input.Err()
			}
			words := strings.Fields(strings.ToLower(input.Text()))
			if len(words) == 0 {
				continue
			}
			if words[0] == "pick" {
				move, ok := parsePick(words, view.LegalMoves)
				if !ok {
					fmt.Fprintln(out, "Choose a source, color and destination from the legal drafts above.")
					continue
				}
				prediction = &move
				fmt.Fprintf(out, "Selected %s. Use reveal, commit, or pick again.\n", moveText(move))
				continue
			}
			switch strings.Join(words, " ") {
			case "board":
				showPosition(out, view)
			case "quit":
				return nil
			case "reveal":
				advice, err := game.CoachClassicTurn(view.Table, prediction)
				if err != nil {
					return err
				}
				showAdvice(out, advice)
			case "commit":
				if prediction == nil {
					fmt.Fprintln(out, "Pick a tentative move first.")
					continue
				}
				if err := playDraft(s, *prediction, out); err != nil {
					return err
				}
				break turn
			default:
				fmt.Fprintln(out, commands)
			}
		}
	}
	winner := "Tie"
	if len(s.Winners) == 1 {
		winner = []string{"You win", "Beginner wins"}[s.Winners[0]-1]
	}
	fmt.Fprintf(out, "\n%s · Final score · You %d, Beginner %d\n", winner, s.Players[0].Score, s.Players[1].Score)
	return out.Flush()
}

func parsePick(words []string, legal []game.Move) (game.Move, bool) {
	if len(words) != 4 {
		return game.Move{}, false
	}
	source, row := words[1], words[3]
	if source == "center" {
		source = "0"
	}
	if row == "floor" {
		row = "0"
	}
	from, err1 := strconv.Atoi(source)
	to, err2 := strconv.Atoi(row)
	move := game.Move{Source: from, Color: words[2], Row: to}
	return move, err1 == nil && err2 == nil && slices.Contains(legal, move)
}

func moveText(m game.Move) string {
	source := "center"
	if m.Source > 0 {
		source = fmt.Sprintf("factory %d", m.Source)
	}
	return fmt.Sprintf("%s from %s → %s", m.Color, source, destination(m.Row))
}

func destination(row int) string {
	if row == 0 {
		return "floor"
	}
	return fmt.Sprintf("line %d", row)
}

func playDraft(s *game.State, move game.Move, out io.Writer) error {
	seat := s.Turn
	events, err := s.ApplyRecorded(seat, move)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s took %d %s.\n", []string{"You", "Beginner"}[seat-1], events[0].Table.LastMove.Count, moveText(move))
	for _, event := range events {
		if event.Kind == "scoring" {
			p := event.Table.LastRound.Players
			fmt.Fprintf(out, "Round %d scored · You +%d wall −%d floor · Beginner +%d wall −%d floor\n",
				event.Table.Round, p[0].Wall, p[0].Penalty, p[1].Wall, p[1].Penalty)
		}
	}
	return nil
}

func showPosition(out io.Writer, v game.View) {
	fmt.Fprintf(out, "\nRound %d · Your turn · You %d, Beginner %d\n", v.Round, v.Players[0].Score, v.Players[1].Score)
	fmt.Fprintln(out, "Wall tiles in UPPERCASE are placed. Lowercase spaces are open.")
	for i, p := range v.Players {
		fmt.Fprintf(out, "%s · floor %v\n", []string{"You", "Beginner"}[i], p.Floor)
		for row, line := range p.Lines {
			wall := make([]string, len(p.Wall[row]))
			for col, filled := range p.Wall[row] {
				wall[col] = v.WallColor(row, col)
				if filled {
					wall[col] = strings.ToUpper(wall[col])
				}
			}
			fmt.Fprintf(out, "  %d  %-5s %d/%d  | %s\n", row+1, line.Color, line.Count, row+1, strings.Join(wall, " "))
		}
	}
	fmt.Fprintln(out, "Legal drafts · SOURCE COLOR (quantity) → available rows")
	if v.MarkerInCenter {
		fmt.Fprintln(out, "First center draft also takes the first-player marker.")
	}
	for moves := v.LegalMoves; len(moves) > 0; {
		m := moves[0]
		tiles, source := v.Center, "center"
		if m.Source > 0 {
			tiles, source = v.Factories[m.Source-1], strconv.Itoa(m.Source)
		}
		taken := 0
		for _, color := range tiles {
			if color == m.Color {
				taken++
			}
		}
		fmt.Fprintf(out, "  %6s %-6s (%d) →", source, m.Color, taken)
		for len(moves) > 0 && moves[0].Source == m.Source && moves[0].Color == m.Color {
			if moves[0].Row == 0 {
				fmt.Fprint(out, " floor")
			} else {
				fmt.Fprintf(out, " %d", moves[0].Row)
			}
			moves = moves[1:]
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintln(out, commands)
}

func showAdvice(out io.Writer, a game.TurnAdvice) {
	fmt.Fprintln(out, "Coach reveal · The coach considers one possible reply. The scores below cover only your proposed draft.")
	describe := func(label string, b game.DraftBranch, reply *game.CoachReply) {
		fmt.Fprintf(out, "  %s · %s · %d fitted, %d to floor, %d discarded\n", label, moveText(b.Move), b.Placed, b.ToFloor, b.Discarded)
		if b.CompletedLine {
			fmt.Fprintf(out, "    Line %d would fill.\n", b.Move.Row)
		}
		if b.MarkerToFloor {
			fmt.Fprintln(out, "    The first-player marker would occupy a penalty slot, included in the floor total below.")
		} else if b.TookMarker {
			fmt.Fprintln(out, "    You would take the first-player marker with no extra penalty on the full floor.")
		}
		if b.RoundEnded {
			fmt.Fprintf(out, "    If played, your score would go from %d to %d (+%d wall, −%d floor, bonuses %s).\n",
				b.ScoreBefore, b.ScoreAfter, b.Awarded.Wall, b.Awarded.Penalty, bonusText(b.AwardedBonus))
		} else {
			fmt.Fprintf(out, "    Your score would stay at %d. If scored now, your board would earn %+d wall and lose %d floor points.\n",
				b.ScoreBefore, b.IfScoredNow.Wall, b.IfScoredNow.Penalty)
		}
		if reply != nil {
			fmt.Fprintf(out, "    Possible opponent reply · %s\n", moveText(reply.Move))
		}
	}
	if a.Prediction == nil {
		describe("Coach pick", a.Pick, a.ReplyToPick)
	} else if a.Prediction.Move == a.Pick.Move {
		describe("Your prediction matches the coach pick", a.Pick, a.ReplyToPick)
	} else {
		describe("Your prediction", *a.Prediction, a.ReplyToPrediction)
		describe("Coach pick", a.Pick, a.ReplyToPick)
	}
	for i, alt := range a.Alternatives {
		describe(fmt.Sprintf("Alternative %d", i+1), alt, nil)
	}
	if a.Prediction == nil {
		fmt.Fprintln(out, "Choose your own move with pick, then type commit to play it.")
	} else {
		fmt.Fprintln(out, "Your selection is still tentative. Type commit to play it, or pick again.")
	}
}
