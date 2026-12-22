// Command gateway serves the public API and management console.
package main

import (
	"context"
	"flag"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/Eleanor1018/NoraAPI/internal/gateway"
	"github.com/Eleanor1018/NoraAPI/internal/serve"
	"github.com/Eleanor1018/NoraAPI/internal/store"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
	config := flag.String("config", "deploy/gateway.json", "gateway inventory")
	web := flag.String("web", "web/dist", "compiled console directory, empty to disable")
	path := flag.String("db", "", "SQLite path for persistent operator configuration")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	file, err := os.Open(*config)
	if err != nil {
		log.Fatal(err)
	}
	var db *store.Store
	var data []byte
	if dsn := os.Getenv("NORA_DATABASE_URL"); *path != "" || dsn != "" {
		db, data, err = store.Open(ctx, *path, dsn, os.Getenv("NORA_MASTER_KEY"))
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		go db.Monitor(ctx, func() {
			log.Print("control database session lost, stopping gateway")
			stop()
		})
	}
	g, err := gateway.LoadState(file, db, data)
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
	if err := g.ConfigureAccount(os.Getenv("NORA_ADMIN_ACCOUNT_FILE")); err != nil {
		log.Fatal(err)
	}
	g.Monitor(ctx)
	handler := g.Handler(assets)
	if err := serve.HTTP(ctx, *addr, handler); err != nil {
		log.Fatal(err)
	}
}
