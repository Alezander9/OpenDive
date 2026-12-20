package speech

import "errors"

// Listen will run sherpa-onnx (Nemotron streaming) on the mic; not yet.
func Listen(words []string, f func(Words)) (stop func(), err error) {
	return nil, errors.New("speech: not yet on Windows")
}
