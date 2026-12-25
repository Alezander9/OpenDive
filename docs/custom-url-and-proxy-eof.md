

# Postmortem & Technical Documentation — OpenDive Local-Proxy Streaming Failure

**Repo:** Alezander9/OpenDive (local patch branch)
**Date:** 2025-07-11
**Severity:** P2 — total loss of model connectivity when pointed at any local OpenAI-compatible proxy

---

## 1. Executive Summary

OpenDive could not be pointed at an arbitrary OpenAI-compatible endpoint (e.g. a local proxy on `127.0.0.1:8045`). Even after manually wiring a URL, every idle tick crashed the HTTP stream. Two independent defects compounded:

1. **No `-url` flag existed** [F], so the only path was `model.Open()` against the Mainplane catalog, which hard-codes provider shapes and has no `base_url` override.
2. **The system prompt demanded a 0-character empty reply on idle ticks** [F]. Local OpenAI-compatible proxies (reproduced on antigravity-tools) close the chunked SSE stream on a 0-token completion *without* emitting `data: [DONE]` or the final `0\r\n\r\n` chunk terminator, producing `unexpected EOF` (Go `net/http`) or `The response ended prematurely (ResponseEnded)` (PowerShell `Invoke-WebRequest`).

A third, subtler issue — **stale keep-alive socket reuse** on short-lived local proxies — caused intermittent `connection reset` errors even when the stream *did* carry data.

The patch (three files, ~60 lines) resolves all three.

---

## 2. Root-Cause Findings

### 2a. No custom OpenAI-compatible `base_url` (`-url`) in OpenDive

[F] The original `cmd/opendive/main.go` exposed only `-model`, `-tier`, `-effort`, `-width`, `-dir`. The `open()` helper called `model.Open(ctx, name, key, logins)`, which resolves the model id against the Mainplane catalog and returns a `Source` whose `Provider` is one of the catalog's fixed shapes. There was no code path to inject an arbitrary `base_url`.

[F] `model.Open()` (line 278 of the pre-patch file) returns `Source{Preset: pr, Name: pr.Name, …}` where `pr.Name` comes from the catalog entry. For a non-catalog id the lookup fails or yields an empty `Name`.

**Consequence:** Any attempt to use a local proxy required out-of-tree monkey-patching.

### 2b. Empty `Source.Name` → `"No connection to ."`

[F] When a `Source` is constructed without a catalog hit, `Source.Name` is `""`. The connection-error path in `main.go` formats the message as `"No connection to " + src.Name + "."`, producing the user-visible string **`No connection to .`** (trailing dot, no host).

[F] The patch's `OpenURL()` sets `name := cmp.Or(u.Host, "custom endpoint")` and assigns it to both `Preset.Name` and `Source.Name`, eliminating the empty-string case.

### 2c. The 0-token idle-tick streaming bug (primary defect)

[F] The pre-patch system prompt in `command/command.go` (line 50) read:

> *"Reply with command lines only, one per line, or with an **empty reply (no text at all, not a placeholder such as "(empty)")** when nothing should be done now."*

[F] On every idle tick (a frame with no new user input), the model is instructed to emit **zero characters**. The LLM produces a 0-token completion.

[F] The local OpenAI-compatible proxy (antigravity-tools, `127.0.0.1:8045`) handles this by closing the chunked HTTP response **without** the SSE terminator sequence:

```
data: [DONE]\n\n
0\r\n\r\n          ← final chunk (Go net/http requires this)
```

[F] Observed client-side errors:

| Client | Error string |
|---|---|
| Go `net/http` (OpenDive) | `unexpected EOF` |
| PowerShell `Invoke-WebRequest` | `The response ended prematurely (ResponseEnded)` |

[F] The Go HTTP client's chunked-encoding reader (`http.readChunk`) expects either a `0\r\n\r\n` final chunk or a clean connection close *after* the body is complete. A premature close mid-stream (no final chunk) is surfaced as `unexpected EOF`.

[D] The proxy likely treats a 0-token completion as "nothing to stream" and calls `resp.Close()` or `w.Close()` before writing the SSE `[DONE]` sentinel, rather than emitting an empty `data: ` line followed by `data: [DONE]`.

**Why this is subtle:** The bug only manifests on *idle* ticks. Any tick with actual content (a user utterance, a frame change) produces ≥ 1 token, the proxy streams normally, and the connection works. The failure is therefore intermittent and load-dependent, making it easy to misdiagnose as a network issue.

### 2d. Stale keep-alive socket reuse on local proxies

[F] The patch wraps the provider's `Headers` callback in `OpenURL()` to set `req.Close = true` on every outgoing request:

```go
s.Provider.Headers = func(req *http.Request, k string) {
    req.Close = true
    if origHeaders != nil {
        origHeaders(req, k)
    }
}
```

[F] `req.Close = true` tells Go's `net/http` transport to send `Connection: close` and **not** return the socket to the idle-connection pool.

[D] Local proxies (antigravity-tools, and likely other lightweight Go/Python SSE servers) do not enforce the HTTP/1.1 keep-alive timeout correctly. A socket returned to the pool may be closed server-side before the next request reuses it, producing `read: connection reset by peer` or a silent `EOF` on the first byte of the next response. Setting `req.Close = true` forces a fresh TCP connection per request, eliminating the race.

---

## 3. What Was Fixed & How

### 3.1 `cmd/opendive/main.go`

| Change | Detail |
|---|---|
| New flag `-url` | `baseURL := flag.String("url", "", "OpenAI-compatible base URL (allows any model id)")` [F] |
| `open()` signature | Gained `baseURL string` parameter [F] |
| `open()` body | Branches: `if baseURL != ""` → `model.OpenURL(baseURL, name, key)`; else → original `model.Open(ctx, name, key, logins)` [F] |
| Call site | `src := open(*modelName, *baseURL, key, logins, failed)` [F] |

### 3.2 `model/model.go`

| Change | Detail |
|---|---|
| New imports | `net/http`, `neturl "net/url"` [F] |
| **`OpenURL()`** (new, ~35 lines) | Parses & validates `rawURL` (scheme + host required). Builds a `catalog.Preset{Name: host, Provider: "custom", Model: id}`. Uses `provider.Shapes["openai-chat"]` for the provider shape. Falls back to a generated key `"opendive-" + statefile.NewID()` if `key("custom")` returns `""`. **Sets `req.Close = true`** via a wrapped `Headers` callback. Returns `Source{Preset, Name: host, key, Provider}` [F] |
| **`noop` filter** (3 sites in `Send()`) | Every line-extraction path now guards with `!strings.EqualFold(l, "noop")`: (1) streaming line-by-line, (2) buffer flush after stream ends, (3) non-streamed `statefile.Text` body split. This ensures the literal token `noop` is never forwarded to the command dispatcher [F] |

### 3.3 `command/command.go`

| Change | Detail |
|---|---|
| Prompt: idle-reply instruction | `"or with an empty reply (no text at all, not a placeholder such as "(empty)")"` → `"or with the single word noop"` [F] |
| Prompt: speech-fragment rule | `"reply empty and the next piece comes"` → `"reply noop and the next piece comes"` [F] |
| Prompt: idle-tick example | `"write nothing"` → `"write noop"` (two occurrences) [F] |
| Prompt: wait-for-appearance rule | `"reply empty: a new frame comes"` → `"reply noop: a new frame comes"` [F] |

The net effect: the model **always emits at least one token** (`noop`) on every tick, so the proxy always has a non-empty completion to stream, always writes `data: [DONE]`, and always terminates the chunked response correctly.

---

## 4. What Still Needs to Be Fixed in Upstream Code

### 4.1 Alezander9/OpenDive

| Item | Detail |
|---|---|
| **Merge `-url` / `OpenURL` upstream** | The flag and function are local patches. Upstream should accept an optional `-url` (or `-base-url`) flag and route through `OpenURL` when set. [D] The maintainer may prefer a config-file approach; either way the code path is ready. |
| **Optional `-noop-idle` flag** | Even with the `noop` prompt change, a user might want to revert to true-empty replies for a proxy that *does* handle 0-token completions correctly. A `-noop-idle` boolean flag (default `true`) would let the prompt switch between `"noop"` and `"empty reply"` at runtime. [D] |
| **Graceful empty-stream handling** | `Send()` should detect a 0-byte / 0-token response and treat it as a successful no-op rather than surfacing `unexpected EOF` as a `*Trouble`. A `resp.Body` read that returns `io.EOF` with zero bytes read should be silently swallowed. [D] |
| **Optional TTS on `say`** | The `say` command currently has no audio output. Upstream should add an optional TTS backend (e.g. `espeak-ng`, `piper`, or a cloud TTS) gated behind a `-tts` flag. [D] |

### 4.2 antigravity-tools proxy

| Item | Detail |
|---|---|
| **Emit SSE `[DONE]` on 0-token completions** | When the upstream model returns 0 tokens, the proxy must still write: `data: [DONE]\n\n` followed by the final chunk `0\r\n\r\n` (or, for HTTP/1.1 chunked, the zero-length final chunk). Closing the connection without these bytes is a protocol violation per RFC 9112 §7.1 and the OpenAI SSE spec. [F] (observed behaviour) / [D] (the fix is on the proxy side, not in this diff) |
| **Respect `Connection: close`** | The proxy should honour `Connection: close` on incoming requests and not attempt to reuse the socket. [D] |

---

## 5. Reproduction & Verification

### 5.1 Reproduce the original failure (pre-patch)

```powershell
# 1. Start the local proxy
antigravity-tools serve --port 8045

# 2. Run OpenDive (pre-patch) pointed at the proxy via a manual patch
#    (or use the patched binary with -url)
opendive -model "local-model" -url "http://127.0.0.1:8045/v1"

# 3. Wait for an idle tick (no user input, no frame change).
#    Observe in the OpenDive log:
#       unexpected EOF
#    Or in a parallel PowerShell:
#       The response ended prematurely (ResponseEnded)
```

[F] The failure is deterministic on the first idle tick after connection.

### 5.2 Verify the fix

```powershell
# 1. Build the patched binary
go build -o opendive ./cmd/opendive

# 2. Run against the local proxy
.\opendive -model "local-model" -url "http://127.0.0.1:8045/v1"

# 3. Confirm:
#    a. No "No connection to ." error (Source.Name is now the host).
#    b. Idle ticks produce the token "noop" in the model log,
#       which is filtered by Send() and never reaches the dispatcher.
#    c. No "unexpected EOF" or "ResponseEnded" errors across
#       ≥ 30 idle ticks.
#    d. User utterances still produce command lines as before.
```

### 5.3 Verify `req.Close = true` (keep-alive fix)

```bash
# Run OpenDive with -url against the proxy.
# In a separate terminal, watch the proxy's open connections:
ss -tnp | grep 8045

# Pre-fix:  you will see sockets lingering in TIME_WAIT / ESTABLISHED
#          being reused across requests, with intermittent resets.
# Post-fix: each request opens a fresh connection; no reuse.
```

[F] `req.Close = true` is set unconditionally in `OpenURL()`'s wrapped `Headers` callback.

### 5.4 Verify `noop` filtering

```bash
# Grep the model's raw response log (under -dir) for "noop".
# The token should appear in the raw model output but should NOT
# appear in the command-dispatch log (i.e