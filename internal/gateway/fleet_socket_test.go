package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// TestDeployedFleetSocket spends two real turns. Use a separate short-lived
// single-model key per device. The two devices deliberately use the same hint.
func TestDeployedFleetSocket(t *testing.T) {
	if os.Getenv("NORA_FLEET_SOCKET_TEST") != "1" {
		t.Skip("requires two authorized test turns on a dedicated gateway")
	}
	origin := os.Getenv("NORA_TEST_ORIGIN")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host {
		t.Fatal("expected a bare HTTPS gateway origin")
	}
	compareSocketTurns(t, &http.Client{}, origin, os.Getenv("NORA_CLIENT_KEY"), os.Getenv("NORA_MODEL"))
}

const markerPrefix = "Reply with only the following marker, without quotes or punctuation: "

func TestReverseFleetSocketProbe(t *testing.T) {
	f := newFleet(t, func(_ string) fleetRunner {
		return func(_ context.Context, r turn.Request, emit turn.Emit) error {
			var first struct{ Content []struct{ Text string } }
			if (len(r.Input) != 1 && len(r.Input) != 3) || json.Unmarshal(r.Input[0], &first) != nil || len(first.Content) != 1 {
				return turn.ErrInvalid
			}
			return emit(turn.Event{Delta: strings.TrimPrefix(first.Content[0].Text, markerPrefix)})
		}
	})
	edge := httptest.NewTLSServer(f.server.Config.Handler)
	defer edge.Close()
	for _, key := range []string{"LAPTOP", "DESKTOP"} {
		compareSocketTurns(t, edge.Client(), edge.URL, os.Getenv(key), "gpt-5.4")
	}
	f.checkIdle(t)
	m := readMetrics(t, f.server.Config.Handler, "", fleetThread)
	if m.Dispatched != 4 || m.AffinityHits != 2 || m.Summary.Completed != 4 {
		t.Fatal("lost or cross-project socket affinity")
	}
}

func compareSocketTurns(t *testing.T, client *http.Client, origin, key, model string) {
	t.Helper()
	if key == "" || model == "" {
		t.Fatal("missing NORA_CLIENT_KEY or NORA_MODEL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, "GET", origin+"/v1/models", nil)
	if err != nil {
		t.Fatal("invalid origin")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal("model list unavailable")
	}
	defer resp.Body.Close()
	var list struct{ Data []struct{ ID string } }
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&list) != nil || len(list.Data) != 1 || list.Data[0].ID != model {
		t.Fatal("expected a dedicated key granting only the test model")
	}
	req.Header.Set("Thread-Id", fleetThread)
	c, _, err := websocket.Dial(ctx, origin+"/v1/responses", &websocket.DialOptions{HTTPClient: client, HTTPHeader: req.Header})
	if err != nil {
		t.Fatal("WebSocket upgrade failed")
	}
	defer c.CloseNow()
	marker := rand.Text()
	history := []json.RawMessage{turn.TextMessage("user", markerPrefix+marker)}
	for i := 1; i <= 2; i++ {
		body := map[string]any{"type": "response.create", "model": model, "input": history}
		if wsjson.Write(ctx, c, body) != nil {
			t.Fatalf("turn %d write failed", i)
		}
		var answer strings.Builder
		for {
			var frame struct{ Type, Delta string }
			if wsjson.Read(ctx, c, &frame) != nil {
				t.Fatalf("turn %d interrupted", i)
			}
			switch frame.Type {
			case "response.completed":
				if strings.TrimSpace(answer.String()) != marker {
					t.Fatalf("turn %d marker mismatch", i)
				}
			case "error", "response.failed", "response.incomplete", "response.cancelled":
				t.Fatalf("turn %d unsuccessful", i)
			case "response.output_text.delta":
				answer.WriteString(frame.Delta)
				if answer.Len() > 256 {
					t.Fatalf("turn %d exceeded marker length bound", i)
				}
				continue
			default:
				continue
			}
			break
		}
		history = append(history, turn.TextMessage("assistant", answer.String()), turn.TextMessage("user", "Repeat the same marker, nothing else."))
	}
}
