package codex

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"github.com/Eleanor1018/NoraAPI/internal/clijob"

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

func (r Runner) command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "codex.exe", args...)
	clijob.Supervise(cmd)
	cmd.Dir = dir
	cmd.Env = append(cliEnv(), "HOME="+dir, "USERPROFILE="+dir, "TEMP="+dir, "TMP="+dir,
		"APPDATA="+filepath.Join(dir, "Roaming"), "LOCALAPPDATA="+filepath.Join(dir, "Local"))
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
