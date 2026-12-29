package observe

import "errors"

// SSEDecoder applies the same framing and size limits as the passive observer.
// The event data is borrowed and only valid until the callback returns.
type SSEDecoder struct {
	parser sseParser
}

func (d *SSEDecoder) Feed(chunk []byte, event func([]byte) error) error {
	var err error
	d.parser.feed(chunk, func(_ string, data []byte) {
		if err == nil {
			err = event(data)
		}
	}, func(string) {
		if err == nil {
			err = errors.New("SSE event too large")
		}
	})
	return err
}
