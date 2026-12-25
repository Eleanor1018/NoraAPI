package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const trialBody = `{"version":1,"model":"two","confirm_usage":true}`

func TestChannelExplicitCheck(t *testing.T) {
	for _, tc := range []struct{ protocol, path, auth, reply string }{
		{"responses", "/v1/responses", "Authorization", `{"status":"completed","output_text":"private-answer"}`},
		{"chat_completions", "/v1/chat/completions", "Authorization", `{"choices":[{"finish_reason":"stop","message":{"content":"private-answer"}}]}`},
		{"anthropic", "/v1/messages", "x-api-key", `{"type":"message","stop_reason":"end_turn","content":[{"type":"text","text":"private-answer"}]}`},
		{"gemini", "/v1/models/m2:generateContent", "x-goog-api-key", `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"private-answer"}]}}]}`},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			g, h := newChannelGateway(t)
			var hits atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				body, _ := io.ReadAll(r.Body)
				if r.URL.String() != tc.path || r.Header.Get("Cookie") != "" || !strings.HasSuffix(r.Header.Get(tc.auth), "private-vendor-key") || !strings.Contains(string(body), "Reply OK") || (tc.protocol != "gemini" && !strings.Contains(string(body), `"model":"m2"`)) {
					t.Error("trial did not use selected target")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer up.Close()
			in := strings.NewReplacer("responses", tc.protocol, "org/", "").Replace(fmt.Sprintf(channelJSON, up.URL))
			channelCall(t, h, "POST", channelsPath, in, 201)
			if len(g.backends.Probes()) != 1 {
				t.Fatal("billable API health probe")
			}
			for _, bad := range []string{`{"version":1,"model":"one"}`, `{"version":1,"confirm_usage":true}`, strings.Replace(trialBody, "two", "unknown", 1)} {
				channelCall(t, h, "POST", channelPath+"/test", bad, 400)
			}
			channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "1", "2", 1), 409)
			if tc.protocol != "chat_completions" {
				channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "{", `{"token_limit_field":"max_tokens",`, 1), 400)
			}
			if hits.Load() != 0 {
				t.Fatal("implicit inference")
			}
			v := channelCall(t, h, "POST", channelPath+"/test", trialBody, 200)
			if v.Active != 0 || v.State != "verified" || v.Version != 2 || v.Check == nil || !v.Check.Passed || v.Check.Model != "two" || hits.Load() != 1 || len(g.pool.Models("s")) != 1 {
				t.Fatal("missing test result or premature activation")
			}
			channelCall(t, h, "POST", channelPath+"/enable", `{"version":1}`, 409)
			v = channelCall(t, h, "POST", channelPath+"/enable", `{"version":2}`, 200)
			if v.State != "enabled" || len(g.pool.Models("s")) != 3 || hits.Load() != 1 {
				t.Fatal("explicit activation")
			}
			if page := requestLog(t, h, "", "private-"); len(page.Items) != 0 {
				t.Fatal("client history contains trial")
			}
		})
	}
}

func TestChannelCheckDoesNotTrustHTTPStatus(t *testing.T) {
	_, h := newChannelGateway(t)
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch hits.Add(1) {
		case 1:
			w.WriteHeader(403)
		case 2:
			_, _ = io.WriteString(w, `{"error":{"message":"private-diagnostic"}}`)
			return
		case 3:
			_, _ = io.WriteString(w, `{"status":"completed"}`)
			return
		}
		_, _ = io.WriteString(w, `{"status":"unknown","body":"private-vendor-key"}`)
	}))
	defer up.Close()
	channelCall(t, h, "POST", channelsPath, fmt.Sprintf(channelJSON, up.URL), 201)
	for revision := 1; revision <= 4; revision++ {
		v := channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "1", fmt.Sprint(revision), 1), 200)
		if revision == 3 {
			if v.State != "verified" {
				t.Fatal("valid test rejected")
			}
			continue
		}
		if v.State != "failed" || v.Check.Passed {
			t.Fatal("trusted invalid response")
		}
		channelCall(t, h, "POST", channelPath+"/enable", fmt.Sprintf(`{"version":%d}`, revision+1), 409)
	}
}

func TestChannelCheckHonorsRetryAfterAcrossModels(t *testing.T) {
	_, h := newChannelGateway(t)
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		respond(w, 200, map[string]string{"status": "completed"})
	}))
	defer up.Close()
	in := fmt.Sprintf(channelJSON, up.URL)
	channelCall(t, h, "POST", channelsPath, in, 201)
	v := channelCall(t, h, "POST", channelPath+"/test", trialBody, 200)
	if v.State != "failed" || v.Version != 2 {
		t.Fatal("rate-limited trial did not record failure")
	}
	channelCall(t, h, "POST", channelPath+"/test", `{"version":2,"model":"one","confirm_usage":true}`, 429)
	if hits.Load() != 1 {
		t.Fatal("another alias bypassed the channel cooldown")
	}

	other := strings.NewReplacer("first", "second", "private-vendor-key", "private-other-key").Replace(in)
	if call(h, "POST", channelsPath, "ADMIN", other).Code != 201 ||
		call(h, "POST", channelsPath+"/second/test", "ADMIN", trialBody).Code != 200 || hits.Load() != 2 {
		t.Fatal("trial cooldown affected another channel")
	}
}

func TestChannelCheckEditRace(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) { testChannelCheckEditRace(t, status) })
	}
}

func testChannelCheckEditRace(t *testing.T, upstreamStatus int) {
	g, h := newChannelGateway(t)
	started, finish := make(chan struct{}), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer private-rotated" {
			respond(w, 200, map[string]string{"status": "completed"})
			return
		}
		close(started)
		select {
		case <-finish:
		case <-r.Context().Done():
		}
		if upstreamStatus == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(upstreamStatus)
			return
		}
		respond(w, 200, map[string]string{"status": "completed"})
	}))
	defer up.Close()
	in := fmt.Sprintf(channelJSON, up.URL)
	channelCall(t, h, "POST", channelsPath, in, 201)
	code := make(chan int, 1)
	go func() { code <- call(h, "POST", channelPath+"/test", "ADMIN", trialBody).Code }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(finish)
		t.Fatal("trial did not start")
	}
	channelCall(t, h, "POST", channelPath+"/test", trialBody, 429)
	update := strings.Replace(in, `"secret":"private-vendor-key"`, `"version":1,"secret":"private-rotated"`, 1)
	edit := channelCall(t, h, "PUT", channelPath, update, 200)
	close(finish)
	if edit.Active != 1 {
		t.Error("edit response lost trial in flight")
	}
	if <-code != 409 {
		t.Fatal("stale verification accepted")
	}
	channelCall(t, h, "POST", channelPath+"/enable", `{"version":2}`, 409)
	var status struct{ Channels []channelView }
	if json.Unmarshal(call(h, "GET", "/admin/api/status", "ADMIN", "").Body.Bytes(), &status) != nil || status.Channels[0].State != "pending" || g.pool.Status().Seats[0].Active != 0 {
		t.Fatal("stale verification published or lease leaked")
	}
	channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "1", "2", 1), 200)
}

func TestChannelChatTrialTokenLimit(t *testing.T) {
	for _, field := range []string{"max_completion_tokens", "max_tokens"} {
		t.Run(field, func(t *testing.T) {
			_, h := newChannelGateway(t)
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body map[string]json.RawMessage
				if json.NewDecoder(r.Body).Decode(&body) != nil || string(body[field]) != "16" ||
					(body["max_tokens"] != nil && body["max_completion_tokens"] != nil) {
					w.WriteHeader(400)
					return
				}
				respond(w, 200, map[string]any{"choices": []any{map[string]string{"finish_reason": "stop"}}})
			}))
			defer up.Close()
			in := strings.Replace(fmt.Sprintf(channelJSON, up.URL), "responses", "chat_completions", 1)
			channelCall(t, h, "POST", channelsPath, in, 201)
			trial := func(name string) string {
				return strings.Replace(trialBody, "{", `{"token_limit_field":"`+name+`",`, 1)
			}
			channelCall(t, h, "POST", channelPath+"/test", trial("unrecognized"), 400)
			if calls.Load() != 0 {
				t.Fatal("invalid field triggered a trial")
			}
			body := trialBody
			if field == "max_tokens" {
				body = trial(field)
			}
			v := channelCall(t, h, "POST", channelPath+"/test", body, 200)
			if v.State != "verified" || calls.Load() != 1 {
				t.Fatal("expected one successful request with the selected limit")
			}
			channelCall(t, h, "POST", channelPath+"/enable", `{"version":2}`, 200)
		})
	}
}

func TestChannelTrialCooldownFollowsConnection(t *testing.T) {
	for _, change := range []string{"secret", "url", "mapping", "trailing-slash", "secret-with-rpm"} {
		t.Run(change, func(t *testing.T) {
			_, h := newChannelGateway(t)
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					w.Header().Set("Retry-After", "3600")
					w.WriteHeader(429)
					return
				}
				respond(w, 200, map[string]string{"status": "completed"})
			}))
			defer up.Close()
			in := fmt.Sprintf(channelJSON, up.URL)
			if change == "secret-with-rpm" {
				in = strings.Replace(in, `"rpm":0`, `"rpm":1`, 1)
			}
			channelCall(t, h, "POST", channelsPath, in, 201)
			if v := channelCall(t, h, "POST", channelPath+"/test", trialBody, 200); v.State != "failed" {
				t.Fatal("expected a rate-limited trial")
			}
			edit := strings.Replace(in, "{", `{"version":2,`, 1)
			switch change {
			case "secret", "secret-with-rpm":
				edit = strings.Replace(edit, "private-vendor-key", "private-rotated", 1)
			case "url":
				edit = strings.Replace(edit, "/v1", "/other/v1", 1)
			case "mapping":
				edit = strings.Replace(edit, "org/m1", "org/new", 1)
			case "trailing-slash":
				edit = strings.Replace(edit, "/v1", "/v1/", 1)
			}
			channelCall(t, h, "PUT", channelPath, edit, 200)
			next := strings.Replace(trialBody, "1", "3", 1)
			if change == "secret" || change == "url" {
				if v := channelCall(t, h, "POST", channelPath+"/test", next, 200); v.State != "verified" || calls.Load() != 2 {
					t.Fatal("replacement did not reach upstream")
				}
			} else {
				channelCall(t, h, "POST", channelPath+"/test", next, 429)
				if calls.Load() != 1 {
					t.Fatal("edit reset the channel budget or unchanged vendor cooldown")
				}
			}
		})
	}
}

func TestChannelCheckCooldownTracksConnection(t *testing.T) {
	for _, change := range []string{"credential", "endpoint"} {
		t.Run(change, func(t *testing.T) {
			_, h := newChannelGateway(t)
			var hits atomic.Int32
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) == 1 {
					w.Header().Set("Retry-After", "60")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				respond(w, 200, map[string]string{"status": "completed"})
			})
			up := httptest.NewServer(handler)
			defer up.Close()
			in := fmt.Sprintf(channelJSON, up.URL)
			channelCall(t, h, "POST", channelsPath, in, 201)
			channelCall(t, h, "POST", channelPath+"/test", trialBody, 200)

			// A model edit must not clear the vendor's cooldown.
			edit := strings.NewReplacer(`"secret":"private-vendor-key"`, `"version":2`, "org/m2", "org/m3").Replace(in)
			channelCall(t, h, "PUT", channelPath, edit, 200)
			channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "1", "3", 1), 429)

			rotate := strings.Replace(edit, `"version":2`, `"version":3,"secret":"private-vendor-key"`, 1)
			if change == "credential" {
				rotate = strings.Replace(rotate, "private-vendor-key", "private-rotated", 1)
			} else {
				other := httptest.NewServer(handler)
				defer other.Close()
				rotate = strings.Replace(rotate, up.URL, other.URL, 1)
			}
			channelCall(t, h, "PUT", channelPath, rotate, 200)
			v := channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "1", "4", 1), 200)
			if v.State != "verified" || hits.Load() != 2 {
				t.Fatal("stale cooldown or unexpected upstream call")
			}
		})
	}
}
