package clickhouse

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	chgen "github.com/iamtelescope/flyql/golang/v2/generators/clickhouse"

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

func flyqlColumnMap(cols map[string]sourceColumn) map[string]*chgen.Column {
	out := make(map[string]*chgen.Column, len(cols))
	for _, c := range cols {
		typ := c.Type
		if c.JSONString {
			typ = "jsonstring"
		}
		out[c.Name] = chgen.NewColumn(chgen.ColumnDef{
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

var clickhouseTimeTypes = []string{
	"datetime64", "datetime", "date32", "date",
	"uint64", "int64", "timestamp",
}

func convertToBaseClickhouse(fullType string) string {
	lower := strings.ToLower(fullType)
	res := ""
	for _, t := range clickhouseTimeTypes {
		if strings.Contains(lower, t) && len(t) > len(res) {
			res = t
		}
	}
	return res
}

func timeColumnExpr(name, typ string) string {
	base := convertToBaseClickhouse(typ)
	switch base {
	case "datetime", "datetime64":
		return fmt.Sprintf("toTimeZone(`%s`, 'UTC')", quoteIdent(name))
	case "timestamp", "uint64", "int64":
		return fmt.Sprintf("toTimeZone(toDateTime(`%s`), 'UTC')", quoteIdent(name))
	}
	return fmt.Sprintf("`%s`", quoteIdent(name))
}

func buildTimeClause(timeCol, dateCol string, r datasources.TimeRange) string {
	from, to := r.From.UnixNano(), r.To.UnixNano()
	dateClause := ""
	if dateCol != "" {
		dateClause = fmt.Sprintf(
			"`%s` BETWEEN toDate(fromUnixTimestamp64Nano(%d)) and toDate(fromUnixTimestamp64Nano(%d)) AND ",
			quoteIdent(dateCol), from, to,
		)
	}
	return fmt.Sprintf(
		"%s`%s` >= fromUnixTimestamp64Nano(%d) AND `%s` < fromUnixTimestamp64Nano(%d)",
		dateClause, quoteIdent(timeCol), from, quoteIdent(timeCol), to,
	)
}

func newestFirst(timeCol, dateCol string) string {
	order := "`" + quoteIdent(timeCol) + "` DESC"
	if dateCol != "" && dateCol != timeCol {
		order = "`" + quoteIdent(dateCol) + "` DESC, " + order
	}
	return order
}

func oldestFirst(timeCol, dateCol string) string {
	order := "`" + quoteIdent(timeCol) + "` ASC"
	if dateCol != "" && dateCol != timeCol {
		order = "`" + quoteIdent(dateCol) + "` ASC, " + order
	}
	return order
}

func readOrder(src datasources.SourceContext, in datasources.ReadInput) string {
	if in.OldestFirst {
		return oldestFirst(src.TimeColumn, src.DateColumn)
	}
	return rowOrder(src)
}

func rowOrder(src datasources.SourceContext) string {
	if order := datasources.SourceOrderBy(src.Data); order != "" {
		return order
	}
	return newestFirst(src.TimeColumn, src.DateColumn)
}

func settingsClause(sourceData json.RawMessage) string {
	if len(sourceData) == 0 || string(sourceData) == "null" {
		return ""
	}
	var d struct {
		Settings string `json:"settings"`
	}
	if err := json.Unmarshal(sourceData, &d); err != nil {
		return ""
	}
	if d.Settings == "" {
		return ""
	}
	return " SETTINGS " + d.Settings
}

func extractDatabaseTable(sourceData json.RawMessage) (string, string) {
	if len(sourceData) == 0 || string(sourceData) == "null" {
		return "", ""
	}
	var d struct {
		Database string `json:"database"`
		Table    string `json:"table"`
	}
	if err := json.Unmarshal(sourceData, &d); err != nil {
		return "", ""
	}
	return d.Database, d.Table
}

func fromDBTable(database, table string) string {
	return fmt.Sprintf("`%s`.`%s`", quoteIdent(database), quoteIdent(table))
}
