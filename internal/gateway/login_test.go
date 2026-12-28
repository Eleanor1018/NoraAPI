package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
)

const (
	loginEmail    = "owner@example.test"
	loginPassword = "dummy password"
	loginBody     = `{"account":"` + loginEmail + `","password":"` + loginPassword + `"}`
)

func loginGateway(t *testing.T) *Gateway {
	t.Helper()
	tokens(t)
	g, err := Load(strings.NewReader(bootstrap))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestAdminTokenMode(t *testing.T) {
	g := loginGateway(t)
	if err := g.ConfigureAccount(""); err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	out := call(h, "GET", "/admin/api/auth", "", "")
	if out.Code != 200 || strings.TrimSpace(out.Body.String()) != `{"mode":"token"}` {
		t.Fatal("unexpected token mode discovery")
	}
	if call(h, "GET", "/admin/api/status", "ADMIN", "").Code != 200 ||
		call(h, "POST", "/admin/api/login", "ADMIN", loginBody).Code != 404 {
		t.Fatal("expected only operator token access")
	}
}

func TestConfigureAccountRejectsBadFile(t *testing.T) {
	g := loginGateway(t)
	path := filepath.Join(t.TempDir(), "admin.json")
	if err := g.ConfigureAccount(path); err == nil {
		t.Fatal("accepted missing account file")
	}
	if err := os.WriteFile(path, []byte(loginBody), 0600); err != nil {
		t.Fatal(err)
	}
	if err := g.ConfigureAccount(path); err == nil || strings.Contains(err.Error(), loginPassword) {
		t.Fatal("expected a safe error for a plaintext account file")
	}
}

func accountGateway(t *testing.T) *Gateway {
	t.Helper()
	g := loginGateway(t)
	account, err := auth.NewAccount(loginEmail, loginPassword)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(account)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "admin.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := g.ConfigureAccount(path); err != nil {
		t.Fatal(err)
	}
	return g
}

func postLogin(h http.Handler, body, media, site string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/admin/api/login", strings.NewReader(body))
	r.Header.Set("Content-Type", media)
	r.Header.Set("Sec-Fetch-Site", site)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, r)
	return out
}

func TestAdminAccountSession(t *testing.T) {
	g := accountGateway(t)
	h := g.Handler(nil)
	out := call(h, "GET", "/admin/api/auth", "", "")
	if out.Code != 200 || strings.TrimSpace(out.Body.String()) != `{"mode":"account"}` {
		t.Fatal("unexpected account mode discovery")
	}
	for _, body := range []string{
		strings.Replace(loginBody, loginEmail, "unknown@example.test", 1),
		strings.Replace(loginBody, loginPassword, "incorrect", 1),
	} {
		out := postLogin(h, body, "application/json", "same-origin")
		if out.Code != 401 || strings.TrimSpace(out.Body.String()) != `{"error":{"message":"Unauthorized"}}` {
			t.Fatal("incorrect credentials must return a generic error")
		}
	}
	out = postLogin(h, loginBody, "application/json; charset=utf-8", "same-origin")
	var session struct{ Token string }
	if out.Code != 200 || out.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(out.Body.Bytes(), &session) != nil || session.Token == "" {
		t.Fatal("expected a non-cacheable session response")
	}
	t.Setenv("SESSION", session.Token)
	status := call(h, "GET", "/admin/api/status", "SESSION", "")
	if status.Code != 200 || call(h, "GET", "/v1/models", "SESSION", "").Code != 401 {
		t.Fatal("session must grant admin access only")
	}
	for _, secret := range []string{loginEmail, loginPassword, g.login.account.PasswordHash, os.Getenv("ADMIN")} {
		if strings.Contains(out.Body.String(), secret) || strings.Contains(status.Body.String(), secret) {
			t.Fatal("login or status exposed administrator credentials")
		}
	}
	if strings.Contains(status.Body.String(), session.Token) {
		t.Fatal("status exposed session token")
	}
	if call(h, "POST", "/admin/api/logout", "SESSION", "").Code != 204 ||
		call(h, "GET", "/admin/api/status", "SESSION", "").Code != 401 ||
		call(h, "GET", "/admin/api/status", "ADMIN", "").Code != 200 {
		t.Fatal("logout must revoke the session and preserve operator access")
	}
}

func TestAdminLoginRestrictions(t *testing.T) {
	g := accountGateway(t)
	h := g.Handler(nil)
	if got := postLogin(h, loginBody, "application/json", "cross-site").Code; got != 403 {
		t.Fatalf("cross-site login: got %d, want 403", got)
	}
	if got := postLogin(h, loginBody, "text/plain", "same-origin").Code; got != 415 {
		t.Fatalf("non-JSON login: got %d, want 415", got)
	}
	if cap(g.login.slots) != 2 {
		t.Fatalf("password verification slots: got %d, want 2", cap(g.login.slots))
	}
	for range cap(g.login.slots) {
		g.login.slots <- struct{}{}
	}
	if got := postLogin(h, loginBody, "application/json", "same-origin").Code; got != 429 {
		t.Fatalf("all slots occupied: got %d, want 429", got)
	}
	for range cap(g.login.slots) {
		<-g.login.slots
	}
	// Refuse all attempts without depending on how quickly tokens refill.
	g.login.attempts.SetBurst(0)
	if got := postLogin(h, loginBody, "application/json", "same-origin").Code; got != 429 {
		t.Fatalf("rate limited: got %d, want 429", got)
	}
}

func TestEdgeConsoleSession(t *testing.T) {
	g := accountGateway(t)
	h := g.Handler(nil)
	session := "Bearer " + g.login.sessions.Issue()
	operator := "Bearer " + os.Getenv("ADMIN")
	request := func(method, path string, values []string, direct string) int {
		t.Helper()
		r := httptest.NewRequest(method, "/admin/api/"+path, nil)
		for _, v := range values {
			r.Header.Add("X-Nora-Console-Session", v)
		}
		if direct != "" {
			r.Header.Set("Authorization", direct)
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		return out.Code
	}
	for _, tc := range []struct {
		name   string
		edge   []string
		direct string
		want   int
	}{
		{"proxy session", []string{session}, "", 200},
		{"operator through proxy", []string{operator}, "", 401},
		{"no bearer", []string{strings.TrimPrefix(session, "Bearer ")}, "", 401},
		{"duplicate", []string{session, session}, "", 401},
		{"mixed", []string{session}, operator, 401},
		{"empty mixed", []string{""}, operator, 401},
		{"local operator", nil, operator, 200},
	} {
		if got := request("GET", "status", tc.edge, tc.direct); got != tc.want {
			t.Errorf("%s: got %d want %d", tc.name, got, tc.want)
		}
	}
	if request("POST", "logout", []string{session}, "") != 204 || request("GET", "status", []string{session}, "") != 401 {
		t.Fatal("proxy logout failed to invalidate the session")
	}
	h = loginGateway(t).Handler(nil)
	if request("GET", "status", []string{"Bearer " + os.Getenv("ADMIN")}, "") != 401 {
		t.Fatal("token-only deployment accepted a proxy credential")
	}
}
