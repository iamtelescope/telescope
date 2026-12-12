package e2e

import (
	"path/filepath"
	"testing"

	"github.com/iamtelescope/axon"
	"github.com/iamtelescope/axon/loader"
)

func TestWorkflowsLoadAndValidate(t *testing.T) {
	paths, err := filepath.Glob("workflows/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no workflows found")
	}
	for _, path := range paths {
		l, err := loader.Load(path)
		if err != nil {
			t.Errorf("Load(%q): %v", path, err)
			continue
		}
		if err := axon.New(l.Registry).Validate(l.Workflow); err != nil {
			t.Errorf("validate %q: %v", path, err)
		}
	}
}
