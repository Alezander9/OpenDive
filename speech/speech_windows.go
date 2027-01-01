package speech

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/Alezander9/OpenDive/speech/tinyasr"
)

// The engine is Telegram's TinyASR, whose English model and voice detector are
// downloaded on the first Listen (34 MB).
const (
	modelURL = "https://huggingface.co/TelegramMessenger/TinyASR/resolve/0b8ad96c026b90e3d47e20fa2b3d7b0c87a68239/models/"
	asrName  = "en-es-it-pt.tzf.gz"
	asrSum   = "7f2dcfcf16abd076769291aff538afa48ae08697c1ec69b90c7b9896f28b2e20"
	vadName  = "silero_vad.onnx.gz"
	vadSum   = "4f4fd094f7d05a852d037c5c190c91fd2c0b87047f4f788da63ad7322e7fbc13"
	bufs     = 16  // mic buffers queued in the driver
	bufLen   = 800 // samples in one (50 ms)
	backlog  = 400 // buffers that wait for the recognizer at most (20 s)
)

var (
	winmm           = syscall.NewLazyDLL("winmm.dll")
	pWaveInNum      = winmm.NewProc("waveInGetNumDevs")
	pWaveInCaps     = winmm.NewProc("waveInGetDevCapsW")
	pWaveInOpen     = winmm.NewProc("waveInOpen")
	pWaveInPrepare  = winmm.NewProc("waveInPrepareHeader")
	pWaveInUnprep   = winmm.NewProc("waveInUnprepareHeader")
	pWaveInAdd      = winmm.NewProc("waveInAddBuffer")
	pWaveInStart    = winmm.NewProc("waveInStart")
	pWaveInReset    = winmm.NewProc("waveInReset")
	pWaveInClose    = winmm.NewProc("waveInClose")
	kernel          = syscall.NewLazyDLL("kernel32.dll")
	pCreateEvent    = kernel.NewProc("CreateEventW")
	pWaitForSingle  = kernel.NewProc("WaitForSingleObject")
	pLocalAlloc     = kernel.NewProc("LocalAlloc")
	pLocalFree      = kernel.NewProc("LocalFree")
	pSetProcessInfo = kernel.NewProc("SetProcessInformation")
	pSetPriority    = kernel.NewProc("SetThreadPriority")
)

// Windows runs a process without a visible window at low power (EcoQoS),
// which made the recognizer 5x slower than real time on a test laptop. Opt out.
func init() {
	st := [3]uint32{1, 1, 0} // PROCESS_POWER_THROTTLING_STATE: version 1, EXECUTION_SPEED, off
	pSetProcessInfo.Call(^uintptr(0), 4, uintptr(unsafe.Pointer(&st)), 12)
}

type waveHdr struct {
	data           *int16
	length, got    uint32
	user           uintptr
	flags, loops   uint32
	next, reserved uintptr
}

var (
	mu   sync.Mutex
	eng  *tinyasr.Engine
	busy sync.Mutex // held by the listening that uses eng
	quit chan struct{}
)

// Mics are the names of the microphones, cut at 31 characters by Windows.
func Mics() (names []string) {
	n, _, _ := pWaveInNum.Call()
	for i := range n {
		if name := micName(i); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// micName is the name of device i, "" when it has just gone.
func micName(i uintptr) string {
	var caps struct {
		mid, pid       uint16
		ver            uint32
		name           [32]uint16
		formats        uint32
		channels, resv uint16
	}
	if r, _, _ := pWaveInCaps.Call(i, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps)); r != 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(caps.name[:]))
}

const mapper = 0xFFFFFFFF // WAVE_MAPPER, the system's microphone

// device is the mic named, or the mapper when it is not there.
func device(mic string) uintptr {
	n, _, _ := pWaveInNum.Call()
	for i := range n {
		if mic != "" && micName(i) == mic {
			return i
		}
	}
	return mapper
}

// Listen starts TinyASR on the mic named, or on the system's when that one is
// not there, and calls f for each update until stop: the utterance so far, then
// final at the end of speech. It calls changed when it should start again: the
// mic named was plugged in or out. note gets what it is busy with before that
// (the first time, the download of the model) and why it stopped by itself.
// words are names to expect.
func Listen(mic string, words []string, note func(string), changed func(), f func(Words)) (stop func(), err error) {
	mu.Lock()
	defer mu.Unlock()
	if quit != nil {
		return nil, errors.New("already listening")
	}
	if eng == nil {
		if eng, err = load(note); err != nil {
			return nil, err
		}
	}
	ev, _, _ := pCreateEvent.Call(0, 0, 0, 0)
	format := struct {
		tag, channels    uint16
		rate, byteRate   uint32
		align, bits, ext uint16
	}{1, 1, rate, 2 * rate, 2, 16, 0}
	var h uintptr
	dev, flags := device(mic), uintptr(0x50000) // CALLBACK_EVENT
	if dev != mapper {
		flags |= 4 // WAVE_MAPPED: converts to our format, as the mapper does
	}
	if r, _, _ := pWaveInOpen.Call(uintptr(unsafe.Pointer(&h)), dev, uintptr(unsafe.Pointer(&format)), ev, 0, flags); r != 0 {
		syscall.CloseHandle(syscall.Handle(ev))
		return nil, fmt.Errorf("no microphone (waveInOpen %d)", r)
	}
	// Headers and samples live outside the Go heap: the driver keeps them.
	size := unsafe.Sizeof(waveHdr{})
	mem, _, _ := pLocalAlloc.Call(0x40, bufs*(size+2*bufLen)) // LPTR
	hdrs := unsafe.Slice((*waveHdr)(unsafe.Pointer(mem)), bufs)
	data := unsafe.Slice((*int16)(unsafe.Pointer(mem+bufs*size)), bufs*bufLen)
	for i := range hdrs {
		hdrs[i] = waveHdr{data: &data[i*bufLen], length: 2 * bufLen}
		pWaveInPrepare.Call(h, uintptr(unsafe.Pointer(&hdrs[i])), size)
		pWaveInAdd.Call(h, uintptr(unsafe.Pointer(&hdrs[i])), size)
	}
	pWaveInStart.Call(h)
	q, taken := make(chan struct{}), make(chan struct{})
	quit = q
	pcm := make(chan []int16, backlog)
	var out sync.Mutex // no words after stop
	stop = sync.OnceFunc(func() {
		out.Lock()
		close(q)
		out.Unlock()
		<-taken
		pWaveInReset.Call(h)
		for i := range hdrs {
			pWaveInUnprep.Call(h, uintptr(unsafe.Pointer(&hdrs[i])), size)
		}
		pWaveInClose.Call(h)
		pLocalFree.Call(mem)
		syscall.CloseHandle(syscall.Handle(ev))
		mu.Lock()
		quit = nil
		mu.Unlock()
	})
	fail := func(why string) {
		fmt.Fprintln(os.Stderr, "opendive: not listening:", why)
		stop()
		note("Not listening: " + why + ". You can type.")
	}
	go func() {
		defer close(taken)
		if !take(h, ev, hdrs, pcm, q) {
			go fail("this PC is too busy for speech recognition")
		}
	}()
	go watch(mic, dev != mapper, changed, q)
	go func() {
		err := hear(eng, words, pcm, q, func(w Words) {
			out.Lock()
			defer out.Unlock()
			select {
			case <-q:
			default:
				f(w)
			}
		})
		if err != nil {
			fail(err.Error())
		}
	}()
	return stop, nil
}

// watch calls changed when the mic named comes or goes.
func watch(mic string, there bool, changed func(), quit <-chan struct{}) {
	for {
		select {
		case <-quit:
			return
		case <-time.After(time.Second):
			if (device(mic) != mapper) != there {
				changed()
				return
			}
		}
	}
}

// take moves the mic buffers in order from the driver to pcm, apart from the
// recognizer: the driver drops audio when it has no free buffer. It ends at
// quit, or with false when the recognizer is too far behind.
func take(h, ev uintptr, hdrs []waveHdr, pcm chan<- []int16, quit <-chan struct{}) bool {
	runtime.LockOSThread()            // the thread ends with this goroutine
	pSetPriority.Call(^uintptr(1), 2) // HIGHEST: on a busy PC the driver runs out of buffers in 0.8 s
	i := 0
	for {
		select {
		case <-quit:
			return true
		default:
		}
		pWaitForSingle.Call(ev, 100)
		for hdrs[i].flags&1 != 0 { // WHDR_DONE
			b := append([]int16(nil), unsafe.Slice(hdrs[i].data, hdrs[i].got/2)...)
			hdrs[i].flags &^= 1
			pWaveInAdd.Call(h, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(waveHdr{}))
			i = (i + 1) % len(hdrs)
			select {
			case pcm <- b:
			default:
				return false
			}
		}
	}
}

// hear runs the recognizer until quit. A step of it can take seconds on a busy
// PC: stop does not wait for it, and the next listening starts after it.
func hear(eng *tinyasr.Engine, words []string, pcm <-chan []int16, quit <-chan struct{}, f func(Words)) error {
	busy.Lock()
	defer busy.Unlock()
	s, err := eng.Session(words)
	if err != nil {
		return err
	}
	defer s.Close()
	for {
		select {
		case <-quit:
			return nil
		case b := <-pcm:
			text, final, err := s.Hear(b)
			if err != nil {
				return err
			}
			if text != "" {
				f(Words{At: time.Now().Add(-time.Duration(len(pcm)) * bufLen * time.Second / rate), Text: text, Final: final})
			}
		}
	}
}

// load gets the model, the first time from the internet, and starts TinyASR.
func load(note func(string)) (*tinyasr.Engine, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".opendive", "models")
	get := func(name, sum string) ([]byte, error) {
		path := filepath.Join(dir, name)
		if err := download(modelURL+name, path, sum, func(pc int) { note(fmt.Sprintf("Downloading the speech model, %d%%. You can type.", pc)) }); err != nil {
			return nil, err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		z, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		return io.ReadAll(z)
	}
	vad, err := get(vadName, vadSum)
	if err != nil {
		return nil, err
	}
	asr, err := get(asrName, asrSum)
	if err != nil {
		return nil, err
	}
	note("Loading the speech model. You can type.")
	e, err := tinyasr.Load(asr, vad)
	if err != nil {
		return nil, err
	}
	old, _ := filepath.Glob(filepath.Join(dir, "sherpa-onnx-nemotron-*")) // the model before TinyASR: 634 MB
	for _, p := range append(old, filepath.Join(dir, "silero_vad.onnx")) {
		os.RemoveAll(p)
	}
	return e, nil
}
