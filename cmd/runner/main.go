// Command runner executes the official CLI in an isolated environment.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/codex"
	"github.com/Eleanor1018/NoraAPI/internal/serve"
	"github.com/Eleanor1018/NoraAPI/internal/tunnel"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8090", "private HTTP listen address")
	connect := flag.String("connect", "", "gateway origin for outbound-only operation")
	verify := flag.Bool("verify", false, "verify CLI capabilities and account, then exit")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	id := worker.Identity{ID: os.Getenv("NORA_WORKER_ID"), Seat: os.Getenv("NORA_SEAT"), Model: os.Getenv("NORA_MODEL")}
	secret := os.Getenv("NORA_WORKER_KEY")
	cli := codex.Runner{Binary: "codex", Account: os.Getenv("NORA_ACCOUNT_EMAIL")}
	if cli.Account == "" || (!*verify && (id.ID == "" || id.Seat == "" || id.Model == "" || len(secret) < 32)) {
		log.Fatal("runner requires worker identity, model, seat, account email and a dedicated key")
	}
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	err := cli.Verify(startup)
	cancel()
	if err != nil {
		log.Fatal("check CLI compatibility, dedicated CODEX_HOME and login: ", err)
	}
	if *verify {
		return
	}
	handler := worker.Handler(id, secret, cli)
	if *connect != "" {
		if err := tunnel.Connect(ctx, *connect, id.ID, secret, handler); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := serve.HTTP(ctx, *addr, handler); err != nil {
		log.Fatal(err)
	}
}
