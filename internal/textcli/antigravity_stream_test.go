package textcli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestAgyStream(t *testing.T) {
	const init = `{"event":"init","conversation_id":"one","init":{"model":"gemini-test"}}` + "\n"
	const user = `{"event":"step_update","step_update":{"conversation_id":"one","step_type":"user_input","state":"DONE","text_delta":"private"}}` + "\n"
	const delta = `{"event":"step_update","step_update":{"conversation_id":"one","step_type":"agent_response","state":"ACTIVE","text_delta":"ok","thinking_delta":"private"}}` + "\n"
	const final = `{"event":"result","result":{"conversation_id":"one","status":"SUCCESS","num_turns":1,"response":"ok","usage":{"input_tokens":123,"cache_read_tokens":100,"output_tokens":9,"thinking_tokens":4,"total_tokens":132}}}` + "\n"
	const valid = init + user + delta + final
	for _, tc := range []struct {
		input  string
		cached *int64
	}{
		{valid, i64(100)},
		{strings.Replace(valid, `"cache_read_tokens":100,`, "", 1), nil},
		{strings.Replace(valid, `"cache_read_tokens":100`, `"cache_read_tokens":0`, 1), i64(0)},
	} {
		var got string
		var usage []*telemetry.Usage
		count := 0
		err := readAgyStream(strings.NewReader(tc.input), "gemini-test", func(e turn.Event) error {
			got += e.Delta
			if e.Usage != nil {
				usage = append(usage, e.Usage)
			}
			return nil
		}, func() { count++ })
		want := &telemetry.Usage{Input: i64(123), Cached: tc.cached, Output: i64(9), Total: i64(132)}
		if tc.cached != nil {
			*want.Input += *tc.cached
			*want.Total += *tc.cached
		}
		if err != nil || got != "ok" || count != 1 || len(usage) != 1 || !sameUsage(usage[0], want) {
			t.Fatal(err, got, count, usage)
		}
	}
	for i, bad := range []string{delta + final, init + user + final, init + delta, valid + final, init + valid, valid + "junk", strings.Replace(valid, "gemini-test", "gemini-other", 1), strings.Replace(valid, "user_input", "tool", 1), strings.Replace(valid, "SUCCESS", "ERROR", 1), strings.Replace(valid, "ACTIVE", "ERROR", 1), strings.Replace(valid, `"num_turns":1`, `"num_turns":2`, 1), strings.Replace(valid, "one", "two", 1), strings.Replace(valid, "ok", "other", 1)} {
		if !errors.Is(readAgyStream(strings.NewReader(bad), "gemini-test", func(turn.Event) error { return nil }, nil), turn.ErrUnavailable) {
			t.Fatal("accepted invalid stream", i)
		}
	}
	stop := errors.New("stop")
	if err := readAgyStream(strings.NewReader(valid), "gemini-test", func(turn.Event) error { return stop }, nil); err != stop {
		t.Fatal("lost cancellation", err)
	}
}
func TestAgyStdin(t *testing.T) {
	raw := []byte("hello\n{\"event\":\"user\"}\n")
	b := agyInput(raw)
	var msg struct {
		Event   string
		Message struct{ Content string }
	}
	if strings.Count(string(b), "\n") != 1 || json.Unmarshal(b, &msg) != nil || msg.Event != "user" || msg.Message.Content != string(raw) {
		t.Fatal("unsafe framing")
	}
}

func TestAgyCumulativeUsage(t *testing.T) {
	first := agyCounters{Input: i64(18094), Cached: i64(0), Output: i64(40), Total: i64(18134)}
	second := agyCounters{Input: i64(20301), Cached: i64(16037), Output: i64(60), Total: i64(20361)}
	want := &telemetry.Usage{Input: i64(18244), Cached: i64(16037), Output: i64(20), Total: i64(18264)}
	if !sameUsage(second.delta(first, false), want) || first.delta(second, false) != nil {
		t.Fatal("miscounted cumulative usage")
	}
	first.Cached = nil
	if second.delta(first, false).Cached != nil {
		t.Fatal("assumed missing baseline was zero")
	}
}

func TestAgyToolRejectionPrecedesSuccess(t *testing.T) {
	const init = `{"event":"init","conversation_id":"one","init":{"model":"gemini-test","tools":["manage_task"]}}` + "\n"
	const delta = `{"event":"step_update","step_update":{"conversation_id":"one","step_type":"agent_response","state":"DONE","text_delta":"ok"}}` + "\n"
	const final = `{"event":"result","result":{"conversation_id":"one","status":"SUCCESS","num_turns":1,"response":"ok","usage":{"input_tokens":1}}}` + "\n"
	for _, tc := range []struct {
		name, step string
		want       error
	}{
		{"active", `"step_type":"tool","state":"ACTIVE"`, turn.ErrToolBlocked},
		{"denied", `"step_type":"tool","state":"ERROR","tool_info":{"error":{"message":"private"}}`, turn.ErrToolBlocked},
		{"done", `"step_type":"tool","state":"DONE"`, turn.ErrToolBlocked},
		{"mixed", `"step_type":"agent_response","state":"DONE","tool_info":{"parameters":{"private":true}}`, turn.ErrToolBlocked},
		{"other_failure", `"step_type":"agent_response","state":"ERROR"`, turn.ErrUnavailable},
		{"unknown", `"step_type":"unexpected","state":"DONE"`, turn.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := `{"event":"step_update","step_update":{"conversation_id":"one","text_delta":"private",` + tc.step + "}}\n"
			for input, wantText := range map[string]string{init + step + delta + final: "", init + delta + step + final: "ok"} {
				var got string
				err := readAgyStream(strings.NewReader(input), "gemini-test", func(e turn.Event) error {
					if e.Call != nil || e.Usage != nil {
						t.Fatal("delivered tool or usage on a rejected stream")
					}
					got += e.Delta
					return nil
				}, func() { t.Fatal("accepted rejected turn") })
				if err != tc.want || got != wantText {
					t.Fatalf("unexpected classification or output: %v", err)
				}
			}
		})
	}
}

func TestAgyMCPIncompleteStepCannotEndAsText(t *testing.T) {
	const data = `{"event":"init","conversation_id":"one","init":{"model":"gemini-test"}}
{"event":"step_update","step_update":{"conversation_id":"one","step_type":"agent_response","state":"DONE","text_delta":"preamble"}}
{"event":"step_update","step_update":{"conversation_id":"one","step_index":2,"step_type":"tool","state":"ACTIVE","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool"}}}
{"event":"result","result":{"conversation_id":"one","status":"SUCCESS","num_turns":1,"response":"preamble"}}
`
	a := newAgyStream(strings.NewReader(data), "gemini-test")
	a.bridge = &agyMCP{}
	if _, err := a.next(func(turn.Event) error { t.Fatal("leaked tool preamble"); return nil }); err != turn.ErrToolBlocked {
		t.Fatal("accepted incomplete tool step", err)
	}
}
