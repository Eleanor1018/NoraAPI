// Package clijob supervises each Windows CLI turn in a nested Job Object.
package clijob

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const supervisorFlag = "--nora-supervise-cli"

// Supervise keeps the original CommandContext cancellation and wraps the
// trusted CLI in this executable before any descendants can be spawned.
func Supervise(cmd *exec.Cmd) {
	self, err := os.Executable()
	if err != nil {
		cmd.Err = err
		return
	}
	cmd.Args = append([]string{self, supervisorFlag, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = self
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
	if len(os.Args) < 3 || !filepath.IsAbs(os.Args[2]) {
		os.Exit(1)
	}
	binary, args := os.Args[2], os.Args[3:]
	switch strings.ToLower(filepath.Base(binary)) {
	case "codex.exe", "claude.exe", "gemini.exe":
	case "gemini.cmd":
		// Run the installed npm entry point without a command interpreter.
		script := filepath.Join(filepath.Dir(binary), "node_modules", "@google", "gemini-cli", "bundle", "gemini.js")
		binary, args = "node.exe", append([]string{script}, args...)
	default:
		os.Exit(1)
	}
	child := exec.Command(binary, args...)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := child.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
	os.Exit(0)
}
