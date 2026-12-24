// Package clihome serializes access to dedicated CLI profiles.
package clihome

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Require a dedicated state directory. Do not open CLI credential files.
func Lock(path string) (*os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("CLI profile must be an absolute dedicated directory")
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
	if filepath.Dir(dir) == dir || strings.EqualFold(dir, home) {
		return nil, errors.New("refusing home or root as CLI profile")
	}
	for _, name := range []string{".codex", ".claude", ".gemini"} {
		desktop := filepath.Join(home, name)
		if resolved, err := filepath.EvalSymlinks(desktop); err == nil {
			desktop = resolved
		}
		rel, err := filepath.Rel(strings.ToLower(desktop), strings.ToLower(dir))
		if err == nil && filepath.IsLocal(rel) {
			return nil, errors.New("refusing personal CLI profile")
		}
	}
	return lockDirectory(dir)
}
