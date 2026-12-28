package textcli

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/telemetry"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func agyInput(transcript []byte) []byte {
	// Escape the entire transcript as one user event. In particular a newline
	// in the request cannot introduce an extra CLI command or permission reply.
	content, _ := json.Marshal(string(transcript))
	input := append([]byte(`{"event":"user","message":{"content":`), content...)
	return append(input, '}', '}', '\n')
}

type agyEvent struct {
	Event        string
	Conversation string `json:"conversation_id"`
	Init         struct{ Model string }
	Step         struct {
		Conversation string `json:"conversation_id"`
		Type         string `json:"step_type"`
		State        string
		Delta        string `json:"text_delta"`
	} `json:"step_update"`
	Result struct {
		Conversation     string `json:"conversation_id"`
		Status, Response string
		Turns            int `json:"num_turns"`
		Usage            struct {
			Input  *int64 `json:"input_tokens"`
			Output *int64 `json:"output_tokens"`
			Total  *int64 `json:"total_tokens"`
			Cached *int64 `json:"cache_read_tokens"`
		}
	}
}

func readAgyStream(out io.Reader, model string, emit turn.Emit, finished func()) error {
	scanner, limited := streamScanner(out)
	var id string
	var text strings.Builder
	done := false
	for scanner.Scan() {
		var e agyEvent
		if done || json.Unmarshal(scanner.Bytes(), &e) != nil {
			return turn.ErrUnavailable
		}
		switch e.Event {
		case "init":
			if id != "" || e.Conversation == "" || e.Init.Model != model {
				return turn.ErrUnavailable
			}
			id = e.Conversation
		case "step_update":
			s := e.Step
			if id == "" || s.Conversation != id || (s.State != "ACTIVE" && s.State != "DONE") {
				return turn.ErrUnavailable
			}
			if s.Type == "user_input" {
				continue
			}
			if s.Type != "agent_response" {
				return turn.ErrUnavailable
			}
			if s.Delta != "" {
				if text.Len()+len(s.Delta) > maxStreamFrame {
					return turn.ErrUnavailable
				}
				text.WriteString(s.Delta)
				if err := emit(turn.Event{Delta: s.Delta}); err != nil {
					return err
				}
			}
		case "result":
			r := e.Result
			if id == "" || r.Conversation != id || r.Status != "SUCCESS" || r.Turns != 1 || text.Len() == 0 || r.Response != text.String() {
				return turn.ErrUnavailable
			}
			// agy 1.6.4 subtracts cache reads from both input and total.
			// Thinking tokens are already part of output.
			u := telemetry.NormalizeUsage(&telemetry.Usage{
				Input:  addNonNeg(r.Usage.Input, r.Usage.Cached),
				Output: r.Usage.Output,
				Total:  addNonNeg(r.Usage.Total, r.Usage.Cached),
				Cached: r.Usage.Cached,
			}, false)
			if u != nil {
				if err := emit(turn.Event{Usage: u}); err != nil {
					return err
				}
			}
			done = true
			if finished != nil {
				finished()
			}
		default:
			return turn.ErrUnavailable
		}
	}
	if limited.N == 0 || scanner.Err() != nil || !done {
		return turn.ErrUnavailable
	}
	return nil
}
