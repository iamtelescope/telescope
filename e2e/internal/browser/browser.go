// Package browser runs the Playwright specs in their container.
//
// Shared by the browser tasks rather than written once per task: axon wires a
// task's dependencies by proto contract and fails a workflow that cannot supply
// every field, so a task that needs a source cannot be reused by a workflow
// that has no source yet. The tasks therefore differ in what they DEPEND on,
// which is a contract question, and agree on what they DO, which is this.
package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
)

// The browser test image, built by `make build-browser-image`.
const DefaultImage = "telescope-e2e-browser-tests:dev"

// Telescope's port INSIDE the network. A container's Output carries the
// host-side mapped port, which nothing on the docker network can reach.
const TelescopeInternalPort = 9898

// Matches the layout the image's Dockerfile sets up.
const (
	appDir        = "/app"
	specMount     = appDir + "/specs"
	resultsMount  = appDir + "/test-results"
	shotMount     = appDir + "/shots"
	hostResultDir = "browser/test-results"
	hostSpecDir   = "browser/specs"
)

type Opts struct {
	Image   string
	Network string
	// Telescope's container name; the browser reaches it by that on the network.
	TelescopeContainer string
	Username           string
	Password           string
	// Anything else the specs read, e.g. the seeded fixture's expectations.
	Env map[string]string
	// Playwright path filters. Empty runs every spec, which is only correct for
	// a workflow that has set up what all of them expect.
	Specs []string
	// Mounts the suite's specs over the image's, for local iteration.
	MountSpecs bool
	SlowMoMs   int32
	// Where the run writes images, RELATIVE TO THE SUITE ROOT -- the same
	// anchor test-results uses. Not the process's working directory: axon runs
	// each task in a scratch directory it removes afterwards, which is where
	// the first version of this quietly put every screenshot.
	//
	// Empty mounts nothing, which is every spec but the screenshot one.
	ShotDir string
}

// ResolveDir turns a suite-relative path into an absolute one, so a task can
// report where its output landed.
func ResolveDir(rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return rel, nil
	}
	root, err := suiteRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, rel), nil
}

// Run executes the specs and returns the runner's combined output. The output
// is returned on failure too: it IS the diagnosis.
func Run(ctx context.Context, o Opts) (string, error) {
	if o.TelescopeContainer == "" {
		return "", fmt.Errorf("telescope dependency missing")
	}
	if o.Network == "" {
		return "", fmt.Errorf("network dependency missing")
	}
	image := o.Image
	if image == "" {
		image = DefaultImage
	}

	root, err := suiteRoot()
	if err != nil {
		return "", err
	}

	// Always mounted out: the container is --rm, so a video or a trace written
	// inside it is gone before anyone can look at it.
	results := filepath.Join(root, hostResultDir)
	if err := os.MkdirAll(results, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", results, err)
	}
	volumes := map[string]string{results: resultsMount}
	if o.MountSpecs {
		volumes[filepath.Join(root, hostSpecDir)] = specMount
	}
	shots := o.ShotDir
	if shots != "" {
		if !filepath.IsAbs(shots) {
			shots = filepath.Join(root, shots)
		}
		// Created here rather than in the container: a directory docker makes
		// for a bind mount is owned by root, and the images then cannot be
		// deleted or replaced from the host without sudo.
		if err := os.MkdirAll(shots, 0o755); err != nil {
			return "", fmt.Errorf("create %s: %w", shots, err)
		}
		volumes[shots] = shotMount
	}

	env := map[string]string{
		"TELESCOPE_URL":      fmt.Sprintf("http://%s:%d", o.TelescopeContainer, TelescopeInternalPort),
		"TELESCOPE_USER":     o.Username,
		"TELESCOPE_PASSWORD": o.Password,
		"TELESCOPE_SLOWMO":   strconv.Itoa(int(o.SlowMoMs)),
		// The image keeps its browsers here; nothing should download another.
		"PLAYWRIGHT_BROWSERS_PATH":         "/ms-playwright",
		"PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD": "1",
	}
	// Passed through rather than plumbed as a task input: it turns on recording
	// for a debugging session, and reaching for an env var is what a person
	// does in that moment.
	if v := os.Getenv("TELESCOPE_ARTIFACTS"); v != "" {
		env["TELESCOPE_ARTIFACTS"] = v
	}
	for k, v := range o.Env {
		env[k] = v
	}

	return dock.RunOnce(ctx, dock.RunOnceOpts{
		Image:   image,
		Network: o.Network,
		WorkDir: appDir,
		Volumes: volumes,
		Env:     env,
		// The runner is already in the image; nothing to install.
		Cmd: append([]string{"npx", "playwright", "test"}, o.Specs...),
	})
}

// Finds the e2e suite root.
//
// Axon runs each task in its own per-run working directory, so a path relative
// to the process's cwd points at a scratch dir -- docker would then happily
// create it empty and mount nothing useful. Walking up for a known file lands
// on the suite root wherever the runner chose to work.
func suiteRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "browser", "playwright.config.ts")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no browser/playwright.config.ts found above the working directory")
		}
		dir = parent
	}
}
