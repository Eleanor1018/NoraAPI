//go:build unix

package textcli

import (
	"bufio"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// The command is constant. No shell expansion of user-controlled commands.
// Only one invocation can own the private response pipe. Others are denied.
const agyToolHooks = `{"guard":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","timeout":5,"command":"deny='{\"decision\":\"deny\",\"reason\":\"not a permitted client call\"}'; if (set -C; : > \"$HOME/.nora-busy\") 2>/dev/null; then IFS= read -r msg || :; printf '%s\\n' \"$msg\" > \"$HOME/.nora-hook\" && IFS= read -r answer < \"$HOME/.nora-answer\" && deny=\"$answer\"; fi; printf '%s\\n' \"$deny\""}]}]}}`

func hookPipe(home, name string) (*os.File, error) {
	path := filepath.Join(home, name)
	if err := syscall.Mkfifo(path, 0600); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0600)
}

func (m *agyMCP) startHook(home string) (func(), error) {
	hold, err := hookPipe(home, ".nora-hook")
	if err != nil {
		return nil, turn.ErrUnavailable
	}
	// Darwin does not poll named pipes. Keep a separate writer open
	// until the job exits so closing it also wakes an unused reader.
	in, err := os.Open(hold.Name())
	if err != nil {
		hold.Close()
		return nil, turn.ErrUnavailable
	}
	out, err := hookPipe(home, ".nora-answer")
	if err != nil {
		in.Close()
		hold.Close()
		return nil, turn.ErrUnavailable
	}
	// The hook uses only shell builtins. Release its exclusive marker
	// only when the client supplied a result for this exact call.
	m.releaseHook = func() error { return os.Remove(filepath.Join(home, ".nora-busy")) }
	done := make(chan struct{})
	go func() {
		defer close(done)
		scan := bufio.NewScanner(in)
		scan.Buffer(make([]byte, 8192), maxStreamFrame)
		for scan.Scan() {
			if !m.authorize(scan.Bytes()) {
				_, _ = out.WriteString("{\"decision\":\"deny\"}\n")
				return
			}
			if _, err := out.WriteString("{\"decision\":\"allow\"}\n"); err != nil {
				return
			}
		}
	}()
	return func() { hold.Close(); <-done; in.Close(); out.Close() }, nil
}
