package speech

import (
	"archive/tar"
	"compress/bzip2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-windows"
)

// The engine is NVIDIA Nemotron Speech Streaming EN 0.6B (560 ms chunks,
// int8) in sherpa-onnx, downloaded on the first Listen (463 MB).
const (
	asrName = "sherpa-onnx-nemotron-speech-streaming-en-0.6b-560ms-int8-2026-04-25"
	asrURL  = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/" + asrName + ".tar.bz2"
	bufs    = 16   // mic buffers queued in the driver
	bufLen  = 800  // samples in one (50 ms)
	tail    = 800  // ms of silence after an utterance
	backlog = 1200 // buffers that wait for the recognizer at most (60 s)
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
	g    *gate
	rec  *sherpa.OnlineRecognizer
	quit chan struct{}
	done chan struct{}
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

// Listen starts Nemotron on the mic named, or on the system's when that one is
// not there, and calls f for each update until stop: the utterance so far, then
// final at the end of speech. It calls changed when it should start again: the
// mic named was plugged in or out. note gets what it is busy with before that:
// the first time, the download of the model. words are not used yet (sherpa
// hotwords need beam search and a BPE vocabulary).
func Listen(mic string, words []string, note func(string), changed func(), f func(Words)) (stop func(), err error) {
	mu.Lock()
	defer mu.Unlock()
	if quit != nil {
		return nil, errors.New("already listening")
	}
	if g == nil {
		if g, err = newGate(); err != nil {
			return nil, err
		}
	}
	if rec == nil {
		if rec, err = newRecognizer(note); err != nil {
			return nil, err
		}
	}
	g.vad.Reset()
	g.pre, g.speaking = nil, false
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
	quit, done = make(chan struct{}), make(chan struct{})
	pcm := make(chan []int16, backlog)
	go take(h, ev, hdrs, pcm, quit)
	go watch(mic, dev != mapper, changed, quit)
	go hear(pcm, f, quit, done)
	q, d := quit, done
	return func() {
		close(q)
		<-d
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
	}, nil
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
// recognizer: the driver drops audio when it has no free buffer.
func take(h, ev uintptr, hdrs []waveHdr, pcm chan<- []int16, quit <-chan struct{}) {
	defer close(pcm)
	i := 0
	for {
		select {
		case <-quit:
			return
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
				fmt.Fprintln(os.Stderr, "opendive: speech recognition is a minute behind: lost 50 ms of audio")
			}
		}
	}
}

// hear gates the mic audio and runs the recognizer on speech. A stream goes on
// across pauses, because one for each utterance costs words, and one for ever
// gets worse: a new one starts after 5 s without speech.
func hear(pcm <-chan []int16, f func(Words), quit, done chan struct{}) {
	defer close(done)
	silence := make([]float32, rate*tail/1000)
	fresh := func() *sherpa.OnlineStream {
		s := sherpa.NewOnlineStream(rec)
		s.AcceptWaveform(rate, silence) // without it, it often misses the first word
		return s
	}
	s := fresh()
	defer func() { sherpa.DeleteOnlineStream(s) }()
	given, last := 0, "" // given is the length of the text in finals
	quiet := 0           // samples since the last speech
	decode := func() string {
		for rec.IsReady(s) {
			rec.Decode(s)
		}
		return rec.GetResult(s).Text
	}
	for b := range pcm {
		select {
		case <-quit:
			continue // until take has closed pcm
		default:
		}
		feed, end := g.hear(b)
		if len(feed) == 0 {
			if quiet += len(b); quiet >= 5*rate && given > 0 {
				sherpa.DeleteOnlineStream(s)
				s, given = fresh(), 0
			}
			continue
		}
		quiet = 0
		s.AcceptWaveform(rate, samples(feed))
		if t := phrase(decode()[given:]); t != "" && t != last && g.speaking {
			last = t
			f(Words{At: time.Now(), Text: t})
		}
		if end {
			at := time.Now().Add(-hang - time.Duration(len(pcm))*bufLen*time.Second/rate)
			s.AcceptWaveform(rate, silence) // pushes the last chunk through
			all := decode()
			if t := phrase(all[given:]); t != "" {
				f(Words{At: at, Text: t, Final: true})
			}
			given, last = len(all), ""
		}
	}
}

// phrase is the text of an utterance without the punctuation that ends the one
// before it.
func phrase(s string) string { return strings.TrimSpace(strings.TrimLeft(s, " .,?!")) }

func samples(s []int16) []float32 {
	f := make([]float32, len(s))
	for i, v := range s {
		f[i] = float32(v) / 32768
	}
	return f
}

func newRecognizer(note func(string)) (*sherpa.OnlineRecognizer, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".opendive", "models", asrName)
	if err := untar(asrURL, dir, note); err != nil {
		return nil, err
	}
	note("Loading the speech model. You can type.")
	m := func(n string) string { return filepath.Join(dir, n) }
	r := sherpa.NewOnlineRecognizer(&sherpa.OnlineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: rate, FeatureDim: 80},
		ModelConfig: sherpa.OnlineModelConfig{
			Transducer: sherpa.OnlineTransducerModelConfig{Encoder: m("encoder.int8.onnx"), Decoder: m("decoder.int8.onnx"), Joiner: m("joiner.int8.onnx")},
			Tokens:     m("tokens.txt"), NumThreads: 2, Provider: "cpu",
		},
		DecodingMethod: "greedy_search",
	})
	if r == nil {
		return nil, fmt.Errorf("cannot load %s", dir)
	}
	return r, nil
}

// untar downloads a .tar.bz2 model and unpacks its one folder to dir, unless
// dir is there.
func untar(url, dir string, note func(string)) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	archive := dir + ".tar.bz2"
	fmt.Fprintln(os.Stderr, "opendive: downloading the speech model (463 MB) to", archive)
	if err := download(url, archive, func(pc int) { note(fmt.Sprintf("Downloading the speech model, %d%% of 463 MB. You can type.", pc)) }); err != nil {
		return err
	}
	note("Unpacking the speech model. You can type.")
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	tmp := dir + ".part"
	os.RemoveAll(tmp)
	tr := tar.NewReader(bzip2.NewReader(f))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		_, rel, _ := strings.Cut(h.Name, "/")
		if h.Typeflag != tar.TypeReg || rel == "" || strings.Contains(rel, "..") {
			continue
		}
		p := filepath.Join(tmp, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		out, err := os.Create(p)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, tr)
		out.Close()
		if err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		return err
	}
	f.Close()
	return os.Remove(archive)
}
