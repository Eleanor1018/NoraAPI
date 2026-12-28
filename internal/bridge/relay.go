package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Relay runs one checked generation. Only tools advertised in this request
// may leave the gateway, even if a worker returns an unexpected event.
func Relay(ctx context.Context, stream *Stream, codec Encoder, req turn.Request, run turn.Execute) error {
	tools, err := declared(req)
	if err != nil {
		return err
	}
	var called, content bool
	err = run(ctx, "", req, func(ev turn.Event) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ev.Call == nil && ev.Delta == "" {
			return codec.Emit(ev)
		}
		if called {
			return turn.ErrUnavailable
		}
		if c := ev.Call; c != nil {
			if !tools[c.Name] || req.ToolChoice == "none" || strings.TrimSpace(c.ID) == "" || c.Custom || c.Namespace != "" || ev.Delta != "" || !object(json.RawMessage(c.Arguments)) {
				return turn.ErrUnavailable
			}
			called = true
		}
		content = content || called || ev.Delta != ""
		return codec.Emit(ev)
	})
	if ctx.Err() != nil && !errors.Is(err, turn.ErrQuota) {
		err = ctx.Err()
	}
	if err == nil && !content {
		err = turn.ErrUnavailable
	}
	if err == nil {
		return codec.Finish()
	}
	// A gateway deadline ends generation, but the client can still be listening.
	if stream.Started() && !errors.Is(ctx.Err(), context.Canceled) {
		// Preserve quota and cancellation signals for the lease owner.
		_ = codec.Fail(err)
	}
	return err
}

func declared(req turn.Request) (map[string]bool, error) {
	if len(req.Input) == 0 {
		return nil, turn.ErrInvalid
	}
	names := make(map[string]bool, len(req.Tools))
	for _, raw := range req.Tools {
		var item struct{ Name string }
		if json.Unmarshal(raw, &item) != nil || item.Name == "" || names[item.Name] {
			return nil, turn.ErrInvalid
		}
		names[item.Name] = true
	}
	for _, raw := range req.Input {
		var item struct{ Type, Name string }
		if json.Unmarshal(raw, &item) != nil || (item.Type == "function_call" && !names[item.Name]) {
			return nil, turn.ErrInvalid
		}
	}
	return names, nil
}
