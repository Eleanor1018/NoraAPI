// NoraAPI runs as a single gateway or as an isolated runner in each CLI pod.
package main

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/codex"
	"github.com/Eleanor1018/NoraAPI/internal/gateway"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

func main() {
	mode := flag.String("mode", "gateway", "gateway, runner or verify")
	addr := flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
	config := flag.String("config", "deploy/gateway.json", "gateway inventory")
	web := flag.String("web", "web/dist", "compiled console directory, empty to disable")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var handler http.Handler
	switch *mode {
	case "gateway":
		file, err := os.Open(*config)
		if err != nil {
			log.Fatal(err)
		}
		g, err := gateway.Load(file)
		file.Close()
		if err != nil {
			log.Fatal(err)
		}
		var assets fs.FS
		if *web != "" {
			root, err := os.OpenRoot(*web)
			if err != nil {
				log.Fatal("build the console first or disable it with -web=''")
			}
			defer root.Close()
			assets = root.FS()
		}
		g.Monitor(ctx)
		handler = g.Handler(assets)
	case "runner", "verify":
		id := worker.Identity{ID: os.Getenv("NORA_WORKER_ID"), Seat: os.Getenv("NORA_SEAT"), Model: os.Getenv("NORA_MODEL")}
		secret := os.Getenv("NORA_WORKER_KEY")
		cli := codex.Runner{Binary: "codex", Account: os.Getenv("NORA_ACCOUNT_EMAIL")}
		if cli.Account == "" || (*mode == "runner" && (id.ID == "" || id.Seat == "" || id.Model == "" || len(secret) < 32)) {
			log.Fatal("runner requires worker identity, model, seat, account email and a dedicated key")
		}
		startup, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := cli.Verify(startup)
		cancel()
		if err != nil {
			log.Fatal("check CLI compatibility, dedicated CODEX_HOME and login: ", err)
		}
		if *mode == "verify" {
			return
		}
		handler = worker.Handler(id, secret, cli)
	default:
		log.Fatal("unknown mode")
	}
	if err := serve(ctx, *addr, handler); err != nil {
		log.Fatal(err)
	}
}

func serve(ctx context.Context, addr string, handler http.Handler) error {
	srv := &http.Server{
		Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 90 * time.Second, WriteTimeout: 11 * time.Minute, MaxHeaderBytes: 64 << 10,
	}
	stopped := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 610*time.Second)
		defer cancel()
		if srv.Shutdown(shutdown) != nil {
			_ = srv.Close()
		}
		close(stopped)
	}()
	log.Printf("listening on %s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}
