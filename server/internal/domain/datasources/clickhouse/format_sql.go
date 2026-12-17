package clickhouse

import (
	"log/slog"
	"strings"

	"github.com/AfterShip/clickhouse-sql-parser/parser"
)

const maxFormattedSQL = 32 << 10

func formatSQL(query string) string {
	if len(query) > maxFormattedSQL {
		return query
	}
	return formatWith(beautify, query)
}

func formatWith(format func(string) (string, error), query string) (out string) {
	defer func() {
		if p := recover(); p != nil {
			slog.Warn("the SQL formatter panicked, the query is shown as it is", "panic", p)
			out = query
		}
	}()
	formatted, err := format(query)
	if err != nil || formatted == "" {
		return query
	}
	return formatted
}

func beautify(query string) (string, error) {
	stmts, err := parser.NewParser(query).ParseStmts()
	if err != nil || len(stmts) != 1 {
		return "", err
	}
	f := parser.NewFormatter().WithBeautify()
	f.WriteExpr(stmts[0])
	return strings.TrimSpace(f.String()), nil
}
