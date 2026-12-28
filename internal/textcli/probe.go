package textcli

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"runtime"
	"time"
)

func (r Runner) command(ctx context.Context, dir string, env, args []string) *exec.Cmd {
	var cmd *exec.Cmd
	if r.Provider == "antigravity" && runtime.GOOS == "darwin" {
		cmd = r.agyMacCommand(ctx, dir, args)
	} else {
		cmd = exec.CommandContext(ctx, r.Binary, args...)
	}
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, 2*time.Second
	isolate(cmd)
	return cmd
}

// Abort an oversized local status response. Never return command arguments,
// output or process errors through the worker transport.
type probeBuffer struct{ data bytes.Buffer }

func (b *probeBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 1<<20 {
		return 0, io.ErrShortBuffer
	}
	return b.data.Write(p)
}

func (r Runner) output(ctx context.Context, dir string, env, args []string) ([]byte, []byte, int, error) {
	cmd := r.command(ctx, dir, env, args)
	var stdout, stderr probeBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		return nil, nil, -1, err
	}
	err := cmd.Wait()
	cleanupGroup(cmd)
	return stdout.data.Bytes(), stderr.data.Bytes(), cmd.ProcessState.ExitCode(), err
}
