package codex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/clijob"
	"golang.org/x/sys/windows"
)

func TestMain(m *testing.M) {
	clijob.EnterJob()
	if len(os.Args) == 2 && os.Args[1] == "login-fixture" {
		os.Exit(41)
	}
	// The fixture is a copy of this test binary named codex.exe.
	if len(os.Args) == 2 && os.Args[1] == "job-fixture" {
		fmt.Println(os.Getpid())
		time.Sleep(time.Minute)
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func TestWindowsJobCancellation(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "codex.exe"), data, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	login := (Runner{Binary: "codex"}).command(ctx, t.TempDir(), "login-fixture")
	if err := login.Run(); err == nil || login.ProcessState == nil || login.ProcessState.ExitCode() != 41 {
		t.Fatal("lost CLI exit code", err)
	}
	cmd := (Runner{Binary: "codex"}).command(ctx, t.TempDir(), "job-fixture")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pid uint32
	if _, err := fmt.Fscan(stdout, &pid); err != nil {
		cancel()
		_ = cmd.Wait()
		t.Fatal("native fixture failed to start", err)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	cancel()
	_ = cmd.Wait()
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if got, err := windows.WaitForSingleObject(h, 5000); err != nil || got != windows.WAIT_OBJECT_0 {
		t.Fatalf("child still running: %d %v", got, err)
	}
}

func TestPrivateWindowsHome(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	for _, shared := range []bool{false, true} {
		sddl := "D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")"
		if shared {
			sddl += "(A;OICI;FR;;;WD)"
		}
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
			t.Fatal(err)
		}
		lock, err := lockHome()
		if shared {
			if err == nil {
				lock.Close()
				t.Fatal("accepted shared directory")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if other, err := lockHome(); err == nil {
			other.Close()
			lock.Close()
			t.Fatal("directory claimed twice")
		}
		lock.Close()
	}
}
