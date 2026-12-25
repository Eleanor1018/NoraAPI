package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStaticSharedAPI(t *testing.T) {
	tokens(t)
	t.Setenv("UPSTREAM", "test-credential")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if r.Header.Get("Authorization") != "Bearer test-credential" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid request")
		}
		respond(w, 200, map[string]string{"model": body.Model, "status": "completed"})
	}))
	defer up.Close()
	conf := strings.Replace(fmt.Sprintf(apiOnly, up.URL), `"model":"paid"`, `"models":[{"model":"a","upstream_model":"org/first"},{"model":"b"}]`, 1)
	conf = strings.Replace(conf, `"upstream_model":"org/model",`, "", 1)
	for _, bad := range []string{
		strings.Replace(conf, `"model":"b"`, `"model":"a"`, 1),
		strings.Replace(conf, `"model":"b"`, `"model":"a b"`, 1),
		strings.Replace(conf, `"models":`, `"model":"extra","models":`, 1),
		strings.Replace(conf, `"responses"`, `"gemini"`, 1),
	} {
		if _, err := Load(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted conflicting API models")
		}
	}
	g, err := Load(strings.NewReader(conf))
	if err != nil {
		t.Fatal(err)
	}
	h := g.Handler(nil)
	for name, upstream := range map[string]string{"a": "org/first", "b": "b"} {
		resp := call(h, "POST", "/v1/responses", "KEY", `{"model":"`+name+`","input":"test"}`)
		if resp.Code != 200 || !strings.Contains(resp.Body.String(), `"model":"`+upstream+`"`) {
			t.Fatal(resp.Code, resp.Body)
		}
	}
	p := requestLog(t, h, "", "test-credential", up.URL, "org/first")
	if len(p.Items) != 2 || p.Items[0].Model == p.Items[1].Model || p.Items[0].Backend != "direct" || p.Items[1].Backend != "direct" {
		t.Fatal("lost public model attribution")
	}
}
