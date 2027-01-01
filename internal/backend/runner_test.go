package backend

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/responses"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type runnerTransport func(*http.Request) (*http.Response, error)

func (f runnerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRunnerDispatchAndFirstContent(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			client := worker.Client{Identity: worker.Identity{Provider: provider, Model: "m"}, URL: "http://runner"}
			client.Transport = runnerTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				defer r.Body.Close()
				reader, writer := io.Pipe()
				go func() {
					defer writer.Close()
					time.Sleep(3 * time.Millisecond)
					_, _ = io.WriteString(writer, `{"event":{"keep_alive":true}}{"event":{"usage":{"input_tokens":7}}}`)
					time.Sleep(8 * time.Millisecond)
					_, _ = io.WriteString(writer, `{"event":{"delta":"hello"}}`)
					time.Sleep(17 * time.Millisecond)
					_, _ = io.WriteString(writer, `{"end":"ok","runner_path":{"process_reused":true,"mode":"continue","decision":"text","startup_ms":0,"verify_ms":1,"prepare_ms":2,"wait_ms":5,"first_ms":9}}`)
				}()
				return &http.Response{StatusCode: http.StatusOK, Body: reader}, nil
			})
			rec := telemetry.Record{StartedAt: time.Now(), Protocol: Responses}
			time.Sleep(7 * time.Millisecond)
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			body := []byte(`{"model":"m","input":"hi","stream":true}`)
			if err := Runner(client).Execute(w, r, body, &rec); err != nil || calls != 1 || w.Code != 200 {
				t.Fatalf("calls %d, status %d, err %v", calls, w.Code, err)
			}
			if rec.Reason != "" || rec.FirstMS == nil || *rec.FirstMS != 18 || rec.Usage.Input == nil || *rec.Usage.Input != 7 {
				t.Fatalf("unexpected first-content timing or usage %+v", rec)
			}
			if provider == "codex" {
				if rec.DispatchMS == nil || *rec.DispatchMS != 7 || rec.RunnerPath == nil || rec.RunnerPath.FirstMS != 9 || rec.RunnerPath.Mode != "continue" {
					t.Fatalf("missing or mixed timings %+v", rec)
				}
			} else if rec.DispatchMS != nil || rec.RunnerPath != nil {
				t.Fatal("recorded Codex diagnostics for another provider")
			}
			output := w.Body.String()
			if !strings.Contains(output, "hello") || strings.Contains(output, "runner_path") || strings.Contains(output, "dispatch_ms") || strings.Contains(output, "process_reused") {
				t.Fatalf("unexpected public stream %s", output)
			}
		})
	}
}

const usageFrames = `{"event":{"keep_alive":true}}{"event":{"usage":{"input_tokens":7,"cached_tokens":4}}}`

func runnerWithFrames(t *testing.T, provider, frames string) Endpoint {
	t.Helper()
	calls := 0
	client := worker.Client{Identity: worker.Identity{Provider: provider, Model: "m"}, URL: "http://runner"}
	client.Transport = runnerTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		defer r.Body.Close()
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(frames))}, nil
	})
	t.Cleanup(func() {
		if calls != 1 {
			t.Errorf("expected one runner call, got %d", calls)
		}
	})
	return Runner(client)
}

func TestRunnerEmptyOutput(t *testing.T) {
	const ok = `{"end":"ok","empty_cause":"no_message"}`
	const tool = `{"event":{"call":{"call_id":"c1","name":"read","arguments":"{}"}}}`
	for _, tc := range []struct {
		name, provider, frames, reason string
		wantErr                        error
		content                        bool
	}{
		{"legacy", "", `{"end":"ok"}`, "empty_output", responses.ErrNoOutput, false},
		{"invalid cause", "codex", `{"end":"ok","empty_cause":"private"}`, "empty_output", responses.ErrNoOutput, false},
		{"tool only", "codex", tool + ok, "", nil, true},
		{"failed", "codex", `{"end":"unavailable","empty_cause":"no_message"}`, "", turn.ErrUnavailable, false},
		{"other provider", "claude", ok, "", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := runnerWithFrames(t, tc.provider, usageFrames+tc.frames)
			rec := telemetry.Record{StartedAt: time.Now(), Protocol: Responses}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			err := runner.Execute(w, r, []byte(`{"model":"m","input":"hi"}`), &rec)
			if err != tc.wantErr || rec.Reason != tc.reason || rec.EmptyCause != "" || (rec.FirstMS != nil) != tc.content || rec.RunnerPath != nil {
				t.Fatalf("err %v, record %+v", err, rec)
			}
			if rec.Usage.Input == nil || *rec.Usage.Input != 7 || rec.Usage.Cached == nil || *rec.Usage.Cached != 4 {
				t.Fatalf("lost usage %+v", rec.Usage)
			}
			if err == nil && (rec.Outcome != telemetry.Completed || w.Code != http.StatusOK || strings.Contains(w.Body.String(), "empty_output")) {
				t.Fatalf("outcome %q, status %d, body %s", rec.Outcome, w.Code, w.Body.String())
			}
		})
	}
}

func TestRunnerEmptyOutputProtocols(t *testing.T) {
	const messages = `"messages":[{"role":"user","content":"hi"}],"model":"m","max_tokens":128`
	const contents = `{"contents":[{"parts":[{"text":"hi"}]}]}`
	for _, tc := range []struct{ protocol, format, path, body, marker string }{
		{Responses, "json", "/v1/responses", `{"model":"m","input":"hi"}`, `"reason":"no_output"`},
		{Responses, "sse", "/v1/responses", `{"model":"m","input":"hi","stream":true}`, "event: response.incomplete"},
		{Anthropic, "json", "/v1/messages", "{" + messages + "}", ""},
		{Anthropic, "sse", "/v1/messages", `{"stream":true,` + messages + "}", "event: error"},
		{Gemini, "json", "/v1beta/models/m:generateContent", contents, ""},
		{Gemini, "sse", "/v1beta/models/m:streamGenerateContent", contents, `"status":"UNAVAILABLE"`},
	} {
		t.Run(tc.protocol+"/"+tc.format, func(t *testing.T) {
			runner := runnerWithFrames(t, "codex", usageFrames+`{"end":"ok","empty_cause":"final_without_delta"}`)
			rec := telemetry.Record{StartedAt: time.Now(), Protocol: tc.protocol, Model: "m"}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, tc.path, nil)
			if tc.protocol == Gemini {
				r.SetPathValue("operation", strings.TrimPrefix(tc.path, "/v1beta/models/"))
			}
			err := runner.Execute(w, r, []byte(tc.body), &rec)
			if rec.Reason != "empty_output" || rec.EmptyCause != "final_without_delta" || rec.FirstMS != nil || rec.RunnerPath != nil || rec.Usage.Cached == nil || *rec.Usage.Cached != 4 {
				t.Fatalf("unexpected telemetry %+v", rec)
			}
			// Native bridges reject empty completions even after a successful Runner end frame.
			if tc.protocol == Responses {
				if err != responses.ErrNoOutput || rec.Outcome == telemetry.Completed || w.Code != http.StatusOK {
					t.Fatalf("err %v, outcome %q, status %d", err, rec.Outcome, w.Code)
				}
			} else if err != turn.ErrUnavailable || rec.Outcome == telemetry.Completed {
				t.Fatalf("err %v, outcome %q", err, rec.Outcome)
			}
			out := w.Body.String()
			if w.Flushed != (tc.format == "sse") || (tc.marker == "" && out != "") ||
				!strings.Contains(out, tc.marker) || strings.Contains(out, "empty_output") ||
				strings.Contains(out, "empty_cause") || strings.Contains(out, rec.EmptyCause) {
				t.Fatalf("unexpected public response %q", out)
			}
		})
	}
}

// Cancellation can win the race with delivery of a clean but empty terminal.
// Neither the user nor the operator should see a new generated outcome.
func TestRunnerCancellationWinsOverEmptyTerminal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := worker.Client{Identity: worker.Identity{Provider: "codex", Model: "m"}, URL: "http://runner"}
	client.Transport = runnerTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		cancel()
		body := io.NopCloser(strings.NewReader(`{"end":"ok","empty_cause":"empty_message"}`))
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	})
	rec := telemetry.Record{StartedAt: time.Now(), Protocol: Responses}
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", nil)
	err := Runner(client).Execute(w, r, []byte(`{"model":"m","input":"hi","stream":true}`), &rec)
	if err != context.Canceled || rec.Reason != "" || rec.EmptyCause != "" || rec.Outcome == telemetry.Completed || w.Body.Len() != 0 {
		t.Fatalf("unexpected outcome after cancellation, err=%v record=%+v", err, rec)
	}
}

func TestAntigravityFunctionInventory(t *testing.T) {
	var names []string
	for i := 0; i < turn.MaxAgyTools+1; i++ {
		names = append(names, fmt.Sprintf(`{"type":"function","name":"tool%d","parameters":{"type":"object"}}`, i))
	}
	const call = `{"event":{"call":{"call_id":"client-call","name":"tool1","arguments":"{}"}}}`
	for _, item := range []struct {
		name   string
		tools  []string
		frames string
		want   error
	}{
		{"all", names[:turn.MaxAgyTools], call, nil},
		{"too many", names, "", turn.ErrLocalInvalid},
		{"duplicate", []string{names[1], names[1]}, "", turn.ErrLocalInvalid},
		{"not a function", []string{names[1], `{"type":"custom","name":"other"}`}, "", turn.ErrLocalInvalid},
		{"undeclared", names[:1], call, turn.ErrToolBlocked},
		{"parallel", names[:2], call + call, turn.ErrToolBlocked},
	} {
		t.Run(item.name, func(t *testing.T) {
			client := worker.Client{Identity: worker.Identity{Provider: "antigravity", AntigravityMCP: true, Model: "m"}, URL: "http://runner"}
			calls := 0
			client.Transport = runnerTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				defer r.Body.Close()
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(item.frames + `{"end":"ok"}`))}, nil
			})
			body := []byte(`{"model":"m","input":"run","stream":true,"tools":[` + strings.Join(item.tools, ",") + `]}`)
			req := WithRunnerScope(httptest.NewRequest("POST", "/v1/responses", nil), strings.Repeat("a", 64))
			rec := telemetry.Record{Protocol: Responses, StartedAt: time.Now()}
			err := Runner(client).Execute(httptest.NewRecorder(), req, body, &rec)
			if err != item.want || (calls == 0) != (item.want == turn.ErrLocalInvalid) || calls > 1 {
				t.Fatal(err, calls)
			}
		})
	}
}
