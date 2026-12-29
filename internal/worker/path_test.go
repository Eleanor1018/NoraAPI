package worker

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestHandlerTimesOnlyFirstContentAndSendsPathAtEnd(t *testing.T) {
	for _, content := range []turn.Event{{Delta: "ok"}, {Call: &turn.Call{ID: "c", Name: "f"}}} {
		synctest.Test(t, func(t *testing.T) {
			id := Identity{Provider: "codex", Model: "m"}
			h := Handler(id, "key", runFunc(func(ctx context.Context, req turn.Request, emit turn.Emit) error {
				p := turn.Path(ctx)
				p.Mode, p.WaitMS = "new", 12
				time.Sleep(2 * time.Millisecond)
				_ = emit(turn.Event{KeepAlive: true})
				_ = emit(turn.Event{Usage: &telemetry.Usage{Input: i64(1)}})
				time.Sleep(10 * time.Millisecond)
				_ = emit(content)
				time.Sleep(20 * time.Millisecond)
				p.Decision = "incomplete"
				return emit(turn.Event{Delta: "later"})
			}))
			// Delay the body to verify that request transfer and decoding
			// are outside the runner's local first-content interval.
			body, send := io.Pipe()
			go func() {
				defer send.Close()
				time.Sleep(7 * time.Millisecond)
				_, _ = io.WriteString(send, `{"model":"m"}`)
			}()
			r := httptest.NewRequest(http.MethodPost, id.runPath(), body)
			r.Header.Set("Authorization", "Bearer key")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			dec := json.NewDecoder(w.Body)
			for range 4 {
				var f frame
				if dec.Decode(&f) != nil || f.Event == nil || f.RunnerPath != nil {
					t.Fatalf("unexpected event frame %+v", f)
				}
			}
			var last frame
			if dec.Decode(&last) != nil || last.End != "ok" || last.Event != nil || dec.Decode(&frame{}) != io.EOF {
				t.Fatalf("unexpected terminal frame %+v", last)
			}
			p := telemetry.DecodeRunnerPath(last.RunnerPath)
			if p == nil || p.FirstMS != 12 || p.WaitMS != 12 || p.Decision != "incomplete" {
				t.Fatalf("bad first content timing %+v", p)
			}
		})
	}
}

func TestHandlerOmitsUnusablePath(t *testing.T) {
	for _, tc := range []struct {
		provider, decision, delta string
	}{
		{"codex", "private", "ok"},
		{"codex", "incomplete", ""},
		{"claude", "text", "ok"},
	} {
		id := Identity{Provider: tc.provider, Model: "m"}
		h := Handler(id, "key", runFunc(func(ctx context.Context, _ turn.Request, emit turn.Emit) error {
			if p := turn.Path(ctx); p != nil {
				p.Mode, p.Decision = "new", tc.decision
			}
			return emit(turn.Event{Delta: tc.delta})
		}))
		r := httptest.NewRequest(http.MethodPost, id.runPath(), strings.NewReader(`{"model":"m"}`))
		r.Header.Set("Authorization", "Bearer key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got := w.Body.String(); !strings.Contains(got, `"end":"ok"`) || strings.Contains(got, "runner_path") {
			t.Fatalf("unexpected stream %s", got)
		}
	}
}

func TestClientAcceptsOnlyBoundedTerminalPath(t *testing.T) {
	const valid = `{"process_reused":false,"mode":"new","startup_ms":0,"verify_ms":0,"prepare_ms":0,"wait_ms":0,"first_ms":0}`
	const content = `{"event":{"delta":"ok"}}`
	const end = `{"end":"ok","runner_path":` + valid + `}`
	for _, tc := range []struct {
		name, provider, stream string
		wantPath               bool
		wantErr                error
	}{
		{"legacy codex", "", content + end, true, nil},
		{"partial with error", "codex", content + strings.Replace(end, "ok", "quota", 1), true, turn.ErrQuota},
		{"legacy worker", "codex", content + `{"end":"ok"}`, false, nil},
		{"other provider", "claude", content + end, false, nil},
		{"no content", "codex", `{"event":{"keep_alive":true}}` + end, false, nil},
		{"bad shape", "codex", content + `{"end":"ok","runner_path":42}`, false, nil},
		{"unknown mode", "codex", content + strings.Replace(end, "new", "secret", 1), false, nil},
		{"early path", "codex", `{"event":{"delta":"ok"},"runner_path":` + valid + `}{"end":"ok"}`, false, nil},
		{"bad end", "codex", content + strings.Replace(end, "ok", "mystery", 1), false, turn.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tc.stream)
			}))
			defer s.Close()
			c := Client{Identity: Identity{Provider: tc.provider, Model: "m"}, URL: s.URL}
			var path telemetry.RunnerPath
			events := 0
			err := c.Run(turn.WithPath(t.Context(), &path), turn.Request{Model: "m"}, func(ev turn.Event) error {
				events++
				if path.Mode != "" {
					t.Fatal("diagnostics arrived before terminal frame")
				}
				return nil
			})
			if err != tc.wantErr || (path.Mode == "new") != tc.wantPath || events != 1 {
				t.Fatalf("events %d, path %+v, err %v", events, path, err)
			}
		})
	}
}

func TestHandlerLimitsEmptyCauseToCleanTerminalFrame(t *testing.T) {
	for _, tc := range []struct {
		name, cause, want string
		event             turn.Event
		err               error
	}{
		{"empty", "empty_message", `"empty_message"`, turn.Event{KeepAlive: true}, nil},
		{"usage", "final_without_delta", `"final_without_delta"`, turn.Event{Usage: &telemetry.Usage{Input: i64(1)}}, nil},
		{"sensitive", "private", "", turn.Event{}, nil},
		{"failed", "no_message", "", turn.Event{}, turn.ErrQuota},
		{"text", "ambiguous", "", turn.Event{Delta: "ok"}, nil},
		{"tool", "no_message", "", turn.Event{Call: &turn.Call{ID: "c", Name: "f"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := Identity{Provider: "codex", Model: "m"}
			h := Handler(id, "key", runFunc(func(ctx context.Context, _ turn.Request, emit turn.Emit) error {
				p := turn.Path(ctx)
				p.Mode, p.EmptyCause = "new", tc.cause
				if err := emit(tc.event); err != nil {
					return err
				}
				return tc.err
			}))
			r := httptest.NewRequest(http.MethodPost, id.runPath(), strings.NewReader(`{"model":"m"}`))
			r.Header.Set("Authorization", "Bearer key")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			dec := json.NewDecoder(w.Body)
			for {
				var f frame
				if err := dec.Decode(&f); err != nil {
					t.Fatal(err)
				}
				if f.Event != nil {
					if f.EmptyCause != nil {
						t.Fatal("leaked empty cause before terminal frame")
					}
					continue
				}
				if f.End != terminal(tc.err) || string(f.EmptyCause) != tc.want || (tc.want != "" && f.RunnerPath != nil) {
					t.Fatalf("unexpected terminal frame: %+v", f)
				}
				break
			}
		})
	}
}

func TestClientValidatesEmptyCause(t *testing.T) {
	const ok = `{"end":"ok","empty_cause":"no_message"}`
	for _, tc := range []struct {
		name, provider, wire, want string
		err                        error
	}{
		{"legacy runner", "codex", `{"end":"ok"}`, "", nil},
		{"legacy codex", "", ok, "no_message", nil},
		{"ambiguous", "codex", `{"end":"ok","empty_cause":"ambiguous"}`, "ambiguous", nil},
		{"provider", "claude", ok, "", nil},
		{"unknown", "codex", `{"end":"ok","empty_cause":"private"}`, "", nil},
		{"bad shape", "codex", `{"end":"ok","empty_cause":{"message":"private"}}`, "", nil},
		{"mixed", "codex", `{"end":"ok","runner_path":{},"empty_cause":"no_message"}`, "", nil},
		{"text", "codex", `{"event":{"delta":"ok"}}` + ok, "", nil},
		{"tool", "codex", `{"event":{"call":{"name":"read"}}}` + ok, "", nil},
		{"early", "codex", `{"event":{"keep_alive":true},"empty_cause":"no_message"}{"end":"ok"}`, "", nil},
		{"failed", "codex", `{"end":"quota","empty_cause":"no_message"}`, "", turn.ErrQuota},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tc.wire) }))
			defer s.Close()
			c := Client{Identity: Identity{Provider: tc.provider, Model: "m"}, URL: s.URL}
			var p telemetry.RunnerPath
			err := c.Run(turn.WithPath(t.Context(), &p), turn.Request{Model: "m"}, nil)
			if err != tc.err || p != (telemetry.RunnerPath{EmptyCause: tc.want}) {
				t.Fatalf("unexpected diagnostics %+v, err %v", p, err)
			}
		})
	}
}
