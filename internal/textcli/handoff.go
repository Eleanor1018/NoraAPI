package textcli

import (
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"strings"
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

// Call arguments can be re-escaped and keys can be reordered by clients.
// Preserve number precision and reject repeated keys before normalization.
func callDigest(c turn.Call) ([sha256.Size]byte, error) {
	if len(c.Arguments) > 128<<10 || !utf8.ValidString(c.Arguments) || !json.Valid([]byte(c.Arguments)) {
		return [sha256.Size]byte{}, turn.ErrInvalid
	}
	d := json.NewDecoder(strings.NewReader(c.Arguments))
	d.UseNumber()
	v, err := argumentValue(d, 0)
	args, ok := v.(map[string]any)
	if err != nil || !ok {
		return [sha256.Size]byte{}, turn.ErrInvalid
	}
	return digest([]any{c.ID, c.Name, args})
}

func argumentValue(d *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, turn.ErrInvalid
	}
	tok, err := d.Token()
	if err != nil {
		return nil, turn.ErrInvalid
	}
	switch tok {
	case json.Delim('{'):
		obj := make(map[string]any)
		for d.More() {
			k, err := d.Token()
			name, ok := k.(string)
			if !ok || err != nil {
				return nil, turn.ErrInvalid
			}
			if _, dup := obj[name]; dup {
				return nil, turn.ErrInvalid
			}
			v, err := argumentValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			obj[name] = v
		}
		_, err = d.Token()
		return obj, err
	case json.Delim('['):
		list := make([]any, 0)
		for d.More() {
			v, err := argumentValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err = d.Token()
		return list, err
	default:
		return tok, nil
	}
}

func checkpoint(q turn.Request, c turn.Call) (handoff, error) {
	if !handoffScope.MatchString(q.Scope) || len(q.Input) == 0 || c.ID == "" || c.Name == "" || c.Custom || c.Namespace != "" {
		return handoff{}, turn.ErrInvalid
	}
	prefix, err := digest(q)
	if err != nil {
		return handoff{}, err
	}
	id, err := callDigest(c)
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
	id, err := callDigest(turn.Call{ID: c.ID, Name: c.Name, Arguments: c.Arguments})
	if err != nil || id != h.call {
		return "", turn.ErrInvalid
	}
	return r.Output, nil
}
