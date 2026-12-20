package main

import "os/exec"

// loopback is the default -sayto: BlackHole, set as the default input.
const loopback = "BlackHole 2ch"

// speak says text into the audio device and returns when it is said.
func speak(device, text string) error { return exec.Command("say", "-a", device, text).Run() }
