package textcli

import "github.com/Eleanor1018/NoraAPI/internal/turn"

const agyToolHooks = ""

func (m *agyMCP) startHook(string) (func(), error) { return nil, turn.ErrUnavailable }
