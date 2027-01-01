// Command build makes %LOCALAPPDATA%\OpenDive: go run ./build
//
// It builds OpenDive.exe without a console window, which logs to
// ~/.opendive/opendive.log, and OpenDive.com with one, which "OpenDive" in a
// terminal runs. It copies the speech library beside them and adds a shortcut
// to the Start menu.
package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed OpenDive.ico
var icon []byte // the Mainplane mark on a white disc

func main() {
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "OpenDive")
	must(os.MkdirAll(dir, 0o755))
	exe := filepath.Join(dir, "OpenDive.exe")
	if f, err := os.OpenFile(exe, os.O_WRONLY, 0); err == nil {
		f.Close()
	} else if !os.IsNotExist(err) {
		fail("cannot replace " + exe + ": quit OpenDive (right-click its taskbar icon), then run this again")
	}
	run("go", "build", "-ldflags=-H=windowsgui", "-o", exe, "./cmd/opendive")
	run("go", "build", "-o", filepath.Join(dir, "OpenDive.com"), "./cmd/opendive")
	libs, _ := filepath.Glob(filepath.Join(dir, "*.dll")) // of builds before TinyASR
	for _, l := range libs {
		must(os.Remove(l))
	}
	dll, err := os.ReadFile(filepath.Join("speech", "tinyasr", "tinyasr.dll"))
	must(err)
	must(os.WriteFile(filepath.Join(dir, "tinyasr.dll"), dll, 0o644))
	ico := filepath.Join(dir, "OpenDive.ico")
	must(os.WriteFile(ico, icon, 0o644))
	lnk := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "OpenDive.lnk")
	c := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:OD_LNK); $s.TargetPath = $env:OD_EXE; $s.WorkingDirectory = $env:OD_DIR; $s.IconLocation = $env:OD_ICO; $s.Save()")
	c.Env = append(os.Environ(), "OD_LNK="+lnk, "OD_EXE="+exe, "OD_DIR="+dir, "OD_ICO="+ico)
	if b, err := c.CombinedOutput(); err != nil {
		fail("shortcut: " + err.Error() + ": " + string(b))
	}
	fmt.Println("built", exe, "\nstart it: OpenDive in the Start menu (it logs to ~/.opendive/opendive.log)")
}

func run(name string, args ...string) {
	c := exec.Command(name, args...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		fail(name + " " + strings.Join(args[:min(len(args), 3)], " ") + ": " + err.Error())
	}
}

func out(name string, args ...string) string {
	b, err := exec.Command(name, args...).Output()
	if err != nil {
		fail(name + ": " + err.Error())
	}
	return strings.TrimSpace(string(b))
}

func must(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(s string) {
	fmt.Fprintln(os.Stderr, "build:", s)
	os.Exit(1)
}
