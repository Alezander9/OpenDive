// Package speech turns the microphone into words while listening is on:
// partial words as they are recognized, then the final ones.
package speech

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Words is a recognized phrase: partial (replaced by the next) or final.
type Words struct {
	At    time.Time // the end of the last word
	Text  string
	Final bool
}

const rate = 16000

// download fetches url to path unless it is there. sum is its SHA-256, "" for
// any. It tells note each new percent.
func download(url, path, sum string, note func(percent int)) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	resp, err := http.Get(url)
	if err != nil {
		return fmt.Errorf("cannot download the speech model: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("cannot download the speech model: %s", resp.Status)
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), &progress{r: resp.Body, all: resp.ContentLength, note: note}); err != nil {
		f.Close()
		return fmt.Errorf("the download of the speech model stopped: %w", err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); sum != "" && got != sum {
		os.Remove(tmp)
		return fmt.Errorf("%s is not the file OpenDive expects (SHA-256 %s)", url, got)
	}
	return os.Rename(tmp, path)
}

// progress tells note how much of r is read, in percent of all.
type progress struct {
	r        io.Reader
	got, all int64
	last     int
	note     func(int)
}

func (p *progress) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.got += int64(n)
	if pc := int(p.got * 100 / max(p.all, 1)); p.all > 0 && pc != p.last {
		p.last = pc
		p.note(pc)
	}
	return n, err
}
