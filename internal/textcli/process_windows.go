package textcli

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Eleanor1018/NoraAPI/internal/clijob"
)

func isolate(cmd *exec.Cmd) {
	home := filepath.Dir(cmd.Dir)
	cmd.Env = append(cmd.Env, "USERPROFILE="+home, "TEMP="+home, "TMP="+home, "APPDATA="+filepath.Join(home, "Roaming"), "LOCALAPPDATA="+filepath.Join(home, "Local"))
	for _, k := range []string{"SystemRoot", "ComSpec", "PATHEXT"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	clijob.Supervise(cmd)
}

// The nested Job was closed by the supervisor on exit.
func cleanupGroup(*exec.Cmd) {}
