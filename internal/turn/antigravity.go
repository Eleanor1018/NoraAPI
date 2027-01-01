package turn

// Limits shared by the Responses gateway and the Antigravity MCP bridge.
// One task may offer several functions, but only one call can wait at a time.
const (
	MaxAgyTools = 16
	MaxAgyCalls = 8
)
