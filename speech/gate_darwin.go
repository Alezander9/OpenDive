package speech

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-macos"
)

const (
	hang    = 300 * time.Millisecond // silence that ends speech
	preroll = rate / 2
	vadURL  = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/silero_vad.onnx"
)

// gate is a VAD (Silero) between the mic and the engine: only speech reaches
// it, and the end of speech finalizes.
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
	if err := download(vadURL, model, "", func(int) {}); err != nil {
		return nil, err
	}
	vad := sherpa.NewVoiceActivityDetector(&sherpa.VadModelConfig{
		SileroVad:  sherpa.SileroVadModelConfig{Model: model, Threshold: 0.5, MinSilenceDuration: float32(hang.Seconds()), MinSpeechDuration: 0.25, WindowSize: 512, MaxSpeechDuration: 30},
		SampleRate: rate,
		NumThreads: 1,
	}, 30)
	if vad == nil {
		return nil, fmt.Errorf("cannot load %s", model)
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
