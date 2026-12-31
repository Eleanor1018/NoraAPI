package textcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Keep the real CLI in an OS sandbox. Only a test handler can open a
// single loopback port. Identity checks stay inside the child process.
func geminiOfflineRunner(t *testing.T, handler http.Handler) (Runner, string) {
	t.Helper()
	cli := os.Getenv("NORA_GEMINI_OFFLINE_CLI")
	if cli == "" || runtime.GOOS != "darwin" {
		t.Skip("on macOS point NORA_GEMINI_OFFLINE_CLI at bundle/gemini.js")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "client"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(node)+":/usr/bin:/bin")
	t.Setenv("HOME", root)
	t.Setenv("TMPDIR", root)
	cli, err = filepath.EvalSymlinks(cli)
	if err != nil || !filepath.IsAbs(cli) || filepath.Base(filepath.Dir(cli)) != "bundle" {
		t.Fatal("expected an absolute Gemini CLI path")
	}
	if err := os.Symlink(cli, filepath.Join(root, "gemini.js")); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	r := Runner{Provider: "gemini", Binary: filepath.Join(root, "gemini"), Home: filepath.Join(root, "profile"), Account: "probe@example.invalid"}
	if err := os.MkdirAll(filepath.Join(r.Home, ".gemini"), 0700); err != nil {
		t.Fatal(err)
	}
	policy := `(version 1)(allow default)(deny network*)
(deny file-read-data file-write* (subpath "/Users"))
(allow file-read-data (subpath (param "PACKAGE")))
(deny file-read-data file-write* (subpath (param "CLIENT")))`
	var endpoint string
	port := 0
	if handler != nil {
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		endpoint = server.URL
		port = server.Listener.Addr().(*net.TCPAddr).Port
		policy += fmt.Sprintf(`(allow network-outbound (remote tcp "localhost:%d"))`, port)
	}
	write(r.Binary, `#!/bin/sh
set -eu
dir=${0%/*}
script=$(/usr/bin/readlink "$dir/gemini.js")
bundle=${script%/*}
exec /usr/bin/sandbox-exec -D "PACKAGE=${bundle%/*}" -D "CLIENT=$dir/client" -p '`+policy+`' node --require "$dir/mock.cjs" "$dir/gemini.js" "$@"
`)
	write(filepath.Join(root, "mock.cjs"), fmt.Sprintf("const port = %d\n", port)+geminiHTTPFixture)
	return r, endpoint
}

const geminiOfflineLogin = `{"access_token":"expired","refresh_token":"offline-fixture","expiry_date":1}`

func geminiFixtureLogin(t *testing.T, r Runner) string {
	t.Helper()
	credentials := filepath.Join(r.Home, ".gemini", "oauth_creds.json")
	if err := os.WriteFile(credentials, []byte(geminiOfflineLogin), 0600); err != nil {
		t.Fatal(err)
	}
	return credentials
}

func TestGeminiOfflineCLI(t *testing.T) {
	r, _ := geminiOfflineRunner(t, nil)
	root := filepath.Dir(r.Binary)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const model = "gemini-2.5-pro"
	if _, err := r.Probe(ctx, model, nil); !errors.Is(err, account.ErrLogin) {
		t.Fatalf("missing login: %v", err)
	}
	credentials := geminiFixtureLogin(t, r)
	s, err := r.Probe(ctx, model, nil)
	if err != nil || s.Login != account.Verified || s.Listed == nil || !*s.Listed || s.Allowed != nil || s.Plan != "" {
		t.Fatalf("authenticated probe: %+v %v", s, err)
	}
	req := turn.Request{Model: model, Input: []json.RawMessage{json.RawMessage(`{"role":"user","content":"offline"}`)}}
	var text string
	emit := func(e turn.Event) error { text += e.Delta; return nil }
	wrong := r
	wrong.Account = "other@example.invalid"
	if err := wrong.Run(ctx, req, emit); !errors.Is(err, account.ErrMismatch) {
		t.Fatalf("wrong identity: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "requests")); !os.IsNotExist(err) {
		t.Fatal("inference attempted before verification")
	}
	if err := r.Run(ctx, req, emit); err != nil || text != "offline-response" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if data, err := os.ReadFile(credentials); err != nil || string(data) != geminiOfflineLogin {
		t.Fatal("wrote to persistent login")
	}
	if entries, err := os.ReadDir(filepath.Join(r.Home, ".gemini")); err != nil || len(entries) != 1 {
		t.Fatal("persistent profile polluted")
	}
}

const geminiHTTPFixture = `
const {PassThrough} = require('node:stream')
const {appendFileSync} = require('node:fs')
const originalFetch = global.fetch
global.fetch = async (url, opts) => {
  if (String(url).startsWith('data:')) return originalFetch(url, opts)
  if (port && String(url.url || url) === 'http://127.0.0.1:' + port + '/mcp') return originalFetch(url, opts)
  return Response.json(response(new URL(url.url || url).pathname))
}
function response(path) {
  if (path.endsWith('/token')) return {access_token:'offline',expires_in:3600}
  if (path.endsWith('/userinfo')) return {email:'probe@example.invalid'}
  if (path.endsWith('/tokeninfo')) return {scope:'test.only',expires_in:3600}
  if (path.endsWith(':loadCodeAssist')) return {currentTier:{id:'free-tier'},cloudaicompanionProject:'offline'}
  if (path.endsWith(':retrieveUserQuota')) return {buckets:[]}
  return {}
}
require('node:https').request = (url, opts, cb) => {
  if (typeof opts === 'function') cb = opts
  const path = new URL(url.path || url, 'https://offline.invalid').pathname
  if (port && path.endsWith(':streamGenerateContent')) {
    // Send only the body to the loopback fixture with no OAuth headers.
    return require('node:http').request({host:'127.0.0.1', port, method:'POST', path, agent:false}, cb)
  }
  const req = new PassThrough()
  if (cb) req.once('response', cb)
  req.resume()
  req.setTimeout = () => req
  req.abort = () => req.destroy()
  req.once('finish', () => {
    const stream = path.endsWith(':streamGenerateContent')
    if (stream) appendFileSync(__dirname + '/requests','x')
    const content = {role:'model',parts:[{text:'offline-response'}]}
    const event = {response:{candidates:[{finishReason:'STOP',index:0,content}]}}
    const body = stream ? 'data: '+JSON.stringify(event)+'\n\n' : JSON.stringify(response(path))
    const res = new PassThrough()
    res.statusCode = 200
    res.headers = {'content-type':stream?'text/event-stream':'application/json','content-length':String(Buffer.byteLength(body))}
    res.rawHeaders = Object.entries(res.headers).flat()
    res.complete = true
    req.emit('response', res)
    res.end(body)
  })
  return req
}
require('node:module').syncBuiltinESMExports()
`
