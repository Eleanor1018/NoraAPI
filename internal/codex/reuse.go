package codex

import "errors"

// WithThreadLimit enables reuse with a per-process budget for new threads.
// As with WithReuse, close the returned Runner after stopping its monitor.
func (r Runner) WithThreadLimit(n int) (Runner, error) {
	if n < 1 || n > 16 {
		return Runner{}, errors.New("thread limit must be between 1 and 16")
	}
	r = r.WithReuse()
	r.slot.threadLimit = n
	return r, nil
}
