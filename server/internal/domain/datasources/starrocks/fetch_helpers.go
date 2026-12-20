package starrocks

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	srgen "github.com/iamtelescope/flyql/golang/v2/generators/starrocks"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type sourceColumn struct {
	Name         string   `json:"-"`
	DisplayName  string   `json:"display_name"`
	Type         string   `json:"type"`
	JSONString   bool     `json:"jsonstring"`
	Autocomplete bool     `json:"autocomplete"`
	Suggest      bool     `json:"suggest"`
	GroupBy      bool     `json:"group_by"`
	Values       []string `json:"values"`
}

func parseSourceColumns(raw json.RawMessage) (map[string]sourceColumn, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]sourceColumn{}, nil
	}
	var asRaw map[string]json.RawMessage
	if err := json.Unmarshal(raw, &asRaw); err != nil {
		return nil, fmt.Errorf("source.columns: %w", err)
	}
	out := make(map[string]sourceColumn, len(asRaw))
	for name, blob := range asRaw {
		var c struct {
			DisplayName  string          `json:"display_name"`
			Type         string          `json:"type"`
			JSONString   bool            `json:"jsonstring"`
			Autocomplete bool            `json:"autocomplete"`
			Suggest      bool            `json:"suggest"`
			GroupBy      bool            `json:"group_by"`
			Values       json.RawMessage `json:"values"`
		}
		if err := json.Unmarshal(blob, &c); err != nil {
			return nil, fmt.Errorf("source.columns[%s]: %w", name, err)
		}
		col := sourceColumn{
			Name:         name,
			DisplayName:  c.DisplayName,
			Type:         c.Type,
			JSONString:   c.JSONString,
			Autocomplete: c.Autocomplete,
			Suggest:      c.Suggest,
			GroupBy:      c.GroupBy,
		}
		if len(c.Values) > 0 {
			var arr []string
			if err := json.Unmarshal(c.Values, &arr); err == nil {
				col.Values = arr
			} else {
				var s string
				if err := json.Unmarshal(c.Values, &s); err == nil {
					for _, p := range strings.Split(s, ",") {
						if t := strings.TrimSpace(p); t != "" {
							col.Values = append(col.Values, t)
						}
					}
				}
			}
		}
		out[name] = col
	}
	return out, nil
}

func flyqlColumnMap(cols map[string]sourceColumn) map[string]*srgen.Column {
	out := make(map[string]*srgen.Column, len(cols))
	for _, c := range cols {
		typ := c.Type
		if c.JSONString {
			typ = "jsonstring"
		}
		out[c.Name] = srgen.NewColumn(srgen.ColumnDef{
			Name:        c.Name,
			Type:        typ,
			Values:      c.Values,
			DisplayName: c.DisplayName,
		})
	}
	return out
}

func sortedColumnNames(cols map[string]sourceColumn) []string {
	out := make([]string, 0, len(cols))
	for k := range cols {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var starrocksTimeTypes = []string{
	"datetime", "date", "timestamp", "uint64", "int64", "bigint",
}

func convertToBaseSR(fullType string) string {
	lower := strings.ToLower(fullType)
	res := ""
	for _, t := range starrocksTimeTypes {
		if strings.Contains(lower, t) && len(t) > len(res) {
			res = t
		}
	}
	return res
}

func isUnixSeconds(typ string) bool {
	switch convertToBaseSR(typ) {
	case "uint64", "int64", "bigint":
		return true
	}
	return false
}

func timeMillisExpr(timeCol, typ string) string {
	if isUnixSeconds(typ) {
		return fmt.Sprintf("(`%s` * 1000)", quoteIdent(timeCol))
	}
	return fmt.Sprintf("timestampdiff(MILLISECOND, '1970-01-01 00:00:00', `%s`)", quoteIdent(timeCol))
}

func buildTimeClause(timeCol, timeType, dateCol string, r datasources.TimeRange) string {
	from, to := datetimeLiteral(r.FromMicroCeil()), datetimeLiteral(r.ToMicroCeil())
	dateClause := ""
	if dateCol != "" {
		dateClause = fmt.Sprintf(
			"`%s` BETWEEN date(%s) and date(%s) AND ",
			quoteIdent(dateCol), from, to,
		)
	}
	if isUnixSeconds(timeType) {
		from, to = fmt.Sprint(secondsCeil(r.From)), fmt.Sprint(secondsCeil(r.To))
	}
	return fmt.Sprintf(
		"%s`%s` >= %s AND `%s` < %s",
		dateClause, quoteIdent(timeCol), from, quoteIdent(timeCol), to,
	)
}

func secondsCeil(t time.Time) int64 {
	s := t.Unix()
	if t.Nanosecond() > 0 {
		s++
	}
	return s
}

func datetimeLiteral(micros int64) string {
	return "CAST('" + time.UnixMicro(micros).UTC().Format("2006-01-02 15:04:05.000000") + "' AS DATETIME)"
}

var queryTimedOut = regexp.MustCompile(`(?i)'query_timeout'|query timeout|reached its timeout`)

func queryErr(err error) error {
	if err != nil && queryTimedOut.MatchString(err.Error()) {
		return datasources.SourceTimedOut(err)
	}
	return err
}

func queryHints(ctx context.Context, sourceData json.RawMessage) string {
	var vars []string
	if secs, ok := datasources.SecondsLeft(ctx); ok {
		vars = append(vars, fmt.Sprintf("query_timeout=%d", secs))
	}
	if len(sourceData) > 0 && string(sourceData) != "null" {
		var d struct {
			Settings string `json:"settings"`
		}
		if err := json.Unmarshal(sourceData, &d); err == nil && strings.TrimSpace(d.Settings) != "" {
			vars = append(vars, d.Settings)
		}
	}
	if len(vars) == 0 {
		return ""
	}
	return fmt.Sprintf("/*+ SET_VAR(%s) */ ", strings.Join(vars, ", "))
}

func readOrder(src datasources.SourceContext, in datasources.ReadInput) string {
	if in.OldestFirst {
		return "`" + quoteIdent(src.TimeColumn) + "` ASC"
	}
	return rowOrder(src)
}

func rowOrder(src datasources.SourceContext) string {
	if order := datasources.SourceOrderBy(src.Data); order != "" {
		return order
	}
	return "`" + quoteIdent(src.TimeColumn) + "` DESC"
}

func extractCatalogDatabaseTable(sourceData json.RawMessage) (string, string, string) {
	if len(sourceData) == 0 || string(sourceData) == "null" {
		return "", "", ""
	}
	var d struct {
		Catalog  string `json:"catalog"`
		Database string `json:"database"`
		Table    string `json:"table"`
	}
	if err := json.Unmarshal(sourceData, &d); err != nil {
		return "", "", ""
	}
	return d.Catalog, d.Database, d.Table
}

func fromDBTable(catalog, database, table string) string {
	if catalog != "" {
		return fmt.Sprintf("`%s`.`%s`.`%s`",
			quoteIdent(catalog), quoteIdent(database), quoteIdent(table))
	}
	return fmt.Sprintf("`%s`.`%s`", quoteIdent(database), quoteIdent(table))
}

func escapeParam(item string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range item {
		switch r {
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case 0:
			b.WriteString(`\0`)
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
