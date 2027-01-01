//go:build unix

package textcli

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Measure Runner-side preparation and the actual stdin frame, excluding CLI
// startup, login checks and inference. Both cases receive identical history.
func BenchmarkAgyPrompt(b *testing.B) {
	q := agyQuestion()
	q.Instructions = strings.Repeat("Preserve all exported functions.\n", 256)
	q.Input[0] = turn.TextMessage("user", strings.Repeat("func example() string { return \"@example\" }\n", 3200))
	for range 8 {
		q = followAgy(q, "Update the example.")
	}
	raw, err := buildTranscript(q)
	if err != nil {
		b.Fatal(err)
	}
	prev := agyCheckpoint{scope: q.Scope, choice: q.ToolChoice, items: len(q.Input), history: sha256.Sum256(raw), reply: sha256.Sum256([]byte("ok"))}
	q = followAgy(q, "Add a test.")
	for _, tc := range []struct {
		name string
		prev agyCheckpoint
	}{{"full", agyCheckpoint{}}, {"continued", prev}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			var size int
			for b.Loop() {
				full, err := buildTranscript(q)
				if err != nil {
					b.Fatal(err)
				}
				send := full
				if delta := tc.prev.continuation(q); delta != nil {
					send = delta
				}
				_ = sha256.Sum256(full)
				size = len(agyInput(send))
			}
			b.ReportMetric(float64(size), "stdin-B/op")
		})
	}
}
