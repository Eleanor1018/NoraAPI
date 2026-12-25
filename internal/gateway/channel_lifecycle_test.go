package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestChannelWithdrawDuringStream(t *testing.T) {
	for _, action := range []string{"disable", "rotate"} {
		t.Run(action, func(t *testing.T) {
			g, h := newChannelGateway(t)
			var hits atomic.Int32
			started, finish := make(chan struct{}), make(chan struct{})
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				var in struct{ Model, Input string }
				if json.NewDecoder(r.Body).Decode(&in) != nil {
					t.Error("request")
					return
				}
				want := "Bearer private-vendor-key"
				if in.Model == "org/replaced" {
					want = "Bearer private-rotated"
				}
				if r.Header.Get("Authorization") != want {
					t.Error("wrong key or mapping")
				}
				switch in.Input {
				case "stream":
					if in.Model != "org/m1" {
						t.Error("changed stream target")
					}
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {\"delta\":\"old\"}\n\n")
					w.(http.Flusher).Flush()
					close(started)
					<-finish
					_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
				case "queued":
					t.Error("queued request reached withdrawn connection")
				default:
					respond(w, 200, map[string]string{"status": "completed", "model": in.Model})
				}
			}))
			defer up.Close()
			defer func() {
				select {
				case <-finish:
				default:
					close(finish)
				}
			}()
			payload := fmt.Sprintf(channelJSON, up.URL)
			channelCall(t, h, "POST", channelsPath, payload, 201)
			channelCall(t, h, "POST", channelPath+"/test", trialBody, 200)
			channelCall(t, h, "POST", channelPath+"/enable", `{"version":2}`, 200)
			stream := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				stream <- call(h, "POST", "/v1/responses", "KEY", `{"model":"one","input":"stream","stream":true}`)
			}()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("stream never opened")
			}
			queued := make(chan int, 1)
			go func() { queued <- call(h, "POST", "/v1/responses", "KEY", `{"model":"two","input":"queued"}`).Code }()
			for deadline := time.Now().Add(time.Second); g.pool.Status().Queued != 1; {
				if time.Now().After(deadline) {
					t.Fatal("models did not share a slot")
				}
				time.Sleep(time.Millisecond)
			}
			if action == "disable" {
				channelCall(t, h, "POST", channelPath+"/disable", `{"version":3}`, 200)
			} else {
				updated := strings.NewReplacer(`"secret":"private-vendor-key"`, `"version":3,"secret":"private-rotated"`, "org/m2", "org/replaced").Replace(payload)
				channelCall(t, h, "PUT", channelPath, updated, 200)
			}
			select {
			case code := <-queued:
				if code != 404 {
					t.Fatal("queue rejection", code)
				}
			case <-time.After(time.Second):
				t.Fatal("withdrawal did not wake queue")
			}
			if call(h, "POST", "/v1/responses", "KEY", `{"model":"two"}`).Code != 404 || g.pool.Status().Seats[0].Active != 1 {
				t.Fatal("leaked new traffic or dropped old lease")
			}
			channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "1", "4", 1), 429)
			close(finish)
			old := <-stream
			if old.Code != 200 || !strings.Contains(old.Body.String(), "response.completed") || hits.Load() != 2 || g.pool.Status().Seats[0].Active != 0 {
				t.Fatal("stream replayed, lost or leaked")
			}
			if action == "rotate" {
				channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "1", "4", 1), 200)
				channelCall(t, h, "POST", channelPath+"/enable", `{"version":5}`, 200)
				res := call(h, "POST", "/v1/responses", "KEY", `{"model":"two"}`)
				if res.Code != 200 || !strings.Contains(res.Body.String(), "org/replaced") || hits.Load() != 4 {
					t.Fatal("new binding unavailable")
				}
			}
			requestLog(t, h, "", "private-", up.URL, "org/")
		})
	}
}

func TestChannelDurableUpgradeAndRollback(t *testing.T) {
	tokens(t)
	path := filepath.Join(t.TempDir(), "channels.db")
	g, h := loadDB(t, path)
	if call(h, "POST", "/admin/api/seats", "ADMIN", `{"id":"s","capacity":3}`).Code != 201 {
		t.Fatal("seat")
	}
	var key struct{ Key string }
	if json.Unmarshal(call(h, "POST", "/admin/api/keys", "ADMIN", `{"name":"test","seat":"s"}`).Body.Bytes(), &key) != nil {
		t.Fatal("key")
	}
	t.Setenv("CLIENT", key.Key)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-vendor-key" {
			t.Error("lost stored key")
		}
		respond(w, 200, map[string]string{"status": "completed"})
	}))
	defer up.Close()
	old := strings.NewReplacer(`"secret_env":"UPSTREAM"`, `"secret":"private-vendor-key"`, `"direct"`, `"first"`).Replace(fmt.Sprintf(apiEntry, up.URL))
	if call(h, "POST", "/admin/api/backends", "ADMIN", old).Code != 201 {
		t.Fatal("legacy")
	}
	g.db.Close()
	g, h = loadDB(t, path)
	run := func(name string) int { return call(h, "POST", "/v1/responses", "CLIENT", `{"model":"`+name+`"}`).Code }
	if run("paid") != 200 {
		t.Fatal("old config lost")
	}
	upgrade := strings.Replace(fmt.Sprintf(channelJSON, up.URL), `"secret":"private-vendor-key"`, `"version":1`, 1)
	channelCall(t, h, "PUT", channelPath, upgrade, 200)
	channelCall(t, h, "POST", channelPath+"/test", strings.Replace(trialBody, "1", "2", 1), 200)
	g.db.Close()
	g, h = loadDB(t, path)
	if run("paid") != 404 || run("one") != 404 {
		t.Fatal("test implicitly enabled route")
	}
	channelCall(t, h, "POST", channelPath+"/enable", `{"version":3}`, 200)
	g.db.Close()
	g, h = loadDB(t, path)
	if run("one") != 200 || run("two") != 200 {
		t.Fatal("enabled channel lost")
	}
	g.db.Close()
	channelCall(t, h, "POST", channelPath+"/disable", `{"version":4}`, 503)
	channelCall(t, h, "PUT", channelPath, strings.Replace(upgrade, `"version":1`, `"version":4,"secret":"private-replacement"`, 1), 503)
	if run("one") != 200 || run("two") != 200 {
		t.Fatal("failed writes replaced live channel")
	}
	g, h = loadDB(t, path)
	channelCall(t, h, "POST", channelPath+"/disable", `{"version":4}`, 200)
	g.db.Close()
	_, h = loadDB(t, path)
	if run("one") != 404 || run("two") != 404 {
		t.Fatal("disabled channel revived")
	}
	plain, err := os.ReadFile(path)
	if err != nil || bytes.Contains(plain, []byte("private-vendor-key")) {
		t.Fatal("unencrypted configuration")
	}
}

func TestChannelBudgetIncludesTrialAndAllModels(t *testing.T) {
	_, h := newChannelGateway(t)
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		respond(w, 200, map[string]string{"status": "completed"})
	}))
	defer up.Close()
	payload := strings.Replace(fmt.Sprintf(channelJSON, up.URL), `"capacity":1,"rpm":0`, `"capacity":2,"rpm":2`, 1)
	channelCall(t, h, "POST", channelsPath, payload, 201)
	channelCall(t, h, "POST", channelPath+"/test", trialBody, 200)
	channelCall(t, h, "POST", channelPath+"/enable", `{"version":2}`, 200)
	run := func(model string) int {
		return call(h, "POST", "/v1/responses", "KEY", `{"model":"`+model+`","input":"test"}`).Code
	}
	if run("one") != 200 || run("two") != 429 || hits.Load() != 2 {
		t.Fatal("activation reset trial usage or public models have separate buckets")
	}
	page := requestLog(t, h, "", "private-", up.URL)
	if len(page.Items) != 2 || page.Items[0].Model != "two" || page.Items[0].Reason != "rate_limited" || page.Items[1].Model != "one" {
		t.Fatal("incorrect channel attribution")
	}
}

func TestStandbyChannelDoesNotReservePublishedAliases(t *testing.T) {
	g, h := newChannelGateway(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"status": "completed", "output_text": "ok"})
	}))
	defer up.Close()
	payload := fmt.Sprintf(channelJSON, up.URL)
	run := func(path, body string, want int) {
		t.Helper()
		if got := call(h, "POST", path, "ADMIN", body).Code; got != want {
			t.Fatalf("%s: got %d, want %d", path, got, want)
		}
	}
	run(channelsPath, payload, 201)
	run(channelPath+"/test", trialBody, 200)
	run(channelPath+"/enable", `{"version":2}`, 200)
	next := channelsPath + "/second"
	run(channelsPath, strings.NewReplacer("first", "second", "vendor", "other").Replace(payload), 201)
	run(next+"/test", trialBody, 200)
	run(next+"/enable", `{"version":2}`, 400)
	if route, ok := g.backends.Resolve("s", "one"); !ok || route.Provider != "vendor" {
		t.Fatal("trial changed live policy")
	}
	run(channelPath+"/disable", `{"version":3}`, 200)
	if _, ok := g.backends.Resolve("s", "one"); ok {
		t.Fatal("disabled alias still published")
	}
	run(next+"/enable", `{"version":2}`, 200)
	raw, err := g.state.encode()
	if err != nil {
		t.Fatal(err)
	}
	g, err = LoadState(strings.NewReader(config), nil, raw)
	if err != nil {
		t.Fatal(err)
	}
	if route, ok := g.backends.Resolve("s", "two"); !ok || route.Provider != "other" {
		t.Fatal("wrong replica after restore")
	}
	if g.backends.Target("s", "two", "first") != nil || g.backends.Trial("first", "two") == nil {
		t.Fatal("disabled channel leaked or lost")
	}
}

func TestChannelCannotEnableOverSubscription(t *testing.T) {
	g, h := newChannelGateway(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"status": "completed", "output_text": "ok"})
	}))
	defer up.Close()
	payload := strings.Replace(fmt.Sprintf(channelJSON, up.URL), `"one"`, `"model"`, 1)
	channelCall(t, h, "POST", channelsPath, payload, 201)
	channelCall(t, h, "POST", channelPath+"/test", trialBody, 200)
	channelCall(t, h, "POST", channelPath+"/enable", `{"version":2}`, 400)
	if len(g.pool.Models("s")) != 1 || g.backends.Target("s", "model", "first") != nil {
		t.Fatal("mixed billing paths")
	}
}
