package observe

import (
	"errors"
	"strings"
	"testing"
)

func TestSSEDecoder(t *testing.T) {
	var d SSEDecoder
	var events []string
	stop := errors.New("stop")
	emit := func(data []byte) error {
		events = append(events, string(data))
		if len(events) == 2 {
			return stop
		}
		return nil
	}
	for _, input := range []string{"\xef\xbb", "\xbf: ignored\r\ndata", ": one\r\ndata: two\r\n\r", "\ndata: 3"} {
		if err := d.Feed([]byte(input), emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Feed([]byte("\n\ndata: extra\n\n"), emit); err != stop || strings.Join(events, "/") != "one\ntwo/3" {
		t.Fatal(err, events)
	}
	if err := d.Feed([]byte("data: "+strings.Repeat("x", maxSSEEventBytes+1)+"\n\n"), emit); err == nil || len(events) != 2 {
		t.Fatal("oversized frame delivered")
	}
}
