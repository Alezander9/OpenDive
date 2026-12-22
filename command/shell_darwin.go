package command

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// shell runs a script in zsh, in the home folder, in its own process group,
// which ctx's end kills whole. A child keeps OpenDive's macOS permissions.
func shell(ctx context.Context, script string) *exec.Cmd {
	c := exec.CommandContext(ctx, "/bin/zsh", "-c", script)
	c.Dir, _ = os.UserHomeDir()
	c.Env = append(os.Environ(), "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "LC_CTYPE=UTF-8") // an app has no locale, and pbcopy then garbles all but ASCII
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 2 * time.Second
	return c
}

// denials are the outputs of a macOS permission refusal, and the setting.
var denials = []struct{ out, setting string }{
	{"(-1743)", "Automation"},
	{"(-1719)", "Accessibility"},
	{"assistive access", "Accessibility"},
	{"could not create image", "Screen Recording"},
	{"Operation not permitted", "Files and Folders or Full Disk Access"},
}

// holder names the app that holds the permissions: OpenDive.app, or the
// terminal a bare opendive binary runs in.
var holder = func() string {
	if exe, _ := os.Executable(); strings.Contains(exe, ".app/Contents/MacOS/") {
		return "OpenDive"
	}
	return "the terminal app that runs opendive"
}()

// denied is one line for the model when the output shows a refused permission.
func denied(out string) string {
	for _, d := range denials {
		if strings.Contains(out, d.out) {
			return "macOS denied " + d.setting + " to " + holder + " and will not ask again: do not retry; ask the user to allow it for " + holder + " in System Settings > Privacy & Security > " + d.setting
		}
	}
	return ""
}
