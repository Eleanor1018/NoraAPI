// Package textcli runs a single text-only turn in an isolated CLI process.
// Native client tools are supported by the direct Messages and Gemini routes.
package textcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type Runner struct{ Provider, Binary, Key string }

func (r Runner) Verify(ctx context.Context) error {
	if r.Key == "" {
		return errors.New("missing provider API key")
	}
	return r.session(ctx, "", nil, nil)
}

func (r Runner) Run(ctx context.Context, q turn.Request, emit turn.Emit) error {
	if emit == nil || q.Effort != "" {
		return turn.ErrInvalid
	}
	input, err := buildTranscript(q)
	if err != nil {
		return err
	}
	return r.session(ctx, q.Model, input, emit)
}

const settings = `{"telemetry":{"enabled":false},"privacy":{"usageStatisticsEnabled":false},"security":{"disableYoloMode":true,"auth":{"selectedType":"gemini-api-key"}},"general":{"enableAutoUpdate":false},"tools":{"core":[]},"hooksConfig":{"enabled":false},"skills":{"enabled":false},"admin":{"extensions":{"enabled":false},"mcp":{"enabled":false},"skills":{"enabled":false}},"advanced":{"ignoreLocalEnv":true}}`
const denyTools = `[[rule]]
toolName = "*"
decision = "deny"
priority = 999
`

func (r Runner) session(ctx context.Context, model string, input []byte, emit turn.Emit) error {
	if !validKey(r.Key) || r.Binary == "" || (!filepath.IsAbs(r.Binary) && r.Binary != r.Provider) {
		return turn.ErrUnavailable
	}
	home, err := os.MkdirTemp("", "nora-text-")
	if err != nil {
		return turn.ErrUnavailable
	}
	defer os.RemoveAll(home)
	dir := filepath.Join(home, "empty")
	if os.Mkdir(dir, 0700) != nil {
		return turn.ErrUnavailable
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + home, "LANG=en_US.UTF-8"}
	args := []string{"--model", model, "--output-format", "stream-json"}
	var auth string
	switch r.Provider {
	case "claude":
		auth = "ANTHROPIC_API_KEY=" + r.Key
		env = append(env, "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
		args = append(args, "-p", "--bare", "--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--permission-mode", "dontAsk", "--no-session-persistence", "--verbose", "--include-partial-messages")
	case "gemini":
		config := filepath.Join(home, ".gemini")
		policy := filepath.Join(home, "policy.toml")
		if os.Mkdir(config, 0700) != nil || os.WriteFile(filepath.Join(config, "settings.json"), []byte(settings), 0600) != nil || os.WriteFile(policy, []byte(denyTools), 0600) != nil {
			return turn.ErrUnavailable
		}
		auth = "GEMINI_API_KEY=" + r.Key
		env = append(env, "GEMINI_CLI_HOME="+home, "GEMINI_CLI_TRUST_WORKSPACE=true", "GOOGLE_GENAI_API_VERSION=v1beta")
		args = append(args, "--policy", policy, "-p", "Answer the last user message in the supplied JSON conversation. Do not use tools.")
	default:
		return turn.ErrInvalid
	}
	if emit == nil {
		args = []string{"--version"}
	} else {
		env = append(env, auth)
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(child, r.Binary, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, 2*time.Second
	isolate(cmd)
	if emit == nil {
		if cmd.Run() != nil {
			return errors.New("cannot run CLI --version")
		}
		return nil
	}
	// Start stdin with a JSON object and escape file reference syntax. No
	// untrusted content becomes an option, command line or shell expression.
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return turn.ErrUnavailable
	}
	// A CLI may leave stdout open after its terminal event. Bound the
	// shutdown phase independently of the generation deadline.
	var grace *time.Timer
	err = readEvents(out, r.Provider, emit, func() {
		grace = time.AfterFunc(2*time.Second, func() { cancel(); _ = out.Close() })
	})
	if err != nil {
		cancel()
	}
	wait := cmd.Wait()
	if grace != nil {
		grace.Stop()
	}
	cleanupGroup(cmd)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if wait != nil {
		return turn.ErrUnavailable
	}
	return nil
}

func readEvents(out io.Reader, provider string, emit turn.Emit, finished func()) error {
	limited := &io.LimitedReader{R: out, N: 32 << 20}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 32<<10), 4<<20)
	done, seen := false, false
	for scanner.Scan() {
		var msg struct {
			Type, Status, Role, Content string
			Delta                       bool
			Failed                      *bool `json:"is_error"`
			Event                       json.RawMessage
			Subtype                     string
		}
		if done || json.Unmarshal(scanner.Bytes(), &msg) != nil {
			return turn.ErrUnavailable
		}
		var delta string
		switch msg.Type {
		case "tool_use", "tool_result", "error":
			return turn.ErrUnavailable
		case "result":
			if (provider == "claude" && (msg.Failed == nil || *msg.Failed || msg.Subtype != "success")) || (provider == "gemini" && msg.Status != "success") {
				return turn.ErrUnavailable
			}
			done = true
			if finished != nil {
				finished()
			}
		case "stream_event":
			var event struct {
				Type  string
				Delta struct{ Type, Text string }
				Block struct{ Type string } `json:"content_block"`
			}
			if provider != "claude" || json.Unmarshal(msg.Event, &event) != nil || strings.HasSuffix(event.Block.Type, "tool_use") || event.Delta.Type == "input_json_delta" {
				return turn.ErrUnavailable
			}
			if event.Type == "content_block_delta" && event.Delta.Type == "text_delta" {
				delta = event.Delta.Text
			}
		case "message":
			if provider == "gemini" && msg.Role == "assistant" && msg.Delta {
				delta = msg.Content
			}
		}
		if delta != "" {
			if err := emit(turn.Event{Delta: delta}); err != nil {
				return err
			}
			seen = true
		}
	}
	if limited.N == 0 || scanner.Err() != nil || !done || !seen {
		return turn.ErrUnavailable
	}
	return nil
}
