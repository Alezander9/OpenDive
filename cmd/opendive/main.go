// Command opendive runs the live loop: it watches the screen, takes the
// user's instructions (typed in the tray window or on stdin, one per line),
// and acts. "opendive ticks [-follow] [run.jsonl]" shows a run's timings.
package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mainplane-ai/mainplane/pkg/catalog"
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
	logins := filepath.Join(home, ".opendive", "login")
	modelName := flag.String("model", "openai/gpt-6.1-terra", "a model of the Mainplane catalog, or google/gemini-4-hydrogen")
	url := flag.String("url", "", "an OpenAI-compatible server, such as http://localhost:11434/v1; -model is then its name there")
	urlKey := flag.String("urlkey", "", "the key for -url, if it needs one")
	tier := flag.String("tier", "fast", "OpenAI service tier")
	effort := flag.String("effort", "", "reasoning effort (default: the lowest the model has)")
	width := flag.Int("width", 512, "frame width in pixels")
	fps := flag.Int("fps", 30, "most frames a second")
	keyFile := flag.String("key", "", "file with the provider's key (default: the one setkey saved); never sent to -url")
	period := flag.Duration("tick", 250*time.Millisecond, "the length of a tick")
	ctxCap := flag.Int("cap", 32000, "rebuild the context past this many tokens")
	listenOn := flag.Bool("listen", true, "start with the microphone on")
	mic := flag.String("mic", "", "the microphone's name, as in the menu (default: the system's)")
	words := flag.String("words", "", "comma-separated names and words that speech should expect")
	configPath := filepath.Join(home, ".opendive", "config")
	configKey := config(configPath)
	next := func(id string) string { // the model to use after a login or setkey of provider id
		if *url == "" && strings.HasPrefix(*modelName, id+"/") {
			return *modelName
		}
		return model.Of(id)
	}
	if len(os.Args) > 2 && os.Args[1] == "login" {
		id := os.Args[2]
		if err := login(id, logins); err != nil {
			fail(err)
		}
		fmt.Fprintln(os.Stderr, "opendive: logged in to", id)
		useModel(configPath, next(id), *url != "")
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "setkey" {
		id := "openai"
		if len(os.Args) > 2 {
			id = os.Args[2]
		}
		if err := askKey(id, next(id)); err != nil {
			fail(err)
		}
		fmt.Fprintln(os.Stderr, "opendive: key saved")
		useModel(configPath, next(id), *url != "")
		return
	}
	flag.Parse()
	if relaunch() {
		return
	}

	key := func(id string) string {
		if *keyFile == "" {
			return cmp.Or(configKey, storedKey(id))
		}
		b, err := os.ReadFile(*keyFile)
		if err != nil {
			fail(err)
		}
		return strings.TrimSpace(string(b))
	}
	var loop *tick.Loop
	var ov *overlay.Overlay
	lis, use, mute := listen(&loop, &ov, mic, strings.Split(*words, ","))
	quit := func() { // the mic before the exit: an exit while the audio thread is in the VAD aborts (Ort::Exception)
		command.QuitShells()
		mute()
		os.Exit(0)
	}
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		if !signal.Ignored(syscall.SIGHUP) { // nohup
			signal.Notify(c, syscall.SIGHUP)
		}
		<-c
		signal.Reset() // a second ctrl+c ends OpenDive at once
		quit()
	}()
	tray.Run(tray.Menu{
		Type:   func(s string) { loop.Typed(s) },
		Stop:   func() { loop.StopTasks() },
		Listen: lis,
		Clear:  func() { ov.Clear("") },
		Fresh:  func() { loop.StartFresh() },
		Quit:   quit,
		Mics:   func() ([]string, string) { return speech.Mics(), *mic },
		Mic: func(name string) {
			saveMic(configPath, name)
			use(name)
		},
	}, func() {
		if !tray.Grants() {
			quit()
		}
		ov = overlay.New()
		ov.OnMark(func(menu bool) {
			if menu {
				tray.PopMenu()
			} else {
				tray.OpenTyping()
			}
		})
		ov.Status("Connecting", false)
		failed := showTrouble(ov)
		src := open(*modelName, *url, *urlKey, key, logins, failed)
		params, cost := params(src.Preset, *effort, *tier)
		sw, sh := input.Size()
		lg, err := log.Open(*dir, map[string]any{"model": *modelName, "tier": *tier, "effort": *effort, "width": *width, "screen": []float64{sw, sh}})
		if err != nil {
			fail(err)
		}
		fmt.Fprintln(os.Stderr, "opendive: logging to", lg.Path)
		fmt.Fprintln(os.Stderr, "opendive: ctrl+space types, esc esc stops; quit with ctrl+c here, "+trayMenu+", or a right-click on the mark")
		h := *width * int(sh) / int(sw)
		m := model.New(src, params, cost, command.Prompt(*width, h, *period))
		env := &command.Env{Scale: sw / float64(*width), Overlay: ov}
		loop = tick.New(m, lg, env, ov.Thinking, failed)
		loop.Cap, loop.Period = *ctxCap, *period
		input.Watch(loop.User)
		if err := capture.Start(*width, *fps, ov.InkWindow(), loop.Frame); err != nil {
			fail(err)
		}
		tray.Ready()
		ov.Hint("Ctrl+Space to type") // until the user first types or speaks
		if *listenOn {
			tray.ToggleListen()
		} else {
			ov.Status(micOff, false)
		}
		fmt.Fprintln(os.Stderr, "opendive: ready")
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

// showTrouble shows why requests fail, on screen and in the log, until one
// works again (nil).
func showTrouble(ov *overlay.Overlay) func(*model.Trouble) {
	shown := ""
	return func(t *model.Trouble) {
		text := ""
		if t != nil {
			if text = t.Text; !t.Stop {
				text += " Trying again."
			}
		}
		if text == shown {
			return
		}
		shown = text
		ov.Trouble(text)
		if t == nil {
			fmt.Fprintln(os.Stderr, "opendive: requests work again")
			return
		}
		fmt.Fprintln(os.Stderr, "opendive:", t)
		if t.Fix != "" {
			fmt.Fprintln(os.Stderr, "opendive: the command:", ownCommand(t.Fix))
		}
	}
}

// open opens the model. Without a key, a login or the network it says so and
// waits for them.
func open(name, url, urlKey string, key func(string) string, logins string, failed func(*model.Trouble)) model.Source {
	for {
		var src model.Source
		var err error
		if url != "" {
			src, err = model.OpenURL(url, name, urlKey)
		} else {
			src, err = model.Open(context.Background(), name, key, logins)
		}
		var t *model.Trouble
		errors.As(err, &t)
		failed(t)
		if t == nil {
			return src
		}
		time.Sleep(2 * time.Second)
	}
}

// listen turns speech on and off from the tray, off the main thread: the
// first start can take a while. use changes the microphone.
func listen(loop **tick.Loop, ov **overlay.Overlay, mic *string, words []string) (set func(bool), use func(string), mute func()) {
	var mu sync.Mutex
	var stop func()
	var turn func()
	var want sync.Mutex // for on and *mic: mu is held while the microphone starts
	var on bool
	var why string  // listening stopped by itself
	mute = func() { // at once, for quit
		want.Lock()
		on = false
		want.Unlock()
		mu.Lock()
		defer mu.Unlock()
		if stop != nil {
			stop()
			stop = nil
		}
	}
	changed := func(stopped error) {
		if stopped == nil {
			turn()
			return
		}
		fmt.Fprintln(os.Stderr, "opendive: not listening:", stopped)
		want.Lock()
		defer want.Unlock()
		if on {
			why = "Not listening: " + stopped.Error() + ". You can type."
			tray.ToggleListen() // the microphone shows as off: one press starts it again
		}
	}
	turn = func() { // to on, with the microphone as it is now
		mu.Lock()
		defer mu.Unlock()
		if stop != nil {
			stop()
			stop = nil
		}
		want.Lock()
		on, name, off := on, *mic, cmp.Or(why, micOff)
		why = ""
		want.Unlock()
		if !on {
			fmt.Fprintln(os.Stderr, "opendive: listening off")
			(*ov).Status(off, false)
			return
		}
		(*ov).Status("Connecting", false)
		state := "Listening"
		if name != "" && !slices.Contains(speech.Mics(), name) {
			state = "Listening on the system's microphone: " + name + " is not connected"
		}
		var err error
		stop, err = speech.Listen(name, words, func(s string) { (*ov).Status(s, false) }, changed, func(w speech.Words) { (*loop).Words(w); (*ov).Heard(w.Text, w.Final) })
		if err != nil {
			fmt.Fprintln(os.Stderr, "opendive: not listening:", err)
			(*ov).Status("Not listening: "+err.Error()+". You can type.", false)
			return
		}
		fmt.Fprintln(os.Stderr, "opendive:", strings.ToLower(state[:1])+state[1:])
		(*ov).Status(state, true)
	}
	set = func(b bool) {
		want.Lock()
		defer want.Unlock()
		on = b
		go turn()
	}
	use = func(name string) {
		want.Lock()
		defer want.Unlock()
		if *mic = name; on {
			go turn()
		}
	}
	return set, use, mute
}

// saveMic makes name the microphone of the config; "" is the system's.
func saveMic(path, name string) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, "opendive: the microphone is not saved:", err)
		return
	}
	s := regexp.MustCompile("(?m)^[ \t]*mic([ \t].*)?(\n|$)").ReplaceAllString(string(b), "")
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if name != "" {
		s += "mic " + name + "\n"
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "opendive: the microphone is not saved:", err)
	}
}

// config reads ~/.opendive/config: lines "NAME VALUE" set the default of flag
// NAME, and "key KEY" is the key of the model's provider, never sent to -url; # starts a comment.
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
		case name == "key":
			key = val
		default:
			if err := flag.Set(name, val); err != nil {
				fail(fmt.Errorf("%s: %s: %v", path, name, err))
			}
		}
	}
	return key
}

// useModel makes id the model of the config. The lines that would win over it
// or stop it (the url and its model, a key, an effort that id does not have)
// become comments.
func useModel(path, id string, url bool) {
	if id == "" {
		fmt.Fprintln(os.Stderr, "opendive: to use it, add a line to", path+": model NAME")
		return
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		fail(err)
	}
	line, there := "model "+id, false
	lines := strings.Split(strings.TrimRight(string(b), "\r\n"), "\n")
	for i, ln := range lines {
		name, val, _ := strings.Cut(strings.TrimSpace(ln), " ")
		switch {
		case name == "model" && !url:
			lines[i], there = line, true
		case name == "model" || name == "url" || name == "key" || name == "effort" && !model.HasEffort(id, strings.TrimSpace(val)):
			lines[i] = "# " + ln
			fmt.Fprintf(os.Stderr, "opendive: the %s line in %s would get in the way: it is a comment now\n", name, path)
		}
	}
	if !there {
		lines = append(lines, line)
	}
	if err := os.WriteFile(path, []byte(strings.TrimLeft(strings.Join(lines, "\n"), "\n")+"\n"), 0o600); err != nil {
		fail(err)
	}
	fmt.Fprintln(os.Stderr, "opendive: the model is now", id+". If OpenDive is open, quit it and open it again.")
}

// params are the preset's at the effort named, or the lowest it has, and at
// the service tier on OpenAI, whose fast and priority tiers cost twice as much.
func params(pr catalog.Preset, effort, tier string) (map[string]json.RawMessage, catalog.Cost) {
	out, cost := maps.Clone(pr.Params), pr.Cost
	for _, s := range pr.Settings {
		if s.Name != "effort" {
			continue
		}
		i := slices.IndexFunc(s.Values, func(v catalog.Value) bool { return v.Name == effort })
		if effort == "" {
			i = 0
		}
		if i < 0 {
			fail(fmt.Errorf("%s has no effort %s", pr.Name, effort))
		}
		maps.Copy(out, s.Values[i].Params)
	}
	if pr.Provider == "openai" && tier != "default" {
		out["service_tier"] = json.RawMessage(fmt.Sprintf("%q", tier))
		cost = catalog.Cost{Input: cost.Input * 2, Output: cost.Output * 2, CacheRead: cost.CacheRead * 2, CacheWrite: cost.CacheWrite * 2}
	}
	return out, cost
}

// login signs in to a subscription: it prints what to open and reads the
// paste from stdin. It does not wait for a paste when stdin has ended.
func login(id, logins string) error {
	ctx, cancel := context.WithCancelCause(context.Background())
	paste, none := make(chan string), make(chan struct{})
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		got := false
		for sc.Scan() {
			if s := strings.TrimSpace(sc.Text()); s != "" {
				got = true
				paste <- s
			}
		}
		if !got {
			close(none)
		}
	}()
	err := model.Login(ctx, id, logins, func(p provider.Prompt) {
		if p.Paste {
			go func() {
				<-none
				cancel(errors.New("this login needs a person: run it in a terminal:\n  " + ownCommand("login "+id)))
			}()
		}
		fmt.Fprintln(os.Stderr, p.Text)
		fmt.Fprintln(os.Stderr, p.URL)
		if p.Code != "" {
			fmt.Fprintln(os.Stderr, "code:", p.Code)
		}
	}, paste)
	return cmp.Or(context.Cause(ctx), err)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "opendive:", err)
	os.Exit(1)
}
