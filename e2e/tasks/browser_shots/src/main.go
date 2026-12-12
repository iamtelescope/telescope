package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/fixtures"
	"github.com/iamtelescope/telescope-e2e/internal/browser"
	browsershotspb "github.com/iamtelescope/telescope-e2e/tasks/browser_shots"
)

// Where the images land when the workflow does not say. Inside the suite rather
// than straight into docs/public/_assets: a run that rewrote the published
// images would make every suite run a documentation change, and which shots to
// take across is a decision for whoever is updating the docs.
const defaultOutDir = "shots"

type browserShots struct{}

func (browserShots) Execute(ctx context.Context, in *browsershotspb.Input) (*browsershotspb.Output, error) {
	slug := in.GetSource().GetSlug()
	if slug == "" {
		return nil, fmt.Errorf("source dependency missing (no slug)")
	}

	// The full span of the golden dump, straight from the artifact. The seed
	// task reports a narrow slice of it for the assertions; a screenshot of
	// thirty rows would show an empty histogram and a third of a screen.
	window, err := fixtures.OtelLogsWindow()
	if err != nil {
		return nil, err
	}

	username := in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}

	outDir := in.GetOutDir()
	if outDir == "" {
		outDir = defaultOutDir
	}
	// Against the suite root. axon gives each task a scratch working directory
	// and removes it afterwards, so resolving against the process's own cwd
	// writes the images somewhere that is gone by the time the run reports.
	outDir, err = browser.ResolveDir(outDir)
	if err != nil {
		return nil, err
	}

	log := sdk.Logger()
	log.Info("taking documentation screenshots",
		"source", slug, "outDir", outDir, "from", window.From, "to", window.To)

	out, err := browser.Run(ctx, browser.Opts{
		Image:              in.GetImage(),
		Network:            in.GetNetwork().GetNetworkName(),
		TelescopeContainer: in.GetTelescope().GetContainerName(),
		Username:           username,
		Password:           password,
		Specs:              []string{"shots"},
		MountSpecs:         in.GetMountSpecs(),
		ShotDir:            outDir,
		Env: map[string]string{
			"TELESCOPE_SOURCE": slug,
			// Absolute milliseconds: a relative range is resolved by the server
			// against real time, and the dump is dated in the past.
			"TELESCOPE_SHOT_FROM_MS": strconv.FormatInt(window.FromMs, 10),
			"TELESCOPE_SHOT_TO_MS":   strconv.FormatInt(window.ToMs, 10),
			// Where the spec writes, inside the container. The task mounts this
			// path over outDir.
			"TELESCOPE_SHOT_DIR": "/app/shots",
		},
	})

	if out != "" {
		log.Info("playwright output", "out", out)
	}
	if err != nil {
		return nil, fmt.Errorf("screenshots failed: %w\n%s", err, out)
	}

	// The margin the documentation wants, added after the fact -- see pad.go for
	// why Playwright cannot be asked for it directly.
	if err := pad(outDir); err != nil {
		return nil, err
	}

	shots, err := countPNGs(outDir)
	if err != nil {
		return nil, err
	}
	// A run that photographs nothing has to fail. Playwright reports success for
	// a spec that quietly matched no test, and a silently empty directory is
	// exactly the failure this task exists to prevent.
	if shots == 0 {
		return nil, fmt.Errorf("no screenshots were written to %s", outDir)
	}

	log.Info("documentation screenshots taken", "shots", shots, "outDir", outDir)
	return &browsershotspb.Output{OutDir: outDir, Shots: int32(shots)}, nil
}

func countPNGs(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", dir, err)
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".png") {
			n++
		}
	}
	return n, nil
}

func main() {
	sdk.RunProto[*browsershotspb.Input, *browsershotspb.Output](browserShots{})
}
