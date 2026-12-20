package codex

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Require a dedicated state directory. Do not open CLI credential files.
func lockHome() (*os.File, error) {
	path := os.Getenv("CODEX_HOME")
	if !filepath.IsAbs(path) {
		return nil, errors.New("CODEX_HOME must be an absolute dedicated directory")
	}
	dir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	home := os.Getenv("HOME")
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	desktop := filepath.Join(home, ".codex")
	if resolved, err := filepath.EvalSymlinks(desktop); err == nil {
		desktop = resolved
	}
	if dir == "/" || dir == home || dir == desktop || strings.HasPrefix(dir, desktop+"/") {
		return nil, errors.New("refusing personal CODEX_HOME")
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("CODEX_HOME must be a private directory (0700)")
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errors.New("CODEX_HOME is already in use or cannot be locked")
	}
	return f, nil
}

// npm launchers can spawn a second native process. Own and cancel the group.
func (r Runner) command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.Binary, args...)
	cmd.Dir = dir
	cmd.Env = append(cliEnv(), "HOME="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
