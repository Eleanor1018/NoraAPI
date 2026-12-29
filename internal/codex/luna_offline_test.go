package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func offlineLunaRunner(t *testing.T, handler http.Handler) Runner {
	t.Helper()
	if runtime.GOOS != "darwin" || os.Getenv("NORA_OFFLINE_TEST") != "1" {
		t.Skip("opt in with NORA_OFFLINE_TEST=1 on macOS")
	}
	path, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "CODEX_HOME", "TMPDIR"} {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(k, dir)
	}
	bin := filepath.Join(t.TempDir(), "codex")
	script := fmt.Sprintf("#!/bin/sh\nexec /usr/bin/sandbox-exec -p '(version 1)(allow default)(deny network*)(allow network-outbound (remote tcp \"localhost:*\"))' %q \"$@\"\n", path)
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	upstream := httptest.NewServer(handler)
	t.Cleanup(upstream.Close)
	runner := Runner{Binary: bin, offlineArgs: []string{
		"-c", `model_provider="fixture"`, "-c", `model_providers.fixture.name="Offline"`, "-c", `model_providers.fixture.env_key="OPENAI_API_KEY"`,
		"-c", `model_providers.fixture.wire_api="responses"`, "-c", `model_providers.fixture.base_url="` + upstream.URL + `/v1"`,
	}}.WithReuse()
	t.Cleanup(runner.Close)
	return runner
}

// Verify the real app-server treats both names as unanswered remote calls.
// A built-in handler, an extra upstream request, or a silent fallback fails.
func TestOfflineLunaDynamicTools(t *testing.T) {

	for _, tc := range []struct{ name, alias, args, want string }{
		{"exec", "nora_0", `{"input":"sample"}`, "sample"},
		{"wait", "nora_1", `{"id":"local"}`, `{"id":"local"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			runner := offlineLunaRunner(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q struct {
					Input []struct {
						Type  string
						Tools []tool
					}
				}
				if requests.Add(1) != 1 || r.URL.Path != "/v1/responses" || json.NewDecoder(r.Body).Decode(&q) != nil ||
					len(q.Input) == 0 || q.Input[0].Type != "additional_tools" || len(q.Input[0].Tools) != 1 || q.Input[0].Tools[0].Name != "functions" {
					t.Error("unexpected upstream request")
					w.WriteHeader(400)
					return
				}
				var names []string
				for _, raw := range q.Input[0].Tools[0].Tools {
					var f tool
					if json.Unmarshal(raw, &f) != nil || f.Type != "function" {
						t.Error("non-function tool exposed")
					}
					names = append(names, f.Name)
				}
				if strings.Join(names, ",") != "nora_0,nora_1,nora_2" {
					t.Errorf("unexpected tools: %q", names)
				}
				item := object{"type": "function_call", "namespace": "functions", "name": tc.alias, "id": "fc_x", "call_id": "call_test", "arguments": tc.args}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, e := range []object{
					{"type": "response.created", "response": object{"id": "resp_x", "status": "in_progress"}},
					{"type": "response.output_item.added", "output_index": 0, "item": item},
					{"type": "response.output_item.done", "output_index": 0, "item": item},
					{"type": "response.completed", "response": object{"id": "resp_x", "status": "completed", "output": []object{item}}},
				} {
					b, _ := json.Marshal(e)
					fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e["type"], b)
				}
			}))
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			q := turn.Request{Model: "gpt-5.6-luna", Scope: strings.Repeat("f", 64), Input: []json.RawMessage{
				json.RawMessage(`{"type":"additional_tools","tools":[` + lunaNamespace + `]}`), turn.TextMessage("user", "offline test")}}
			info := new(telemetry.RunnerPath)
			var calls []turn.Call
			err := runner.Run(turn.WithPath(ctx, info), q, func(e turn.Event) error {
				if e.Call != nil {
					calls = append(calls, *e.Call)
				}
				return nil
			})
			want := turn.Call{Namespace: "functions", Name: tc.name, Custom: tc.name == "exec", ID: "call_test", Arguments: tc.want}
			if err != nil || info.Decision != "tool_wait" || len(calls) != 1 || calls[0] != want {
				t.Fatalf("dynamic callback: err=%v decision=%q calls=%+v", err, info.Decision, calls)
			}
		})
	}
}

// The client sends its complete history every time. The CLI must receive
// one reply per pending tool and only the new user message after the answer.
func TestOfflineLunaToolChain(t *testing.T) {
	var n atomic.Int32
	fake := responses.New(func(ctx context.Context, _ string, q turn.Request, emit turn.Emit) error {
		switch n.Add(1) {
		case 1:
			return emit(turn.Event{Call: &turn.Call{Namespace: "functions", Name: "nora_0", ID: "call_exec", Arguments: `{"input":"SAMPLE_EXEC"}`}})
		case 2:
			return emit(turn.Event{Call: &turn.Call{Namespace: "functions", Name: "nora_1", ID: "call_wait", Arguments: `{"id":"SAMPLE_WAIT"}`}})
		case 3:
			return emit(turn.Event{Delta: "CHAIN_ANSWER"})
		case 4:
			return emit(turn.Event{Delta: "FOLLOWUP_ANSWER"})
		}
		return turn.ErrInvalid
	})
	type request struct {
		Key   string          `json:"prompt_cache_key"`
		Input json.RawMessage `json:"input"`
	}
	requests := make(chan request, 4)
	runner := offlineLunaRunner(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var wire request
		if err != nil || json.Unmarshal(body, &wire) != nil || n.Load() >= 4 {
			t.Error("unexpected upstream request")
			w.WriteHeader(400)
			return
		}
		requests <- wire
		r.Body = io.NopCloser(bytes.NewReader(body))
		fake.ServeHTTP(w, r)
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	q := turn.Request{Model: "gpt-5.6-luna", Scope: strings.Repeat("d", 64), Input: []json.RawMessage{
		json.RawMessage(`{"type":"additional_tools","tools":[` + lunaNamespace + `]}`), turn.TextMessage("user", "CHAIN_USER")}}
	var key string
	for i, tc := range []struct {
		mode, decision, text string
		call                 *turn.Call
		next                 []json.RawMessage
	}{
		{"new", "tool_wait", "", &turn.Call{Namespace: "functions", Name: "exec", Custom: true, ID: "call_exec", Arguments: "SAMPLE_EXEC"}, []json.RawMessage{
			json.RawMessage(`{"type":"custom_tool_call","namespace":"functions","name":"exec","call_id":"call_exec","input":"SAMPLE_EXEC"}`),
			json.RawMessage(`{"type":"custom_tool_call_output","call_id":"call_exec","output":[{"type":"input_text","text":"FIRST_PART"},{"type":"input_text","text":"SECOND_PART"}]}`),
		}},
		{"tool", "tool_wait", "", &turn.Call{Namespace: "functions", Name: "wait", ID: "call_wait", Arguments: `{"id":"SAMPLE_WAIT"}`}, []json.RawMessage{
			json.RawMessage(`{"type":"function_call","namespace":"functions","name":"wait","call_id":"call_wait","arguments":"{\"id\":\"SAMPLE_WAIT\"}"}`),
			json.RawMessage(`{"type":"function_call_output","call_id":"call_wait","output":"WAIT_RESULT"}`),
		}},
		{"tool", "text", "CHAIN_ANSWER", nil, []json.RawMessage{turn.TextMessage("assistant", "CHAIN_ANSWER"), turn.TextMessage("user", "FOLLOWUP_USER")}},
		{"continue", "text", "FOLLOWUP_ANSWER", nil, nil},
	} {
		info := new(telemetry.RunnerPath)
		var calls []turn.Call
		var text strings.Builder
		err := runner.Run(turn.WithPath(ctx, info), q, func(e turn.Event) error {
			text.WriteString(e.Delta)
			if e.Call != nil {
				calls = append(calls, *e.Call)
			}
			return nil
		})
		if err != nil || info.Mode != tc.mode || info.Decision != tc.decision || text.String() != tc.text || n.Load() != int32(i+1) {
			t.Fatalf("step %d: %v path=%+v text=%q requests=%d", i, err, info, text.String(), n.Load())
		}
		if (tc.call == nil && len(calls) > 0) || (tc.call != nil && (len(calls) != 1 || calls[0] != *tc.call)) {
			t.Fatalf("step %d: calls=%+v", i, calls)
		}
		wire := <-requests
		if i == 0 {
			key = wire.Key
		}
		if key == "" || wire.Key != key {
			t.Fatalf("step %d: changed or missing cache key", i)
		}
		input := string(wire.Input)
		last := -1
		for first, markers := range [][]string{
			{"CHAIN_USER"}, {"SAMPLE_EXEC", "FIRST_PART", "SECOND_PART"},
			{"SAMPLE_WAIT", "WAIT_RESULT"}, {"CHAIN_ANSWER", "FOLLOWUP_USER"},
		} {
			for _, marker := range markers {
				pos := strings.Index(input, marker)
				if first > i {
					if pos >= 0 {
						t.Fatalf("step %d: unexpected %s", i, marker)
					}
					continue
				}
				if pos <= last || strings.Count(input, marker) != 1 {
					t.Fatalf("step %d: missing, reordered or duplicated %s", i, marker)
				}
				last = pos
			}
		}
		q.Input = append(q.Input, tc.next...)
	}
}
