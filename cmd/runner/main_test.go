package main

import (
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/textcli"
)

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
