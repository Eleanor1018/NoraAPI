package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

const apiEntry = `{"id":"direct","model":"paid","seat":"s","kind":"api","protocol":"responses","provider":"vendor","base_url":"%s/v1","upstream_model":"org/model","capacity":2,"secret_env":"UPSTREAM"}`
const apiOnly = `{"admin_env":"ADMIN","wait_seconds":1,"seats":[{"id":"s","capacity":2,"key_env":"KEY"}],"backends":[` + apiEntry + `]}`

func call(h http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+os.Getenv(key))
	r.Header.Set("Cookie", "private=cookie")
	r.Header.Set("OpenAI-Organization", "private")
	out := httptest.NewRecorder()
	h.ServeHTTP(out, r)
	return out
}

func TestDirectNativeForwarding(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "test-vendor-credential")
	for _, tc := range []struct{ protocol, path, media, reply string }{
		{"responses", "/v1/responses", "text/event-stream", "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_ID\"}}\n\n"},
		{"chat_completions", "/v1/chat/completions", "application/json", `{"usage":{"total_tokens":5},"choices":[{"message":{"role":"assistant","content":"hello"}}]}`},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			var hits atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.URL.String() != tc.path || r.Header.Get("Authorization") != "Bearer "+os.Getenv("UPSTREAM") || r.Header.Get("OpenAI-Organization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("leaked client header or wrong upstream route")
				}
				body, _ := io.ReadAll(r.Body)
				var fields map[string]json.RawMessage
				if json.Unmarshal(body, &fields) != nil || string(fields["model"]) != `"org/model"` || strings.Count(string(body), `"model":`) != 1 || string(fields["tool_choice"]) != `"required"` || string(fields["vendor_field"]) != "9007199254740993" {
					t.Errorf("lost model override or native fields: %s", body)
				}
				w.Header().Set("Content-Type", tc.media)
				w.Header().Set("Set-Cookie", "private=1")
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer up.Close()
			cfg := strings.Replace(fmt.Sprintf(apiOnly, up.URL), "responses", tc.protocol, 1)
			g, err := Load(strings.NewReader(cfg))
			if err != nil {
				t.Fatal(err)
			}
			h := g.Handler(nil)
			const request = `{"model":"ignore","model":"paid","tool_choice":"required","vendor_field":9007199254740993}`
			out := call(h, "POST", tc.path+"?extra=secret", "KEY", request)
			if out.Code != 200 || out.Body.String() != tc.reply || out.Header().Get("Set-Cookie") != "" {
				t.Fatalf("%d %q", out.Code, out.Body.String())
			}
			if call(h, "POST", tc.path, "UPSTREAM", request).Code != 401 || call(h, "POST", tc.path, "KEY", `{"model":"paid","Model":"bypass"}`).Code != 400 {
				t.Fatal("accepted wrong credential or ambiguous model")
			}
			other := "/v1/responses"
			if tc.path == other {
				other = "/v1/chat/completions"
			}
			if call(h, "POST", other, "KEY", request).Code != 404 || hits.Load() != 1 {
				t.Fatal("unexpected upstream request")
			}
			state := call(h, "GET", "/admin/api/status", "ADMIN", "").Body.String()
			if strings.Contains(state, os.Getenv("UPSTREAM")) || strings.Contains(state, up.URL) || !strings.Contains(state, `"kind":"api"`) {
				t.Fatal("unexpected status")
			}
		})
	}
}

func TestMixedBillingAndActivation(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "vendor-test")
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, os.Getenv("UPSTREAM"), 429)
	}))
	defer up.Close()
	entry := strings.Replace(fmt.Sprintf(apiEntry, up.URL), `"kind"`, `"pending":true,"kind"`, 1)
	cfg := strings.TrimSuffix(config, "}") + `,"backends":[` + entry + `]}`
	if _, err := Load(strings.NewReader(strings.Replace(cfg, `"paid"`, `"model"`, 1))); err == nil {
		t.Fatal("CLI and API share a billing route")
	}
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	run := func(model string) *httptest.ResponseRecorder {
		return call(h, "POST", "/v1/responses", "KEY", `{"model":"`+model+`","input":"hi"}`)
	}
	const activate = "/admin/api/workers/direct/activate"
	if call(h, "POST", activate, "KEY", "").Code != 401 || run("paid").Code != 404 || strings.Contains(call(h, "GET", "/v1/models", "KEY", "").Body.String(), "paid") {
		t.Fatal("pending route exposed")
	}
	if call(h, "POST", activate, "ADMIN", "").Code != 204 || run("model").Code != 503 || hits.Load() != 0 {
		t.Fatal("paid fallback or activation error")
	}
	if out := run("paid"); out.Code != 429 || strings.Contains(out.Body.String(), os.Getenv("UPSTREAM")) || hits.Load() != 1 || g.pool.Status().Seats[0].Paused {
		t.Fatal("bad API rate limit handling")
	}
	page := requestLog(t, h, "?outcome=failed", os.Getenv("UPSTREAM"))
	if len(page.Items) != 1 || page.Items[0].Reason != "upstream_rate_limited" {
		t.Fatal("upstream rate limit lost in monitoring")
	}
	if call(h, "PUT", "/admin/api/workers/direct/drain", "ADMIN", `{"draining":true}`).Code != 204 || run("paid").Code != 503 || hits.Load() != 1 {
		t.Fatal("drain failed")
	}
}

func TestDirectStreamAbortsOnTruncation(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "vendor-key")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"store":false`) {
			t.Error("stateful response allowed")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"delta\":\"text\"}\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer up.Close()
	g, err := Load(strings.NewReader(fmt.Sprintf(apiOnly, up.URL)))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	for _, field := range []string{`"background":true`, `"store":true`, `"previous_response_id":"resp_1"`, `"conversation":"c"`} {
		if call(h, "POST", "/v1/responses", "KEY", `{"model":"paid",`+field+`}`).Code != 400 {
			t.Fatal(field)
		}
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	r, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/v1/responses", strings.NewReader(`{"model":"paid","input":"hi","stream":true}`))
	r.Header.Set("Authorization", "Bearer "+os.Getenv("KEY"))
	resp, err := srv.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err == nil || !strings.Contains(string(data), "text") {
		t.Fatalf("truncation looked like success: %q %v", data, err)
	}
	if status := g.pool.Status(); status.Failed != 1 || status.Seats[0].Active != 0 {
		t.Fatal("lease not released")
	}
}

func TestDirectInvalidRequestAttribution(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "vendor-test")
	const detail = "private-vendor-diagnostic"
	for _, status := range []int{400, 422} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var hits atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				http.Error(w, detail, status)
			}))
			defer up.Close()
			g, err := Load(strings.NewReader(fmt.Sprintf(apiOnly, up.URL)))
			if err != nil {
				t.Fatal(err)
			}
			h := g.Handler(nil)
			local := call(h, "POST", "/v1/responses", "KEY", `{"model":"paid","background":true}`)
			vendor := call(h, "POST", "/v1/responses", "KEY", `{"model":"paid","input":"hi"}`)
			if hits.Load() != 1 || local.Code != 400 || vendor.Code != 400 || local.Body.String() != vendor.Body.String() || strings.Contains(vendor.Body.String(), detail) {
				t.Fatalf("public error changed: local=%d upstream=%d hits=%d", local.Code, vendor.Code, hits.Load())
			}
			log := requestLog(t, h, "", detail, os.Getenv("UPSTREAM"))
			if len(log.Items) != 2 {
				t.Fatalf("unexpected record count %d", len(log.Items))
			}
			failed, rejected := log.Items[0], log.Items[1]
			if failed.Backend != "direct" || failed.Outcome != "failed" || failed.Reason != "upstream_invalid_request" || failed.Transport != "error" {
				t.Fatalf("incorrect upstream attribution: %+v", failed)
			}
			if rejected.Backend != "" || rejected.Outcome != "rejected" || rejected.Reason != "invalid_request" {
				t.Fatalf("incorrect local attribution: %+v", rejected)
			}
			m := readMetrics(t, h, "", detail)
			if m.Summary.Failed != 1 || m.Summary.Rejected != 1 || m.Dispatched != 1 || m.Duration.Samples != 1 || len(m.Reasons) != 2 {
				t.Fatalf("unexpected attribution: %+v", m.Reasons)
			}
		})
	}
}
