package command

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

// shell runs a script in Windows PowerShell, in the home folder, with no
// window; ctx's end kills its whole process tree.
func shell(ctx context.Context, script string) *exec.Cmd {
	script = "$ProgressPreference='SilentlyContinue'; [Console]::OutputEncoding=[Text.Encoding]::UTF8\n" + script
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, r := range u {
		b[2*i], b[2*i+1] = byte(r), byte(r>>8)
	}
	c := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	c.Dir, _ = os.UserHomeDir()
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | syscall.CREATE_NEW_PROCESS_GROUP} // CREATE_NO_WINDOW
	c.Cancel = func() error {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
	}
	c.WaitDelay = 2 * time.Second
	return c
}

// denied is one line for the model when the output shows a refused permission.
func denied(out string) string {
	if strings.Contains(out, "requires elevation") || strings.Contains(out, "Access is denied") || strings.Contains(out, "UnauthorizedAccess") {
		return "Windows denied access (it needs administrator rights or the item is protected): do not retry; tell the user"
	}
	return ""
}
