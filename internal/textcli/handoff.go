package textcli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"unicode/utf8"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

var handoffScope = regexp.MustCompile("^[a-f0-9]{64}$")

// The checkpoint retains neither the client's history nor the tool payload.
// Match the exact gateway scope, original request and single appended pair.
type handoff struct {
	items        int
	prefix, call [sha256.Size]byte
}

func digest(v any) ([sha256.Size]byte, error) {
	h := sha256.New()
	if json.NewEncoder(h).Encode(v) != nil {
		return [sha256.Size]byte{}, turn.ErrInvalid
	}
	return [sha256.Size]byte(h.Sum(nil)), nil
}

func checkpoint(q turn.Request, c turn.Call) (handoff, error) {
	if !handoffScope.MatchString(q.Scope) || len(q.Input) == 0 || c.ID == "" || c.Name == "" || c.Custom || c.Namespace != "" {
		return handoff{}, turn.ErrInvalid
	}
	prefix, err := digest(q)
	if err != nil {
		return handoff{}, err
	}
	id, err := digest(c)
	return handoff{len(q.Input), prefix, id}, err
}

func (h handoff) output(q turn.Request) (string, error) {
	n := h.items
	if n < 1 || len(q.Input) != n+2 {
		return "", turn.ErrInvalid
	}
	call, result := q.Input[n], q.Input[n+1]
	q.Input = q.Input[:n]
	prefix, err := digest(q)
	if err != nil || prefix != h.prefix {
		return "", turn.ErrInvalid
	}
	var c struct {
		Type, Name, Arguments string
		ID                    string `json:"call_id"`
	}
	var r struct {
		Type, Output string
		ID           string `json:"call_id"`
	}
	if json.Unmarshal(call, &c) != nil || c.Type != "function_call" || json.Unmarshal(result, &r) != nil || r.Type != "function_call_output" || r.ID != c.ID ||
		len(r.Output) == 0 || len(r.Output) > ClaudeSDKMaxOutput || !utf8.ValidString(r.Output) {
		return "", turn.ErrInvalid
	}
	var args bytes.Buffer
	if json.Compact(&args, []byte(c.Arguments)) != nil {
		return "", turn.ErrInvalid
	}
	id, err := digest(turn.Call{ID: c.ID, Name: c.Name, Arguments: args.String()})
	if err != nil || id != h.call {
		return "", turn.ErrInvalid
	}
	return r.Output, nil
}
