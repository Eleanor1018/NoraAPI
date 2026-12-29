package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/codex"
	"github.com/Eleanor1018/NoraAPI/internal/textcli"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

func TestInvalidCodexThreadLimitStopsBeforeVerify(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("NORA_CODEX_REUSE", "1")
	id := worker.Identity{Provider: "codex", AuthMode: account.Subscription}
	for _, raw := range []string{"", "-1", "0", "17", "1.5", "invalid", "99999999999999999999"} {
		t.Setenv("NORA_CODEX_MAX_THREADS", raw)
		err := startRunner(t.Context(), codex.Runner{}, id, "", "", "", false)
		if err == nil || !strings.Contains(err.Error(), "NORA_CODEX_MAX_THREADS") {
			t.Errorf("thread limit %q: %v", raw, err)
		}
	}
}

func TestExplicitSubscription(t *testing.T) {
	for provider, keyName := range map[string]string{"claude": "ANTHROPIC_API_KEY", "gemini": "GEMINI_API_KEY"} {
		t.Run(provider, func(t *testing.T) {
			t.Setenv(keyName, "test-key")
			t.Setenv("NORA_CLI_HOME", "")
			t.Setenv("NORA_ACCOUNT_EMAIL", "")
			cli, err := selectCLI(provider, account.Mode(provider, ""))
			if err != nil || cli.(textcli.Runner).Key != "test-key" {
				t.Fatal("legacy API mode", err)
			}
			t.Setenv("NORA_CLI_HOME", t.TempDir())
			t.Setenv("NORA_ACCOUNT_EMAIL", "test@example.org")
			for _, mode := range []string{"", account.APIKey, account.Subscription, "unknown"} {
				if _, err := selectCLI(provider, mode); err == nil {
					t.Fatalf("accepted ambiguous credentials: %s", mode)
				}
			}
			t.Setenv(keyName, "")
			cli, err = selectCLI(provider, account.Subscription)
			if err != nil || cli.(textcli.Runner).Account != "test@example.org" {
				t.Fatal("subscription mode", err)
			}
			t.Setenv("NORA_ACCOUNT_EMAIL", "")
			if _, err := selectCLI(provider, account.Subscription); err == nil {
				t.Fatal("missing identity")
			}
		})
	}
	if account.Mode("codex", "") != account.Subscription || account.Mode("codex", "api_key") != "" || account.Mode("unknown", "subscription") != "" {
		t.Fatal("unexpected default")
	}
}

func TestAntigravitySubscription(t *testing.T) {
	const p = "antigravity"
	t.Setenv("NORA_ACCOUNT_EMAIL", "test@example.org")
	t.Setenv("NORA_CLI_HOME", t.TempDir())
	for _, k := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_APPLICATION_CREDENTIALS"} {
		t.Setenv(k, "")
	}
	r, err := selectCLI(p, account.Mode(p, ""))
	if err != nil || r.(textcli.Runner).Binary != "agy" || r.(textcli.Runner).Key != "" || r.(textcli.Runner).Account != "test@example.org" {
		t.Fatal(err)
	}
	if _, err := selectCLI(p, account.APIKey); err == nil {
		t.Fatal("accepted API mode")
	}
	for k, v := range map[string]string{"NORA_ACCOUNT_EMAIL": "", "NORA_CLI_HOME": "relative", "GEMINI_API_KEY": "test", "GOOGLE_API_KEY": "test", "GOOGLE_APPLICATION_CREDENTIALS": "path"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := selectCLI(p, account.Subscription); err == nil {
				t.Fatal("accepted conflicting configuration")
			}
		})
	}
}

func TestRunnerModels(t *testing.T) {
	t.Setenv("NORA_AUTH_MODE", "")
	t.Setenv("NORA_MODEL", "")
	t.Setenv("NORA_MODELS", "gemini-z, gemini-a")
	id, err := runnerIdentity("antigravity", false)
	if err != nil || !slices.Equal(id.Models, []string{"gemini-a", "gemini-z"}) || id.Model != "" {
		t.Fatal(id, err)
	}
	a := account.Snapshot{Login: account.Verified, CheckedAt: 1, ModelListings: map[string]bool{"gemini-a": true, "gemini-z": false}}
	if verifySubscription(a, id) == nil {
		t.Fatal("verified only one model")
	}
	a.ModelListings["gemini-z"] = true
	if err := verifySubscription(a, id); err != nil {
		t.Fatal(err)
	}
	if _, err := runnerIdentity("gemini", false); err == nil {
		t.Fatal("API key runner accepted multiple models")
	}
	t.Setenv("NORA_MODEL", "old")
	if _, err := runnerIdentity("codex", true); err == nil {
		t.Fatal("ambiguous model grant")
	}
	t.Setenv("NORA_MODELS", "")
	id, err = runnerIdentity("codex", false)
	if err != nil || id.Model != "old" || id.Models != nil {
		t.Fatal(id, err)
	}
	t.Setenv("NORA_MODEL", "")
	for _, raw := range []string{"", ",", "a,", "a,a", "a,*", "--option"} {
		t.Setenv("NORA_MODELS", raw)
		if _, err := runnerIdentity("codex", false); err == nil {
			t.Fatal("accepted", raw)
		}
	}
}
