package starrocks

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

const testConnectionTimeout = 10 * time.Second

func init() {
	datasources.Register("starrocks", New())
}

var pool datasources.PoolPolicy

func SetPool(s datasources.PoolSettings) { pool.Set(s) }

func New() datasources.DataSource {
	return &starrocksDS{clients: datasources.ClientCache[*sql.DB]{
		Kind: "starrocks",
		Idle: pool.IdleTimeout,
		Stats: func(db *sql.DB) datasources.ConnStats {
			st := db.Stats()
			return datasources.ConnStats{InUse: st.InUse, Idle: st.Idle}
		},
	}}
}

type starrocksDS struct {
	clients datasources.ClientCache[*sql.DB]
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

func (s *starrocksDS) client(ctx context.Context, in *testInput) (*sql.DB, func(), error) {
	return s.clients.Acquire(clientKey(in), func() (*sql.DB, error) {
		openCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), testConnectionTimeout)
		defer cancel()
		db, err := openClient(openCtx, in)
		if err != nil {
			return nil, err
		}
		limits := pool.Get()
		db.SetMaxOpenConns(limits.MaxOpenConns)
		db.SetMaxIdleConns(limits.MaxIdleConns)
		db.SetConnMaxLifetime(pooledConnMaxLifetime)
		return db, nil
	})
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
	CertFile       string `json:"certfile"`
	KeyFile        string `json:"keyfile"`
	ServerHostName string `json:"server_host_name"`
	SSLVersion     string `json:"ssl_version"`
	Ciphers        string `json:"ciphers"`
	AltHosts       string `json:"alt_hosts"`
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

func (c *starrocksDS) TestConnection(ctx context.Context, body json.RawMessage) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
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

	db, err := openConnClient(ctx, &in)
	if err != nil {
		return datasources.TestConnectionResult{Error: err.Error()}, nil, nil
	}
	defer db.Close()

	if _, err := db.ExecContext(ctx, "SELECT now()"); err != nil {
		return datasources.TestConnectionResult{Error: err.Error()}, nil, nil
	}
	return datasources.TestConnectionResult{Result: true}, nil, nil
}

type schemaInput struct {
	Catalog  string `json:"catalog"`
	Database string `json:"database"`
	Table    string `json:"table"`
}

func (in *schemaInput) validate() datasources.FieldErrors {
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

func (c *starrocksDS) GetSchema(ctx context.Context, connData, body json.RawMessage) ([]datasources.SchemaColumn, datasources.FieldErrors, error) {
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

	connIn, err := decodeConnData(connData)
	if err != nil {
		return nil, nil, err
	}
	connIn.Database = bodyIn.Database
	connIn.Table = bodyIn.Table

	ctx, cancel := context.WithTimeout(ctx, testConnectionTimeout)
	defer cancel()

	db, err := openClient(ctx, connIn)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()

	// The catalog has to reach both statements. Without it the probe and the
	// column lookup resolve against whatever catalog the session happens to be
	// in, so a source in an external catalog either fails to load its columns
	// or silently describes a same-named table in the default one -- and the
	// data and graph queries, which do qualify the target, then read something
	// the inferred columns do not describe.
	target := fromDBTable(bodyIn.Catalog, bodyIn.Database, bodyIn.Table)
	if _, err := db.ExecContext(ctx, fmt.Sprintf("SELECT 1 FROM %s LIMIT 1", target)); err != nil {
		return nil, nil, err
	}
	cols, err := querySchemaColumns(ctx, db, bodyIn.Catalog, bodyIn.Database, bodyIn.Table)
	if err != nil {
		return nil, nil, err
	}
	return cols, nil, nil
}

// information_schema is per-catalog in StarRocks, so an unqualified lookup
// answers from the session's current catalog regardless of which one the
// source names.
func querySchemaColumns(ctx context.Context, db *sql.DB, catalog, database, table string) ([]datasources.SchemaColumn, error) {
	from := "information_schema.columns"
	if catalog != "" {
		from = fmt.Sprintf("`%s`.information_schema.columns", quoteIdent(catalog))
	}
	rows, err := db.QueryContext(ctx,
		fmt.Sprintf("SELECT column_name, column_type, column_comment FROM %s WHERE table_schema = ? AND table_name = ? ORDER BY ordinal_position", from),
		database, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := []datasources.SchemaColumn{}
	for rows.Next() {
		var name, typ string
		var comment sql.NullString
		if err := rows.Scan(&name, &typ, &comment); err != nil {
			return nil, err
		}
		col := telescopeColumn(name, typ)
		col.Description = datasources.ColumnComment(comment.String)
		cols = append(cols, col)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return cols, nil
}

func (c *starrocksDS) GetAllContextColumnsData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (map[string]any, error) {
	return map[string]any{}, nil
}

func (c *starrocksDS) FetchDataAndGraph(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.DataAndGraph, datasources.FieldErrors, error) {
	return datasources.DataAndGraph{}, nil,
		errors.New("This source does not support combined data/graph queries")
}

func (c *starrocksDS) GetContextColumnData(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (any, datasources.FieldErrors, error) {
	return nil, nil,
		errors.New("starrocks sources do not expose context columns")
}

func (c *starrocksDS) DiscoverJSONKeys(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (datasources.JSONKeysResult, datasources.FieldErrors, error) {
	return datasources.JSONKeysResult{Keys: []datasources.JSONKeyEntry{}}, nil, nil
}

func quoteIdent(s string) string {
	return strings.ReplaceAll(s, "`", "``")
}

func escapeStringLit(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, "'", "''")
}

func openClient(ctx context.Context, in *testInput) (*sql.DB, error) {
	cfg := baseMySQLConfig(in.Host, in.Port, in.User, in.Password)
	if ssl := boolOrDefault(in.SSL, false); ssl {
		tlsCfg, err := buildTLSConfig(tlsInput{
			verify:         boolOrDefault(in.Verify, true),
			caCert:         in.CACert,
			certFile:       in.CertFile,
			keyFile:        in.KeyFile,
			serverHostName: in.ServerHostName,
		})
		if err != nil {
			return nil, err
		}
		cfg.TLS = tlsCfg
	}
	return openMySQL(ctx, cfg)
}

func openConnClient(ctx context.Context, in *connTestInput) (*sql.DB, error) {
	cfg := baseMySQLConfig(in.Host, in.Port, in.User, in.Password)
	if ssl := boolOrDefault(in.SSL, false); ssl {
		tlsCfg, err := buildTLSConfig(tlsInput{
			verify:         boolOrDefault(in.Verify, true),
			caCert:         in.CACert,
			certFile:       in.ClientCert,
			keyFile:        in.ClientCertKey,
			serverHostName: in.ServerHostName,
		})
		if err != nil {
			return nil, err
		}
		cfg.TLS = tlsCfg
	}
	return openMySQL(ctx, cfg)
}

func baseMySQLConfig(host string, port int, user, password string) *mysql.Config {
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = fmt.Sprintf("%s:%d", host, port)
	cfg.User = user
	cfg.Passwd = password
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.Timeout = testConnectionTimeout

	cfg.CheckConnLiveness = true
	return cfg
}

func openMySQL(ctx context.Context, cfg *mysql.Config) (*sql.DB, error) {
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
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

func (c *starrocksDS) Local(op datasources.Operation) bool {
	return op == datasources.OperationScope
}
