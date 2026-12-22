package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// trayMenu is where the startup line sends the user to quit.
const trayMenu = "its Dock icon"

// micOff is the state shown while the user has the microphone off.
const micOff = "Microphone off, Ctrl+Option+Space to talk"

// ownCommand is the shell line that runs OpenDive with args, and pipe the one
// that gives it an environment variable on stdin.
func ownCommand(args string) string {
	exe, _ := os.Executable()
	return exe + " " + args
}

func pipe(env, args string) string { return "printenv " + env + " | " + ownCommand(args) }

// relaunch makes an OpenDive.app started from a terminal start again through
// macOS (open), so that the app, not the terminal, holds its permissions; it
// returns true then and this process should end. An app that macOS started
// logs to ~/.opendive/opendive.log. A bare binary (go build) runs as it is.
func relaunch() bool {
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	i := strings.Index(exe, ".app/Contents/MacOS/")
	if i < 0 {
		return false
	}
	home, _ := os.UserHomeDir()
	logPath := filepath.Join(home, ".opendive", "opendive.log")
	if os.Getppid() == 1 {
		os.MkdirAll(filepath.Dir(logPath), 0o755)
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			syscall.Dup2(int(f.Fd()), 2)
		}
		return false
	}
	if err := exec.Command("open", append([]string{"-a", exe[:i+4], "--args"}, os.Args[1:]...)...).Run(); err != nil {
		fail(err)
	}
	fmt.Fprintln(os.Stderr, "opendive: started", exe[:i+4], "through macOS, so that it holds its own permissions. Log:", logPath, "Quit: right-click its Dock icon.")
	return true
}
