package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestStream(t *testing.T) {
	const delta = `{"method":"item/agentMessage/delta","params":{"threadId":"t","delta":"hi"}}` + "\n"
	for _, tc := range []struct {
		last string
		want error
	}{
		{`{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"completed"}}}`, nil},
		{`{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"failed","error":{"codexErrorInfo":"usageLimitExceeded"}}}}`, turn.ErrQuota},
		{`{"method":"turn/completed","params":{"threadId":"other","turn":{"status":"completed"}}}`, turn.ErrUnavailable},
		{`{"method":"item/commandExecution/requestApproval","id":1}`, turn.ErrUnavailable},
		{"", turn.ErrUnavailable},
	} {
		var out string
		s := newRPC(new(bytes.Buffer), strings.NewReader(delta+tc.last))
		err := s.stream("t", "", nil, func(e turn.Event) error {
			if e.Usage != nil {
				t.Fatalf("unexpected usage event: %+v", e.Usage)
			}
			out += e.Delta
			return nil
		})
		if err != tc.want || out != "hi" {
			t.Fatalf("%q => %s %v", tc.last, out, err)
		}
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
		delta = `{"method":"item/agentMessage/delta","params":{"threadId":"t","delta":"hi"}}` + "\n"
		done  = `{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"completed"}}}` + "\n"
		quota = `{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"failed","error":{"codexErrorInfo":"usageLimitExceeded"}}}}` + "\n"
	)
	for _, tc := range []struct {
		name string
		body string
		want error
		us   []*telemetry.Usage
	}{
		{
			name: "last_breakdown_with_total_ignored",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","turnId":"u1","tokenUsage":{"total":{"inputTokens":999,"outputTokens":888,"totalTokens":1887,"cachedInputTokens":777},"last":{"inputTokens":120,"outputTokens":45,"totalTokens":165,"cachedInputTokens":80,"reasoningOutputTokens":10},"modelContextWindow":258400}}}` + "\n" +
				done,
			us: []*telemetry.Usage{{Input: i64(120), Output: i64(45), Total: i64(165), Cached: i64(80)}},
		},
		{
			name: "multiple_snapshots",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":10,"outputTokens":5,"totalTokens":15,"cachedInputTokens":0}}}}` + "\n" +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":10,"outputTokens":20,"totalTokens":30,"cachedInputTokens":0}}}}` + "\n" +
				done,
			us: []*telemetry.Usage{
				{Input: i64(10), Output: i64(5), Total: i64(15), Cached: i64(0)},
				{Input: i64(10), Output: i64(20), Total: i64(30), Cached: i64(0)},
			},
		},
		{
			name: "derive_missing_total_preserve_zero_cached",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":100,"outputTokens":25,"cachedInputTokens":0}}}}` + "\n" +
				done,
			us: []*telemetry.Usage{{Input: i64(100), Output: i64(25), Total: i64(125), Cached: i64(0)}},
		},
		{
			name: "preserve_vendor_total_and_nil_cached",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":100,"outputTokens":25,"totalTokens":180}}}}` + "\n" +
				done,
			us: []*telemetry.Usage{{Input: i64(100), Output: i64(25), Total: i64(180)}},
		},
		{
			name: "partial_usage_no_derived_total",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":50}}}}` + "\n" +
				done,
			us: []*telemetry.Usage{{Input: i64(50)}},
		},
		{
			name: "ignore_empty_missing_last_and_negative",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{}}}}` + "\n" +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"total":{"inputTokens":99}}}}` + "\n" +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":-1}}}}` + "\n" +
				done,
		},
		{
			name: "drop_negative_and_overflow_derived_total",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":9223372036854775807,"outputTokens":1,"cachedInputTokens":-5}}}}` + "\n" +
				done,
			us: []*telemetry.Usage{{Input: i64(math.MaxInt64), Output: i64(1)}},
		},
		{
			name: "ignore_other_thread_usage",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"other","tokenUsage":{"last":{"inputTokens":10,"outputTokens":5,"totalTokens":15}}}}` + "\n" +
				done,
		},
		{
			name: "reject_server_request_id_on_usage",
			body: delta +
				`{"method":"thread/tokenUsage/updated","id":9,"params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":10}}}}` + "\n" +
				done,
			want: turn.ErrUnavailable,
		},
		{
			name: "preserve_usage_before_quota_failure",
			body: delta +
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":10,"outputTokens":5,"totalTokens":15}}}}` + "\n" +
				quota,
			want: turn.ErrQuota,
			us:   []*telemetry.Usage{{Input: i64(10), Output: i64(5), Total: i64(15)}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out string
			var got []*telemetry.Usage
			s := newRPC(new(bytes.Buffer), strings.NewReader(tc.body))
			err := s.stream("t", "", nil, func(e turn.Event) error {
				if e.Usage != nil {
					if e.Delta != "" || e.Call != nil || e.KeepAlive {
						t.Fatalf("usage must be emitted separately: %+v", e)
					}
					got = append(got, e.Usage)
				}
				out += e.Delta
				return nil
			})
			if err != tc.want || out != "hi" {
				t.Fatalf("got out=%q err=%v, want hi %v", out, err, tc.want)
			}
			if len(got) != len(tc.us) {
				t.Fatalf("got %d usage events, want %d", len(got), len(tc.us))
			}
			for i := range got {
				if !sameUsage(got[i], tc.us[i]) {
					t.Fatalf("usage[%d]=%+v, want %+v", i, got[i], tc.us[i])
				}
			}
		})
	}

	t.Run("usage_before_tool_call", func(t *testing.T) {
		c, _, err := prepare(turn.Request{
			Model: "m",
			Input: []json.RawMessage{json.RawMessage(`{"role":"user","content":"hi"}`)},
			Tools: []json.RawMessage{json.RawMessage(`{"type":"function","name":"read_file","description":"read"}`)},
		})
		if err != nil {
			t.Fatal(err)
		}
		var outBuf bytes.Buffer
		body := delta +
			`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":80,"outputTokens":12,"totalTokens":92,"cachedInputTokens":30}}}}` + "\n" +
			`{"method":"item/tool/call","id":7,"params":{"threadId":"t","turnId":"turn_1","callId":"call_1","tool":"nora_0","arguments":{"path":"README.md"}}}` + "\n"
		var out string
		var gotUsage *telemetry.Usage
		var gotCall *turn.Call
		s := newRPC(&outBuf, strings.NewReader(body))
		if err := s.stream("t", "", c, func(e turn.Event) error {
			if e.Usage != nil {
				if e.Delta != "" || e.Call != nil || e.KeepAlive {
					t.Fatalf("usage must be emitted separately: %+v", e)
				}
				gotUsage = e.Usage
			}
			if e.Call != nil {
				gotCall = e.Call
			}
			out += e.Delta
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		wantUsage := &telemetry.Usage{Input: i64(80), Output: i64(12), Total: i64(92), Cached: i64(30)}
		if out != "hi" || !sameUsage(gotUsage, wantUsage) {
			t.Fatalf("out=%q usage=%+v", out, gotUsage)
		}
		if gotCall == nil || gotCall.ID != "call_1" || gotCall.Name != "read_file" || gotCall.Arguments != `{"path":"README.md"}` {
			t.Fatalf("unexpected call: %+v", gotCall)
		}
		if !strings.Contains(outBuf.String(), `"turn/interrupt"`) {
			t.Fatalf("missing turn/interrupt: %s", outBuf.String())
		}
	})

	t.Run("cancel_on_usage_emit", func(t *testing.T) {
		stop := errors.New("canceled")
		body := delta +
			`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"last":{"inputTokens":10,"outputTokens":5,"totalTokens":15}}}}` + "\n" +
			done
		s := newRPC(new(bytes.Buffer), strings.NewReader(body))
		err := s.stream("t", "", nil, func(e turn.Event) error {
			if e.Usage != nil {
				return stop
			}
			return nil
		})
		if err != stop {
			t.Fatalf("got %v, want %v", err, stop)
		}
	})
}

func TestExclusiveHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	if _, err := lockHome(); err == nil {
		t.Fatal("inherited desktop home")
	}
	if runtime.GOOS == "windows" {
		return
	} // TestPrivateWindowsHome creates an explicit ACL.
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", dir)
	f, err := lockHome()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := lockHome(); err == nil {
		t.Fatal("duplicate state ownership")
	}
}

func TestNoModelFallbackBeforeHistory(t *testing.T) {
	for _, resolved := range []string{"", "different"} {
		var calls bytes.Buffer
		r := newRPC(&calls, strings.NewReader(`{"id":1,"result":{"thread":{"id":"t"},"model":"`+resolved+`"}}`))
		err := r.runTurn(turn.Request{Model: "requested"}, &catalog{}, []json.RawMessage{json.RawMessage(`"local-history"`)}, nil)
		if !errors.Is(err, turn.ErrUnavailable) {
			t.Fatalf("model %q: %v", resolved, err)
		}
		var first struct {
			Method string
			Params struct {
				Model                      string
				AllowProviderModelFallback *bool
			}
		}
		if json.Unmarshal(calls.Bytes(), &first) != nil || first.Method != "thread/start" ||
			first.Params.Model != "requested" || first.Params.AllowProviderModelFallback == nil || *first.Params.AllowProviderModelFallback {
			t.Fatal("expected a single thread/start with model fallback disabled")
		}
	}
}
