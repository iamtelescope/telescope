package main

import (
	"fmt"
	"os"

	"golang.org/x/term"

	"github.com/iamtelescope/telescope/cli/internal/cmd"
)

func main() {
	os.Exit(run(environment()))
}

func environment() *cmd.Env {
	return &cmd.Env{
		In:         os.Stdin,
		Out:        os.Stdout,
		Err:        os.Stderr,
		Getenv:     os.Getenv,
		InTTY:      term.IsTerminal(int(os.Stdin.Fd())),
		OutTTY:     term.IsTerminal(int(os.Stdout.Fd())),
		Argv:       os.Args,
		OpenURL:    openBrowser,
		Hostname:   os.Hostname,
		ReadSecret: readSecret,
	}
}

func readSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	raw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func run(env *cmd.Env) int {
	return cmd.Main(env, os.Args[1:])
}
