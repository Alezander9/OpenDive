package main

import (
	"os/exec"
	"strings"
)

// storedKey is the OpenAI key in the login keychain (service OpenDive), or "".
func storedKey() string {
	b, err := exec.Command("security", "find-generic-password", "-s", "OpenDive", "-a", "openai", "-w").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// setKey puts the OpenAI key in the login keychain.
func setKey(k string) error {
	return exec.Command("security", "add-generic-password", "-U", "-s", "OpenDive", "-a", "openai", "-w", k).Run()
}
