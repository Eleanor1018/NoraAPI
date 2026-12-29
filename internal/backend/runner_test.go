package backend

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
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
			if rec.FirstMS == nil || *rec.FirstMS != 18 || rec.Usage.Input == nil || *rec.Usage.Input != 7 {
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
