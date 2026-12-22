# OpenDive

A live computer use loop in Go: the model watches the screen, hears you, and acts as it streams.
A reference implementation of a Skydive-like loop on public model APIs, not a product.

```
tick machine:    every period (-tick, 250 ms): record frames, words, typed lines -> process -> processed tick (maybe empty)
request machine: whenever no request is in flight: send all ready processed ticks in one request
                 -> each streamed line of the reply runs at once
```

macOS 26 and Windows 11. Needs Go 1.27, Xcode (swiftc) on the Mac or MinGW-w64 gcc (for cgo) on Windows, and an OpenAI key.

```
go run ./build                         # makes ~/Applications/OpenDive.app and signs it (see below)
./opendive setkey < FILE               # puts the OpenAI key in the login keychain (or OPENAI_API_KEY, -key FILE, ~/.opendive/config)
open ~/Applications/OpenDive.app       # first start: it lists the permissions it needs and opens their settings
ctrl+space                             # type an instruction in the field over the mark (or click the mark, or ctrl+opt+return)
ctrl+opt+space                         # listen (or "listen true" in ~/.opendive/config); cmd+d in the field, or its mic button
escape escape                          # within a second: stop all tasks (or the stop button)
                                       # quit: Quit in the OD menu bar item, or right-click the mark
```

The app signs with "OpenDive Local", a self-signed certificate that the first build makes in the login keychain (no Apple account). That build asks once, in the terminal, for the login password, so that codesign may use the key without a dialog. The identity stays the same, so the permissions survive rebuilds. OPENDIVE_SIGN_IDENTITY signs with another identity.

macOS gives permissions to the app that started a process: OpenDive.app holds Screen Recording, Accessibility, Microphone, and Automation for the apps its scripts control. Started from a terminal, the app starts itself again through macOS and logs to `~/.opendive/opendive.log`. For development, a bare binary runs in the terminal with the terminal's permissions (quit with ctrl+c):

```
go generate ./speech && go build ./cmd/opendive && ./opendive -listen    # type an instruction in the terminal and press Return
./opendive ticks                       # per-stage timings of the last run
```

On Windows:

```
go run ./build                         # makes %LOCALAPPDATA%\OpenDive (OpenDive.exe, no console, and the speech DLLs) and an OpenDive Start menu entry
Get-Content FILE | & "$env:LOCALAPPDATA\OpenDive\OpenDive.exe" setkey   # puts the OpenAI key in the Credential Manager
OpenDive                               # from the Start menu; it logs to ~/.opendive/opendive.log; the OD icon (in the notification area overflow) has the menu
ctrl+space, ctrl+alt+space, esc esc    # as on the Mac; ctrl+d in the field toggles listening
```

It needs no permissions (only the Windows microphone privacy switch). Speech is NVIDIA Nemotron Speech Streaming 0.6B in sherpa-onnx, downloaded on the first listen (463 MB). sh runs Windows PowerShell. For development, `go build ./cmd/opendive` makes a console binary; copy the sherpa-onnx DLLs (lib/x86_64-pc-windows-gnu of the sherpa-onnx-go-windows module) beside it.

`~/.opendive/config` holds flag defaults, one per line (`listen true`, `width 640`), and can hold `openai_key KEY`.

The model can run shell commands: `sh CMD` runs at once in the background, and a `sh <<` block runs when its `end` line arrives. The output (at most 2,000 characters) comes back in its next message. When macOS refuses a permission, the model is told not to retry and to ask you.

Where things are: `tick/loop.go` runs the two machines, `tick/process.go` turns each period into what the model gets,
`command/command.go` is the command language, `model/` talks to the model. Every run is logged to `~/.opendive/runs/`.

The shortcuts follow Skydive. While OpenDive runs it takes Control+Space with an event tap, ahead of Skydive's own launcher and the macOS input source switch; they get it back when it quits.

The two numbers over the mark at the top of the screen are the run's cost so far and the last request's latency (sent to its first command line).

The model sees "context left N of M tokens" (-cap, 32000) in each message. At 0, or when it writes newcontext, the context starts fresh: older ticks drop out, and its memory, tasks and notes are kept. search QUERY finds earlier lines.

MIT license.
