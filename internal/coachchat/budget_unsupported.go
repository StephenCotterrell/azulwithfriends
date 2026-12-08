//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package coachchat

import "os"

// Guest games and deterministic coaching still build without file locks.
func openBudgetFile(string) (*os.File, error) { return nil, ErrBudgetUnavailable }
func lockBudget(*os.File) error               { return ErrBudgetUnavailable }
