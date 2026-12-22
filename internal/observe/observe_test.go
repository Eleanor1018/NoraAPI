package observe_test

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/observe"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

var safeReasonRE = regexp.MustCompile(`^[a-z0-9_]+$`)

func i64(v int64) *int64 { return &v }

func assertPtr(t *testing.T, name string, got, want *int64) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Fatalf("%s = %d, want nil", name, *got)
		}
		return
	}
	if got == nil {
		t.Fatalf("%s = nil, want %d", name, *want)
	}
	if *got != *want {
		t.Fatalf("%s = %d, want %d", name, *got, *want)
	}
}

func assertUsage(t *testing.T, got telemetry.Usage, in, out, total, cached *int64) {
	t.Helper()
	assertPtr(t, "Input", got.Input, in)
	assertPtr(t, "Output", got.Output, out)
	assertPtr(t, "Total", got.Total, total)
	assertPtr(t, "Cached", got.Cached, cached)
}

func assertSafeReason(t *testing.T, res observe.Result, forbidden ...string) {
	t.Helper()
	if !safeReasonRE.MatchString(res.Reason) {
		t.Fatalf("reason %q is not a safe lowercase code", res.Reason)
	}
	for _, s := range forbidden {
		if strings.Contains(res.Reason, s) || strings.Contains(res.Outcome, s) {
			t.Fatalf("result (%q, %q) leaked payload string %q", res.Outcome, res.Reason, s)
		}
	}
}

func feedSplit(obs *observe.Observer, stream string, size int) {
	b := []byte(stream)
	for i := 0; i < len(b); i += size {
		end := i + size
		if end > len(b) {
			end = len(b)
		}
		obs.Feed(b[i:end])
	}
}

func TestResponsesSSE(t *testing.T) {
	prefix := strings.Join([]string{
		": keep-alive",
		"",
		"event: response.created",
		`data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
		"",
		"event: response.in_progress",
		`data: {"type":"response.in_progress","response":{"id":"resp_1","status":"in_progress"}}`,
		"",
		"event: response.output_item.added",
		`data: {"type":"response.output_item.added","item":{"type":"message","role":"assistant","content":[]}}`,
		"",
		"event: response.content_part.added",
		`data: {"type":"response.content_part.added","part":{"type":"output_text","text":""}}`,
		"",
		"event: response.output_text.delta",
		`data: {"type":"response.output_text.delta","delta":""}`,
		"",
		"",
	}, "\r\n")

	delta := "event: response.output_text.delta\r\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello\"}\r\n\r\n"

	t.Run("completed with usage and HasContent gating", func(t *testing.T) {
		obs := observe.New("responses")
		feedSplit(obs, prefix, 5)
		if obs.HasContent() {
			t.Fatalf("HasContent should be false before real text/tool delta")
		}
		feedSplit(obs, delta, 3)
		if !obs.HasContent() {
			t.Fatalf("HasContent should be true after text delta")
		}
		completed := "event: response.completed\r\n" +
			"data: {\"type\":\"response.completed\",\r\n" +
			"data: \"response\":{\"status\":\"completed\",\"error\":null,\"usage\":{\"input_tokens\":100,\"output_tokens\":25,\"total_tokens\":125,\"input_tokens_details\":{\"cached_tokens\":40}}}}\r\n\r\n"
		feedSplit(obs, completed, 4)

		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want %q", res.Outcome, telemetry.Completed)
		}
		assertSafeReason(t, res)
		assertUsage(t, res.Usage, i64(100), i64(25), i64(125), i64(40))
	})

	t.Run("missing terminal at EOF is incomplete", func(t *testing.T) {
		obs := observe.New("responses")
		obs.Feed([]byte(prefix + delta))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete {
			t.Fatalf("outcome = %q, want %q", res.Outcome, telemetry.Incomplete)
		}
		assertSafeReason(t, res)
	})

	t.Run("DONE ignored without response.completed", func(t *testing.T) {
		obs := observe.New("responses")
		obs.Feed([]byte(prefix + delta + "data: [DONE]\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete {
			t.Fatalf("outcome = %q, want %q", res.Outcome, telemetry.Incomplete)
		}
		assertSafeReason(t, res)
	})

	t.Run("response.failed preserves partial usage and wins over completed", func(t *testing.T) {
		obs := observe.New("responses")
		obs.Feed([]byte(delta))
		obs.Feed([]byte("event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":\"server_error\",\"message\":\"SECRET_UPSTREAM_MSG\"},\"usage\":{\"input_tokens\":12,\"output_tokens\":3}}}\n\n"))
		obs.Feed([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want %q", res.Outcome, telemetry.Failed)
		}
		assertSafeReason(t, res, "SECRET_UPSTREAM_MSG")
		assertUsage(t, res.Usage, i64(12), i64(3), nil, nil)
	})

	t.Run("stream error after completed wins", func(t *testing.T) {
		obs := observe.New("responses")
		obs.Feed([]byte("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"))
		obs.Feed([]byte("event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"LATE_BOOM\"}}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want %q", res.Outcome, telemetry.Failed)
		}
		assertSafeReason(t, res, "LATE_BOOM")
	})

	t.Run("response.incomplete and response.cancelled", func(t *testing.T) {
		obs := observe.New("responses")
		obs.Feed([]byte("data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"}}}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete || res.Reason != "max_output_tokens" {
			t.Fatalf("got (%q, %q), want incomplete/max_output_tokens", res.Outcome, res.Reason)
		}

		obs2 := observe.New("responses")
		obs2.Feed([]byte("data: {\"type\":\"response.cancelled\",\"response\":{\"status\":\"cancelled\"}}\n\n"))
		res2 := obs2.Result()
		if res2.Outcome != telemetry.Cancelled {
			t.Fatalf("outcome = %q, want %q", res2.Outcome, telemetry.Cancelled)
		}
		assertSafeReason(t, res2)
	})

	t.Run("tool call item triggers HasContent", func(t *testing.T) {
		obs := observe.New("responses")
		obs.Feed([]byte("data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"read_file\",\"arguments\":\"\"}}\n\n"))
		if !obs.HasContent() {
			t.Fatalf("expected HasContent true on function_call item")
		}
	})
}

func TestResponsesJSON(t *testing.T) {
	t.Run("standard completed JSON with zero cached and missing total", func(t *testing.T) {
		obs := observe.New("responses")
		obs.JSON([]byte(`{"status":"completed","error":null,"output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":10,"output_tokens":0,"input_tokens_details":{"cached_tokens":0}}}`))
		if !obs.HasContent() {
			t.Fatalf("expected HasContent true")
		}
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		assertUsage(t, res.Usage, i64(10), i64(0), nil, i64(0))
	})

	t.Run("JSON 200 without explicit status permitted", func(t *testing.T) {
		obs := observe.New("responses")
		obs.JSON([]byte(`{"id":"resp_1","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}]}`))
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		assertSafeReason(t, res)
	})

	t.Run("JSON 200 explicit error fails", func(t *testing.T) {
		obs := observe.New("responses")
		obs.JSON([]byte(`{"status":"completed","error":{"code":"bad","message":"SENSITIVE_ERR"}}`))
		res := obs.Result()
		if res.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want failed", res.Outcome)
		}
		assertSafeReason(t, res, "SENSITIVE_ERR")
	})

	t.Run("invalid and empty JSON bodies", func(t *testing.T) {
		for _, body := range []string{"", "   ", "[]", "{truncated"} {
			obs := observe.New("responses")
			obs.JSON([]byte(body))
			res := obs.Result()
			if res.Outcome != telemetry.Incomplete {
				t.Fatalf("body=%q: outcome=%q, want incomplete", body, res.Outcome)
			}
			assertSafeReason(t, res)
		}
	})
}

func TestChatCompletionsSSEAndJSON(t *testing.T) {
	t.Run("requires DONE even after finish_reason stop", func(t *testing.T) {
		obs := observe.New("chat_completions")
		obs.Feed([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n"))
		if obs.HasContent() {
			t.Fatalf("role-only empty delta must not set HasContent")
		}
		obs.Feed([]byte("data: {\"choices\":[{\"delta\":{\"content\":\" \"}}]}\n\n"))
		if !obs.HasContent() {
			t.Fatalf("space token must set HasContent")
		}
		obs.Feed([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete {
			t.Fatalf("outcome = %q, want incomplete without [DONE]", res.Outcome)
		}
		assertSafeReason(t, res)
	})

	t.Run("completed with DONE and cumulative usage replace", func(t *testing.T) {
		obs := observe.New("chat_completions")
		stream := strings.Join([]string{
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read","arguments":""}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":4,"total_tokens":24,"prompt_tokens_details":{"cached_tokens":8}}}`,
			"",
			`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":null}`,
			"",
			`data: {"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":9,"total_tokens":29,"prompt_tokens_details":{"cached_tokens":8}}}`,
			"",
			`data: [DONE]`,
			"",
			"",
		}, "\n")
		feedSplit(obs, stream, 11)
		if !obs.HasContent() {
			t.Fatalf("tool_calls delta should set HasContent")
		}
		res := obs.Result()
		if res.Outcome != telemetry.Completed || res.Reason != "tool_calls" {
			t.Fatalf("got (%q, %q), want completed/tool_calls", res.Outcome, res.Reason)
		}
		assertUsage(t, res.Usage, i64(20), i64(9), i64(29), i64(8))
	})

	t.Run("length and content_filter with DONE are incomplete", func(t *testing.T) {
		for _, tc := range []struct {
			finish string
			reason string
		}{
			{"length", "length"},
			{"content_filter", "content_filter"},
		} {
			obs := observe.New("chat_completions")
			obs.Feed([]byte(`data: {"choices":[{"delta":{"content":"x"},"finish_reason":"` + tc.finish + `"}]}` + "\n\ndata: [DONE]\n\n"))
			res := obs.Result()
			if res.Outcome != telemetry.Incomplete || res.Reason != tc.reason {
				t.Fatalf("finish=%s: got (%q, %q), want incomplete/%s", tc.finish, res.Outcome, res.Reason, tc.reason)
			}
		}
	})

	t.Run("error wins over DONE", func(t *testing.T) {
		obs := observe.New("chat_completions")
		obs.Feed([]byte(`data: {"error":{"message":"RATE_LIMIT_SECRET"}}` + "\n\ndata: [DONE]\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want failed", res.Outcome)
		}
		assertSafeReason(t, res, "RATE_LIMIT_SECRET")
	})

	t.Run("JSON without finish_reason permitted except error", func(t *testing.T) {
		obs := observe.New("chat_completions")
		obs.JSON([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`))
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		if !obs.HasContent() {
			t.Fatalf("expected HasContent true")
		}
		assertUsage(t, res.Usage, i64(5), i64(2), nil, nil)

		obsErr := observe.New("chat_completions")
		obsErr.JSON([]byte(`{"error":{"type":"invalid_request_error","message":"BAD_KEY"}}`))
		resErr := obsErr.Result()
		if resErr.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want failed", resErr.Outcome)
		}
		assertSafeReason(t, resErr, "BAD_KEY")
	})
}

func TestAnthropicSSEAndJSON(t *testing.T) {
	t.Run("message_start + message_delta cumulative + message_stop", func(t *testing.T) {
		obs := observe.New("anthropic")
		meta := strings.Join([]string{
			"event: message_start",
			`data: {"type":"message_start","message":{"id":"msg_1","type":"message","content":[],"usage":{"input_tokens":10,"cache_creation_input_tokens":20,"cache_read_input_tokens":30,"output_tokens":1}}}`,
			"",
			"event: ping",
			`data: {"type":"ping"}`,
			"",
			"event: content_block_start",
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			"",
			"",
		}, "\n")
		obs.Feed([]byte(meta))
		if obs.HasContent() {
			t.Fatalf("metadata/ping/empty block must not set HasContent")
		}

		body := strings.Join([]string{
			"event: content_block_delta",
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}`,
			"",
			"event: message_delta",
			`data: {"type":"message_delta","delta":{"stop_reason":null},"usage":{"output_tokens":12}}`,
			"",
			"event: message_delta",
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":45}}`,
			"",
			"event: message_stop",
			`data: {"type":"message_stop"}`,
			"",
			"",
		}, "\n")
		feedSplit(obs, body, 7)

		if !obs.HasContent() {
			t.Fatalf("expected HasContent true after text_delta")
		}
		res := obs.Result()
		if res.Outcome != telemetry.Completed || res.Reason != "end_turn" {
			t.Fatalf("got (%q, %q), want completed/end_turn", res.Outcome, res.Reason)
		}
		assertUsage(t, res.Usage, i64(60), i64(45), nil, i64(30))
	})

	t.Run("cumulative input update in message_delta replaces without double counting", func(t *testing.T) {
		obs := observe.New("anthropic")
		stream := strings.Join([]string{
			`data: {"type":"message_start","message":{"usage":{"input_tokens":10,"cache_creation_input_tokens":5,"cache_read_input_tokens":100,"output_tokens":1}}}`,
			"",
			`data: {"type":"content_block_start","content_block":{"type":"tool_use","id":"tu_1","name":"read"}}`,
			"",
			`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"input_tokens":15,"cache_creation_input_tokens":5,"cache_read_input_tokens":100,"output_tokens":20}}`,
			"",
			`data: {"type":"message_stop"}`,
			"",
			"",
		}, "\n")
		obs.Feed([]byte(stream))
		if !obs.HasContent() {
			t.Fatalf("tool_use block should set HasContent")
		}
		res := obs.Result()
		if res.Outcome != telemetry.Completed || res.Reason != "tool_use" {
			t.Fatalf("got (%q, %q), want completed/tool_use", res.Outcome, res.Reason)
		}
		assertUsage(t, res.Usage, i64(120), i64(20), nil, i64(100))
	})

	t.Run("missing message_stop is incomplete and keeps partial usage", func(t *testing.T) {
		obs := observe.New("anthropic")
		obs.Feed([]byte("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":5,\"cache_read_input_tokens\":10,\"output_tokens\":1}}}\n\n"))
		obs.Feed([]byte("data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":9}}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete {
			t.Fatalf("outcome = %q, want incomplete without message_stop", res.Outcome)
		}
		assertUsage(t, res.Usage, i64(15), i64(9), nil, i64(10))
	})

	t.Run("max_tokens and error precedence", func(t *testing.T) {
		obsMax := observe.New("anthropic")
		obsMax.Feed([]byte("data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":100}}\n\ndata: {\"type\":\"message_stop\"}\n\n"))
		resMax := obsMax.Result()
		if resMax.Outcome != telemetry.Incomplete || resMax.Reason != "max_tokens" {
			t.Fatalf("got (%q, %q), want incomplete/max_tokens", resMax.Outcome, resMax.Reason)
		}

		obsErr := observe.New("anthropic")
		obsErr.Feed([]byte("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":8,\"output_tokens\":0}}}\n\n"))
		obsErr.Feed([]byte("event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"CLAUDE_SECRET\"}}\n\n"))
		obsErr.Feed([]byte("data: {\"type\":\"message_stop\"}\n\n"))
		resErr := obsErr.Result()
		if resErr.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want failed", resErr.Outcome)
		}
		assertSafeReason(t, resErr, "CLAUDE_SECRET", "overloaded_error")
		assertUsage(t, resErr.Usage, i64(8), i64(0), nil, nil)
	})

	t.Run("JSON usage normalization and implicit completed", func(t *testing.T) {
		obs := observe.New("anthropic")
		obs.JSON([]byte(`{"id":"msg_1","type":"message","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":7,"cache_creation_input_tokens":3,"cache_read_input_tokens":10,"output_tokens":4}}`))
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		assertUsage(t, res.Usage, i64(20), i64(4), nil, i64(10))

		obsErr := observe.New("anthropic")
		obsErr.JSON([]byte(`{"type":"error","error":{"type":"api_error","message":"INTERNAL_DETAILS"}}`))
		resErr := obsErr.Result()
		if resErr.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want failed", resErr.Outcome)
		}
		assertSafeReason(t, resErr, "INTERNAL_DETAILS")
	})
}

func TestGeminiSSEAndJSON(t *testing.T) {
	t.Run("SSE finishReason STOP with trailing usageMetadata snapshot", func(t *testing.T) {
		obs := observe.New("gemini")
		obs.Feed([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"\"}]}}],\"usageMetadata\":{\"promptTokenCount\":15,\"candidatesTokenCount\":0,\"totalTokenCount\":15}}\n\n"))
		if obs.HasContent() {
			t.Fatalf("empty text part must not set HasContent")
		}
		obs.Feed([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"read\",\"args\":{}}}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":15,\"candidatesTokenCount\":6,\"totalTokenCount\":21}}\n\n"))
		if !obs.HasContent() {
			t.Fatalf("functionCall part should set HasContent")
		}
		obs.Feed([]byte("data: {\"usageMetadata\":{\"promptTokenCount\":15,\"candidatesTokenCount\":8,\"totalTokenCount\":23,\"cachedContentTokenCount\":5}}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Completed || res.Reason != "stop" {
			t.Fatalf("got (%q, %q), want completed/stop", res.Outcome, res.Reason)
		}
		assertUsage(t, res.Usage, i64(15), i64(8), i64(23), i64(5))
	})

	t.Run("SSE missing finishReason or UNSPECIFIED is incomplete", func(t *testing.T) {
		obs := observe.New("gemini")
		obs.Feed([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"partial\"}]},\"finishReason\":\"FINISH_REASON_UNSPECIFIED\"}]}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete {
			t.Fatalf("outcome = %q, want incomplete", res.Outcome)
		}
		assertSafeReason(t, res)
	})

	t.Run("SSE MAX_TOKENS, SAFETY, prompt block, and tool failure", func(t *testing.T) {
		cases := []struct {
			payload string
			outcome string
			reason  string
		}{
			{`{"candidates":[{"finishReason":"MAX_TOKENS"}]}`, telemetry.Incomplete, "max_tokens"},
			{`{"candidates":[{"finishReason":"SAFETY"}]}`, telemetry.Incomplete, "safety"},
			{`{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`, telemetry.Incomplete, "prompt_blocked"},
			{`{"candidates":[{"finishReason":"MALFORMED_FUNCTION_CALL"}]}`, telemetry.Failed, "malformed_function_call"},
		}
		for _, tc := range cases {
			obs := observe.New("gemini")
			obs.Feed([]byte("data: " + tc.payload + "\n\n"))
			res := obs.Result()
			if res.Outcome != tc.outcome || res.Reason != tc.reason {
				t.Fatalf("payload=%s: got (%q, %q), want (%q, %q)", tc.payload, res.Outcome, res.Reason, tc.outcome, tc.reason)
			}
			assertSafeReason(t, res)
		}
	})

	t.Run("SSE error wins over STOP", func(t *testing.T) {
		obs := observe.New("gemini")
		obs.Feed([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]}\n\n"))
		obs.Feed([]byte("data: {\"error\":{\"code\":500,\"message\":\"GEMINI_INTERNAL_SECRET\"}}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want failed", res.Outcome)
		}
		assertSafeReason(t, res, "GEMINI_INTERNAL_SECRET")
	})

	t.Run("JSON without finishReason permitted except block or error", func(t *testing.T) {
		obs := observe.New("gemini")
		obs.JSON([]byte(`{"candidates":[{"content":{"parts":[{"text":"hi"}]}}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":2}}`))
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		assertUsage(t, res.Usage, i64(4), i64(2), nil, nil)

		obsBlock := observe.New("gemini")
		obsBlock.JSON([]byte(`{"promptFeedback":{"blockReason":"SAFETY"}}`))
		if resBlock := obsBlock.Result(); resBlock.Outcome != telemetry.Incomplete || resBlock.Reason != "prompt_blocked" {
			t.Fatalf("got (%q, %q), want incomplete/prompt_blocked", resBlock.Outcome, resBlock.Reason)
		}

		obsErr := observe.New("gemini")
		obsErr.JSON([]byte(`{"error":{"code":429,"message":"QUOTA_SECRET"}}`))
		resErr := obsErr.Result()
		if resErr.Outcome != telemetry.Failed {
			t.Fatalf("outcome = %q, want failed", resErr.Outcome)
		}
		assertSafeReason(t, resErr, "QUOTA_SECRET")
	})
}

func TestUsageEdgeCasesAndSafety(t *testing.T) {
	t.Run("negative and overflowing values ignored without breaking parse", func(t *testing.T) {
		obs := observe.New("responses")
		obs.JSON([]byte(`{"status":"completed","usage":{"input_tokens":-10,"output_tokens":9223372036854775808,"total_tokens":0,"input_tokens_details":{"cached_tokens":5}}}`))
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		assertUsage(t, res.Usage, nil, nil, i64(0), i64(5))
	})

	t.Run("Claude sum avoids int64 overflow and negative component corruption", func(t *testing.T) {
		obs := observe.New("anthropic")
		obs.JSON([]byte(fmt.Sprintf(`{"type":"message","stop_reason":"end_turn","usage":{"input_tokens":%d,"cache_read_input_tokens":1,"output_tokens":2}}`, math.MaxInt64)))
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		assertUsage(t, res.Usage, nil, i64(2), nil, i64(1))

		obsNeg := observe.New("anthropic")
		obsNeg.JSON([]byte(`{"type":"message","stop_reason":"end_turn","usage":{"input_tokens":-5,"cache_read_input_tokens":10,"output_tokens":2}}`))
		resNeg := obsNeg.Result()
		assertUsage(t, resNeg.Usage, nil, i64(2), nil, i64(10))
	})

	t.Run("Result usage pointers are isolated copies", func(t *testing.T) {
		obs := observe.New("chat_completions")
		obs.JSON([]byte(`{"choices":[{"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":22,"total_tokens":33}}`))
		r1 := obs.Result()
		*r1.Usage.Input = 99999
		r2 := obs.Result()
		assertUsage(t, r2.Usage, i64(11), i64(22), i64(33), nil)
	})

	t.Run("arbitrary payload strings never leak into Result", func(t *testing.T) {
		cases := []struct {
			proto string
			body  string
			token string
		}{
			{"responses", `{"status":"SECRET_STATUS_1"}`, "SECRET_STATUS_1"},
			{"responses", `{"status":"incomplete","incomplete_details":{"reason":"SECRET_INC_2"}}`, "SECRET_INC_2"},
			{"chat_completions", `{"choices":[{"finish_reason":"SECRET_FIN_3"}]}`, "SECRET_FIN_3"},
			{"anthropic", `{"stop_reason":"SECRET_STOP_4"}`, "SECRET_STOP_4"},
			{"gemini", `{"candidates":[{"finishReason":"SECRET_GEM_5"}]}`, "SECRET_GEM_5"},
			{"gemini", `{"promptFeedback":{"blockReason":"SECRET_BLK_6"}}`, "SECRET_BLK_6"},
		}
		for _, tc := range cases {
			obs := observe.New(tc.proto)
			obs.JSON([]byte(tc.body))
			res := obs.Result()
			assertSafeReason(t, res, tc.token)
		}
	})

	t.Run("unsupported protocol handled safely", func(t *testing.T) {
		obs := observe.New("unknown_SECRET_proto")
		obs.Feed([]byte("data: [DONE]\n\n"))
		if obs.HasContent() {
			t.Fatalf("expected HasContent false")
		}
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete {
			t.Fatalf("outcome = %q, want incomplete", res.Outcome)
		}
		assertSafeReason(t, res, "unknown_SECRET_proto")
	})
}
