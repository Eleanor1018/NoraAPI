package gateway

import (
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
