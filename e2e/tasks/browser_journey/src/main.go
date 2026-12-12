package main

import (
	"context"
	"fmt"
	"strconv"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/browser"
	browserjourneypb "github.com/iamtelescope/telescope-e2e/tasks/browser_journey"
)

// ClickHouse's port INSIDE the network. Telescope reaches it across the docker
// network, so the wizard is filled in with this rather than the host mapping.
const clickhouseInternalPort = "8123"

type browserJourney struct{}

func (browserJourney) Execute(ctx context.Context, in *browserjourneypb.Input) (*browserjourneypb.Output, error) {
	seed := in.GetSeed()
	if seed.GetTotal() == 0 {
		return nil, fmt.Errorf("seed dependency missing (no rows)")
	}
	chSource := in.GetChSource()
	if chSource.GetDatabase() == "" || chSource.GetTable() == "" {
		return nil, fmt.Errorf("clickhouse source dependency missing (no database/table)")
	}

	username := in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}

	specs := in.GetSpecs()
	if len(specs) == 0 {
		// Only the journey by default: the other specs assume a populated
		// Telescope, which this workflow does not have until the browser is done.
		specs = []string{"journey"}
	}

	log := sdk.Logger()
	log.Info("running browser journey",
		"database", chSource.GetDatabase(), "table", chSource.GetTable(), "specs", specs)

	out, err := browser.Run(ctx, browser.Opts{
		Image:              in.GetImage(),
		Network:            in.GetNetwork().GetNetworkName(),
		TelescopeContainer: in.GetTelescope().GetContainerName(),
		Username:           username,
		Password:           password,
		Specs:              specs,
		MountSpecs:         in.GetMountSpecs(),
		SlowMoMs:           in.GetSlowMoMs(),
		Env: map[string]string{
			// Typed into the connection wizard.
			"TELESCOPE_CH_HOST":     in.GetClickhouse().GetContainerName(),
			"TELESCOPE_CH_PORT":     clickhouseInternalPort,
			"TELESCOPE_CH_USER":     chSource.GetReadUsername(),
			"TELESCOPE_CH_PASSWORD": chSource.GetReadPassword(),
			"TELESCOPE_CH_DATABASE": chSource.GetDatabase(),
			"TELESCOPE_CH_TABLE":    chSource.GetTable(),

			// What the source the wizard just created must then show.
			"TELESCOPE_ROWS":    strconv.Itoa(int(seed.GetTotal())),
			"TELESCOPE_FROM_MS": strconv.FormatInt(seed.GetFromMs(), 10),
			"TELESCOPE_TO_MS":   strconv.FormatInt(seed.GetToMs(), 10),
			"TELESCOPE_BODY":    seed.GetUniqueBody(),

			// The non-admin account, for the access checks.
			"TELESCOPE_SECOND_USER":     in.GetSecondUser().GetUsername(),
			"TELESCOPE_SECOND_PASSWORD": in.GetSecondUser().GetPassword(),
		},
	})

	if out != "" {
		log.Info("playwright output", "out", out)
	}
	if err != nil {
		return nil, fmt.Errorf("browser journey failed: %w\n%s", err, out)
	}

	log.Info("browser journey passed")
	return &browserjourneypb.Output{SpecsPassed: 1}, nil
}

func main() {
	sdk.RunProto[*browserjourneypb.Input, *browserjourneypb.Output](browserJourney{})
}
