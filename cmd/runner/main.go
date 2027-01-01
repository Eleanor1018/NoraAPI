// Command runner executes the official CLI in an isolated environment.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/codex"
	"github.com/Eleanor1018/NoraAPI/internal/serve"
	"github.com/Eleanor1018/NoraAPI/internal/textcli"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type verifiedRunner interface {
	worker.Runner
	account.Provider
	Verify(context.Context) error
}

func selectCLI(provider, mode string) (verifiedRunner, error) {
	email := strings.TrimSpace(os.Getenv("NORA_ACCOUNT_EMAIL"))
	if mode == "" || mode != account.Mode(provider, mode) {
		return nil, errors.New("unsupported CLI or NORA_AUTH_MODE")
	}
	if mode == account.Subscription && email == "" {
		return nil, errors.New("subscription requires NORA_ACCOUNT_EMAIL")
	}
	if provider == "codex" {
		plan := os.Getenv("NORA_CODEX_PLAN")
		if plan != account.Plan(plan) {
			return nil, errors.New("unknown NORA_CODEX_PLAN")
		}
		return codex.Runner{Binary: "codex", Account: email, ExpectedPlan: plan}, nil
	}
	if provider == "antigravity" {
		home := os.Getenv("NORA_CLI_HOME")
		if !filepath.IsAbs(home) || os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("GOOGLE_API_KEY") != "" || os.Getenv("GOOGLE_APPLICATION_CREDENTIALS") != "" {
			return nil, errors.New("antigravity requires an absolute NORA_CLI_HOME and no Google API credentials")
		}
		return textcli.Runner{Provider: provider, Binary: "agy", Account: email, Home: filepath.Clean(home)}, nil
	}
	keyName := "ANTHROPIC_API_KEY"
	if provider == "gemini" {
		keyName = "GEMINI_API_KEY"
	}
	key, home := os.Getenv(keyName), os.Getenv("NORA_CLI_HOME")
	cli := textcli.Runner{Provider: provider, Binary: provider}
	if mode == account.Subscription {
		if key != "" || !filepath.IsAbs(home) {
			return nil, errors.New("subscription requires an absolute NORA_CLI_HOME and no provider API key")
		}
		cli.Home, cli.Account = filepath.Clean(home), email
	} else {
		if home != "" || key == "" {
			return nil, errors.New("api_key requires " + keyName + " and no NORA_CLI_HOME")
		}
		cli.Key = key
	}
	return cli, nil
}

func runnerIdentity(provider string, verify bool) (worker.Identity, error) {
	id := worker.Identity{
		AntigravityMCP: os.Getenv("NORA_AGY_MCP_TOOLS") == "1",
		ClaudeSDK:      os.Getenv("NORA_CLAUDE_SDK_TOOLS") == "1",
		AuthMode:       os.Getenv("NORA_AUTH_MODE"), Provider: provider, ID: os.Getenv("NORA_WORKER_ID"),
		Seat: os.Getenv("NORA_SEAT"), Model: os.Getenv("NORA_MODEL"),
	}
	if raw := os.Getenv("NORA_MODELS"); raw != "" {
		id.Models = strings.Split(raw, ",")
		for i := range id.Models {
			id.Models[i] = strings.TrimSpace(id.Models[i])
		}
	}
	// Keep the legacy login-only check when no model was requested.
	if verify && !id.AntigravityMCP && !id.ClaudeSDK && id.Model == "" && id.Models == nil {
		id.AuthMode = account.Mode(provider, id.AuthMode)
		return id, nil
	}
	return id.Canonical()
}

func verifySubscription(a account.Snapshot, id worker.Identity) error {
	if a.Login != account.Verified || !a.ValidFor(id.ModelIDs()) {
		return errors.New("could not verify the subscription login")
	}
	plan := os.Getenv("NORA_CODEX_PLAN")
	if id.Provider == "antigravity" || (id.Provider == "codex" && plan != "") {
		if a.Blocked() || (id.Provider == "codex" && a.Plan != plan) {
			return errors.New("could not confirm subscription plan or allowance")
		}
		for _, model := range id.ModelIDs() {
			if listed := a.ListedFor(model); listed == nil || !*listed {
				return errors.New("could not confirm availability of all requested models")
			}
		}
	}
	return nil
}

func run() {
	provider := flag.String("provider", "codex", "CLI to run: codex, claude, gemini or antigravity")
	addr := flag.String("listen", "127.0.0.1:8090", "private HTTP listen address")
	connect := flag.String("connect", "", "gateway origin for outbound-only operation")
	verify := flag.Bool("verify", false, "check CLI setup and subscription identity, then exit")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	id, err := runnerIdentity(*provider, *verify)
	if err != nil {
		log.Fatal(err)
	}
	secret := os.Getenv("NORA_WORKER_KEY")
	cli, err := selectCLI(*provider, id.AuthMode)
	if err != nil {
		log.Fatal(err)
	}
	if !*verify && (id.ID == "" || id.Seat == "" || len(secret) < 32) {
		log.Fatal("runner requires worker identity, model, seat and a dedicated key")
	}
	if err := startRunner(ctx, cli, id, secret, *connect, *addr, *verify); err != nil {
		log.Fatal(err)
	}
}

func reuseCodex(r codex.Runner) (codex.Runner, error) {
	raw, set := os.LookupEnv("NORA_CODEX_MAX_THREADS")
	if !set {
		return r.WithReuse(), nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return codex.Runner{}, errors.New("thread limit must be an integer")
	}
	return r.WithThreadLimit(n)
}

func startRunner(ctx context.Context, cli verifiedRunner, id worker.Identity, secret, connect, addr string, verifyOnly bool) error {
	// The monitor can borrow Verify's empty server and recheck the account.
	// Register Close first so the monitor stops before the profile is released.
	if r, ok := cli.(codex.Runner); ok && !verifyOnly && id.AuthMode == account.Subscription && os.Getenv("NORA_CODEX_REUSE") == "1" {
		warm, err := reuseCodex(r)
		if err != nil {
			return fmt.Errorf("NORA_CODEX_MAX_THREADS: %w", err)
		}
		defer warm.Close()
		cli = warm
	}
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	err := cli.Verify(startup)
	if verifyOnly && err == nil && id.AuthMode == account.Subscription {
		var a account.Snapshot
		a, err = cli.ProbeModels(startup, id.ModelIDs(), nil)
		if err == nil {
			err = verifySubscription(a, id)
		}
	}
	cancel()
	if err != nil {
		return fmt.Errorf("%s CLI setup failed: %w", id.Provider, err)
	}
	if verifyOnly {
		return nil
	}
	if id.Provider == "antigravity" {
		r, ok := cli.(textcli.Runner)
		if !ok || id.AuthMode != account.Subscription {
			return errors.New("Antigravity requires a subscription")
		}
		if os.Getenv("NORA_AGY_REUSE") == "1" {
			r = r.WithAgyReuse()
		}
		if id.AntigravityMCP {
			r = r.WithAgyMCP()
		}
		defer r.Close()
		cli = r
	}
	if id.ClaudeSDK {
		r, ok := cli.(textcli.Runner)
		if !ok || id.Provider != "claude" || id.AuthMode != account.Subscription {
			return errors.New("Claude SDK requires a Claude subscription")
		}
		enabled := r.WithClaudeSDK()
		defer enabled.Close()
		cli = enabled
	}
	var executor worker.Runner = cli
	if id.AuthMode == account.Subscription {
		monitor := account.MonitorModels(ctx, cli, id.Provider, id.ModelIDs(), account.RefreshInterval)
		defer monitor.Close()
		executor = monitor
	}
	handler := worker.Handler(id, secret, executor)
	if connect != "" {
		return tunnel.Connect(ctx, connect, id.ID, secret, handler)
	}
	return serve.HTTP(ctx, addr, handler)
}
