//go:build unix

package clihome

import (
	"errors"
	"os"

	"syscall"
)

func lockDirectory(dir string) (*os.File, error) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("CLI profile must be a private directory (0700)")
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errors.New("CLI profile is already in use or cannot be locked")
	}
	return f, nil
}
