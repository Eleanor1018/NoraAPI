package textcli

import (
	"bufio"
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
		Index        int    `json:"step_index"`
		ToolName     string `json:"tool_name"`
		ToolInfo     *struct {
			Name       string
			Parameters agyArguments
			Output     string
		} `json:"tool_info"`
	} `json:"step_update"`
	Result struct {
		Conversation     string `json:"conversation_id"`
		Status, Response string
		Turns            int `json:"num_turns"`
		Usage            agyCounters
	}
}

type agyCounters struct {
	Input  *int64 `json:"input_tokens"`
	Output *int64 `json:"output_tokens"`
	Total  *int64 `json:"total_tokens"`
	Cached *int64 `json:"cache_read_tokens"`
}

// Counters are cumulative within a conversation. agy excludes cache reads
// from input and total, and includes thinking in output. If a reading is
// missing or regresses, that field is unknown for this interval.
func (u agyCounters) delta(prev agyCounters, first bool) *telemetry.Usage {
	diff := func(n, old *int64) *int64 {
		if n == nil || *n < 0 {
			return nil
		}
		if first {
			return n
		}
		if old == nil || *old < 0 || *old > *n {
			return nil
		}
		v := *n - *old
		return &v
	}
	cache := diff(u.Cached, prev.Cached)
	return telemetry.NormalizeUsage(&telemetry.Usage{
		Input:  addNonNeg(diff(u.Input, prev.Input), cache),
		Output: diff(u.Output, prev.Output),
		Total:  addNonNeg(diff(u.Total, prev.Total), cache), Cached: cache,
	}, false)
}

type agyStream struct {
	scanner   *bufio.Scanner
	limited   *io.LimitedReader
	id, model string
	turns     int
	usage     agyCounters
	bridge    *agyMCP
}

func newAgyStream(out io.Reader, model string) *agyStream {
	scanner, limited := streamScanner(out)
	return &agyStream{scanner: scanner, limited: limited, model: model}
}

func readAgyStream(out io.Reader, model string, emit turn.Emit, finished func()) error {
	return newAgyStream(out, model).readOne(emit, finished)
}
func (stream *agyStream) readOne(emit turn.Emit, finished func()) error {
	if _, err := stream.next(emit); err != nil {
		return err
	}
	if finished != nil {
		finished()
	}
	if stream.scanner.Scan() || stream.limited.N == 0 || stream.scanner.Err() != nil {
		return turn.ErrUnavailable
	}
	return nil
}

func (a *agyStream) next(emit turn.Emit) (string, error) {
	var text strings.Builder
	toolDone, before, active := false, 0, 0
	for a.scanner.Scan() {
		var e agyEvent
		if a.limited.N == 0 || json.Unmarshal(a.scanner.Bytes(), &e) != nil {
			return "", turn.ErrUnavailable
		}
		switch e.Event {
		case "init":
			if a.id != "" || e.Conversation == "" || e.Init.Model != a.model {
				return "", turn.ErrUnavailable
			}
			a.id = e.Conversation
		case "step_update":
			s := e.Step
			if a.id == "" || s.Conversation != a.id {
				return "", turn.ErrUnavailable
			}
			// A denied tool can produce ERROR followed by SUCCESS. Classify
			// the step before checking its state or emitting any text.
			if s.Type == "tool" || s.ToolInfo != nil {
				if a.bridge == nil || s.Type != "tool" || s.ToolInfo == nil || s.ToolName != "call_mcp_tool" || s.ToolInfo.Name != s.ToolName {
					return "", turn.ErrToolBlocked
				}
				if s.Index <= 0 || (active != 0 && active != s.Index) {
					return "", turn.ErrToolBlocked
				}
				switch s.State {
				case "ACTIVE":
					active = s.Index
				case "DONE":
					if !a.bridge.confirm(a.id, s.Index, s.ToolInfo.Parameters, s.ToolInfo.Output) {
						return "", turn.ErrToolBlocked
					}
					toolDone, before, active = true, text.Len(), 0
				default:
					return "", turn.ErrToolBlocked
				}
				continue
			}
			if s.State != "ACTIVE" && s.State != "DONE" {
				return "", turn.ErrUnavailable
			}
			if s.Type == "user_input" {
				continue
			}
			if s.Type != "agent_response" {
				return "", turn.ErrUnavailable
			}
			if s.Delta != "" {
				if text.Len()+len(s.Delta) > maxStreamFrame {
					return "", turn.ErrUnavailable
				}
				text.WriteString(s.Delta)
				// Any intermediate response can be a preamble to another
				// tool. Only the final suffix belongs to the client.
				if a.bridge != nil {
					continue
				}
				if err := emit(turn.Event{Delta: s.Delta}); err != nil {
					return "", err
				}
			}
		case "result":
			r := e.Result
			if a.id == "" || r.Conversation != a.id || r.Status != "SUCCESS" || r.Turns != a.turns+1 || text.Len() == 0 || r.Response != text.String() {
				return "", turn.ErrUnavailable
			}
			if a.bridge != nil {
				if active != 0 || !a.bridge.validEnd(toolDone) || strings.TrimSpace(r.Response[before:]) == "" {
					return "", turn.ErrToolBlocked
				}
				if err := emit(turn.Event{Delta: r.Response[before:]}); err != nil {
					return "", err
				}
			}
			if u := r.Usage.delta(a.usage, a.turns == 0); u != nil {
				if err := emit(turn.Event{Usage: u}); err != nil {
					return "", err
				}
			}
			a.turns++
			a.usage = r.Usage
			return r.Response, nil
		default:
			return "", turn.ErrUnavailable
		}
	}
	return "", turn.ErrUnavailable
}
