package main

import (
	"context"
	"fmt"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/sr"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	preparestarrockssourcepb "github.com/iamtelescope/telescope-e2e/tasks/prepare_starrocks_source"
)

const (
	database = "logs"
	reader   = "telescope_reader"
	readerPw = "reader-pw"

	// Row i (1..total) is at base + i seconds; every 5th is an ERROR and the
	// odd ones are from the service 'api'.
	total      = 60
	errorCount = total / 5
	apiCount   = total / 2

	// 100 rows of 400 KB: 40 MB, over the 32 MB budget of an explorer read.
	fatRows  = 100
	fatBytes = 400_000

	connectionSlug = "e2e-starrocks"
	sourceSlug     = "e2e-starrocks-app"
	fatSourceSlug  = "e2e-starrocks-fat"
	unixSourceSlug = "e2e-starrocks-unix"
)

var base = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func tableDDL(name, timeType string) string {
	return fmt.Sprintf(`CREATE TABLE %s.%s (
    ts %s NOT NULL,
    level VARCHAR(16),
    service VARCHAR(64),
    message VARCHAR(1048576),
    attrs MAP<VARCHAR(64), VARCHAR(64)>
) DUPLICATE KEY(ts) DISTRIBUTED BY HASH(ts) BUCKETS 1 PROPERTIES ('replication_num' = '1')`, database, name, timeType)
}

type prepareStarRocksSource struct{}

func (prepareStarRocksSource) Execute(ctx context.Context, in *preparestarrockssourcepb.Input) (*preparestarrockssourcepb.Output, error) {
	container := in.GetStarrocks().GetContainerName()
	if container == "" {
		return nil, fmt.Errorf("starrocks dependency missing")
	}
	if in.GetTelescope().GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	log := sdk.Logger()

	start := base.Format("2006-01-02 15:04:05")
	statements := []string{
		fmt.Sprintf("CREATE DATABASE IF NOT EXISTS %s", database),
		fmt.Sprintf("DROP TABLE IF EXISTS %s.app", database),
		fmt.Sprintf("DROP TABLE IF EXISTS %s.app_fat", database),
		fmt.Sprintf("DROP TABLE IF EXISTS %s.app_unix", database),
		tableDDL("app", "DATETIME"),
		tableDDL("app_fat", "DATETIME"),
		tableDDL("app_unix", "BIGINT"),
		// The same rows as `app`, with the time as a number of seconds.
		fmt.Sprintf(`INSERT INTO %s.app_unix
SELECT %d + generate_series,
       if(generate_series %% 5 = 0, 'ERROR', 'INFO'),
       if(generate_series %% 2 = 1, 'api', 'worker'),
       concat('line ', generate_series),
       if(generate_series %% 2 = 1, map{'http.method': 'GET', 'seq': cast(generate_series AS VARCHAR)}, map{'http.method': 'POST'})
FROM TABLE(generate_series(1, %d))`, database, base.Unix(), total),
		fmt.Sprintf(`INSERT INTO %s.app
SELECT date_add('%s', INTERVAL generate_series SECOND),
       if(generate_series %% 5 = 0, 'ERROR', 'INFO'),
       if(generate_series %% 2 = 1, 'api', 'worker'),
       concat('line ', generate_series),
       if(generate_series %% 2 = 1, map{'http.method': 'GET', 'seq': cast(generate_series AS VARCHAR)}, map{'http.method': 'POST'})
FROM TABLE(generate_series(1, %d))`, database, start, total),
		fmt.Sprintf(`INSERT INTO %s.app_fat
SELECT date_add('%s', INTERVAL generate_series SECOND), 'INFO', 'fat',
       concat(generate_series, '-', repeat('x', %d)), NULL
FROM TABLE(generate_series(1, %d))`, database, start, fatBytes, fatRows),
		fmt.Sprintf("CREATE USER IF NOT EXISTS '%s' IDENTIFIED BY '%s'", reader, readerPw),
		fmt.Sprintf("GRANT SELECT ON ALL TABLES IN DATABASE %s TO USER '%s'", database, reader),
	}
	for i, q := range statements {
		if _, err := sr.Exec(ctx, container, q); err != nil {
			return nil, fmt.Errorf("statement %d failed: %w\n%.200s", i+1, err, q)
		}
	}
	log.Info("starrocks tables provisioned", "database", database, "rows", total, "fatRows", fatRows)

	client, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer client.Close()

	if _, err := client.Connections.Create(ctx, &telescopev1.CreateConnectionRequest{
		Connection: &telescopev1.Connection{
			Slug:        connectionSlug,
			Name:        connectionSlug,
			Description: "E2E StarRocks connection",
			Config: &telescopev1.Connection_Starrocks{Starrocks: &telescopev1.StarRocksConnection{
				Host:     in.GetStarrocks().GetHost(),
				Port:     in.GetStarrocks().GetPort(),
				User:     reader,
				Password: readerPw,
				Ssl:      proto.Bool(false),
				Verify:   proto.Bool(false),
			}},
		},
	}); err != nil {
		return nil, fmt.Errorf("create connection %s: %w", connectionSlug, err)
	}

	for _, s := range []struct{ slug, table, timeType string }{
		{sourceSlug, "app", "DATETIME"},
		{fatSourceSlug, "app_fat", "DATETIME"},
		{unixSourceSlug, "app_unix", "BIGINT"},
	} {
		slug, table := s.slug, s.table
		if _, err := client.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
			Slug:               slug,
			Name:               slug,
			Description:        "E2E StarRocks source over " + database + "." + table,
			Connection:         connectionSlug,
			ExecuteQueryOnOpen: proto.Bool(false),
			SupportRawQuery:    true,
			Config: &telescopev1.Source_Starrocks{Starrocks: &telescopev1.StarRocksSource{
				Catalog:  "default_catalog",
				Database: database,
				Table:    table,
				Columns: []*telescopev1.Column{
					{Name: "ts", Type: s.timeType, Suggest: true},
					{Name: "level", Type: "VARCHAR", Autocomplete: true, Suggest: true, GroupBy: true, Facet: true},
					{Name: "service", Type: "VARCHAR", Autocomplete: true, Suggest: true, GroupBy: true, Facet: true},
					{Name: "message", Type: "VARCHAR", Suggest: true},
					{Name: "attrs", Type: "MAP<VARCHAR(64), VARCHAR(64)>", Facet: true},
				},
				TimeColumn:           "ts",
				SeverityColumn:       "level",
				DefaultChosenColumns: []string{"message"},
			}},
		}}); err != nil {
			return nil, fmt.Errorf("create source %s: %w", slug, err)
		}
		log.Info("starrocks source created", "slug", slug, "table", table)
	}

	return &preparestarrockssourcepb.Output{
		Slug:       sourceSlug,
		FromMs:     base.Add(-time.Hour).UnixMilli(),
		ToMs:       base.Add(time.Hour).UnixMilli(),
		Total:      total,
		ErrorCount: errorCount,
		ApiCount:   apiCount,
		FatSlug:    fatSourceSlug,
		FatRows:    fatRows,
		UnixSlug:   unixSourceSlug,
	}, nil
}

func main() {
	sdk.RunProto[*preparestarrockssourcepb.Input, *preparestarrockssourcepb.Output](prepareStarRocksSource{})
}
