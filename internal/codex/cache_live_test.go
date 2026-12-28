package codex

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// TestLunaCacheControls consumes real quota. Run only with the dedicated
// subscription Runner stopped and its isolated profile mounted. No tool,
// prompt, output, account identifier or credential is written to the log.
func TestLunaCacheControls(t *testing.T) {
	if os.Getenv("NORA_LUNA_CACHE_TEST") != "1" {
		t.Skip("requires explicit opt-in and the dedicated test account")
	}
	r := Runner{Binary: "codex", Account: os.Getenv("NORA_ACCOUNT_EMAIL"), ExpectedPlan: "free"}
	if r.Account == "" {
		t.Fatal("missing test account")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	msg := func(role, text string) json.RawMessage {
		raw, err := json.Marshal(map[string]string{"type": "message", "role": role, "content": text})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	const instructions = "You are running a deterministic text transport check. Return only the two letters OK on every turn. Never repeat the sample."
	var prefix strings.Builder
	prefix.WriteString(rand.Text() + "\n")
	for i := range 480 {
		fmt.Fprintf(&prefix, "row %03d: alpha blue river.\n", i)
	}
	user := msg("user", prefix.String()+"Reply OK.")
	again := msg("user", "Once more. Reply OK.")
	groups := []string{"cold", "warm_process", "same_thread"}
	if os.Getenv("NORA_LUNA_REVERSE") == "1" {
		slices.Reverse(groups)
	}
	for _, group := range groups {
		var id string
		run := func(s *rpc, round int, start time.Time) error {
			items := []json.RawMessage{user}
			if round == 2 {
				items = append(items, msg("assistant", "OK"), again)
			}
			req := turn.Request{Instructions: instructions, Model: "gpt-5.6-luna", Effort: "low", Input: items}
			catalog, history, err := prepare(req)
			if err != nil {
				return err
			}
			if group == "same_thread" && round == 2 {
				history = history[len(history)-1:]
			} else {
				id, err = s.startThread(req, catalog)
				if err != nil {
					return err
				}
			}
			var first time.Duration
			var usage *telemetry.Usage
			var output strings.Builder
			err = s.appendTurn(id, req, catalog, history, func(e turn.Event) error {
				if e.Usage != nil {
					usage = e.Usage
				}
				if e.Delta != "" {
					if first == 0 {
						first = time.Since(start)
					}
					output.WriteString(e.Delta)
				}
				return nil
			})
			if err != nil {
				return err
			}
			if output.String() != "OK" {
				return fmt.Errorf("unexpected response, cannot assume an exact prefix")
			}
			data, _ := json.Marshal(usage)
			t.Logf("%s turn=%d first_ms=%d elapsed_ms=%d usage=%s", group, round, first.Milliseconds(), time.Since(start).Milliseconds(), data)
			return nil
		}
		for i := 1; i <= 2; i++ {
			start := time.Now()
			err := r.withServer(ctx, func(s *rpc) error {
				if err := run(s, i, start); err != nil {
					return err
				}
				if group != "cold" {
					return run(s, 2, time.Now())
				}
				return nil
			})
			if err != nil {
				t.Fatalf("%s: %v", group, err)
			}
			if group != "cold" {
				break
			}
		}
	}
}
