// Package speech turns the microphone into words while listening is on:
// partial words as they are recognized, then the final ones. A VAD (Silero)
// gates the engine: only speech reaches it, and the end of speech finalizes.
package speech

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-macos"
)

// Words is a recognized phrase: partial (replaced by the next) or final.
type Words struct {
	At    time.Time // the end of the last word
	Text  string
	Final bool
}

const (
	rate    = 16000
	hang    = 300 * time.Millisecond // silence that ends speech
	preroll = rate / 2
	vadURL  = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/silero_vad.onnx"
)

// gate is the VAD between the mic and the engine.
type gate struct {
	vad      *sherpa.VoiceActivityDetector
	pre      []int16 // the last audio before speech, fed when speech starts
	speaking bool
}

func newGate() (*gate, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	model := filepath.Join(home, ".opendive", "models", "silero_vad.onnx")
	if err := download(vadURL, model); err != nil {
		return nil, err
	}
	vad := sherpa.NewVoiceActivityDetector(&sherpa.VadModelConfig{
		SileroVad:  sherpa.SileroVadModelConfig{Model: model, Threshold: 0.5, MinSilenceDuration: float32(hang.Seconds()), MinSpeechDuration: 0.25, WindowSize: 512, MaxSpeechDuration: 30},
		SampleRate: rate,
		NumThreads: 1,
	}, 30)
	if vad == nil {
		return nil, fmt.Errorf("speech: cannot load %s", model)
	}
	return &gate{vad: vad}, nil
}

// hear takes the next mic samples and tells what to do with them: feed is
// audio for the engine, and end is true when speech just ended.
func (g *gate) hear(s []int16) (feed []int16, end bool) {
	f := make([]float32, len(s))
	for i, v := range s {
		f[i] = float32(v) / 32768
	}
	g.vad.AcceptWaveform(f)
	for !g.vad.IsEmpty() {
		g.vad.Pop()
	}
	speaking := g.vad.IsSpeech()
	switch {
	case speaking && !g.speaking:
		fmt.Fprintln(os.Stderr, "opendive: speech")
		feed, g.pre = append(g.pre, s...), nil
	case speaking || g.speaking:
		feed, end = s, !speaking
	default:
		g.pre = append(g.pre, s...)
		g.pre = g.pre[max(0, len(g.pre)-preroll):]
	}
	g.speaking = speaking
	return feed, end
}

// download fetches url to path unless it is there.
func download(url, path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("speech: %s: %s", url, resp.Status)
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
