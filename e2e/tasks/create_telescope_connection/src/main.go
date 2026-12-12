package main

import (
	"context"
	"fmt"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	createtelescopeconnectionpb "github.com/iamtelescope/telescope-e2e/tasks/create_telescope_connection"
)

type createTelescopeConnection struct{}

func (createTelescopeConnection) Execute(ctx context.Context, in *createtelescopeconnectionpb.Input) (*createtelescopeconnectionpb.Output, error) {
	connectionName := in.GetConnectionName()
	if connectionName == "" {
		connectionName = "e2e-clickhouse"
	}
	clickhouseHost := in.GetClickhouseHost()
	if clickhouseHost == "" {
		clickhouseHost = "telescope-e2e-clickhouse"
	}
	clickhousePort := in.GetClickhousePort()
	if clickhousePort == 0 {
		clickhousePort = 8123
	}

	if in.GetTelescope().GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	token := in.GetAuth().GetApiToken()

	log := sdk.Logger()
	log.Info("creating telescope connection",
		"name", connectionName, "clickhouseHost", clickhouseHost, "clickhousePort", clickhousePort,
		"telescopeHost", in.GetTelescope().GetHost())

	client, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), token)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	created, err := client.Connections.Create(ctx, &telescopev1.CreateConnectionRequest{
		Connection: &telescopev1.Connection{
			Slug:        connectionName,
			Name:        connectionName,
			Description: "E2E ClickHouse connection",
			Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
				Host:     clickhouseHost,
				Port:     clickhousePort,
				User:     in.GetSource().GetReadUsername(),
				Ssl:      proto.Bool(false),
				Verify:   proto.Bool(false),
				Password: in.GetSource().GetReadPassword(),
			}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create connection %s: %w", connectionName, err)
	}
	slug := created.GetSlug()

	log.Info("connection created", "name", connectionName, "slug", slug)
	return &createtelescopeconnectionpb.Output{Slug: slug}, nil
}

func main() {
	sdk.RunProto[*createtelescopeconnectionpb.Input, *createtelescopeconnectionpb.Output](createTelescopeConnection{})
}
