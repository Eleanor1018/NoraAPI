package textcli

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestTextTranscript(t *testing.T) {
	q := turn.Request{Model: "m", Instructions: "Answer briefly.", Input: []json.RawMessage{
		json.RawMessage(`{"role":"user","content":"@secrets /command"}`),
		json.RawMessage(`{"role":"assistant","content":[{"type":"output_text","text":"ok"}]}`),
	}}
	raw, err := buildTranscript(q)
	if err != nil || !json.Valid(raw) || strings.Contains(string(raw), "@") || !strings.Contains(string(raw), `\u0040secrets`) {
		t.Fatal("failed to isolate file mention")
	}
	for _, item := range []string{`{"type":"function_call"}`, `{"role":"user","content":[{"type":"input_image"}]}`, `{"role":"tool","content":"x"}`} {
		q.Input = []json.RawMessage{json.RawMessage(item)}
		if _, err = buildTranscript(q); !errors.Is(err, turn.ErrInvalid) {
			t.Error("allowed non-text content", item)
		}
	}
	q.Tools = []json.RawMessage{json.RawMessage(`{}`)}
	if _, err = buildTranscript(q); !errors.Is(err, turn.ErrInvalid) {
		t.Fatal("tools accepted")
	}
}

func TestBoundedStreams(t *testing.T) {
	const text = `{"type":"message","role":"assistant","delta":true,"content":"a"}` + "\n"
	const done = `{"type":"result","status":"success"}` + "\n"
	const event = `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"b"}}}` + "\n"
	const success = `{"type":"result","subtype":"success","is_error":false,"result":"b"}` + "\n"
	for _, v := range []struct {
		vendor, body, want string
		ok                 bool
	}{
		{"gemini", text + done, "a", true},
		{"gemini", text, "a", false},
		{"gemini", text + done + done, "a", false},
		{"gemini", `{"type":"tool_use"}` + "\n" + text + done, "", false},
		{"claude", `{"type":"system","event":"ui.render"}` + "\n" + event + success, "b", true},
		{"claude", event + `{"type":"result","is_error":true}`, "b", false},
		{"claude", event + `{"type":"result"}`, "b", false},
		{"claude", `{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use"}}}` + "\n" + event + success, "", false},
		{"claude", event + strings.Repeat("x", 5<<20), "b", false},
	} {
		var got string
		err := readEvents(strings.NewReader(v.body), v.vendor, func(e turn.Event) error {
			if e.Usage != nil {
				t.Errorf("%s: unexpected usage event %+v", v.vendor, e.Usage)
			}
			got += e.Delta
			return nil
		}, nil)
		if (err == nil) != v.ok || v.want != got {
			t.Errorf("%s: %q, err=%v", v.vendor, got, err)
		}
	}
	stop := errors.New("client disconnected")
	if err := readEvents(strings.NewReader(text+done), "gemini", func(turn.Event) error { return stop }, nil); err != stop {
		t.Error("lost cancellation")
	}
}

func i64(v int64) *int64 { return &v }

func sameInt64(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameUsage(a, b *telemetry.Usage) bool {
	if a == nil || b == nil {
		return a == b
	}
	return sameInt64(a.Input, b.Input) && sameInt64(a.Output, b.Output) &&
		sameInt64(a.Total, b.Total) && sameInt64(a.Cached, b.Cached)
}

func TestStreamUsage(t *testing.T) {
	const (
		geminiText  = `{"type":"message","role":"assistant","delta":true,"content":"a"}` + "\n"
		claudeEvent = `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"b"}}}` + "\n"
	)
	for _, tc := range []struct {
		name   string
		vendor string
		body   string
		text   string
		ok     bool
		usage  *telemetry.Usage
	}{
		{
			name:   "claude_full_normalized_with_cache",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{"input_tokens":12,"output_tokens":34,"cache_read_input_tokens":500,"cache_creation_input_tokens":100,"service_tier":"standard"}}` + "\n",
			text:   "b",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(612), Output: i64(34), Total: i64(646), Cached: i64(500)},
		},
		{
			name:   "claude_zero_uncached_input_with_cache",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{"input_tokens":0,"output_tokens":7,"cache_read_input_tokens":200,"cache_creation_input_tokens":0}}` + "\n",
			text:   "b",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(200), Output: i64(7), Total: i64(207), Cached: i64(200)},
		},
		{
			name:   "claude_omitted_cache_keys_stay_nil",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{"input_tokens":15,"output_tokens":5}}` + "\n",
			text:   "b",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(15), Output: i64(5), Total: i64(20)},
		},
		{
			name:   "claude_explicit_zero_cache_read",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{"input_tokens":15,"output_tokens":5,"cache_read_input_tokens":0}}` + "\n",
			text:   "b",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(15), Output: i64(5), Total: i64(20), Cached: i64(0)},
		},
		{
			name:   "claude_failed_result_retains_partial_usage",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"error_during_execution","is_error":true,"usage":{"input_tokens":15,"cache_read_input_tokens":50}}` + "\n",
			text:   "b",
			ok:     false,
			usage:  &telemetry.Usage{Input: i64(65), Cached: i64(50)},
		},
		{
			name:   "claude_empty_usage_emits_none",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{}}` + "\n",
			text:   "b",
			ok:     true,
		},
		{
			name:   "claude_negative_fields_dropped",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{"input_tokens":15,"output_tokens":-3,"cache_read_input_tokens":-10,"cache_creation_input_tokens":5}}` + "\n",
			text:   "b",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(20)},
		},
		{
			name:   "claude_negative_input_keeps_output_and_cached",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{"input_tokens":-1,"output_tokens":7,"cache_read_input_tokens":20}}` + "\n",
			text:   "b",
			ok:     true,
			usage:  &telemetry.Usage{Output: i64(7), Cached: i64(20)},
		},
		{
			name:   "claude_cache_overflow_drops_input_and_total",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{"input_tokens":9223372036854775807,"output_tokens":5,"cache_read_input_tokens":1,"cache_creation_input_tokens":0}}` + "\n",
			text:   "b",
			ok:     true,
			usage:  &telemetry.Usage{Output: i64(5), Cached: i64(1)},
		},
		{
			name:   "claude_total_overflow_keeps_input_and_output",
			vendor: "claude",
			body:   claudeEvent + `{"type":"result","subtype":"success","is_error":false,"result":"b","usage":{"input_tokens":9223372036854775807,"output_tokens":1,"cache_read_input_tokens":0}}` + "\n",
			text:   "b",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(math.MaxInt64), Output: i64(1), Cached: i64(0)},
		},
		{
			name:   "gemini_full_stats",
			vendor: "gemini",
			body:   geminiText + `{"type":"result","status":"success","stats":{"total_tokens":150,"input_tokens":100,"output_tokens":50,"cached":40,"input":60,"duration_ms":812,"tool_calls":0}}` + "\n",
			text:   "a",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(100), Output: i64(50), Total: i64(150), Cached: i64(40)},
		},
		{
			name:   "gemini_preserve_vendor_total_and_zero_cached",
			vendor: "gemini",
			body:   geminiText + `{"type":"result","status":"success","stats":{"total_tokens":210,"input_tokens":100,"output_tokens":50,"cached":0,"input":100}}` + "\n",
			text:   "a",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(100), Output: i64(50), Total: i64(210), Cached: i64(0)},
		},
		{
			name:   "gemini_missing_total_not_derived",
			vendor: "gemini",
			body:   geminiText + `{"type":"result","status":"success","stats":{"input_tokens":100,"output_tokens":50}}` + "\n",
			text:   "a",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(100), Output: i64(50)},
		},
		{
			name:   "gemini_negative_fields_dropped",
			vendor: "gemini",
			body:   geminiText + `{"type":"result","status":"success","stats":{"input_tokens":100,"output_tokens":-1,"total_tokens":-2,"cached":-3}}` + "\n",
			text:   "a",
			ok:     true,
			usage:  &telemetry.Usage{Input: i64(100)},
		},
		{
			name:   "gemini_failed_result_retains_partial_stats",
			vendor: "gemini",
			body:   geminiText + `{"type":"result","status":"error","stats":{"input_tokens":80}}` + "\n",
			text:   "a",
			ok:     false,
			usage:  &telemetry.Usage{Input: i64(80)},
		},
		{
			name:   "gemini_non_token_stats_emits_none",
			vendor: "gemini",
			body:   geminiText + `{"type":"result","status":"success","stats":{"duration_ms":100,"tool_calls":0}}` + "\n",
			text:   "a",
			ok:     true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotText string
			var usages []*telemetry.Usage
			err := readEvents(strings.NewReader(tc.body), tc.vendor, func(e turn.Event) error {
				if e.Usage != nil {
					if e.Delta != "" || e.Call != nil || e.KeepAlive {
						t.Fatalf("usage must be emitted separately: %+v", e)
					}
					usages = append(usages, e.Usage)
				}
				gotText += e.Delta
				return nil
			}, nil)
			if (err == nil) != tc.ok || gotText != tc.text {
				t.Fatalf("got text=%q err=%v, want text=%q ok=%v", gotText, err, tc.text, tc.ok)
			}
			if tc.usage == nil {
				if len(usages) != 0 {
					t.Fatalf("expected no usage events, got %d", len(usages))
				}
				return
			}
			if len(usages) != 1 || !sameUsage(usages[0], tc.usage) {
				t.Fatalf("got usages=%+v, want %+v", usages, tc.usage)
			}
		})
	}

	stop := errors.New("canceled")
	body := geminiText + `{"type":"result","status":"success","stats":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}` + "\n"
	err := readEvents(strings.NewReader(body), "gemini", func(e turn.Event) error {
		if e.Usage != nil {
			return stop
		}
		return nil
	}, nil)
	if err != stop {
		t.Fatalf("lost cancellation on usage event: got %v", err)
	}
}

func TestGeminiWarningsAndLocalFailureStats(t *testing.T) {
	const text = `{"type":"message","role":"assistant","delta":true,"content":"a"}` + "\n"
	const result = `{"type":"result","status":"success","stats":{"input_tokens":2,"total_tokens":5}}`
	for _, severity := range []string{"warning", "error"} {
		body := `{"type":"error","severity":"` + severity + `"}` + "\n" + text + result
		var usage *telemetry.Usage
		err := readEvents(strings.NewReader(body), "gemini", func(e turn.Event) error {
			if e.Usage != nil {
				usage = e.Usage
			}
			return nil
		}, nil)
		if (err == nil) != (severity == "warning") || usage == nil || usage.Total == nil || *usage.Total != 5 {
			t.Fatalf("%s %v %+v", severity, err, usage)
		}
	}
	if parseGeminiUsage([]byte(`{"models":{},"total_tokens":0,"input_tokens":0,"output_tokens":0}`)) != nil {
		t.Fatal("placeholder counted as a report")
	}
	if parseGeminiUsage([]byte(`{"models":{"m":{}},"total_tokens":0}`)) == nil {
		t.Fatal("real zero lost")
	}
}

func TestSubscriptionErrorPreservesUsage(t *testing.T) {
	line := `{"type":"result","status":"error","error":{"type":"TerminalQuotaError"},"stats":{"input_tokens":7,"output_tokens":1,"total_tokens":8}}`
	total := int64(-1)
	err := readStream(strings.NewReader(line), "gemini", func(e turn.Event) error {
		if e.Usage != nil && e.Usage.Total != nil {
			total = *e.Usage.Total
		}
		return nil
	}, func(line []byte) error { return geminiSignal(line, nil) }, nil)
	if err != turn.ErrQuota || total != 8 {
		t.Fatal(err, total)
	}
}

func TestInterceptBeforeTextSuccess(t *testing.T) {
	for _, tc := range []struct{ provider, line string }{
		{"gemini", `{"type":"tool_result","content":{"text":"hidden"}}`},
		{"gemini", `{"type":"result","status":"success","stats":{"tool_calls":1}}`},
		{"claude", `{"type":"stream_event","event":{"type":"message_delta","delta":{"stop_reason":"tool_use"}}}`},
		{"claude", `{"type":"stream_event","event":{"type":"message_start","message":{"content":[{"type":"tool_use"}]}}}`},
		{"claude", `{"type":"stream_event","parent_tool_use_id":"private"}`},
		{"claude", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"private"}]}}`},
	} {
		err := readEvents(strings.NewReader(tc.line+"\n"), tc.provider, func(turn.Event) error { t.Fatal("unexpected output"); return nil }, nil)
		if !errors.Is(err, turn.ErrToolBlocked) {
			t.Errorf("%s: %v", tc.line, err)
		}
	}
}
