package codex

import "encoding/json"

// Only structured authentication signals can block a Runner. Vendor error
// strings can contain private data and must never classify or leave the CLI.
func unauthorized(info json.RawMessage) bool {
	if string(info) == `"unauthorized"` {
		return true
	}
	type status struct{ HTTPStatusCode int }
	var failure struct {
		HTTPConnectionFailed           status
		ResponseStreamConnectionFailed status
		ResponseStreamDisconnected     status
		ResponseTooManyFailedAttempts  status
	}
	if json.Unmarshal(info, &failure) != nil {
		return false
	}
	return failure.HTTPConnectionFailed.HTTPStatusCode == 401 ||
		failure.ResponseStreamConnectionFailed.HTTPStatusCode == 401 ||
		failure.ResponseStreamDisconnected.HTTPStatusCode == 401 ||
		failure.ResponseTooManyFailedAttempts.HTTPStatusCode == 401
}

func rpcUnauthorized(raw json.RawMessage) bool {
	var rpcErr struct {
		Code int
		Data json.RawMessage
	}
	if json.Unmarshal(raw, &rpcErr) != nil {
		return false
	}
	if rpcErr.Code == 401 || unauthorized(rpcErr.Data) {
		return true
	}
	var data struct {
		HTTPStatusCode int
		CodexErrorInfo json.RawMessage
	}
	return json.Unmarshal(rpcErr.Data, &data) == nil && (data.HTTPStatusCode == 401 || unauthorized(data.CodexErrorInfo))
}
