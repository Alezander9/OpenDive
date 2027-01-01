# OpenDive

**Live computer use like OpenAI's Skydive, open source, with the model you choose.**

- Sends the model your screen and words as they change, so it never has to ask for a screenshot
- Clicks, types and draws before the model has finished its answer
- Runs on Mac and Windows
- About 6,500 lines of Go, easy to read and change

<!-- DEMO VIDEO: replace this line with the video URL on a line of its own -->

## How it compares with Skydive

![Seconds until it clicks, after you type a request and after the button it waits for appears](docs/speed.svg)

| | Skydive | OpenDive |
|---|:-:|:-:|
| Open source | <img src="docs/x.svg" width="18" align="absmiddle" alt="no"> | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> |
| Choose your model | <img src="docs/x.svg" width="18" align="absmiddle" alt="no"> | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> |
| Windows | <img src="docs/x.svg" width="18" align="absmiddle" alt="no"> | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> |
| Shell commands | through the Terminal app | run directly |
| Your voice reaches the model as | sound | text, which is slower |
| Check before serious actions | built in | an instruction to the model |
| You pay with | ChatGPT plan | API key, ChatGPT or Claude plan |

## How to install it

**Mac** (Apple silicon, macOS 26). You need [Go](https://go.dev/dl/) and Xcode.

```sh
git clone https://github.com/Alezander9/OpenDive
cd OpenDive
go run ./build
/Applications/OpenDive.app/Contents/MacOS/OpenDive setkey
open /Applications/OpenDive.app
```

`setkey` asks for your OpenAI API key. On first start, allow Screen Recording, Accessibility and the microphone when asked, one after the other. macOS may ask to quit and reopen OpenDive: let it.

**Windows 11.** Install Git and Go:

```powershell
winget install Git.Git
winget install GoLang.Go
```

Then, in a new PowerShell window:

```powershell
git clone https://github.com/Alezander9/OpenDive
cd OpenDive
go run ./build
& "$env:LOCALAPPDATA\OpenDive\OpenDive" setkey
```

Then open OpenDive from the Start menu. The first start downloads a 34 MB speech model; until it is done, you can type.

**With a coding agent.** It can do all of this but the permissions. It gives `setkey` the key through a pipe, such as `printenv OPENAI_API_KEY | … setkey`, and reads `~/.opendive/opendive.log` to see what OpenDive waits for.

## How to use it

It listens from the start: just say what you want. Or use the keys:

| Press | To |
|---|---|
| `Ctrl+Space` | type a request |
| `Ctrl+Option+Space` (Windows: `Ctrl+Alt+Space`) | turn the microphone off or on |
| `Esc` `Esc` | stop everything |

You can also click the box at the top of the screen to type. Its x hides the box, and a click on the plane brings it back.

**To quit**, right-click the Dock icon (Windows: the taskbar icon) or the plane at the top of the screen. The plane's menu also has **Microphone**, to choose which one it uses, and **Start fresh**: it stops all work and forgets everything so far, so old requests do not affect new ones.

It sends nothing to the model until you first type or speak. The price so far is shown on screen, if it is known.

> [!NOTE]
> It acts without asking and has full control of your computer, like Skydive. Your own click or key press interrupts it.

## Which models work

| Model | Works | `OpenDive` command |
|---|---|---|
| OpenAI `openai/gpt-6.1-terra` | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> default | `setkey` |
| Claude `anthropic/claude-haiku-5-5` | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> | `setkey anthropic` |
| ChatGPT plan `chatgpt/gpt-6.1-terra` | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> slower | `login chatgpt` |
| Claude plan `claude-code/claude-haiku-5-5` | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> slower | `login claude-code` |
| Gemini `google/gemini-4-hydrogen` | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> slower | `setkey google` |
| MiniMax `minimax/MiniMax-M3.1-Flash` | <img src="docs/check.svg" width="18" align="absmiddle" alt="yes"> slower | `setkey minimax` |
| DeepSeek `deepseek/deepseek-flash` | sometimes misclicks | `setkey deepseek` |

To switch, run its command as you ran `setkey` in the install steps (`login` needs no key) and reopen OpenDive. The `model` line in `~/.opendive/config` shows which one it uses.

Any OpenAI-compatible server works too, such as Ollama, vLLM or LM Studio, with a model that takes images. For Ollama, add the lines `url http://localhost:11434/v1` and `model mimo-v2.6:9b`. The 9B models we tried often misclick, so use a larger one if you can. If the server needs a key, add a line `urlkey KEY`: your other keys are never sent to it.

## Why Skydive is so fast

![Most agents: the model must ask for each screenshot. Skydive: the model never asks, the screen is sent to it.](docs/live.svg)

- **The model never asks for a screenshot.** Your Mac streams the screen and your voice, and the newest frames are fed to the model.
- **It acts before you finish speaking**, once it is clear what you want.
- **It mostly answers with nothing.** Sometimes it writes a short command, such as `move 412,230`, which runs the moment it arrives.

## How OpenDive does it with any model API

![In both, new frames are sent to the model. Skydive most likely does this next to the model, OpenDive on your computer.](docs/loop.svg)

The model never asks here either. Skydive most likely feeds the frames in on OpenAI's server, to a model that keeps running. OpenDive sends them from your computer, so it works with any API, but each time is a new request.

1. Four times a second, the app collects what is new: the screen, what you said, what you typed.
2. As soon as the model has finished its last answer, the app sends it everything new.
3. Each command in the answer runs as soon as its line is complete.

<sub>OpenAI has not published how Skydive works. This is our reading of its app, its network traffic and our tests.</sub>

## Skydive's commands next to ours

| Group | Skydive | OpenDive | Why it differs |
|---|---|---|---|
| Mouse | `move` `click` `scroll` `hold` `release` | <img src="docs/check.svg" width="18" align="absmiddle" alt=""> same names | |
| Keyboard | `text` `press` | <img src="docs/check.svg" width="18" align="absmiddle" alt=""> same names | |
| Timing | `sleep` `wait` `stop` | <img src="docs/check.svg" width="18" align="absmiddle" alt=""> same names | |
| Drawing | `rect` `circle` `arc` `line` `polyline` `label` `platter` `eraser` `clear` | <img src="docs/check.svg" width="18" align="absmiddle" alt=""> same names | |
| Memory | `search` | <img src="docs/check.svg" width="18" align="absmiddle" alt=""> same name | |
| Mouse | none | `drag` | one line, not three |
| Keyboard | `hotkey` | none | `press` does it |
| Drawing | `pen2`…`pen7` `bg` `text1` `selection` | `pen` `marker` `write` `select` | clearer names |
| Drawing | none | `arrow` | one line, not several |
| Drawing | `canvas` | none | not built |
| Memory | `newContext` `contextRemaining`, notes and memory | `newcontext` `note` `memorize` | one plain line each |
| Tasks | `task.activate` `task.finish` `task.dismiss` | `task` `done` `dismiss` | shorter |
| Apps | none | `open` `window` | fewer clicks |
| Shell | none | `sh` | fewer clicks |
| Captions | shown by the app | `say` | the model writes them |
| Approval | `confirm` | none | an instruction, not a command |
| Screen | `inspect` | none | the model uses the image |
| Voice | `hangup` | none | you turn it off |

## Where to change how it works

- [`tick/process.go`](tick/process.go): what the model sees
- [`command/command.go`](command/command.go): the prompt and every command
- [`tick/loop.go`](tick/loop.go): when the model is called

Issues are welcome. We do not take pull requests: we write the code ourselves and credit you as co-author.

MIT license; on Windows, speech recognition is Telegram's [TinyASR](https://github.com/dkaraush/tinyasr), under [Apache 2.0](speech/tinyasr/LICENSE). A side project from [Mainplane](https://github.com/mainplane-ai/mainplane), not affiliated with OpenAI.
