package model

import (
	"regexp"
	"strings"
)

// Trouble is a failed request in plain words.
type Trouble struct {
	Text string
	Raw  string // the vendor's words, for the log; never with a part of the key
	Fix  string // the OpenDive command that mends it, such as "setkey"
	Stop bool   // the same request would fail again until the user does something
	Bad  bool   // the vendor does not take the context as it is: a clean one can work
}

func (t *Trouble) Error() string {
	if t.Raw == "" {
		return t.Text
	}
	return t.Text + " (" + t.Raw + ")"
}

// fix is the command that gives OpenDive the source's key or login.
func (s Source) fix() string {
	switch {
	case s.login:
		return "login " + s.Preset.Provider
	case s.Preset.Provider == "openai":
		return "setkey"
	}
	return "setkey " + s.Preset.Provider
}

var (
	status  = regexp.MustCompile(`: (\d{3}) `)
	message = regexp.MustCompile(`"message"\s*:\s*"((?:[^"\\]|\\.)*)`)
	secret  = regexp.MustCompile(`(sk-|AIza)\S+`)
)

// trouble reads the provider's error. The provider package gives text only, and
// vendors differ in the status they send, so their words count first.
func (s Source) trouble(raw string) *Trouble {
	raw = secret.ReplaceAllString(raw, "(key)")
	low := strings.ToLower(raw)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	code := ""
	if m := status.FindStringSubmatch(raw); m != nil {
		code = m[1]
	}
	t := &Trouble{Raw: raw}
	switch {
	case has("insufficient_quota", "exceeded your current quota", "credit balance is too low", "insufficient balance", "insufficient credits") || code == "402":
		t.Text, t.Stop = s.Name+" says your account has no credit left.", true
	case s.login && has("usage_limit", "usage limit", "hit your limit", "limit reached"):
		t.Text, t.Stop = "You have reached the usage limit of your "+s.Name+".", true
	case s.login && (code == "401" || has("not signed in", "sign-in is no longer valid", "not logged in", "/login", "authentication")):
		t.Text, t.Fix, t.Stop = s.Name+" refused the login. Run "+s.fix()+" again.", s.fix(), true
	case s.custom && code == "401":
		t.Text, t.Raw, t.Stop = s.Name+" refused the key. Write its key as a line urlkey KEY in ~/.opendive/config and reopen OpenDive.", "", true
	case s.custom && code == "404" && !message.MatchString(raw):
		t.Text, t.Stop = s.Name+" has no chat API at this url. Most end in /v1.", true
	case code == "401" || has("api key not valid", "api_key_invalid"):
		t.Text, t.Raw, t.Fix, t.Stop = s.Name+" refused the API key. Run "+s.fix()+" again.", "", s.fix(), true // the vendor's words can hold a part of the key
	case code == "429":
		t.Text = s.Name + " says there are too many requests, or no credit left."
	case code >= "500":
		t.Text = s.Name + " has a problem right now."
	case code == "" && has("dial", "lookup", "connect", "network", "timeout", "deadline", "tls", "eof", "no answer", "no bytes", "no event", "reset by peer"):
		t.Text = "No connection to " + s.Name + "."
	default:
		words := raw
		if m := message.FindStringSubmatch(raw); m != nil {
			words = m[1]
		}
		if r := []rune(strings.Join(strings.Fields(words), " ")); len(r) > 160 {
			words = string(r[:160]) + "…"
		}
		t.Text, t.Stop, t.Bad = s.Name+" refused the request: "+words, code != "", code == "400" || code == "413"
	}
	return t
}
