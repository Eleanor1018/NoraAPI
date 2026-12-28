// Package bridge translates native client protocols at the CLI boundary.
// Codecs are per request. They never choose routes or make upstream calls.
package bridge

import (
	"encoding/json"
	"net/http"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Encoder receives each event exactly once. Finish follows the Runner's
// terminal frame. Fail is used only after a stream has started.
type Encoder interface {
	Emit(turn.Event) error
	Finish() error
	Fail(error) error
}

type Stream struct {
	Writer  http.ResponseWriter
	started bool
}

func (s *Stream) Started() bool { return s.started }

func (s *Stream) JSON(value any) error {
	s.Writer.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(s.Writer).Encode(value)
}

// SSE writes a single JSON event and flushes it before accepting more data.
// Gemini uses unnamed data events. Messages uses named events.
func (s *Stream) SSE(event string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	frame := make([]byte, 0, len(data)+len(event)+18)
	if event != "" {
		frame = append(frame, "event: "...)
		frame = append(frame, event...)
		frame = append(frame, '\n')
	}
	frame = append(frame, "data: "...)
	frame = append(frame, data...)
	frame = append(frame, '\n', '\n')
	return s.flush(frame)
}

func (s *Stream) Heartbeat() error {
	// agy rejects SSE comments as malformed data. An empty line keeps
	// the transport active without emitting a generation event.
	return s.flush([]byte("\n\n"))
}

func (s *Stream) flush(frame []byte) error {
	if !s.started {
		s.Writer.Header().Set("Content-Type", "text/event-stream")
		s.Writer.Header().Set("Cache-Control", "no-store")
		s.Writer.Header().Set("X-Accel-Buffering", "no")
		s.started = true
	}
	if _, err := s.Writer.Write(frame); err != nil {
		return err
	}
	return http.NewResponseController(s.Writer).Flush()
}
