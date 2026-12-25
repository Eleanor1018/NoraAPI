package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStaticSharedAPI(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "test-credential")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if r.Header.Get("Authorization") != "Bearer test-credential" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid request")
		}
		respond(w, 200, map[string]string{"model": body.Model, "status": "completed"})
	}))
	defer up.Close()
	conf := strings.Replace(fmt.Sprintf(apiOnly, up.URL), `"model":"paid"`, `"models":[{"model":"a","upstream_model":"org/first"},{"model":"b"}]`, 1)
	conf = strings.Replace(conf, `"upstream_model":"org/model",`, "", 1)
	for _, bad := range []string{
		strings.Replace(conf, `"model":"b"`, `"model":"a"`, 1),
		strings.Replace(conf, `"model":"b"`, `"model":"a b"`, 1),
		strings.Replace(conf, `"models":`, `"model":"extra","models":`, 1),
		strings.Replace(conf, `"responses"`, `"gemini"`, 1),
	} {
		if _, err := Load(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted conflicting API models")
		}
	}
	g, err := Load(strings.NewReader(conf))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	for name, upstream := range map[string]string{"a": "org/first", "b": "b"} {
		resp := call(h, "POST", "/v1/responses", "KEY", `{"model":"`+name+`","input":"test"}`)
		if resp.Code != 200 || !strings.Contains(resp.Body.String(), `"model":"`+upstream+`"`) {
			t.Fatal(resp.Code, resp.Body)
		}
	}
	p := requestLog(t, h, "", "test-credential", up.URL, "org/first")
	if len(p.Items) != 2 || p.Items[0].Model == p.Items[1].Model || p.Items[0].Backend != "direct" || p.Items[1].Backend != "direct" {
		t.Fatal("lost public model attribution")
	}
}

const channelsPath = "/admin/api/channels"
const channelPath = channelsPath + "/first"
const channelJSON = `{"id":"first","seat":"s","provider":"vendor","protocol":"responses","base_url":"%s/v1","secret":"private-vendor-key","capacity":1,"rpm":0,"models":[{"model":"one","upstream_model":"org/m1"},{"model":"two","upstream_model":"org/m2"}]}`

func channelCall(t *testing.T, h http.Handler, method, path, body string, code int) channelView {
	t.Helper()
	resp := call(h, method, path, "ADMIN", body)
	if resp.Code != code || strings.Contains(resp.Body.String(), "private-") || strings.Contains(resp.Body.String(), "127.0.0.1") {
		t.Fatalf("%s %s: expected %d, got %d or unredacted body", method, path, code, resp.Code)
	}
	var v channelView
	if code == 200 || code == 201 {
		if err := json.Unmarshal(resp.Body.Bytes(), &v); err != nil || v.ID != "first" || v.Version == 0 {
			t.Fatal("channel response", err)
		}
	}
	return v
}

func newChannelGateway(t *testing.T) (*Gateway, http.Handler) {
	t.Helper()
	tokens(t)
	g, err := Load(strings.NewReader(strings.Replace(config, `"capacity":1`, `"capacity":4`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	return g, g.Handler(nil)
}

func TestChannelSafeChange(t *testing.T) {
	g, h := newChannelGateway(t)
	in := fmt.Sprintf(channelJSON, "https://vendor.invalid")
	if call(h, "POST", channelsPath, "KEY", in).Code != 401 {
		t.Fatal("accepted client key")
	}
	for _, bad := range []string{
		strings.Replace(in, `"one"`, `"model"`, 1),
		strings.Replace(in, `"one"`, `"two"`, 1),
		strings.Replace(in, `"secret":`, `"pending":false,"secret":`, 1),
		strings.Replace(in, `"secret":`, `"secret_env":"ADMIN","secret":`, 1),
		strings.Replace(in, `https://vendor.invalid`, `https://private-key@vendor.invalid`, 1),
	} {
		channelCall(t, h, "POST", channelsPath, bad, 400)
	}
	if v := channelCall(t, h, "POST", channelsPath, in, 201); v.Version != 1 || v.State != "pending" {
		t.Fatal("not pending")
	}
	channelCall(t, h, "POST", channelsPath, in, 409)
	channelCall(t, h, "POST", channelPath+"/enable", `{"version":1}`, 409)
	channelCall(t, h, "POST", "/admin/api/workers/first/activate", "", 409)
	if len(g.pool.Models("s")) != 1 || call(h, "POST", "/v1/responses", "KEY", `{"model":"one"}`).Code != 404 {
		t.Fatal("pending API published")
	}
	update := strings.Replace(in, `"secret":"private-vendor-key"`, `"version":1`, 1)
	channelCall(t, h, "PUT", channelPath, strings.Replace(update, "vendor.invalid", "attacker.invalid", 1), 400)
	v := channelCall(t, h, "PUT", channelPath, strings.Replace(update, "org/m1", "org/m3", 1), 200)
	if v.Version != 2 || v.State != "pending" || v.Models[0].UpstreamModel != "org/m3" {
		t.Fatal("edit failed")
	}
	channelCall(t, h, "PUT", channelPath, update, 409)
	channelCall(t, h, "POST", channelPath+"/disable", `{"version":2}`, 200)
	status := call(h, "GET", "/admin/api/status", "ADMIN", "").Body.String()
	if strings.Contains(status, "vendor.invalid") || strings.Contains(status, "private-") || !strings.Contains(status, `"state":"disabled"`) || !strings.Contains(status, `"pending":[]`) {
		t.Fatal("unsafe status or legacy activation")
	}
}

func TestReplicaSpecificMappingAndSharedCooldown(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "first-credential")
	t.Setenv("OTHER", "second-credential")
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("request")
			return
		}
		switch calls.Add(1) {
		case 1:
			if body.Model != "org/first" || r.Header.Get("Authorization") != "Bearer first-credential" {
				t.Error("wrong first target")
			}
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(429)
		case 2:
			if body.Model != "org/second" || r.Header.Get("Authorization") != "Bearer second-credential" {
				t.Error("wrong second target")
			}
			respond(w, 200, map[string]string{"status": "completed"})
		default:
			t.Error("cooldown did not cover sibling models")
		}
	}))
	defer up.Close()
	entry := fmt.Sprintf(apiEntry, up.URL)
	first := strings.Replace(strings.Replace(entry, `"model":"paid"`, `"models":[{"model":"paid","upstream_model":"org/first"},{"model":"other"}]`, 1), `"upstream_model":"org/model",`, "", 1)
	second := strings.NewReplacer(`"direct"`, `"second"`, "UPSTREAM", "OTHER", "org/model", "org/second").Replace(entry)
	cfg := strings.Replace(fmt.Sprintf(apiOnly, up.URL), entry, first+","+second, 1)
	g, err := Load(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	run := func(name string) int { return call(h, "POST", "/v1/responses", "KEY", `{"model":"`+name+`"}`).Code }
	if run("paid") != 429 || calls.Load() != 1 || run("other") != 429 || calls.Load() != 1 || run("paid") != 200 || calls.Load() != 2 {
		t.Fatal("shared health or replica dispatch failed")
	}
}
