package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestControlStateFencesLegacyReaders(t *testing.T) {
	tokens(t)
	for _, s := range []overlay{
		{Projects: map[string]project{"p": {}}},
		{Backends: []binding{{Version: 1}}},
		{Keys: []issuedKey{{keyInfo: keyInfo{keyPolicy: keyPolicy{RPM: 1}}}}},
		{Keys: []issuedKey{{keyInfo: keyInfo{keyPolicy: keyPolicy{Models: []string{"a"}}}}}},
	} {
		raw, err := s.encode()
		var legacy struct{ Keys []struct{ Seat string } }
		if err != nil || json.Unmarshal(raw, &legacy) == nil {
			t.Fatal("old gateway would ignore access restrictions")
		}
	}
	for _, raw := range []string{controlV2, "nora-control-v3\n{}"} {
		if _, err := LoadState(strings.NewReader(config), nil, []byte(raw)); err == nil {
			t.Fatal("accepted truncated or unknown control version")
		}
	}
}
