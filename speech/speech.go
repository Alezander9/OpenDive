// Package speech turns the microphone into words while listening is on:
// partial words as they are recognized, then the final ones.
package speech

import (
	"errors"
	"time"
)

// Words is a recognized phrase: partial (replaced by the next) or final.
type Words struct {
	At    time.Time // the end of the last word
	Text  string
	Final bool
}

// Listen starts recognition and calls f for each update until stop. The local
// engine for each platform is not chosen yet, so there is none.
func Listen(f func(Words)) (stop func(), err error) {
	return nil, errors.New("speech: no engine yet")
}
