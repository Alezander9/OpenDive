package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
)

// trayMenu is where the startup line sends the user to quit.
const trayMenu = "its taskbar icon"

// micOff is the state shown while the user has the microphone off.
const micOff = "Microphone off, Ctrl+Alt+Space to talk"

// relaunch never starts OpenDive again on Windows (it needs no permissions),
// but the app build (a windowsgui exe, go run ./build) has no stderr unless
// one is redirected: then it logs to ~/.opendive/opendive.log.
func relaunch() bool {
	if h := os.Stderr.Fd(); h != 0 && h != ^uintptr(0) {
		return false
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".opendive", "opendive.log")
	os.MkdirAll(filepath.Dir(p), 0o755)
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		os.Stderr = f
		debug.SetCrashOutput(f, debug.CrashOptions{})
	}
	return false
}
