package coachchat

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// MaxBudgetRequests is a lifetime ceiling for one explicitly provisioned budget.
const MaxBudgetRequests = 10

const budgetHeader = "azul-coach-budget-v1\n"

var (
	ErrBudgetUnavailable = errors.New("coaching budget unavailable")
	ErrBudgetBusy        = errors.New("a coaching request is in progress")
	ErrBudgetExhausted   = errors.New("coaching budget exhausted")
)

// Budget uses one pre-created file on a persistent filesystem with shared flock
// and fsync semantics. Every replica and release must use the same file. The
// operator owns its lifecycle; nothing here creates, truncates or replaces it.
type Budget struct {
	path string
	info os.FileInfo
}

func NewBudget(path string) (*Budget, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%w: absolute file path required", ErrBudgetUnavailable)
	}
	f, info, err := openBudget(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := &Budget{path: path, info: info}
	// A second process can start while the first holds a reservation.
	if err := lockBudget(f); errors.Is(err, ErrBudgetBusy) {
		return b, nil
	} else if err != nil {
		return nil, err
	}
	if _, err := spentRequests(f); err != nil {
		return nil, err
	}
	return b, nil
}

func openBudget(path string) (*os.File, os.FileInfo, error) {
	// Do not follow a symlink, create a missing file or block on a FIFO.
	f, err := openBudgetFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: cannot open file", ErrBudgetUnavailable)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		f.Close()
		return nil, nil, fmt.Errorf("%w: expected a private regular file with mode 0600", ErrBudgetUnavailable)
	}
	return f, info, nil
}

func spentRequests(f *os.File) (int, error) {
	// R durably spends a request before dispatch. D records a known completion.
	// A final unmatched R means dispatch may have happened before a crash.
	const maxLength = len(budgetHeader) + 2*MaxBudgetRequests
	data, err := io.ReadAll(io.LimitReader(f, int64(maxLength+1)))
	records, validHeader := strings.CutPrefix(string(data), budgetHeader)
	if err != nil || !validHeader || len(data) > maxLength {
		return 0, fmt.Errorf("%w: invalid budget file", ErrBudgetUnavailable)
	}
	for len(records) >= 2 {
		if records[:2] != "RD" {
			return 0, fmt.Errorf("%w: invalid budget records", ErrBudgetUnavailable)
		}
		records = records[2:]
	}
	if records != "" {
		return 0, fmt.Errorf("%w: incomplete budget record", ErrBudgetUnavailable)
	}
	return (len(data) - len(budgetHeader)) / 2, nil
}

func appendBudgetRecord(f *os.File, record string) error {
	if _, err := f.WriteString(record); err != nil {
		return fmt.Errorf("%w: cannot write record", ErrBudgetUnavailable)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("%w: cannot persist record", ErrBudgetUnavailable)
	}
	return nil
}

// Reserve holds the exclusive file lock until Finish or Abandon. The caller
// can dispatch one request only after Reserve returns successfully.
func (b *Budget) Reserve() (*Reservation, error) {
	f, info, err := openBudget(b.path)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, b.info) {
		f.Close()
		return nil, fmt.Errorf("%w: budget file changed", ErrBudgetUnavailable)
	}
	if err := lockBudget(f); err != nil {
		f.Close()
		return nil, err
	}
	spent, err := spentRequests(f)
	if err == nil && spent >= MaxBudgetRequests {
		err = ErrBudgetExhausted
	}
	if err == nil {
		err = appendBudgetRecord(f, "R")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return &Reservation{f: f}, nil
}

type Reservation struct {
	f    *os.File
	once sync.Once
	err  error
}

// Finish releases the lock after a definitive response. The credit stays spent.
func (r *Reservation) Finish() error { return r.release(true) }

// Abandon releases the OS lock but leaves the budget blocked until an operator
// reconciles the uncertain provider outcome. A process crash has the same effect.
func (r *Reservation) Abandon() error { return r.release(false) }

func (r *Reservation) release(finished bool) error {
	r.once.Do(func() {
		if finished {
			r.err = appendBudgetRecord(r.f, "D")
		}
		if err := r.f.Close(); err != nil && r.err == nil {
			r.err = fmt.Errorf("%w: could not close file", ErrBudgetUnavailable)
		}
	})
	return r.err
}
