package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/Alezander9/OpenDive/model"
)

// askKey gets provider id's key, tries it with one small request and saves it.
// using is the model OpenDive runs; it is the one tried if it is id's.
func askKey(id, using string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	name, try, err := model.ForKey(ctx, id)
	if err != nil {
		return err
	}
	if strings.HasPrefix(using, id+"/") {
		try = using
	}
	k, err := readKey(id, name)
	if err != nil {
		return err
	}
	src, err := model.Open(ctx, try, func(string) string { return k }, "")
	if err != nil {
		return err
	}
	params, cost := params(src.Preset, "", "default")
	m := model.New(src, params, cost, "Reply with the word ok.")
	m.Once = true
	if _, err := m.Send(ctx, []model.Part{{Text: "ok?"}}, func(string) {}); err != nil {
		return fmt.Errorf("key not saved: %w", err)
	}
	return setKey(id, k)
}

// readKey asks for the key on a terminal, without showing it, or reads it from
// a pipe or file. It never waits for a person who is not there.
func readKey(id, name string) (string, error) {
	var b []byte
	var err error
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		fmt.Fprintf(os.Stderr, "Paste your %s API key, then press Return: ", name)
		b, err = term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
	} else {
		read := make(chan struct{})
		go func() { b, err = io.ReadAll(os.Stdin); close(read) }()
		select {
		case <-read:
		case <-time.After(10 * time.Second):
			return "", errors.New(noKey(id))
		}
	}
	if err != nil {
		return "", err
	}
	k := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if k == "" {
		return "", errors.New(noKey(id))
	}
	if strings.ContainsFunc(k, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", errors.New("that is not one API key: it has spaces, line breaks or other characters in it")
	}
	return k, nil
}

func noKey(id string) string {
	env := strings.ToUpper(id) + "_API_KEY"
	return fmt.Sprintf("no key given. Run this in a terminal and paste the key when it asks:\n  %s\nor, with the key in %s:\n  %s", ownCommand("setkey "+id), env, pipe(env, "setkey "+id))
}
