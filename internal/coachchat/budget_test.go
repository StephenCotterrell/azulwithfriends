//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package coachchat

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func newTestBudget(t *testing.T) (string, *Budget) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "requests")
	if err := os.WriteFile(path, []byte(budgetHeader), 0600); err != nil {
		t.Fatal(err)
	}
	budget, err := NewBudget(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, budget
}

func TestBudgetConcurrentReservationsAndLifetimeCap(t *testing.T) {
	path, budget := newTestBudget(t)
	second, err := NewBudget(path)
	if err != nil {
		t.Fatal(err)
	}
	for range MaxBudgetRequests {
		type attempt struct {
			r   *Reservation
			err error
		}
		const parallel = 8
		start, results := make(chan struct{}), make(chan attempt, parallel)
		for i := range parallel {
			app := []*Budget{budget, second}[i%2]
			go func() {
				<-start
				r, err := app.Reserve()
				results <- attempt{r, err}
			}()
		}
		close(start)
		var winner *Reservation
		for range parallel {
			result := <-results
			switch {
			case result.err == nil && winner == nil:
				winner = result.r
			case !errors.Is(result.err, ErrBudgetBusy):
				t.Fatalf("unexpected additional reservation: %+v", result)
			}
		}
		if winner == nil {
			t.Fatal("no request acquired reservation")
		}
		if err := winner.Finish(); err != nil {
			t.Fatal(err)
		}
		if err := winner.Finish(); err != nil {
			t.Fatalf("repeated Finish: %v", err)
		}
	}
	restarted, err := NewBudget(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Reserve(); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("after restart: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != budgetHeader+strings.Repeat("RD", MaxBudgetRequests) {
		t.Fatalf("budget = %q, %v", got, err)
	}
}

func TestBudgetUncertainOutcomeBlocksFutureRequests(t *testing.T) {
	path, budget := newTestBudget(t)
	r, err := budget.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Abandon(); err != nil {
		t.Fatal(err)
	}
	// A deferred Finish cannot overwrite a deliberate Abandon.
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := budget.Reserve(); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("after ambiguous outcome: %v", err)
	}
	if _, err := NewBudget(path); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("after restart: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != budgetHeader+"R" {
		t.Fatalf("budget = %q, %v", got, err)
	}
}

func TestBudgetCompletionWriteFailureStaysBlocked(t *testing.T) {
	path, budget := newTestBudget(t)
	r, err := budget.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	// Force the completion append to fail after the reservation is durable.
	if err := r.f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("failed completion: %v", err)
	}
	if _, err := NewBudget(path); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("restart after failed completion: %v", err)
	}
}

func TestBudgetCrashWhileProviderMayBeRunning(t *testing.T) {
	const childPath = "AZUL_TEST_CRASH_BUDGET"
	if path := os.Getenv(childPath); path != "" {
		b, err := NewBudget(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := b.Reserve()
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println("reserved")
		io.Copy(io.Discard, os.Stdin)
		// Parent kills this process while it holds the reservation.
		r.Finish()
		return
	}
	path, budget := newTestBudget(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestBudgetCrashWhileProviderMayBeRunning$")
	cmd.Env = []string{childPath + "=" + path}
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	})
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "reserved\n" {
		t.Fatalf("child reservation: %q, %v", line, err)
	}
	restarted, err := NewBudget(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []*Budget{budget, restarted} {
		if _, err := owner.Reserve(); !errors.Is(err, ErrBudgetBusy) {
			t.Fatalf("second process should be busy: %v", err)
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("child exited cleanly despite kill")
	}
	if _, err := budget.Reserve(); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("reservation after process death: %v", err)
	}
	if _, err := NewBudget(path); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("restart after process death: %v", err)
	}
}

func TestBudgetRejectsMalformedOrMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests")
	for _, body := range []string{
		"", "wrong version\n", budgetHeader + "DR", budgetHeader + "RR", budgetHeader + "X",
		budgetHeader + strings.Repeat("RD", MaxBudgetRequests+1),
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewBudget(path); !errors.Is(err, ErrBudgetUnavailable) {
			t.Fatalf("accepted invalid file %q: %v", body, err)
		}
	}
	missing := path + ".missing"
	for _, invalid := range []string{"", "relative", missing, filepath.Dir(path)} {
		if _, err := NewBudget(invalid); !errors.Is(err, ErrBudgetUnavailable) {
			t.Fatalf("accepted path %q: %v", invalid, err)
		}
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("budget created missing file: %v", err)
	}
}

func TestBudgetRejectsUnsafeOrReplacedFile(t *testing.T) {
	path, budget := newTestBudget(t)
	link := path + ".link"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := NewBudget(link); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("accepted symlink: %v", err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := budget.Reserve(); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("accepted open permissions: %v", err)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(budgetHeader), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := budget.Reserve(); !errors.Is(err, ErrBudgetUnavailable) {
		t.Fatalf("accepted replacement file: %v", err)
	}
}
