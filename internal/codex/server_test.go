package codex

import (
	"bytes"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestStream(t *testing.T) {
	const delta = `{"method":"item/agentMessage/delta","params":{"threadId":"t","delta":"hi"}}` + "\n"
	for _, tc := range []struct {
		last string
		want error
	}{
		{`{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"completed"}}}`, nil},
		{`{"method":"turn/completed","params":{"threadId":"t","turn":{"status":"failed","error":{"codexErrorInfo":"usageLimitExceeded"}}}}`, turn.ErrQuota},
		{`{"method":"turn/completed","params":{"threadId":"other","turn":{"status":"completed"}}}`, turn.ErrUnavailable},
		{`{"method":"item/commandExecution/requestApproval","id":1}`, turn.ErrUnavailable},
		{"", turn.ErrUnavailable},
	} {
		var out string
		s := newRPC(new(bytes.Buffer), strings.NewReader(delta+tc.last))
		err := s.stream("t", nil, func(e turn.Event) error { out += e.Delta; return nil })
		if err != tc.want || out != "hi" {
			t.Fatalf("%q => %s %v", tc.last, out, err)
		}
	}
}

func TestExclusiveHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	if _, err := lockHome(); err == nil {
		t.Fatal("inherited desktop home")
	}
	if runtime.GOOS == "windows" {
		return
	} // TestPrivateWindowsHome creates an explicit ACL.
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", dir)
	f, err := lockHome()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := lockHome(); err == nil {
		t.Fatal("duplicate state ownership")
	}
}
