package codex

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	desktop := filepath.Join(home, ".codex")
	if resolved, err := filepath.EvalSymlinks(desktop); err == nil {
		desktop = resolved
	}
	rel, err := filepath.Rel(desktop, dir)
	if filepath.Dir(dir) == dir || strings.EqualFold(dir, home) || (err == nil && filepath.IsLocal(rel)) {
		return nil, errors.New("refusing personal CODEX_HOME")
	}
	return lockDirectory(dir)
}
