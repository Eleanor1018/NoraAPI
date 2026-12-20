package gateway

import (
	"os"
	"strings"
	"testing"
)

const config = `{"admin_env":"ADMIN","wait_seconds":2,"queue_limit":3,
 "seats":[{"id":"s","capacity":1,"key_env":"KEY"}],
 "workers":[{"id":"pod","seat":"s","model":"model","url":"http://localhost:9000","secret_env":"SECRET"}]}`

func tokens(t *testing.T) {
	for _, name := range []string{"ADMIN", "KEY", "SECRET"} {
		t.Setenv(name, strings.Repeat(name, 12))
	}
}
func TestValidate(t *testing.T) {
	tokens(t)
	if _, err := Load(strings.NewReader(config)); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		config + "{}",
		strings.Replace(config, "SECRET", "KEY", 1),
		strings.Replace(config, "ADMIN", "KEY", 1),
		strings.Replace(config, "localhost", "user@localhost", 1),
		strings.Replace(config, "pod", "..", 1),
		strings.Replace(config, "s\",\"model", "other\",\"model", 1),
	} {
		if _, err := Load(strings.NewReader(input)); err == nil {
			t.Fatal("accepted", input)
		}
	}
}

func TestDeploymentInventories(t *testing.T) {
	for _, k := range []string{"NORA_CLIENT_KEY", "NORA_ADMIN_KEY", "NORA_UPSTREAM_KEY", "NORA_WORKER_KEY"} {
		t.Setenv(k, strings.Repeat(k, 4))
	}
	for _, name := range []string{"api", "gateway", "docker", "mixed"} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open("../../deploy/" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			g, err := Load(f)
			if err != nil {
				t.Fatal(err)
			}
			status := g.pool.Status()
			if len(status.Workers) != 1 || (name == "mixed") != (len(status.Pending) == 1) {
				t.Fatal("unexpected inventory")
			}
		})
	}
}
