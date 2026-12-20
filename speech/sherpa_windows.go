package speech

import sherpa "github.com/k2-fsa/sherpa-onnx-go-windows"

// The sherpa-onnx names speech.go uses; each OS has its own module.
type (
	vad          = sherpa.VoiceActivityDetector
	vadConfig    = sherpa.VadModelConfig
	sileroConfig = sherpa.SileroVadModelConfig
)

var newVAD = sherpa.NewVoiceActivityDetector
