package codex

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows permission bits do not represent who can access a directory.
// Accept only private directories owned by this user, SYSTEM or admins.
func privateHome(dir string) error {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	trusted := func(sid *windows.SID) bool {
		return sid != nil && (sid.Equals(user.User.Sid) || sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid))
	}
	owner, _, err := sd.Owner()
	if err != nil || !trusted(owner) {
		return errors.New("untrusted CODEX_HOME owner")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return errors.New("CODEX_HOME requires a private access list")
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &entry); err != nil {
			return err
		}
		if entry.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if entry.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !trusted((*windows.SID)(unsafe.Pointer(&entry.SidStart))) {
			return errors.New("CODEX_HOME must grant access only to its owner, SYSTEM and Administrators")
		}
	}
	return nil
}

func lockDirectory(dir string) (*os.File, error) {
	if err := privateHome(dir); err != nil {
		return nil, err
	}
	name := filepath.Join(dir, ".nora-runner.lock")
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	// Share mode zero releases the exclusive lock when the handle closes,
	// including when the runner exits abnormally. Never follow a reparse point.
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, errors.New("CODEX_HOME is already in use or cannot be locked")
	}
	return os.NewFile(uintptr(h), name), nil
}

const supervisorFlag = "--nora-supervise-codex"

func (r Runner) command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	self, err := os.Executable()
	cmd := exec.CommandContext(ctx, self, append([]string{supervisorFlag}, args...)...)
	if err != nil {
		cmd.Err = err
	}
	cmd.Dir = dir
	cmd.Env = append(cliEnv(), "HOME="+dir, "USERPROFILE="+dir, "TEMP="+dir, "TMP="+dir,
		"APPDATA="+filepath.Join(dir, "Roaming"), "LOCALAPPDATA="+filepath.Join(dir, "Local"))
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// EnterJob creates an outer job for the Runner and a nested one in each
// per-turn helper. Each process keeps its non-inheritable job handle until
// exit. A crash of either supervisor then terminates all its descendants.
func EnterJob() {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		log.Fatal("cannot create Runner job: ", err)
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		log.Fatal("cannot configure Runner job: ", err)
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		log.Fatal("cannot enter Runner job: ", err)
	}
	if len(os.Args) < 2 || os.Args[1] != supervisorFlag {
		return
	}
	child := exec.Command("codex.exe", os.Args[2:]...)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	if child.Run() != nil {
		os.Exit(1)
	}
	os.Exit(0)
}
