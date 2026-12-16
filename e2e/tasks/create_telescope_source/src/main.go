package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	createtelescopesourcepb "github.com/iamtelescope/telescope-e2e/tasks/create_telescope_source"
)

type createTelescopeSource struct{}

func (createTelescopeSource) Execute(ctx context.Context, in *createtelescopesourcepb.Input) (*createtelescopesourcepb.Output, error) {
	database := in.GetDatabase()
	if database == "" {
		database = "logs"
	}
	table := in.GetTable()
	if table == "" {
		table = "otel_logs"
	}
	sourceName := in.GetSourceName()
	if sourceName == "" {
		sourceName = database + "." + table
	}
	sourceSlug := in.GetSourceSlug()
	if sourceSlug == "" {
		sourceSlug = database + "-" + table
	}

	if in.GetTelescope().GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	token := in.GetAuth().GetApiToken()
	connSlug := in.GetConnection().GetSlug()

	log := sdk.Logger()
	log.Info("creating telescope source",
		"slug", sourceSlug, "name", sourceName, "database", database, "table", table, "connection", connSlug)

	columns, err := fetchColumns(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), in.GetSource().GetReadUsername(), in.GetSource().GetReadPassword(), database, table)
	if err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("no columns found for %s.%s", database, table)
	}
	log.Info("fetched table schema", "columns", len(columns))

	description := in.GetSourceDescription()
	if description == "" {
		description = database + "." + table
	}

	client, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), token)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	created, err := client.Sources.Create(ctx, &telescopev1.CreateSourceRequest{
		Source: &telescopev1.Source{
			Slug:               sourceSlug,
			Name:               sourceName,
			Description:        description,
			Connection:         connSlug,
			ExecuteQueryOnOpen: proto.Bool(true),
			Config: &telescopev1.Source_Clickhouse{Clickhouse: &telescopev1.ClickHouseSource{
				Database:             database,
				Table:                table,
				Columns:              columns,
				TimeColumn:           in.GetTimeColumn(),
				DateColumn:           in.GetDateColumn(),
				SeverityColumn:       in.GetSeverityColumn(),
				DefaultChosenColumns: splitColumns(in.GetDefaultChosenColumns()),
			}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create source %s: %w", sourceSlug, err)
	}
	slug := created.GetSlug()
	if slug == "" {
		return nil, fmt.Errorf("source create returned an empty slug")
	}
	log.Info("source created", "slug", slug)
	return &createtelescopesourcepb.Output{Slug: slug}, nil
}

func fetchColumns(ctx context.Context, host string, port int, readUser, readPassword, database, table string) ([]*telescopev1.Column, error) {
	query := fmt.Sprintf(
		"SELECT name, type FROM system.columns WHERE database = '%s' AND table = '%s' FORMAT TabSeparated",
		database, table,
	)
	rows, err := ch.QueryRows(ctx, host, port, readUser, readPassword, query)
	if err != nil {
		return nil, fmt.Errorf("fetch columns: %w", err)
	}

	columns := make([]*telescopev1.Column, 0, len(rows))
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		columns = append(columns, &telescopev1.Column{
			Name:         r[0],
			Type:         r[1],
			Autocomplete: true,
			Suggest:      true,
			// The text of a log row has a value for each row: a group
			// for each is what the setting exists to stop.
			GroupBy: r[0] != "Body",
			Facet:   r[0] == "SeverityText" || r[0] == "ServiceName" || r[0] == "TraceId" || r[0] == "LogAttributes",
		})
	}
	return columns, nil
}

func splitColumns(list string) []string {
	var out []string
	for _, name := range strings.Split(list, ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func main() {
	sdk.RunProto[*createtelescopesourcepb.Input, *createtelescopesourcepb.Output](createTelescopeSource{})
}
