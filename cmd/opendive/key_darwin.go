package main

import (
	"fmt"
	"os/exec"
	"strings"
)

// storedKey is provider id's key in the login keychain (service OpenDive, account id), or "".
func storedKey(id string) string {
	b, err := exec.Command("security", "find-generic-password", "-s", "OpenDive", "-a", id, "-w").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// setKey puts provider id's key in the login keychain.
func setKey(id, k string) error {
	b, err := exec.Command("security", "add-generic-password", "-U", "-s", "OpenDive", "-a", id, "-w", k).CombinedOutput()
	if err != nil {
		return fmt.Errorf("the key works, but macOS did not save it. Run this in the Terminal app on the Mac itself, not over ssh. (%s)", strings.TrimSpace(string(b)))
	}
	return nil
}
