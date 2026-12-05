// Command coach plays Classic solo offline or reviews a saved public draft.
package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

//go:embed testdata/round-end.json
var example []byte

const usage = `Usage: go run ./cmd/coach [play | decision.json | -]

Run "play" for a local Classic game against Beginner with optional coaching.

With no argument, review a saved round-ending draft. Pass a JSON file or
pipe one to "-" to review your own decision. The file contains "table"
(the public position just before the draft) and "actual" (source, color, row).
`

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "coach:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, out io.Writer) error {
	var input io.Reader = bytes.NewReader(example)
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "play":
		state := game.New()
		return playGame(&state, stdin, out)
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		_, err := io.WriteString(out, usage)
		return err
	case len(args) == 1 && args[0] == "-":
		input = stdin
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		file, err := os.Open(args[0])
		if err != nil {
			return err
		}
		defer file.Close()
		input = file
	default:
		return fmt.Errorf("expected a decision file or - for stdin\n%s", usage)
	}
	table, move, err := readDecision(input)
	if err != nil {
		return err
	}
	review, err := game.AnalyzeClassicDraft(table, move)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, report(review))
	return err
}

func report(review game.DraftAnalysis) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Classic solo · Round %d · Your score before the draft: %d\n", review.Round, review.Actual.ScoreBefore)
	out.WriteString("Horizon: one human draft, including any round scoring and final bonuses it triggers.\n")
	if !review.Actual.RoundEnded {
		out.WriteString("Tiles remain after this draft. Later choices can change the round score.\n")
	}
	out.WriteString("Wall and floor totals cover your whole board, including tiles already there.\n")
	writeBranch(&out, "Played", review.Actual)
	for i, alternative := range review.Alternatives {
		writeBranch(&out, fmt.Sprintf("Alternative %d", i+1), alternative)
		fmt.Fprintf(&out, "  Score difference from played at this horizon: %+d.", alternative.ScoreAfter-review.Actual.ScoreAfter)
		if !alternative.RoundEnded {
			projected := alternative.IfScoredNow.Wall - alternative.IfScoredNow.Penalty
			played := review.Actual.IfScoredNow.Wall - review.Actual.IfScoredNow.Penalty
			fmt.Fprintf(&out, " If both boards were scored now, the difference would be %+d.", projected-played)
		} else if alternative.Awarded.Wall == review.Actual.Awarded.Wall && alternative.Awarded.Penalty != review.Actual.Awarded.Penalty {
			fmt.Fprintf(&out, " Same wall points. The floor costs %d instead of %d.", alternative.Awarded.Penalty, review.Actual.Awarded.Penalty)
		}
		out.WriteByte('\n')
	}
	switch len(review.Alternatives) {
	case 0:
		out.WriteString("\nYour draft was the only legal move.\n")
	case 1:
		out.WriteString("\nThis position had one legal alternative.\n")
	default:
		out.WriteString("\nAlternatives are ranked by your score if the round closed now, including bonuses actually awarded at game end. Ties favor less spill, then more tiles fitted, then engine order.\n")
	}
	return out.String()
}

func writeBranch(out *strings.Builder, label string, b game.DraftBranch) {
	source, destination := "center", "floor"
	if b.Move.Source != 0 {
		source = fmt.Sprintf("factory %d", b.Move.Source)
	}
	if b.Move.Row != 0 {
		destination = fmt.Sprintf("line %d", b.Move.Row)
	}
	fmt.Fprintf(out, "\n%s — %d %s from %s → %s\n", label, b.Taken, b.Move.Color, source, destination)
	fmt.Fprintf(out, "  Tiles fitted: %d. Colored tiles added to the floor: %d.", b.Placed, b.ToFloor)
	if b.CompletedLine {
		fmt.Fprintf(out, " Line %d fills.", b.Move.Row)
	}
	if b.Discarded > 0 {
		fmt.Fprintf(out, " The full floor sends %d directly to discard.", b.Discarded)
	}
	if b.MarkerToFloor {
		out.WriteString(" The first-player marker takes another floor slot.")
	} else if b.TookMarker {
		out.WriteString(" You take the first-player marker with the floor already full.")
	}
	if b.TookMarker && !b.GameEnded {
		out.WriteString(" You open the next round if the game continues.")
	}
	out.WriteByte('\n')
	if b.RoundEnded {
		fmt.Fprintf(out, "  Round scoring: wall +%d, floor deduction %d (net %+d).\n", b.Awarded.Wall, b.Awarded.Penalty, b.Awarded.Wall-b.Awarded.Penalty)
	} else {
		fmt.Fprintf(out, "  Round points awarded now: 0. If scored now: wall +%d, floor deduction %d (net %+d).\n", b.IfScoredNow.Wall, b.IfScoredNow.Penalty, b.IfScoredNow.Wall-b.IfScoredNow.Penalty)
	}
	if b.GameEnded {
		fmt.Fprintf(out, "  Final bonuses awarded: %s.\n", bonusText(b.AwardedBonus))
	} else {
		fmt.Fprintf(out, "  Projected end bonuses on the wall if scored now: %s (unawarded).\n", bonusText(b.BonusOnProjectedWall))
	}
	fmt.Fprintf(out, "  Score at horizon: %d → %d (%+d).\n", b.ScoreBefore, b.ScoreAfter, b.ScoreAfter-b.ScoreBefore)
}

func bonusText(b game.Bonus) string {
	if b == (game.Bonus{}) {
		return "0"
	}
	return fmt.Sprintf("+%d (rows +%d, columns +%d, colors +%d)", b.Rows+b.Columns+b.Colors, b.Rows, b.Columns, b.Colors)
}
