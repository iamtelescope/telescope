package clickhouse

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

const (
	accessDeniedCode = 497
	historyMinutes   = 60
)

var accessDenied = regexp.MustCompile(`\bCode: 497\b|\(ACCESS_DENIED\)`)

var unknownTable = regexp.MustCompile(`\bCode: 60\b|\(UNKNOWN_TABLE\)`)

var limitSettings = []struct{ name, label string }{
	{"readonly", "Read-only mode"},
	{"max_execution_time", "Longest query, seconds"},
	{"max_memory_usage", "Memory for one query, bytes"},
	{"max_concurrent_queries_for_user", "Queries at one time"},
	{"max_rows_to_read", "Rows one query may read"},
	{"max_bytes_to_read", "Bytes one query may read"},
	{"max_result_rows", "Rows in one answer"},
}

func (c *clickhouseDS) PoolStatus(connData json.RawMessage) (datasources.PoolStatus, error) {
	var in testInput
	if len(connData) > 0 && string(connData) != "null" {
		if err := json.Unmarshal(connData, &in); err != nil {
			return datasources.PoolStatus{}, fmt.Errorf("invalid connection data: %w", err)
		}
	}
	out := c.clients.Status(clientKey(&in))
	out.MaxOpen = pool.Get().MaxOpenConns
	return out, nil
}

func (c *clickhouseDS) Inspect(ctx context.Context, connData json.RawMessage, target datasources.InspectTarget) ([]datasources.StatusBlock, error) {
	var in testInput
	if len(connData) > 0 && string(connData) != "null" {
		if err := json.Unmarshal(connData, &in); err != nil {
			return nil, fmt.Errorf("invalid connection data: %w", err)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, datasources.InspectTimeout)
	defer cancel()

	server := datasources.StatusBlock{Key: "server", Title: "Server", Items: []datasources.StatusItem{}}
	conn, err := openClient(ctx, &in)
	if err != nil {
		server.Error = inspectError(err)
		return []datasources.StatusBlock{server}, nil
	}
	defer conn.Close()

	blocks := []datasources.StatusBlock{
		inspectServer(ctx, conn, server),
		inspectLimits(ctx, conn),
	}
	database, table := "", ""
	if target.Source != nil {
		database, table = extractDatabaseTable(target.Source.Data)
		blocks = append(blocks, inspectTable(ctx, conn, *target.Source))
	}
	blocks = append(blocks, inspectHistory(ctx, conn, database, table, time.Now()))
	return append(blocks, inspectRunning(ctx, conn)), nil
}

func inspectError(err error) string {
	var ex *clickhouse.Exception
	if (errors.As(err, &ex) && ex.Code == accessDeniedCode) || accessDenied.MatchString(err.Error()) {
		return "The account of the connection has no access to this data."
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Sprintf("ClickHouse did not answer in %s.", datasources.InspectTimeout)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("ClickHouse did not answer in %s.", datasources.InspectTimeout)
	}
	text := datasources.HideAddress(err).Error()
	if line, _, found := strings.Cut(text, "\n"); found {
		text = line
	}
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}

func inspectServer(ctx context.Context, conn clickhouse.Conn, block datasources.StatusBlock) datasources.StatusBlock {
	var version, user string
	var uptime uint64
	if err := conn.QueryRow(ctx, "SELECT version(), toUInt64(uptime()), currentUser()").Scan(&version, &uptime, &user); err != nil {
		block.Error = inspectError(err)
		return block
	}
	block.Items = []datasources.StatusItem{
		{Label: "Version", Value: version},
		{Label: "Uptime", Value: uptimeText(time.Duration(uptime) * time.Second)},
		{Label: "Account", Value: user},
	}
	return block
}

func uptimeText(d time.Duration) string {
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", minutes)
}

func inspectLimits(ctx context.Context, conn clickhouse.Conn) datasources.StatusBlock {
	block := datasources.StatusBlock{Key: "limits", Title: "Limits of the account in ClickHouse", Items: []datasources.StatusItem{}}
	names := make([]string, 0, len(limitSettings))
	for _, s := range limitSettings {
		names = append(names, s.name)
	}
	plain, stop := withoutDeadline(ctx)
	defer stop()
	rows, err := conn.Query(plain, "SELECT name, toString(value) FROM system.settings WHERE name IN (?)", names)
	if err != nil {
		block.Error = inspectError(err)
		return block
	}
	defer rows.Close()
	values := map[string]string{}
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			block.Error = inspectError(err)
			return block
		}
		values[name] = value
	}
	if err := rows.Err(); err != nil {
		block.Error = inspectError(err)
		return block
	}
	for _, s := range limitSettings {
		value, ok := values[s.name]
		if !ok {
			continue
		}
		block.Items = append(block.Items, datasources.StatusItem{Label: s.label, Value: limitText(s.name, value), Note: s.name})
	}
	return block
}

func withoutDeadline(ctx context.Context) (context.Context, func()) {
	plain, cancel := context.WithCancel(context.WithoutCancel(ctx))
	left := datasources.InspectTimeout
	if deadline, ok := ctx.Deadline(); ok {
		left = time.Until(deadline)
	}
	timer := time.AfterFunc(left, cancel)
	return plain, func() {
		timer.Stop()
		cancel()
	}
}

func limitText(name, value string) string {
	if name == "readonly" {
		switch value {
		case "0":
			return "off: the account may write"
		case "1":
			return "on: the account may not change settings"
		case "2":
			return "on: the account may change settings"
		}
		return value
	}
	if value == "0" {
		return "no limit"
	}
	return value
}

func inspectTable(ctx context.Context, conn clickhouse.Conn, src datasources.SourceContext) datasources.StatusBlock {
	block := datasources.StatusBlock{Key: "table", Title: "Table", Items: []datasources.StatusItem{}}
	database, table := extractDatabaseTable(src.Data)
	if database == "" || table == "" {
		block.Error = "The source names no database and table."
		return block
	}
	var engine, sortingKey, partitionKey string
	var totalRows, totalBytes *uint64
	err := conn.QueryRow(ctx,
		"SELECT engine, sorting_key, partition_key, total_rows, total_bytes FROM system.tables WHERE database = ? AND name = ?",
		database, table,
	).Scan(&engine, &sortingKey, &partitionKey, &totalRows, &totalBytes)
	if errors.Is(err, sql.ErrNoRows) {
		block.Error = "The table " + database + "." + table + " does not exist, or the account of the connection cannot see it."
		return block
	}
	if err != nil {
		block.Error = inspectError(err)
		return block
	}
	block.Items = []datasources.StatusItem{
		{Label: "Name", Value: database + "." + table},
		{Label: "Engine", Value: engine},
		{Label: "Rows", Value: countText(totalRows)},
		{Label: "Size", Value: sizeText(totalBytes)},
		{Label: "Sorting key", Value: orNone(sortingKey)},
		{Label: "Partition key", Value: orNone(partitionKey)},
	}
	if src.TimeColumn == "" {
		return block
	}
	unit := timeUnit(largestTime(ctx, conn, src, database, table))
	block.Items = append(block.Items, timeColumnItem(src.TimeColumn, engine, sortingKey, partitionKey, unit))
	return block
}

func timeColumnItem(column, engine, sortingKey, partitionKey, unit string) datasources.StatusItem {
	item := datasources.StatusItem{Label: "Time column", Value: column}
	switch {
	case sortingKey == "" && partitionKey == "":
		item.Note = "The engine " + engine + " has no keys of its own; the tables behind it decide how much a query reads."
	case mentions(sortingKey, column):
		item.Note = "In the sorting key: a query reads only the parts of the table in its time range."
	case mentions(partitionKey, column):
		item.Note = "In the partition key, not in the sorting key: a query reads whole partitions of its time range."
	default:
		item.Warn = true
		item.Note = "Not in the sorting key and not in the partition key: each query reads the whole table."
	}
	if unit != "" {
		item.Warn = true
		item.Note = "The values look like " + unit + ", but an integer time column is read as seconds, so queries find no rows. Use a DateTime64 column. " + item.Note
	}
	return item
}

func largestTime(ctx context.Context, conn clickhouse.Conn, src datasources.SourceContext, database, table string) float64 {
	columns, err := parseSourceColumns(src.Columns)
	if err != nil {
		return 0
	}
	switch convertToBaseClickhouse(columns[src.TimeColumn].Type) {
	case "uint64", "int64":
	default:
		return 0
	}
	column := "`" + quoteIdent(src.TimeColumn) + "`"
	var largest float64
	query := fmt.Sprintf("SELECT toFloat64(max(assumeNotNull(%s))) FROM (SELECT %s FROM %s LIMIT 1000)", column, column, fromDBTable(database, table))
	if err := conn.QueryRow(ctx, query).Scan(&largest); err != nil {
		return 0
	}
	return largest
}

func timeUnit(value float64) string {
	switch {
	case value < 1e11:
		return ""
	case value < 1e14:
		return "milliseconds"
	case value < 1e17:
		return "microseconds"
	}
	return "nanoseconds"
}

func mentions(key, column string) bool {
	if key == "" || column == "" {
		return false
	}
	found, err := regexp.MatchString(`(^|[^A-Za-z0-9_])`+regexp.QuoteMeta(column)+`($|[^A-Za-z0-9_])`, key)
	return err == nil && found
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func countText(n *uint64) string {
	if n == nil {
		return "unknown"
	}
	return strconv.FormatUint(*n, 10)
}

func sizeText(n *uint64) string {
	if n == nil {
		return "unknown"
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	size, unit := float64(*n), 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", *n)
	}
	return fmt.Sprintf("%.1f %s", size, units[unit])
}

func inspectRunning(ctx context.Context, conn clickhouse.Conn) datasources.StatusBlock {
	block := datasources.StatusBlock{Key: "running", Title: "In-flight queries (ClickHouse)", Items: []datasources.StatusItem{}}
	var count uint64
	err := conn.QueryRow(ctx, "SELECT count() FROM system.processes WHERE user = currentUser() AND query_id != queryID()").Scan(&count)
	if err != nil {
		block.Error = inspectError(err)
		if accessDenied.MatchString(err.Error()) {
			block.Error = "The account of the connection has no access to system.processes. To see its queries here, give it SELECT on system.processes."
		}
		return block
	}
	block.Items = []datasources.StatusItem{{Label: "Queries", Value: strconv.FormatUint(count, 10)}}
	return block
}

func inspectHistory(ctx context.Context, conn clickhouse.Conn, database, table string, now time.Time) datasources.StatusBlock {
	block := datasources.StatusBlock{Key: "history", Title: "Queries of the account in the last hour", Items: []datasources.StatusItem{}}
	query := "SELECT toUnixTimestamp(toStartOfMinute(event_time)) AS t, count(), " +
		"countIf(type != 'QueryFinish'), quantile(0.5)(query_duration_ms), quantile(0.95)(query_duration_ms), sum(read_bytes), max(memory_usage) " +
		"FROM system.query_log " +
		"WHERE event_date >= toDate(now() - 3600) AND event_time > now() - 3600 " +
		"AND type IN ('QueryFinish', 'ExceptionWhileProcessing', 'ExceptionBeforeStart') " +
		"AND user = currentUser() AND is_initial_query AND query_kind = 'Select' " +
		"AND notEmpty(tables) AND NOT has(databases, 'system')"
	args := []any{}
	if database != "" && table != "" {
		query += " AND has(tables, ?)"
		args = append(args, database+"."+table)
	}
	rows, err := conn.Query(ctx, query+" GROUP BY t ORDER BY t", args...)
	if err != nil {
		block.Error = inspectError(err)
		switch {
		case accessDenied.MatchString(err.Error()):
			block.Error = "The account of the connection has no access to system.query_log. To see the history here, give it SELECT on system.query_log."
		case unknownTable.MatchString(err.Error()):
			block.Error = "ClickHouse has no table system.query_log: its query log is off, or it has not written the log yet."
		}
		return block
	}
	defer rows.Close()

	type minute struct {
		queries, failed, readBytes, memory uint64
		median, p95                        float64
	}
	seen := map[int64]minute{}
	var total, failed uint64
	for rows.Next() {
		var t uint32
		var m minute
		if err := rows.Scan(&t, &m.queries, &m.failed, &m.median, &m.p95, &m.readBytes, &m.memory); err != nil {
			block.Error = inspectError(err)
			return block
		}
		seen[int64(t)] = m
		total += m.queries
		failed += m.failed
	}
	if err := rows.Err(); err != nil {
		block.Error = inspectError(err)
		return block
	}

	last := now.Truncate(time.Minute).Unix()
	timestamps := make([]int64, 0, historyMinutes)
	series := make([][]*float64, 6)
	for i := historyMinutes - 1; i >= 0; i-- {
		at := last - int64(i)*60
		timestamps = append(timestamps, at*1000)
		m, ok := seen[at]
		values := []float64{float64(m.queries - m.failed), float64(m.failed), m.median, m.p95, float64(m.readBytes) / (1 << 20), float64(m.memory) / (1 << 20)}
		for n, v := range values {
			if !ok && (n == 2 || n == 3) {
				series[n] = append(series[n], nil)
				continue
			}
			series[n] = append(series[n], &v)
		}
	}
	block.Charts = []datasources.StatusChart{
		{Key: "queries", Title: "Queries per minute", Timestamps: timestamps, Stacked: true, Series: []datasources.StatusSeries{
			{Name: "Succeeded", Data: series[0]}, {Name: "Failed", Data: series[1]},
		}},
		{Key: "duration", Title: "Duration, ms", Timestamps: timestamps, Series: []datasources.StatusSeries{
			{Name: "Median", Data: series[2]}, {Name: "95th percentile", Data: series[3]},
		}},
		{Key: "read", Title: "Read, MiB per minute", Timestamps: timestamps, Series: []datasources.StatusSeries{
			{Name: "Read", Data: series[4]},
		}},
		{Key: "memory", Title: "Memory of the largest query, MiB", Timestamps: timestamps, Series: []datasources.StatusSeries{
			{Name: "Memory", Data: series[5]},
		}},
	}
	return block
}
