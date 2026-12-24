package codex

import (
	"context"

	"os/exec"
	"path/filepath"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/clijob"
)

func (r Runner) command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "codex.exe", args...)
	clijob.Supervise(cmd)
	cmd.Dir = dir
	cmd.Env = append(cliEnv(), "HOME="+dir, "USERPROFILE="+dir, "TEMP="+dir, "TMP="+dir,
		"APPDATA="+filepath.Join(dir, "Roaming"), "LOCALAPPDATA="+filepath.Join(dir, "Local"))
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
