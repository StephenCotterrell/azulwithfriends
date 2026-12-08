//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package coachchat

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func openBudgetFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func lockBudget(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrBudgetBusy
	}
	if err != nil {
		return fmt.Errorf("%w: could not acquire file lock", ErrBudgetUnavailable)
	}
	return nil
}
