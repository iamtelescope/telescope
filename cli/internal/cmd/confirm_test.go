package cmd

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/iamtelescope/telescope/cli/internal/agent"
	"github.com/iamtelescope/telescope/cli/internal/errs"
)

func confirmState(input string, inTTY bool, isAgent, yes bool) (*State, *bytes.Buffer) {
	var errOut bytes.Buffer
	s := &State{
		Env: &Env{
			In: strings.NewReader(input), Out: &bytes.Buffer{}, Err: &errOut, InTTY: inTTY, OutTTY: inTTY,
			Getenv: func(string) string { return "" },
			Argv:   []string{"/usr/local/bin/telescopectl", "connection", "delete", "prod"},
		},
		Agent: agent.Detection{Agent: isAgent},
	}
	s.flags.yes = yes
	return s, &errOut
}

func TestConfirm(t *testing.T) {
	s, _ := confirmState("", true, false, true)
	if err := s.Confirm("Delete connection prod?"); err != nil {
		t.Errorf("--yes: %v", err)
	}

	for name, st := range map[string]*State{
		"no terminal":           first(confirmState("y\n", false, false, false)),
		"agent on a terminal":   first(confirmState("y\n", true, true, false)),
		"agent with no answers": first(confirmState("", false, true, false)),
	} {
		err := st.Confirm("Delete connection prod?")
		var e *errs.Error
		if !errors.As(err, &e) || e.Body.Code != errs.CodeConfirmationRequired || e.Exit != errs.ExitConfirmation {
			t.Errorf("%s: %v", name, err)
			continue
		}
		want := []string{"telescopectl", "connection", "delete", "prod", "--yes"}
		if len(e.Next) != 1 || !slices.Equal(e.Next[0], want) {
			t.Errorf("%s: next = %v", name, e.Next)
		}
	}

	s, errOut := confirmState("y\n", true, false, false)
	if err := s.Confirm("Delete connection prod?"); err != nil {
		t.Errorf("answered y: %v", err)
	}
	if !strings.Contains(errOut.String(), "[y/N]") {
		t.Errorf("the question goes to stderr: %q", errOut)
	}
	s, _ = confirmState("n\n", true, false, false)
	var e *errs.Error
	if err := s.Confirm("Delete connection prod?"); !errors.As(err, &e) || e.Body.Code != errs.CodeCanceled {
		t.Errorf("answered n: %v", err)
	}
}

func first(s *State, _ *bytes.Buffer) *State { return s }
