package speech

// The Swift shim is built into a .syso, which go build links. ld -r drops the
// __LLVM section that swiftc adds and cgo refuses.
//go:generate sh -c "swiftc -c -wmo -O -swift-version 5 -parse-as-library -module-name odspeech -import-objc-header speech_darwin.h -o swift.o apple_darwin.swift && ld -r -o speech_darwin_arm64.syso swift.o && rm swift.o"

/*
#cgo LDFLAGS: -L/usr/lib/swift -framework Speech -framework AVFoundation -framework CoreMedia -framework Foundation
#include <stdlib.h>
char *od_speech_mics(void);
char *od_speech_start(const char *mic, const char *words);
void od_speech_stop(void);
void od_speech_feed(short *samples, int n);
char *od_speech_finalize(void);
*/
import "C"

import (
	"errors"
	"strings"
	"sync"
	"time"
	"unsafe"
)

var (
	mu       sync.Mutex
	started  bool
	g        *gate
	onWords  func(Words)
	onChange func(error)
)

// Mics are the names of the microphones.
func Mics() []string {
	c := C.od_speech_mics()
	defer C.free(unsafe.Pointer(c))
	return strings.FieldsFunc(C.GoString(c), func(r rune) bool { return r == '\n' })
}

// Listen starts Apple's SpeechAnalyzer on the mic named, or on the system's when
// that one is not there, and calls f for each update until stop: the utterance
// so far, then final at the end of speech. It calls changed(nil) when it should start
// again: a mic was plugged in or out. note is for Windows, which downloads its model.
func Listen(mic string, words []string, note func(string), changed func(stopped error), f func(Words)) (stop func(), err error) {
	mu.Lock()
	defer mu.Unlock()
	if g == nil {
		if g, err = newGate(); err != nil {
			return nil, err
		}
	}
	g.vad.Reset()
	g.pre, g.speaking = nil, false
	onWords, onChange = f, changed
	m := C.CString(mic)
	defer C.free(unsafe.Pointer(m))
	w := C.CString(strings.Join(words, "\n"))
	defer C.free(unsafe.Pointer(w))
	if e := C.od_speech_start(m, w); e != nil {
		defer C.free(unsafe.Pointer(e))
		return nil, errors.New(C.GoString(e))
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
	if end {
		at, f := time.Now().Add(-hang), onWords
		go func() {
			c := C.od_speech_finalize()
			defer C.free(unsafe.Pointer(c))
			if text := strings.TrimSpace(C.GoString(c)); text != "" {
				f(Words{At: at, Text: text, Final: true})
			}
		}()
	}
}

//export odChanged
func odChanged() { go onChange(nil) }

// odWords takes partial words during speech only: after it, the final words
// are on their way, and a late partial would outlive them.
//
//export odWords
func odWords(c *C.char) {
	mu.Lock()
	defer mu.Unlock()
	if text := strings.TrimSpace(C.GoString(c)); text != "" && started && g.speaking {
		onWords(Words{At: time.Now(), Text: text})
	}
}
