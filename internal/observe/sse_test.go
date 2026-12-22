package observe

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

type capturedEvent struct {
	name string
	data string
}

func TestSSEParserFramingAndSplits(t *testing.T) {
	raw := "\xEF\xBB\xBF" +
		": initial comment\r\n" +
		"\r\n" +
		"event: orphan\r\n" +
		"\r\n" +
		"data: line1\r\n" +
		": mid-event comment\r\n" +
		"data:  line2\r" +
		"data:\tline3\n" +
		"\r\n" +
		"event: custom\r" +
		"data: second\r\r" +
		"data: third\n\n"

	want := []capturedEvent{
		{name: "", data: "line1\n line2\n\tline3"},
		{name: "custom", data: "second"},
		{name: "", data: "third"},
	}

	for _, step := range []int{1, 2, 3, 7, len(raw)} {
		var p sseParser
		var got []capturedEvent
		oversized := 0
		onEvent := func(name string, data []byte) {
			got = append(got, capturedEvent{name: name, data: string(data)})
		}
		onOversized := func(string) { oversized++ }

		b := []byte(raw)
		for i := 0; i < len(b); i += step {
			end := i + step
			if end > len(b) {
				end = len(b)
			}
			p.feed(b[i:end], onEvent, onOversized)
		}

		if oversized != 0 {
			t.Fatalf("step=%d: unexpected oversized count %d", step, oversized)
		}
		if len(got) != len(want) {
			t.Fatalf("step=%d: got %d events %+v, want %d %+v", step, len(got), got, len(want), want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("step=%d: event[%d] = %+v, want %+v", step, i, got[i], want[i])
			}
		}
	}
}

func TestSSEParserGiantCommentAllowed(t *testing.T) {
	var p sseParser
	var got []capturedEvent
	oversized := 0

	giantComment := ":" + strings.Repeat("c", maxSSELineBytes+1024) + "\r\n"
	stream := giantComment + "event: ok\r\ndata: {\"a\":1}\r\n\r\n"
	p.feed([]byte(stream), func(name string, data []byte) {
		got = append(got, capturedEvent{name: name, data: string(data)})
	}, func(string) {
		oversized++
	})

	if oversized != 0 {
		t.Fatalf("oversized = %d, want 0", oversized)
	}
	if len(got) != 1 || got[0].name != "ok" || got[0].data != `{"a":1}` {
		t.Fatalf("got = %+v, want single ok event", got)
	}
}

func TestSSEParserOversizedEventRecovery(t *testing.T) {
	t.Run("exact limit succeeds", func(t *testing.T) {
		var p sseParser
		payload := strings.Repeat("x", maxSSEEventBytes)
		var gotLen int
		oversized := 0
		p.feed([]byte("data: "+payload+"\n\n"), func(_ string, data []byte) {
			gotLen = len(data)
		}, func(string) {
			oversized++
		})
		if oversized != 0 || gotLen != maxSSEEventBytes {
			t.Fatalf("oversized=%d gotLen=%d, want 0 and %d", oversized, gotLen, maxSSEEventBytes)
		}
	})

	t.Run("single oversized line recovers", func(t *testing.T) {
		var p sseParser
		var got []capturedEvent
		var oversizedEvents []string
		big := "event: big\ndata: " + strings.Repeat("a", maxSSEEventBytes+256) + "\r\n\r\n"
		next := "event: small\ndata: ok\r\n\r\n"
		p.feed([]byte(big+next), func(name string, data []byte) {
			got = append(got, capturedEvent{name: name, data: string(data)})
		}, func(name string) {
			oversizedEvents = append(oversizedEvents, name)
		})
		if len(oversizedEvents) != 1 || oversizedEvents[0] != "big" {
			t.Fatalf("oversizedEvents = %+v, want [big]", oversizedEvents)
		}
		if len(got) != 1 || got[0].name != "small" || got[0].data != "ok" {
			t.Fatalf("got = %+v, want recovered small event", got)
		}
	})

	t.Run("multiline oversized event recovers", func(t *testing.T) {
		var p sseParser
		var got []capturedEvent
		oversized := 0
		chunk := "data: " + strings.Repeat("b", 300*1024) + "\n"
		stream := chunk + chunk + chunk + chunk + "data: trailing-in-oversized\n\n" + "data: after\n\n"
		p.feed([]byte(stream), func(name string, data []byte) {
			got = append(got, capturedEvent{name: name, data: string(data)})
		}, func(string) {
			oversized++
		})
		if oversized != 1 {
			t.Fatalf("oversized = %d, want 1", oversized)
		}
		if len(got) != 1 || got[0].data != "after" {
			t.Fatalf("got = %+v, want recovered after event", got)
		}
	})

	t.Run("observer reports event_too_large when oversized terminal dropped", func(t *testing.T) {
		obs := New(protocolResponses)
		obs.Feed([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n"))
		obs.Feed([]byte("data: {\"type\":\"response.completed\",\"pad\":\"" + strings.Repeat("z", maxSSEEventBytes+100) + "\"}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete || res.Reason != reasonEventTooLarge {
			t.Fatalf("got (%q, %q), want (%q, %q)", res.Outcome, res.Reason, telemetry.Incomplete, reasonEventTooLarge)
		}
	})

	t.Run("observer recovers if valid terminal follows oversized event", func(t *testing.T) {
		obs := New(protocolChatCompletions)
		obs.Feed([]byte("data: {\"pad\":\"" + strings.Repeat("z", maxSSEEventBytes+100) + "\"}\n\n"))
		obs.Feed([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n"))
		obs.Feed([]byte("data: [DONE]\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Completed || res.Reason != reasonStop {
			t.Fatalf("got (%q, %q), want (%q, %q)", res.Outcome, res.Reason, telemetry.Completed, reasonStop)
		}
		if !obs.HasContent() {
			t.Fatalf("expected HasContent to be true")
		}
	})

	t.Run("oversized failure event locks precedence over later completion", func(t *testing.T) {
		obs := New(protocolResponses)
		obs.Feed([]byte("event: response.failed\ndata: " + strings.Repeat("z", maxSSEEventBytes+100) + "\n\n"))
		obs.Feed([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Failed || res.Reason != reasonResponseFailed {
			t.Fatalf("got (%q, %q), want (%q, %q)", res.Outcome, res.Reason, telemetry.Failed, reasonResponseFailed)
		}
	})
}

func TestSSEParserEOFHandling(t *testing.T) {
	t.Run("missing blank line discards pending DONE idempotently", func(t *testing.T) {
		obs := New(protocolChatCompletions)
		obs.Feed([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n"))
		res1 := obs.Result()
		res2 := obs.Result()
		if res1.Outcome != telemetry.Incomplete || res1.Reason != reasonMissingTerminal {
			t.Fatalf("res1 = %+v, want incomplete/missing_terminal", res1)
		}
		if res2.Outcome != res1.Outcome || res2.Reason != res1.Reason {
			t.Fatalf("Result not idempotent: res1=%+v res2=%+v", res1, res2)
		}
	})

	t.Run("missing blank line discards pending response.completed", func(t *testing.T) {
		obs := New(protocolResponses)
		obs.Feed([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n"))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete || res.Reason != reasonMissingTerminal {
			t.Fatalf("got (%q, %q), want (%q, %q)", res.Outcome, res.Reason, telemetry.Incomplete, reasonMissingTerminal)
		}
	})

	t.Run("truncated JSON at EOF without blank line is discarded", func(t *testing.T) {
		obs := New(protocolResponses)
		obs.Feed([]byte(`data: {"type":"response.completed","response":{"status":"comp`))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete || res.Reason != reasonMissingTerminal {
			t.Fatalf("got (%q, %q), want (%q, %q)", res.Outcome, res.Reason, telemetry.Incomplete, reasonMissingTerminal)
		}
	})

	t.Run("oversized event truncated at EOF", func(t *testing.T) {
		obs := New(protocolResponses)
		obs.Feed([]byte("data: " + strings.Repeat("a", maxSSEEventBytes+100)))
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete || res.Reason != reasonEventTooLarge {
			t.Fatalf("got (%q, %q), want (%q, %q)", res.Outcome, res.Reason, telemetry.Incomplete, reasonEventTooLarge)
		}
	})

	t.Run("partial BOM at EOF is incomplete", func(t *testing.T) {
		obs := New(protocolResponses)
		obs.Feed([]byte{0xEF, 0xBB})
		res := obs.Result()
		if res.Outcome != telemetry.Incomplete || res.Reason != reasonMissingTerminal {
			t.Fatalf("got (%q, %q), want (%q, %q)", res.Outcome, res.Reason, telemetry.Incomplete, reasonMissingTerminal)
		}
	})
}

func TestObserverPreservesAndDoesNotRetainInputBytes(t *testing.T) {
	t.Run("Feed does not mutate or retain chunk", func(t *testing.T) {
		obs := New(protocolResponses)
		c1 := []byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"hel")
		c1Orig := append([]byte(nil), c1...)
		obs.Feed(c1)
		if !bytes.Equal(c1, c1Orig) {
			t.Fatalf("Feed mutated c1")
		}
		for i := range c1 {
			c1[i] = 'X'
		}

		c2 := []byte("lo\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}}\n\n")
		c2Orig := append([]byte(nil), c2...)
		obs.Feed(c2)
		if !bytes.Equal(c2, c2Orig) {
			t.Fatalf("Feed mutated c2")
		}
		for i := range c2 {
			c2[i] = 'Y'
		}

		if !obs.HasContent() {
			t.Fatalf("expected HasContent true")
		}
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		if res.Usage.Input == nil || *res.Usage.Input != 3 || res.Usage.Output == nil || *res.Usage.Output != 2 {
			t.Fatalf("unexpected usage: %+v", res.Usage)
		}
	})

	t.Run("JSON does not mutate or retain body", func(t *testing.T) {
		obs := New(protocolResponses)
		body := []byte("\xEF\xBB\xBF" + `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":5,"output_tokens":7}}`)
		orig := append([]byte(nil), body...)
		obs.JSON(body)
		if !bytes.Equal(body, orig) {
			t.Fatalf("JSON mutated body")
		}
		for i := range body {
			body[i] = 'Z'
		}

		if !obs.HasContent() {
			t.Fatalf("expected HasContent true")
		}
		res := obs.Result()
		if res.Outcome != telemetry.Completed {
			t.Fatalf("outcome = %q, want completed", res.Outcome)
		}
		if res.Usage.Input == nil || *res.Usage.Input != 5 || res.Usage.Output == nil || *res.Usage.Output != 7 || res.Usage.Total != nil {
			t.Fatalf("unexpected usage: %+v", res.Usage)
		}
	})
}
