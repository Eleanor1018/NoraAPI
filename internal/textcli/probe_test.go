package textcli

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestProbeOutputBound(t *testing.T) {
	var b probeBuffer
	// Exercise io.Copy's ReaderFrom fast path as used by os/exec.
	source := io.LimitReader(strings.NewReader(strings.Repeat("x", 2<<20)), 2<<20)
	if _, err := io.Copy(&b, source); !errors.Is(err, io.ErrShortBuffer) || b.data.Len() > 1<<20 {
		t.Fatalf("len=%d err=%v", b.data.Len(), err)
	}
}
