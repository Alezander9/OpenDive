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
	bufs    = 16  // mic buffers queued in the driver
	bufLen  = 800 // samples in one (50 ms)
)

var (
	winmm           = syscall.NewLazyDLL("winmm.dll")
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

// Listen starts Nemotron on the default mic and calls f for each update until
// stop: the utterance so far, then final at the end of speech. words are not
// used yet (sherpa hotwords need beam search and a BPE vocabulary).
func Listen(words []string, f func(Words)) (stop func(), err error) {
	mu.Lock()
	defer mu.Unlock()
	if quit != nil {
		return nil, errors.New("speech: already listening")
	}
	if g == nil {
		if g, err = newGate(); err != nil {
			return nil, err
		}
	}
	if rec == nil {
		if rec, err = newRecognizer(); err != nil {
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
	if r, _, _ := pWaveInOpen.Call(uintptr(unsafe.Pointer(&h)), 0xFFFFFFFF, uintptr(unsafe.Pointer(&format)), ev, 0, 0x50000); r != 0 { // WAVE_MAPPER, CALLBACK_EVENT
		syscall.CloseHandle(syscall.Handle(ev))
		return nil, fmt.Errorf("speech: no microphone (waveInOpen %d)", r)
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
	go hear(h, ev, hdrs, f, quit, done)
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

// hear takes the mic buffers in order as the driver fills them, gates them,
// and runs the recognizer on speech.
func hear(h, ev uintptr, hdrs []waveHdr, f func(Words), quit, done chan struct{}) {
	defer close(done)
	s := sherpa.NewOnlineStream(rec)
	defer func() { sherpa.DeleteOnlineStream(s) }()
	last, i := "", 0
	for {
		select {
		case <-quit:
			return
		default:
		}
		pWaitForSingle.Call(ev, 100)
		for hdrs[i].flags&1 != 0 { // WHDR_DONE
			pcm := append([]int16(nil), unsafe.Slice(hdrs[i].data, hdrs[i].got/2)...)
			hdrs[i].flags &^= 1
			pWaveInAdd.Call(h, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(waveHdr{}))
			i = (i + 1) % len(hdrs)
			feed, end := g.hear(pcm)
			if len(feed) > 0 {
				s.AcceptWaveform(rate, samples(feed))
				for rec.IsReady(s) {
					rec.Decode(s)
				}
				if t := strings.TrimSpace(rec.GetResult(s).Text); t != "" && t != last && g.speaking {
					last = t
					f(Words{At: time.Now(), Text: t})
				}
			}
			if end {
				at := time.Now().Add(-hang)
				s.AcceptWaveform(rate, make([]float32, rate*6/10)) // tail padding: the last chunk
				s.InputFinished()
				for rec.IsReady(s) {
					rec.Decode(s)
				}
				if t := strings.TrimSpace(rec.GetResult(s).Text); t != "" {
					f(Words{At: at, Text: t, Final: true})
				}
				sherpa.DeleteOnlineStream(s)
				s, last = sherpa.NewOnlineStream(rec), ""
			}
		}
	}
}

func samples(s []int16) []float32 {
	f := make([]float32, len(s))
	for i, v := range s {
		f[i] = float32(v) / 32768
	}
	return f
}

func newRecognizer() (*sherpa.OnlineRecognizer, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".opendive", "models", asrName)
	if err := untar(asrURL, dir); err != nil {
		return nil, err
	}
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
		return nil, fmt.Errorf("speech: cannot load %s", dir)
	}
	return r, nil
}

// untar downloads a .tar.bz2 model and unpacks its one folder to dir, unless
// dir is there.
func untar(url, dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	archive := dir + ".tar.bz2"
	fmt.Fprintln(os.Stderr, "opendive: downloading the speech model (463 MB) to", archive)
	if err := download(url, archive); err != nil {
		return err
	}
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
