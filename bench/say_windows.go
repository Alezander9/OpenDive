package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// loopback is the default -sayto: VB-CABLE's playback side, with CABLE
// Output set as the default recording device.
const loopback = "CABLE Input"

var (
	winmm      = syscall.NewLazyDLL("winmm.dll")
	pNumDevs   = winmm.NewProc("waveOutGetNumDevs")
	pDevCaps   = winmm.NewProc("waveOutGetDevCapsW")
	pOutOpen   = winmm.NewProc("waveOutOpen")
	pOutPrep   = winmm.NewProc("waveOutPrepareHeader")
	pOutWrite  = winmm.NewProc("waveOutWrite")
	pOutUnprep = winmm.NewProc("waveOutUnprepareHeader")
	pOutClose  = winmm.NewProc("waveOutClose")
)

// speak synthesizes text with Windows' own voice (System.Speech) and plays
// it to the output device whose name contains device; it returns when the
// device has played it.
func speak(device, text string) error {
	wav := filepath.Join(os.TempDir(), "opendive-bench.wav")
	ps := "Add-Type -AssemblyName System.Speech; $s = New-Object System.Speech.Synthesis.SpeechSynthesizer; " +
		"$s.SetOutputToWaveFile($env:OD_WAV, (New-Object System.Speech.AudioFormat.SpeechAudioFormatInfo 16000, 'Sixteen', 'Mono')); $s.Speak($env:OD_TEXT); $s.Dispose()"
	c := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ps)
	c.Env = append(os.Environ(), "OD_WAV="+wav, "OD_TEXT="+text)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("speak: %v: %s", err, out)
	}
	b, err := os.ReadFile(wav)
	if err != nil {
		return err
	}
	var format, data []byte
	for i := 12; i+8 <= len(b); {
		id, n := string(b[i:i+4]), int(binary.LittleEndian.Uint32(b[i+4:]))
		switch id {
		case "fmt ":
			format = append(append([]byte{}, b[i+8:i+8+16]...), 0, 0) // WAVEFORMATEX, cbSize 0
		case "data":
			data = b[i+8 : min(i+8+n, len(b))]
		}
		i += 8 + n + n%2
	}
	if format == nil || len(data) == 0 {
		return fmt.Errorf("speak: bad wav %s", wav)
	}
	dev := -1
	n, _, _ := pNumDevs.Call()
	for d := range int(n) {
		caps := make([]uint16, 42) // WAVEOUTCAPSW (84 bytes): name at bytes 8..72
		pDevCaps.Call(uintptr(d), uintptr(unsafe.Pointer(&caps[0])), 84)
		if strings.Contains(syscall.UTF16ToString(caps[4:36]), device) {
			dev = d
		}
	}
	if dev < 0 {
		return fmt.Errorf("speak: no output device %q", device)
	}
	var h uintptr
	if r, _, _ := pOutOpen.Call(uintptr(unsafe.Pointer(&h)), uintptr(dev), uintptr(unsafe.Pointer(&format[0])), 0, 0, 0); r != 0 {
		return fmt.Errorf("speak: waveOutOpen %d", r)
	}
	defer pOutClose.Call(h)
	hdr := struct {
		data           *byte
		length, got    uint32
		user           uintptr
		flags, loops   uint32
		next, reserved uintptr
	}{data: &data[0], length: uint32(len(data))}
	pOutPrep.Call(h, uintptr(unsafe.Pointer(&hdr)), unsafe.Sizeof(hdr))
	pOutWrite.Call(h, uintptr(unsafe.Pointer(&hdr)), unsafe.Sizeof(hdr))
	for hdr.flags&1 == 0 { // WHDR_DONE
		time.Sleep(5 * time.Millisecond)
	}
	pOutUnprep.Call(h, uintptr(unsafe.Pointer(&hdr)), unsafe.Sizeof(hdr))
	return nil
}
