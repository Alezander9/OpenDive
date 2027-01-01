// Package tinyasr runs Telegram's TinyASR speech recognizer, tinyasr.dll.
//
// tinyasr.dll is github.com/dkaraush/tinyasr at commit c2e03f2 (Apache 2.0, see
// LICENSE), changed by OpenDive with tinyasr.patch: a sentence that runs past
// 20 s ends at its last full stop, so that a busy PC does not fall behind for
// ever. To build it again on Linux, with Rust 1.101.0, its target
// x86_64-pc-windows-gnu and uv (the folder matters: its path changes the bytes):
//
//	git clone https://github.com/dkaraush/tinyasr /tmp/tinyasr && cd /tmp/tinyasr
//	git checkout c2e03f2 && git apply OPENDIVE/speech/tinyasr/tinyasr.patch
//	SOURCE_DATE_EPOCH=0 uvx --from cargo-zigbuild==0.25.1 --with ziglang==0.17.1 \
//		cargo-zigbuild rustc --lib --release --features c-api --crate-type cdylib --target x86_64-pc-windows-gnu
package tinyasr

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unsafe"
)

const (
	dllSum = "35ac34e7c8e17a897a6d3ab3ac70ab459e44e8bbebe8b36cbb6185fc0030e209"
	beam   = 4
	hold   = 16000 * 4 / 10 // samples a word stays the same before it is given: it is decoded again each 0.32 s
	bufLen = 800            // samples that Hear takes at most
	maxOut = 1 << 20        // bytes of an answer at most
)

// Engine is the loaded model. It is not safe for use by two goroutines at once.
type Engine struct {
	dll    *syscall.DLL
	models uintptr
}

// Load starts the recognizer, tinyasr.dll in the folder of this program, with
// the bytes of its model and of Silero VAD. Both must be files known to be good.
func Load(model, vad []byte) (*Engine, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(filepath.Dir(exe), "tinyasr.dll")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != dllSum {
		return nil, fmt.Errorf("%s is not the file OpenDive expects: run go run ./build again", path)
	}
	dll, err := syscall.LoadDLL(path)
	if err != nil {
		return nil, err
	}
	e, msg := &Engine{dll: dll}, make([]byte, 512)
	if e.models = e.call("tinyasr_load", uintptr(unsafe.Pointer(&model[0])), uintptr(len(model)), uintptr(unsafe.Pointer(&vad[0])), uintptr(len(vad)), uintptr(unsafe.Pointer(&msg[0])), uintptr(len(msg))); e.models == 0 {
		return nil, fmt.Errorf("cannot load the speech model: %s", bytes.TrimRight(msg, "\x00"))
	}
	return e, nil
}

// call calls a function of the DLL. The directive keeps the Go memory in args
// alive and in place for that time, when it is converted in the call itself.
//
//go:uintptrescapes
func (e *Engine) call(name string, args ...uintptr) uintptr {
	r, _, _ := e.dll.MustFindProc(name).Call(args...)
	return r
}

// str is the C string at p, or "" if it is too long.
func str(p uintptr) string {
	if p == 0 {
		return ""
	}
	b := *(**byte)(unsafe.Pointer(&p))
	for n := range maxOut {
		if *(*byte)(unsafe.Add(unsafe.Pointer(b), n)) == 0 {
			return string(unsafe.Slice(b, n))
		}
	}
	return ""
}

// Session is one stretch of listening.
type Session struct {
	e     *Engine
	s     uintptr
	at    int    // samples heard
	done  []word // the utterance's words that do not change any more
	all   []word // and with those that still can
	given int    // words of it given
	gave  string // those words
}

type word struct {
	Text  string
	Join  bool // no space before it
	since int  // samples heard when it came
}

// Session starts to listen for English. words are names to expect, 32 at most.
func (e *Engine) Session(words []string) (*Session, error) {
	lang, msg := []byte("en\x00"), make([]byte, 512)
	s := e.call("tinyasr_session_new", e.models, uintptr(unsafe.Pointer(&lang[0])), 0, beam, 0, uintptr(unsafe.Pointer(&msg[0])), uintptr(len(msg)))
	if s == 0 {
		return nil, fmt.Errorf("cannot start speech recognition: %s", bytes.TrimRight(msg, "\x00"))
	}
	if len(words) > 0 {
		names := []byte(strings.ReplaceAll(strings.Join(words, ", "), "\x00", "") + "\x00")
		e.call("tinyasr_session_set_context", s, uintptr(unsafe.Pointer(&names[0])), 0, 0, 0)
	}
	return &Session{e: e, s: s}, nil
}

func (s *Session) Close() { s.e.call("tinyasr_session_free", s.s) }

// Hear takes the next 16 kHz samples, bufLen at most. It gives the utterance so
// far when there is more of it, final when the speaker has paused after it.
// Before that a word must stay the same for a while: the first guesses at the
// last words are often wrong.
func (s *Session) Hear(pcm []int16) (text string, final bool, err error) {
	if len(pcm) == 0 || len(pcm) > bufLen {
		return "", false, fmt.Errorf("%d samples", len(pcm))
	}
	f := make([]float32, len(pcm))
	for i, v := range pcm {
		f[i] = float32(v) / 32768
	}
	var events []struct {
		Type              string
		Words, Open, Tail []word
	}
	answer := str(s.e.call("tinyasr_session_push", s.s, uintptr(unsafe.Pointer(&f[0])), uintptr(len(f))))
	if err := json.Unmarshal([]byte(answer), &events); err != nil {
		return "", false, err
	}
	s.at += len(pcm)
	for _, ev := range events {
		now := s.done
		switch ev.Type {
		case "commit": // a sentence is over, but the speaker may be in the next one already
			s.done = append(s.done, ev.Words...)
			now, final = s.done, true
		case "partial":
			open := append(ev.Open, ev.Tail...)
			now, final = append(s.done[:len(s.done):len(s.done)], open...), final && len(open) == 0
		default:
			continue
		}
		same := true
		for i := range now {
			same = same && i < len(s.all) && norm(now[i].Text) == norm(s.all[i].Text)
			if now[i].since = s.at; same {
				now[i].since = s.all[i].since
			}
		}
		s.all = now
	}
	if final {
		text = join(s.all)
		s.done, s.all, s.given, s.gave = nil, nil, 0, ""
		return text, text != "", nil
	}
	n := 0
	for n < len(s.all) && (n < len(s.done) || s.at-s.all[n].since >= hold) {
		n++
	}
	if text = join(s.all[:n]); n < s.given || text == s.gave {
		return "", false, nil
	}
	s.given, s.gave = n, text
	return text, false, nil
}

func norm(w string) string {
	return strings.ToLower(strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }))
}

func join(ws []word) string {
	s := ""
	for _, w := range ws {
		if !w.Join {
			s += " "
		}
		s += w.Text
	}
	return strings.TrimSpace(s)
}
