package textcli

import "os/exec"

// cmd/runner already owns the process tree via a Windows Job.
func isolate(cmd *exec.Cmd) {
	cmd.Env = append(cmd.Env, "USERPROFILE="+cmd.Dir, "TEMP="+cmd.Dir, "TMP="+cmd.Dir)
}
