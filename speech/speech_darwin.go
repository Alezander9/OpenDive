package speech

// The Swift shim is built into a .syso, which go build links. ld -r drops the
// __LLVM section that swiftc adds and cgo refuses.
//go:generate sh -c "swiftc -c -wmo -O -swift-version 5 -parse-as-library -module-name odspeech -import-objc-header speech_darwin.h -o swift.o apple_darwin.swift && ld -r -o speech_darwin_arm64.syso swift.o && rm swift.o"

/*
#cgo LDFLAGS: -L/usr/lib/swift -framework Speech -framework AVFoundation -framework CoreMedia -framework Foundation
#include <stdlib.h>
char *od_speech_start(const char *words);
void od_speech_stop(void);
void od_speech_feed(short *samples, int n);
char *od_speech_finalize(void);
*/
import "C"

import (
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unsafe"
)

var (
	mu      sync.Mutex
	started bool
	g       *gate
	onWords func(Words)
	last    string    // the newest partial words
	held    time.Time // when speech that ended on a correction word stopped; zero if none
)

// correction matches words that end speech mid-thought ("no, wait"): the
// utterance stays open for hold more, so the correction joins it.
var correction = regexp.MustCompile(`(?i)\b(no|wait|actually|sorry|i mean|scratch that|or rather)[.,!?]*$`)

const hold = 700 * time.Millisecond

// Listen starts Apple's SpeechAnalyzer on the mic and calls f for each update
// until stop: the utterance so far, then final at the end of speech.
func Listen(words []string, f func(Words)) (stop func(), err error) {
	mu.Lock()
	defer mu.Unlock()
	if g == nil {
		if g, err = newGate(); err != nil {
			return nil, err
		}
	}
	g.vad.Reset()
	g.pre, g.speaking = nil, false
	onWords, last, held = f, "", time.Time{}
	w := C.CString(strings.Join(words, "\n"))
	defer C.free(unsafe.Pointer(w))
	if e := C.od_speech_start(w); e != nil {
		defer C.free(unsafe.Pointer(e))
		return nil, errors.New("speech: " + C.GoString(e))
	}
	started = true
	return func() {
		mu.Lock()
		started = false
		mu.Unlock()
		C.od_speech_stop() // not under mu: it waits for the mic tap, which takes mu
	}, nil
}

//export odAudio
func odAudio(p *C.short, n C.int) {
	mu.Lock()
	defer mu.Unlock()
	if !started {
		return
	}
	feed, end := g.hear(unsafe.Slice((*int16)(unsafe.Pointer(p)), int(n)))
	if len(feed) > 0 {
		C.od_speech_feed((*C.short)(unsafe.Pointer(&feed[0])), C.int(len(feed)))
	}
	at := time.Now().Add(-hang)
	if g.speaking {
		held = time.Time{}
	}
	if end && correction.MatchString(last) {
		held, end = at, false
	}
	if !held.IsZero() && time.Since(held) > hang+hold {
		at, end, held = held, true, time.Time{}
	}
	if end {
		last = ""
		f := onWords
		go func() {
			c := C.od_speech_finalize()
			defer C.free(unsafe.Pointer(c))
			if text := strings.TrimSpace(C.GoString(c)); text != "" {
				f(Words{At: at, Text: text, Final: true})
			}
		}()
	}
}

// odWords takes partial words during speech only: after it, the final words
// are on their way, and a late partial would outlive them.
//
//export odWords
func odWords(c *C.char) {
	mu.Lock()
	defer mu.Unlock()
	if text := strings.TrimSpace(C.GoString(c)); text != "" && started && g.speaking {
		last = text
		onWords(Words{At: time.Now(), Text: text})
	}
}
