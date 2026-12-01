package database

import (
	"testing"
	"time"
)

func TestClockCreditsSameSeatAfterScoring(t *testing.T) {
	started := time.Unix(1000, 0)
	clock := GameClock{RemainingMS: [2]int64{12_000, 18_000}}
	clock.startTurn(1, started)
	cutoff := started.Add(4 * time.Second)
	clock.creditDraft(1, cutoff, 5)

	// The first-player marker brings the same seat back after scoring.
	scored := cutoff.Add(2 * time.Second)
	clock.startTurn(1, scored)
	if clock.RemainingMS != [2]int64{13_000, 18_000} || clock.Deadline.Sub(scored) != 13*time.Second {
		t.Fatalf("clock after 4s of play, +5s and 2s of scoring: %+v", clock)
	}
}

func TestClockPreservesFinalFractionWithoutIncrement(t *testing.T) {
	deadline := time.Unix(1000, 0)
	clock := GameClock{RemainingMS: [2]int64{10, 20}, Deadline: &deadline}
	clock.creditDraft(2, deadline.Add(-time.Microsecond), 0)
	if clock.RemainingMS != [2]int64{10, 1} {
		t.Fatalf("balances after last-microsecond move: %v", clock.RemainingMS)
	}
}
