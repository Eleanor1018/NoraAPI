// Command runner executes the official CLI in an isolated environment.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/codex"
	"github.com/Eleanor1018/NoraAPI/internal/serve"
	"github.com/Eleanor1018/NoraAPI/internal/textcli"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type verifiedRunner interface {
	worker.Runner
	Verify(context.Context) error
}

func selectCLI(provider string) (verifiedRunner, error) {
	switch provider {
	case "codex":
		email := os.Getenv("NORA_ACCOUNT_EMAIL")
		if email == "" {
			return nil, errors.New("codex requires the expected NORA_ACCOUNT_EMAIL and a dedicated CODEX_HOME")
		}
		return codex.Runner{Binary: "codex", Account: email}, nil
	case "claude":
		return textcli.Runner{Provider: provider, Binary: "claude", Key: os.Getenv("ANTHROPIC_API_KEY")}, nil
	case "gemini":
		return textcli.Runner{Provider: provider, Binary: "gemini", Key: os.Getenv("GEMINI_API_KEY")}, nil
	default:
		return nil, errors.New("unsupported CLI, choose codex, claude or gemini")
	}
}

func run() {
	provider := flag.String("provider", "codex", "CLI to run: codex, claude or gemini")
	addr := flag.String("listen", "127.0.0.1:8090", "private HTTP listen address")
	connect := flag.String("connect", "", "gateway origin for outbound-only operation")
	verify := flag.Bool("verify", false, "check CLI setup and, for Codex, account identity, then exit")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	id := worker.Identity{Provider: *provider, ID: os.Getenv("NORA_WORKER_ID"), Seat: os.Getenv("NORA_SEAT"), Model: os.Getenv("NORA_MODEL")}
	secret := os.Getenv("NORA_WORKER_KEY")
	cli, err := selectCLI(*provider)
	if err != nil {
		log.Fatal(err)
	}
	if !*verify && (id.ID == "" || id.Seat == "" || id.Model == "" || len(secret) < 32) {
		log.Fatal("runner requires worker identity, model, seat and a dedicated key")
	}
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = cli.Verify(startup)
	if c, ok := cli.(codex.Runner); ok && *verify && err == nil {
		err = c.CheckLogin(startup)
	}
	cancel()
	if err != nil {
		log.Fatal(*provider, " CLI setup failed: ", err)
	}
	if *verify {
		return
	}
	if err := serveRunner(ctx, cli, id, secret, *connect, *addr); err != nil {
		log.Fatal(err)
	}
}

func serveRunner(ctx context.Context, cli worker.Runner, id worker.Identity, secret, connect, addr string) error {
	executor := cli
	if c, ok := cli.(codex.Runner); ok {
		monitor := c.Monitor(ctx, id.Model)
		defer monitor.Close()
		executor = monitor
	}
	handler := worker.Handler(id, secret, executor)
	if connect != "" {
		return tunnel.Connect(ctx, connect, id.ID, secret, handler)
	}
	return serve.HTTP(ctx, addr, handler)
}
