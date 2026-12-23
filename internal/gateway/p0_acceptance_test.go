package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
)

func requestLog(t *testing.T, h http.Handler, query string, secrets ...string) telemetry.Page {
	t.Helper()
	out := call(h, "GET", "/admin/api/requests"+query, "ADMIN", "")
	if out.Code != 200 || out.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("request log %q: HTTP %d, expected non-cacheable 200", query, out.Code)
	}
	for _, value := range secrets {
		if strings.Contains(out.Body.String(), value) {
			t.Fatal("request log leaked private data")
		}
	}
	var page struct {
		telemetry.Page
		Capacity int
		Dropped  *int
	}
	if err := json.Unmarshal(out.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Capacity != 4096 || page.Dropped == nil || *page.Dropped != 0 || page.Total != page.Summary.Requests {
		t.Fatalf("invalid request window or inconsistent summary for %q", query)
	}
	return page.Page
}

func TestResponsesRequestLog(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "test-upstream-secret")
	const delta = `event: response.output_text.delta
data: {"type":"response.output_text.delta","delta":"private-answer"}

`
	cases := []struct{ outcome, terminal string }{
		{"completed", `event: response.completed
data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":8,"output_tokens":2,"total_tokens":10,"input_tokens_details":{"cached_tokens":1}}}}

`},
		{"incomplete", ""},
		{"failed", `event: response.failed
data: {"type":"response.failed","response":{"status":"failed","error":{"message":"private-error"},"usage":{"input_tokens":2}}}

`},
	}
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(hits.Add(1)) - 1
		if i >= len(cases) {
			t.Error("unexpected upstream replay")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Request-ID", "private-upstream")
		io.WriteString(w, delta)
		w.(http.Flusher).Flush()
		io.WriteString(w, cases[i].terminal)
	}))
	defer up.Close()
	g, err := Load(strings.NewReader(fmt.Sprintf(apiOnly, up.URL)))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	var issued struct{ Key, ID string }
	key := call(h, "POST", "/admin/api/keys", "ADMIN", `{"seat":"s","name":"private-key-name"}`)
	if key.Code != 201 || json.Unmarshal(key.Body.Bytes(), &issued) != nil || issued.Key == "" || issued.ID == "" {
		t.Fatal("key issuance failed")
	}
	t.Setenv("ISSUED", issued.Key)
	const body = `{"model":"paid","input":"private-prompt","stream":true}`
	if call(h, "GET", "/admin/api/requests", "ISSUED", "").Code != 401 ||
		call(h, "POST", "/v1/responses", "UPSTREAM", body).Code != 401 {
		t.Fatal("request log and inference credentials were not isolated")
	}

	ids := make(map[string]string)
	for _, tc := range cases {
		r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+issued.Key)
		r.Header.Set("Session-Id", "private-session")
		r.Header.Set("X-Request-ID", "private-client")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if out.Code != 200 || out.Body.String() != delta+tc.terminal {
			t.Fatalf("%s: HTTP %d or stream bytes changed", tc.outcome, out.Code)
		}
		id := out.Result().Header.Get("X-Request-ID")
		if id == "" || strings.Contains(id, "private-") {
			t.Fatal("missing gateway-generated request ID")
		}
		ids[tc.outcome] = id
	}
	if s := g.pool.Status(); s.Completed != 1 || s.Failed != 2 || s.Seats[0].Active != 0 {
		t.Fatalf("scheduler completed=%d failed=%d active=%d", s.Completed, s.Failed, s.Seats[0].Active)
	}
	page := requestLog(t, h, "", "private-", issued.Key, fmt.Sprintf("%x", auth.Key(issued.Key)), os.Getenv("UPSTREAM"), up.URL, "org/model")
	report := readMetrics(t, h, "?window=15m", "private-", issued.ID, issued.Key, os.Getenv("UPSTREAM"), up.URL, "org/model")
	if report.Summary.Requests != 3 || report.Summary.Completed != 1 || report.Summary.Failed != 1 ||
		report.Summary.Incomplete != 1 || report.Summary.KnownUsage != 1 || report.Summary.TotalTokens != 10 ||
		report.Dispatched != 3 || report.First.Samples != 3 || report.Queue.Samples != 3 {
		t.Errorf("metrics do not match HTTP 200 stream outcomes: %+v", report.Summary)
	}
	s := page.Summary
	if len(page.Items) != 3 || s.Requests != 3 || s.Completed != 1 || s.Failed != 1 || s.Incomplete != 1 ||
		s.KnownUsage != 1 || s.InputTokens != 10 || s.OutputTokens != 2 || s.CachedTokens != 1 || s.TotalTokens != 10 {
		t.Fatalf("unexpected stream accounting: %+v", s)
	}
	for outcome, id := range ids {
		p := requestLog(t, h, "?request_id="+url.QueryEscape(id))
		if p.Total != 1 || len(p.Items) != 1 {
			t.Fatalf("%s: expected exactly one matching record", outcome)
		}
		r := p.Items[0]
		if r.ID != id || r.KeyID != issued.ID || r.Model != "paid" || r.Seat != "s" || r.Protocol != "responses" ||
			r.Backend != "direct" || r.Provider != "vendor" || r.Kind != "api" || !r.Stream || r.Status != 200 ||
			r.Outcome != outcome || r.Transport == "" || r.StartedAt.IsZero() || r.FirstMS == nil || *r.FirstMS < 0 || *r.FirstMS > r.DurationMS {
			t.Fatalf("%s: unexpected request record: %+v", outcome, r)
		}
	}
	p := requestLog(t, h, "?key_id="+issued.ID+"&seat=s&backend=direct&model=paid&protocol=responses&offset=1&limit=1")
	if len(p.Items) != 1 || p.Items[0].ID != ids["incomplete"] || p.Total != 3 || p.Summary.TotalTokens != 10 ||
		len(p.ByModel) != 1 || p.ByModel[0].Model != "paid" || p.ByModel[0].Requests != 3 {
		t.Fatal("pagination changed the filtered summary or order")
	}
	if p := requestLog(t, h, "?outcome=failed"); p.Total != 1 || p.Summary.Failed != 1 || p.Summary.InputTokens != 2 || p.Summary.KnownUsage != 0 {
		t.Fatal("failed stream lost partial usage or acquired an invented total")
	}
	start := page.Items[2].StartedAt
	for _, filter := range []string{"seat=other", "backend=other", "model=other", "protocol=gemini", "key_id=other",
		"since=" + start.Add(time.Hour).UTC().Format(time.RFC3339), "until=" + start.Add(-time.Hour).UTC().Format(time.RFC3339)} {
		if p := requestLog(t, h, "?"+filter); p.Total != 0 || len(p.Items) != 0 || len(p.ByModel) != 0 || p.Summary.TotalTokens != 0 {
			t.Errorf("filter %s did not exclude unrelated data", filter)
		}
	}
}

func TestNativeRequestLog(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "test-upstream-secret")
	const chat = "/v1/chat/completions"
	const messages = "/v1/messages"
	const gemini = "/v1beta/models/paid:streamGenerateContent?alt=sse"
	const done = "data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	for _, tc := range []struct {
		name, protocol, path, reply, outcome string
		known                                int
		input, output, total, cached         int64
	}{
		{"claude snapshots", "anthropic", messages, claudeStream, "completed", 1, 2, 4, 6, 0},
		{"gemini reported total", "gemini", gemini, strings.Replace(geminiStream, `"totalTokenCount":6`, `"totalTokenCount":9`, 1), "completed", 1, 2, 4, 9, 0},
		{"chat unknown", "chat_completions", chat, done, "completed", 0, 0, 0, 0, 0},
		{"chat zero", "chat_completions", chat, `{"choices":[{"finish_reason":"stop"}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`, "completed", 1, 0, 0, 0, 0},
		{"chat cached", "chat_completions", chat, `{"choices":[{"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":1,"total_tokens":9,"prompt_tokens_details":{"cached_tokens":3}}}`, "completed", 1, 8, 1, 9, 3},
		{"claude failure", "anthropic", messages, "event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"private-error\"}}\n\n", "failed", 0, 0, 0, 0, 0},
		{"count only", "anthropic", messages + "/count_tokens", `{"input_tokens":500}`, "", 0, 0, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := !strings.HasPrefix(tc.reply, "{")
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				io.WriteString(w, tc.reply)
			}))
			defer up.Close()
			cfg := strings.NewReplacer("responses", tc.protocol, "org/model", "physical").Replace(fmt.Sprintf(apiOnly, up.URL))
			g, err := Load(strings.NewReader(cfg))
			if err != nil {
				t.Fatal(err)
			}
			h := g.Handler(nil)
			body := fmt.Sprintf(`{"model":"paid","stream":%t}`, stream)
			if tc.protocol == "gemini" {
				body = "{}"
			}
			out := call(h, "POST", tc.path, "KEY", body)
			if out.Code != 200 || out.Body.String() != tc.reply {
				t.Fatalf("HTTP %d or native bytes changed", out.Code)
			}
			p := requestLog(t, h, "", "private-", os.Getenv("KEY"), os.Getenv("UPSTREAM"))
			s := p.Summary
			if tc.outcome == "" {
				if p.Total != 0 || len(p.Items) != 0 || s.InputTokens != 0 {
					t.Error("count_tokens recorded as generation")
				}
				return
			}
			if len(p.Items) != 1 || s.Requests != 1 || s.KnownUsage != tc.known ||
				s.InputTokens != tc.input || s.OutputTokens != tc.output || s.TotalTokens != tc.total || s.CachedTokens != tc.cached {
				t.Fatalf("unexpected usage: %+v", s)
			}
			r := p.Items[0]
			if r.Outcome != tc.outcome || r.Protocol != tc.protocol || r.Stream != stream ||
				(tc.known == 1 && (r.Usage.Input == nil || r.Usage.Output == nil || r.Usage.Total == nil)) ||
				(tc.known == 0 && r.Usage != (telemetry.Usage{})) {
				t.Fatalf("unexpected native record: %+v", r)
			}
		})
	}
}
