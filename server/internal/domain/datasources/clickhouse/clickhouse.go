package clickhouse

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

const testConnectionTimeout = 10 * time.Second

func init() {
	datasources.Register("clickhouse", New())
}

var pool datasources.PoolPolicy

func SetPool(s datasources.PoolSettings) { pool.Set(s) }

func New() datasources.DataSource {
	return &clickhouseDS{clients: datasources.ClientCache[clickhouse.Conn]{
		Kind: "clickhouse",
		Idle: pool.IdleTimeout,
		Stats: func(conn clickhouse.Conn) datasources.ConnStats {
			st := conn.Stats()
			return datasources.ConnStats{InUse: st.Open, Idle: st.Idle}
		},
	}}
}

type clickhouseDS struct {
	clients datasources.ClientCache[clickhouse.Conn]
}

const timeoutExceededCode = 159

var timeoutExceeded = regexp.MustCompile(`\bCode: 159\b|\(TIMEOUT_EXCEEDED\)`)

func queryErr(err error) error {
	var ex *clickhouse.Exception
	if errors.As(err, &ex) && ex.Code == timeoutExceededCode {
		return datasources.SourceTimedOut(err)
	}
	if err != nil && timeoutExceeded.MatchString(err.Error()) {
		return datasources.SourceTimedOut(err)
	}
	return err
}

func withQuerySettings(ctx context.Context, database string) context.Context {
	settings := clickhouse.Settings{}
	if database != "" {
		settings["database"] = database
	}
	if secs, ok := datasources.SecondsLeft(ctx); ok {
		settings["max_execution_time"] = secs
	}
	if len(settings) == 0 {
		return ctx
	}
	return clickhouse.Context(ctx, clickhouse.WithSettings(settings))
}

type testInput struct {
	Host           string `json:"host"`
	Port           int    `json:"port"`
	User           string `json:"user"`
	Password       string `json:"password"`
	Database       string `json:"database"`
	Table          string `json:"table"`
	SSL            *bool  `json:"ssl"`
	Verify         *bool  `json:"verify"`
	CACert         string `json:"ca_cert"`
	ClientCert     string `json:"client_cert"`
	ClientCertKey  string `json:"client_cert_key"`
	ServerHostName string `json:"server_host_name"`
}

type connTestInput struct {
	Host           string `json:"host"`
	Port           int    `json:"port"`
	User           string `json:"user"`
	Password       string `json:"password"`
	SSL            *bool  `json:"ssl"`
	Verify         *bool  `json:"verify"`
	CACert         string `json:"ca_cert"`
	ClientCert     string `json:"client_cert"`
	ClientCertKey  string `json:"client_cert_key"`
	ServerHostName string `json:"server_host_name"`
}

func (in *connTestInput) validate() datasources.FieldErrors {
	errs := datasources.FieldErrors{}
	if strings.TrimSpace(in.Host) == "" {
		errs["host"] = "This field may not be blank."
	}
	if in.Port == 0 {
		errs["port"] = "This field is required."
	} else if in.Port < 1 || in.Port > 65535 {
		errs["port"] = "port must be between 1 and 65535"
	}
	if strings.TrimSpace(in.User) == "" {
		errs["user"] = "This field may not be blank."
	}
	if in.SSL == nil {
		errs["ssl"] = "This field is required."
	}
	if in.Verify == nil {
		errs["verify"] = "This field is required."
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func (c *clickhouseDS) TestConnection(ctx context.Context, body json.RawMessage) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
	var in connTestInput
	if len(body) == 0 {
		return datasources.TestConnectionResult{}, nil, errors.New("empty request body")
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return datasources.TestConnectionResult{}, nil, fmt.Errorf("invalid request body: %w", err)
	}
	if fieldErrs := in.validate(); fieldErrs != nil {
		return datasources.TestConnectionResult{}, fieldErrs, nil
	}

	ctx, cancel := context.WithTimeout(ctx, testConnectionTimeout)
	defer cancel()

	conn, err := openConnClient(ctx, &in)
	if err != nil {
		return datasources.TestConnectionResult{Error: err.Error()}, nil, nil
	}
	defer conn.Close()

	if err := conn.Exec(ctx, "SELECT now()"); err != nil {
		return datasources.TestConnectionResult{Error: err.Error()}, nil, nil
	}
	return datasources.TestConnectionResult{Result: true}, nil, nil
}

func openConnClient(ctx context.Context, in *connTestInput) (clickhouse.Conn, error) {
	opts := &clickhouse.Options{
		Addr:     []string{fmt.Sprintf("%s:%d", in.Host, in.Port)},
		Protocol: clickhouse.HTTP,
		Auth: clickhouse.Auth{
			Username: in.User,
			Password: in.Password,
		},
		DialTimeout: testConnectionTimeout,
	}
	if ssl := boolOrDefault(in.SSL, false); ssl {
		tlsCfg, err := buildTLSConfig(tlsInput{
			verify:         boolOrDefault(in.Verify, true),
			caCert:         in.CACert,
			clientCert:     in.ClientCert,
			clientCertKey:  in.ClientCertKey,
			serverHostName: in.ServerHostName,
		})
		if err != nil {
			return nil, err
		}
		opts.TLS = tlsCfg
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, err
	}
	if err := conn.Ping(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

type schemaInput struct {
	Catalog  string `json:"catalog"`
	Database string `json:"database"`
	Table    string `json:"table"`
}

func (in *schemaInput) validate() datasources.FieldErrors {
	if in.Catalog != "" {
		return noCatalogs()
	}
	errs := datasources.FieldErrors{}
	if strings.TrimSpace(in.Database) == "" {
		errs["database"] = "This field may not be blank."
	}
	if strings.TrimSpace(in.Table) == "" {
		errs["table"] = "This field may not be blank."
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func (c *clickhouseDS) GetSchema(ctx context.Context, connData, body json.RawMessage) ([]datasources.SchemaColumn, datasources.FieldErrors, error) {
	var bodyIn schemaInput
	if len(body) == 0 {
		return nil, nil, errors.New("empty request body")
	}
	if err := json.Unmarshal(body, &bodyIn); err != nil {
		return nil, nil, fmt.Errorf("invalid request body: %w", err)
	}
	if fieldErrs := bodyIn.validate(); fieldErrs != nil {
		return nil, fieldErrs, nil
	}

	var connIn testInput
	if len(connData) > 0 && string(connData) != "null" {
		if err := json.Unmarshal(connData, &connIn); err != nil {
			return nil, nil, fmt.Errorf("invalid connection data: %w", err)
		}
	}

	connIn.Database = bodyIn.Database
	connIn.Table = bodyIn.Table

	ctx, cancel := context.WithTimeout(ctx, testConnectionTimeout)
	defer cancel()

	conn, err := openClient(ctx, &connIn)
	if err != nil {
		return nil, nil, err
	}
	defer conn.Close()

	rows, err := conn.Query(ctx,
		"SELECT name, type, comment FROM system.columns WHERE database = ? AND table = ? ORDER BY position",
		bodyIn.Database, bodyIn.Table)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	cols := []datasources.SchemaColumn{}
	for rows.Next() {
		var name, typ, comment string
		if err := rows.Scan(&name, &typ, &comment); err != nil {
			return nil, nil, err
		}
		col := telescopeColumn(name, typ)
		col.Description = datasources.ColumnComment(comment)
		cols = append(cols, col)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(cols) == 0 {
		return nil, nil, fmt.Errorf("the table %s.%s does not exist, or the account of the connection cannot see it",
			bodyIn.Database, bodyIn.Table)
	}
	return cols, nil, nil
}

func (c *clickhouseDS) GetAllContextColumnsData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (map[string]any, error) {
	return map[string]any{}, nil
}

func (c *clickhouseDS) FetchDataAndGraph(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.DataAndGraph, datasources.FieldErrors, error) {
	return datasources.DataAndGraph{}, nil,
		errors.New("This source does not support combined data/graph queries")
}

func (c *clickhouseDS) GetContextColumnData(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (any, datasources.FieldErrors, error) {
	return nil, nil,
		errors.New("clickhouse sources do not expose context columns")
}

func quoteIdent(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, "`", "``")
}

func escapeStringLit(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, "'", "''")
}

const pooledConnMaxLifetime = 5 * time.Minute

func clientKey(in *testInput) string {
	key := *in
	key.Database = ""
	key.Table = ""
	raw, _ := json.Marshal(key)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (c *clickhouseDS) client(ctx context.Context, in *testInput) (clickhouse.Conn, func(), error) {
	conn, release, err := c.clients.Acquire(clientKey(in), func() (clickhouse.Conn, error) {
		openCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), testConnectionTimeout)
		defer cancel()
		return openClientWith(openCtx, in, func(opts *clickhouse.Options) {
			limits := pool.Get()
			opts.Auth.Database = ""
			opts.MaxOpenConns = limits.MaxOpenConns
			opts.MaxIdleConns = limits.MaxIdleConns
			opts.ConnMaxLifetime = pooledConnMaxLifetime
			opts.Settings = clickhouse.Settings{
				"readonly": 2,
				"cancel_http_readonly_queries_on_client_close": 1,
			}
		})
	})
	if err != nil {
		return nil, nil, err
	}
	return countedConn{withQueryLog(conn, slog.Default())}, release, nil
}

func openClient(ctx context.Context, in *testInput) (clickhouse.Conn, error) {
	return openClientWith(ctx, in, nil)
}

func openClientWith(ctx context.Context, in *testInput, tune func(*clickhouse.Options)) (clickhouse.Conn, error) {
	opts := &clickhouse.Options{
		Addr:     []string{fmt.Sprintf("%s:%d", in.Host, in.Port)},
		Protocol: clickhouse.HTTP,
		Auth: clickhouse.Auth{
			Database: in.Database,
			Username: in.User,
			Password: in.Password,
		},
		DialTimeout: testConnectionTimeout,
	}
	if ssl := boolOrDefault(in.SSL, false); ssl {
		tlsCfg, err := buildTLSConfig(tlsInput{
			verify:         boolOrDefault(in.Verify, true),
			caCert:         in.CACert,
			clientCert:     in.ClientCert,
			clientCertKey:  in.ClientCertKey,
			serverHostName: in.ServerHostName,
		})
		if err != nil {
			return nil, err
		}
		opts.TLS = tlsCfg
	}
	if tune != nil {
		tune(opts)
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, err
	}

	if err := conn.Ping(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func boolOrDefault(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func telescopeColumn(name, typ string) datasources.SchemaColumn {
	col := datasources.SchemaColumn{
		Name:         name,
		DisplayName:  "",
		Values:       "",
		Type:         typ,
		JSONString:   false,
		Autocomplete: true,
		Suggest:      true,
		GroupBy:      true,
		Facet:        datasources.FacetByDefault(typ),
	}
	low := strings.ToLower(typ)
	switch {
	case strings.Contains(low, "datetime"):
		col.Autocomplete = false
		col.GroupBy = false
	case strings.HasPrefix(typ, "Enum"):

		if open := strings.Index(typ, "("); open >= 0 {
			if close := strings.LastIndex(typ, ")"); close > open {
				inner := typ[open+1 : close]
				parts := strings.Split(inner, ",")
				vals := make([]string, 0, len(parts))
				for _, p := range parts {
					head := strings.SplitN(strings.TrimSpace(p), " = ", 2)[0]
					head = strings.Trim(strings.TrimSpace(head), "'")
					if head != "" {
						vals = append(vals, head)
					}
				}
				col.Values = strings.Join(vals, ",")
			}
		}
	}
	return col
}

func (c *clickhouseDS) Local(op datasources.Operation) bool {
	return op == datasources.OperationScope
}
