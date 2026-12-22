// Command demo starts the real gateway with loopback-only simulated CLI workers.
// It cannot read CLI credentials or contact upstream services.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/gateway"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/Eleanor1018/NoraAPI/internal/worker"
)

type echo string

func (id echo) Run(ctx context.Context, _ turn.Request, emit turn.Emit) error {
	for _, part := range []string{"NoraAPI ", string(id), " · ", "offline demo"} {
		if err := emit(turn.Event{Delta: part}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return nil
}
func main() {
	port := flag.Int("port", 8181, "loopback HTTP port")
	flag.Parse()
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	var entries []string
	for _, env := range []string{"DEMO_OPERATOR", "DEMO_CLIENT", "DEMO_BACKEND_0", "DEMO_BACKEND_1", "DEMO_API"} {
		if err := os.Setenv(env, rand.Text()+rand.Text()); err != nil {
			log.Fatal(err)
		}
	}
	for i := range 2 {
		id := fmt.Sprintf("demo-codex-%d", i)
		env := fmt.Sprintf("DEMO_BACKEND_%d", i)
		identity := worker.Identity{ID: id, Model: "demo", Seat: "demo-seat"}
		server := httptest.NewServer(worker.Handler(identity, os.Getenv(env), echo(id)))
		defer server.Close()
		entries = append(entries, fmt.Sprintf(`{"id":%q,"model":"demo","seat":"demo-seat","url":%q,"secret_env":%q}`, id, server.URL, env))
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+os.Getenv("DEMO_API") || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+`{"id":"demo","object":"chat.completion.chunk","model":"demo-chat","choices":[{"index":0,"delta":{"role":"assistant","content":"NoraAPI offline demo"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":4,"total_tokens":15}}`+"\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"demo","object":"chat.completion","model":"demo-chat","choices":[{"index":0,"message":{"role":"assistant","content":"NoraAPI offline demo"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":4,"total_tokens":15}}`)
	}))
	defer api.Close()
	g, err := gateway.Load(strings.NewReader(`{"admin_env":"DEMO_OPERATOR","queue_limit":8,"wait_seconds":10,
 "seats":[{"id":"demo-seat","capacity":1,"key_env":"DEMO_CLIENT"}],
 "backends":[{"id":"demo-api","kind":"api","provider":"openai","protocol":"chat_completions","seat":"demo-seat","model":"demo-chat","base_url":"` + api.URL + `/v1","secret_env":"DEMO_API","capacity":3,"pending":true}],
 "workers":[` + strings.Join(entries, ",") + `]}`))
	if err != nil {
		log.Fatal(err)
	}
	if err := g.ConfigureAccount(os.Getenv("NORA_ADMIN_ACCOUNT_FILE")); err != nil {
		log.Fatal(err)
	}
	g.Monitor(context.Background())
	root, err := os.OpenRoot("web/dist")
	if err != nil {
		log.Fatal("build web/dist first")
	}
	defer root.Close()
	fmt.Printf("Offline demo at http://%s/admin/\n", addr)
	if os.Getenv("NORA_ADMIN_ACCOUNT_FILE") == "" {
		fmt.Println("Operator:", os.Getenv("DEMO_OPERATOR"))
		fmt.Println("Client:", os.Getenv("DEMO_CLIENT"))
	}
	server := http.Server{Addr: addr, Handler: g.Handler(root.FS()), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	log.Fatal(server.ListenAndServe())
}
