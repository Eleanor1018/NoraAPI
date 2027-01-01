package textcli

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestAgyClientDeclarations(t *testing.T) {
	raw := make([]json.RawMessage, turn.MaxAgyTools+1)
	for i := range raw {
		raw[i] = json.RawMessage(fmt.Sprintf(`{"type":"function","name":"f%d","parameters":{"type":"object"}}`, i))
	}
	tools, err := agyDeclarations(raw[:turn.MaxAgyTools])
	if err != nil || len(tools) != turn.MaxAgyTools || tools[1].Name != "f1" {
		t.Fatal("lost declarations", err)
	}
	if ValidateClaudeSDKTools(raw[:2]) == nil {
		t.Fatal("Claude SDK unexpectedly accepted multiple functions")
	}
	for _, bad := range [][]json.RawMessage{nil, raw, {raw[0], raw[0]}, {raw[0], json.RawMessage(`{"type":"function","name":"x,Write","parameters":{"type":"object"}}`)}} {
		if _, err := agyDeclarations(bad); err != turn.ErrInvalid {
			t.Fatal("unexpected declaration acceptance")
		}
	}
}
