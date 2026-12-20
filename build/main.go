//go:build darwin

// Command build makes ~/Applications/OpenDive.app: go run ./build
//
// It builds the binary, bundles it with the speech libraries and an
// Info.plist, and signs it. The signing identity is $OPENDIVE_SIGN_IDENTITY, or
// "OpenDive Local": a self-signed certificate that build makes once in the
// login keychain. A stable identity keeps the macOS permissions across
// rebuilds; no Apple account is needed.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	id    = "ai.mainplane.opendive"
	local = "OpenDive Local"
)

func main() {
	home, _ := os.UserHomeDir()
	app := filepath.Join(home, "Applications", "OpenDive.app")
	tmp := app + ".new"
	os.RemoveAll(tmp)
	c := filepath.Join(tmp, "Contents")
	for _, d := range []string{"MacOS", "Frameworks"} {
		must(os.MkdirAll(filepath.Join(c, d), 0o755))
	}
	run("go", "generate", "./speech")
	run("go", "build", "-ldflags=-extldflags=-Wl,-rpath,@executable_path/../Frameworks", "-o", filepath.Join(c, "MacOS", "OpenDive"), "./cmd/opendive")
	arch := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH]
	libs, _ := filepath.Glob(filepath.Join(out("go", "list", "-m", "-f", "{{.Dir}}", "github.com/k2-fsa/sherpa-onnx-go-macos"), "lib", arch+"-apple-darwin", "*.dylib"))
	if len(libs) == 0 {
		fail("no sherpa-onnx libraries")
	}
	for _, l := range libs {
		b, err := os.ReadFile(l)
		must(err)
		must(os.WriteFile(filepath.Join(c, "Frameworks", filepath.Base(l)), b, 0o644))
	}
	must(os.WriteFile(filepath.Join(c, "Info.plist"), []byte(plist), 0o644))

	ident := os.Getenv("OPENDIVE_SIGN_IDENTITY")
	if ident == "" {
		ident = local
		ensureLocal()
	}
	run("codesign", "--force", "--deep", "--sign", ident, tmp) // one run: one keychain prompt at most (none once the partition list is set)
	must(os.RemoveAll(app))
	must(os.Rename(tmp, app))
	fmt.Println("built", app, "signed by", ident, "\nstart it: open", app)
}

// ensureLocal makes the "OpenDive Local" code signing certificate and its key
// in the login keychain, once.
func ensureLocal() {
	if exec.Command("security", "find-certificate", "-c", local).Run() == nil {
		return
	}
	dir, err := os.MkdirTemp("", "opendive-cert")
	must(err)
	defer os.RemoveAll(dir)
	p := func(f string) string { return filepath.Join(dir, f) }
	run("/usr/bin/openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "3650", "-subj", "/CN="+local,
		"-addext", "keyUsage=critical,digitalSignature", "-addext", "extendedKeyUsage=critical,codeSigning", "-addext", "basicConstraints=critical,CA:false",
		"-keyout", p("key.pem"), "-out", p("cert.pem"))
	run("/usr/bin/openssl", "pkcs12", "-export", "-inkey", p("key.pem"), "-in", p("cert.pem"), "-name", local, "-passout", "pass:opendive", "-out", p("id.p12"))
	run("security", "import", p("id.p12"), "-P", "opendive", "-T", "/usr/bin/codesign")
	fmt.Println("made the code signing certificate", local, "in the login keychain.\nType your login password once below, so that codesign may use its key without asking again.")
	run("security", "set-key-partition-list", "-S", "apple-tool:,apple:", "-s", "-t", "private", "-l", local) // asks the password on the terminal
}

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key><string>` + id + `</string>
	<key>CFBundleName</key><string>OpenDive</string>
	<key>CFBundleExecutable</key><string>OpenDive</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>0.1</string>
	<key>LSMinimumSystemVersion</key><string>26.0</string>
	<key>LSUIElement</key><true/>
	<key>NSMicrophoneUsageDescription</key><string>OpenDive listens to what you say to it.</string>
	<key>NSSpeechRecognitionUsageDescription</key><string>OpenDive turns what you say into text on this Mac.</string>
	<key>NSAppleEventsUsageDescription</key><string>OpenDive runs scripts that you or its model write to control apps on this Mac.</string>
	<key>NSDesktopFolderUsageDescription</key><string>A script OpenDive runs wants files on your Desktop.</string>
	<key>NSDocumentsFolderUsageDescription</key><string>A script OpenDive runs wants files in Documents.</string>
	<key>NSDownloadsFolderUsageDescription</key><string>A script OpenDive runs wants files in Downloads.</string>
	<key>NSNetworkVolumesUsageDescription</key><string>A script OpenDive runs wants files on a network drive.</string>
	<key>NSRemovableVolumesUsageDescription</key><string>A script OpenDive runs wants files on a removable drive.</string>
</dict>
</plist>
`

func run(name string, args ...string) {
	c := exec.Command(name, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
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
