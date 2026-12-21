// Command opendive runs the live loop: it watches the screen, takes the
// user's instructions (typed in the tray window or on stdin, one per line),
// and acts. "opendive ticks [-follow] [run.jsonl]" shows a run's timings.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mainplane-ai/mainplane/pkg/provider"

	"github.com/Alezander9/OpenDive/capture"
	"github.com/Alezander9/OpenDive/command"
	"github.com/Alezander9/OpenDive/input"
	"github.com/Alezander9/OpenDive/log"
	"github.com/Alezander9/OpenDive/model"
	"github.com/Alezander9/OpenDive/overlay"
	"github.com/Alezander9/OpenDive/speech"
	"github.com/Alezander9/OpenDive/tick"
	"github.com/Alezander9/OpenDive/tray"
)

func main() {
	home, _ := os.UserHomeDir()
	dir := flag.String("dir", filepath.Join(home, ".opendive"), "where runs are logged")
	if len(os.Args) > 1 && os.Args[1] == "ticks" {
		fs := flag.NewFlagSet("ticks", flag.ExitOnError)
		follow := fs.Bool("follow", false, "keep reading as the run goes")
		fs.Parse(os.Args[2:])
		if err := log.Ticks(os.Stdout, *dir, fs.Arg(0), *follow); err != nil {
			fail(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "setkey" {
		b, err := io.ReadAll(os.Stdin)
		if err == nil {
			err = setKey(strings.TrimSpace(string(b)))
		}
		if err != nil {
			fail(err)
		}
		fmt.Fprintln(os.Stderr, "opendive: key saved")
		return
	}
	modelName := flag.String("model", "gpt-6.1-terra", "OpenAI model")
	tier := flag.String("tier", "fast", "service tier")
	effort := flag.String("effort", "none", "reasoning effort")
	width := flag.Int("width", 512, "frame width in pixels")
	fps := flag.Int("fps", 30, "most frames a second")
	keyFile := flag.String("key", "", "file with the OpenAI key (default $OPENAI_API_KEY)")
	period := flag.Duration("tick", 250*time.Millisecond, "the length of a tick")
	ctxCap := flag.Int("cap", 32000, "rebuild the context past this many tokens")
	maxUSD := flag.Float64("maxusd", 5, "stop when the run has spent this much")
	chatgpt := flag.String("chatgpt", "", "use the ChatGPT plan: a dir with the login's chatgpt.json, instead of a key")
	listenOn := flag.Bool("listen", false, "start with listening on")
	words := flag.String("words", "", "comma-separated names and words that speech should expect")
	configKey := config(filepath.Join(home, ".opendive", "config"))
	flag.Parse()
	if relaunch() {
		return
	}

	key := os.Getenv("OPENAI_API_KEY")
	if *keyFile != "" {
		b, err := os.ReadFile(*keyFile)
		if err != nil {
			fail(err)
		}
		key = strings.TrimSpace(string(b))
	}
	if key == "" {
		key = configKey
	}
	if key == "" {
		key = storedKey()
	}
	if key == "" && *chatgpt == "" {
		fail(fmt.Errorf("no OpenAI key: run opendive setkey < FILE, or set OPENAI_API_KEY, -key FILE or openai_key in ~/.opendive/config"))
	}
	params := map[string]json.RawMessage{
		"reasoning":         json.RawMessage(fmt.Sprintf(`{"effort":%q}`, *effort)),
		"max_output_tokens": json.RawMessage(`256`),
	}
	if *tier != "default" {
		params["service_tier"] = json.RawMessage(fmt.Sprintf("%q", *tier))
	}

	var loop *tick.Loop
	var ov *overlay.Overlay
	lis, mute := listen(&loop, &ov, strings.Split(*words, ","))
	tray.Run(tray.Menu{
		Type:   func(s string) { loop.Typed(s) },
		Stop:   func() { loop.StopTasks() },
		Listen: lis,
		Clear:  func() { ov.Clear("") },
		Quit:   func() { mute(); os.Exit(0) }, // the mic first: exit while the audio thread is in the VAD aborts (Ort::Exception)
	}, func() {
		if !tray.Grants() {
			fail(fmt.Errorf("missing permissions"))
		}
		ov = overlay.New()
		ov.OnMark(func(menu bool) {
			if menu {
				tray.PopMenu()
			} else {
				tray.OpenTyping()
			}
		})
		sw, sh := input.Size()
		lg, err := log.Open(*dir, map[string]any{"model": *modelName, "tier": *tier, "effort": *effort, "width": *width, "screen": []float64{sw, sh}})
		if err != nil {
			fail(err)
		}
		fmt.Fprintln(os.Stderr, "opendive: logging to", lg.Path)
		fmt.Fprintln(os.Stderr, "opendive: ctrl+space types, esc esc stops; quit with ctrl+c here, "+trayMenu+", or a right-click on the mark")
		h := *width * int(sh) / int(sw)
		p := provider.OpenAI("", key)
		if *chatgpt != "" {
			p = provider.ChatGPT("", *chatgpt)
		}
		m := model.New(p, *modelName, params, command.Prompt(*width, h, *period))
		env := &command.Env{Scale: sw / float64(*width), Overlay: ov}
		loop = tick.New(m, lg, env, ov.Thinking, *maxUSD)
		loop.Cap, loop.Period = *ctxCap, *period
		input.Watch(loop.User)
		if err := capture.Start(*width, *fps, ov.InkWindow(), loop.Frame); err != nil {
			fail(err)
		}
		if *listenOn {
			tray.ToggleListen()
		}
		go func() {
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				if s := strings.TrimSpace(sc.Text()); s != "" {
					loop.Typed(s)
				}
			}
		}()
		loop.Run(context.Background())
	})
}

// listen turns speech on and off from the tray, off the main thread: the
// first start can take a while.
func listen(loop **tick.Loop, ov **overlay.Overlay, words []string) (set func(bool), mute func()) {
	var mu sync.Mutex
	var stop func()
	mute = func() { // at once, for quit
		mu.Lock()
		defer mu.Unlock()
		if stop != nil {
			stop()
			stop = nil
		}
	}
	return func(on bool) {
		go func() {
			mu.Lock()
			defer mu.Unlock()
			(*ov).Listening(on)
			if stop != nil {
				stop()
				stop = nil
			}
			if !on {
				fmt.Fprintln(os.Stderr, "opendive: listening off")
				return
			}
			fmt.Fprintln(os.Stderr, "opendive: listening on")
			var err error
			if stop, err = speech.Listen(words, func(w speech.Words) { (*loop).Words(w); (*ov).Heard(w.Text, w.Final) }); err != nil {
				fmt.Fprintln(os.Stderr, "opendive:", err)
			}
		}()
	}, mute
}

// config reads ~/.opendive/config: lines "NAME VALUE" set the default of flag
// NAME, and "openai_key KEY" is the key; # starts a comment.
func config(path string) (key string) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		fail(err)
	}
	for _, ln := range strings.Split(string(b), "\n") {
		name, val, _ := strings.Cut(strings.TrimSpace(ln), " ")
		val = strings.TrimSpace(val)
		switch {
		case name == "" || strings.HasPrefix(name, "#"):
		case name == "openai_key":
			key = val
		default:
			if err := flag.Set(name, val); err != nil {
				fail(fmt.Errorf("%s: %s: %v", path, name, err))
			}
		}
	}
	return key
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "opendive:", err)
	os.Exit(1)
}
