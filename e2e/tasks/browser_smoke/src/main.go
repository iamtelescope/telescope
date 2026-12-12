package main

import (
	"context"
	"fmt"
	"strconv"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/browser"
	browsersmokepb "github.com/iamtelescope/telescope-e2e/tasks/browser_smoke"
)

// Drives a browser over a Telescope the API tasks already populated: the
// prerendered login page, the embedded SPA, every route, and the explorer
// showing the seeded rows.
//
// The UI journey is a separate task (browser_journey) because it depends on
// LESS -- no connection, no source, no api token, since it makes those itself,
// and axon fails a workflow that cannot supply every field of a task's contract.
type browserSmoke struct{}

func (browserSmoke) Execute(ctx context.Context, in *browsersmokepb.Input) (*browsersmokepb.Output, error) {
	slug := in.GetSource().GetSlug()
	if slug == "" {
		return nil, fmt.Errorf("source dependency missing (no slug)")
	}
	seed := in.GetSeed()
	if seed.GetTotal() == 0 {
		return nil, fmt.Errorf("seed dependency missing (no rows)")
	}

	username := in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}

	log := sdk.Logger()
	log.Info("running browser checks",
		"source", slug, "connection", in.GetConnection().GetSlug(), "specs", in.GetSpecs())

	out, err := browser.Run(ctx, browser.Opts{
		Image:              in.GetImage(),
		Network:            in.GetNetwork().GetNetworkName(),
		TelescopeContainer: in.GetTelescope().GetContainerName(),
		Username:           username,
		Password:           password,
		Specs:              in.GetSpecs(),
		MountSpecs:         in.GetMountSpecs(),
		SlowMoMs:           in.GetSlowMoMs(),
		Env: map[string]string{
			"TELESCOPE_SOURCE":     slug,
			"TELESCOPE_CONNECTION": in.GetConnection().GetSlug(),
			// What the explorer must show. Passed in rather than hardcoded in
			// the spec so the fixture stays the single source of truth.
			"TELESCOPE_ROWS":    strconv.Itoa(int(seed.GetTotal())),
			"TELESCOPE_FROM_MS": strconv.FormatInt(seed.GetFromMs(), 10),
			"TELESCOPE_TO_MS":   strconv.FormatInt(seed.GetToMs(), 10),
			"TELESCOPE_BODY":    seed.GetUniqueBody(),
		},
	})

	// Printed either way: on a failure this is the whole diagnosis, and axon
	// only surfaces the error string.
	if out != "" {
		log.Info("playwright output", "out", out)
	}
	if err != nil {
		return nil, fmt.Errorf("browser checks failed: %w\n%s", err, out)
	}

	log.Info("browser checks passed", "source", slug)
	return &browsersmokepb.Output{SpecsPassed: 1}, nil
}

func main() {
	sdk.RunProto[*browsersmokepb.Input, *browsersmokepb.Output](browserSmoke{})
}
