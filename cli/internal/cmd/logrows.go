package cmd

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/api/client/service/query"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

type logColumn struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	SourceType string `json:"source_type,omitempty"`
}

type logRow struct {
	LogTime string         `json:"log_time"`
	Values  map[string]any `json:"values"`
}

type logWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type logsPage struct {
	Columns       []logColumn  `json:"columns"`
	Items         []logRow     `json:"items"`
	NextPageToken string       `json:"next_page_token,omitempty"`
	Truncated     bool         `json:"truncated,omitempty"`
	Warnings      []logWarning `json:"warnings,omitempty"`
}

func columnsOut(cols []*telescopev1.LogColumn) []logColumn {
	out := make([]logColumn, len(cols))
	for i, c := range cols {
		out[i] = logColumn{Name: c.GetName(), Type: rpc.EnumText("VALUE_TYPE_", c.GetType().String()), SourceType: c.GetSourceType()}
	}
	return out
}

func warningsOut(ws []*telescopev1.QueryWarning) []logWarning {
	var out []logWarning
	for _, w := range ws {
		out = append(out, logWarning{Code: rpc.EnumText("QUERY_WARNING_CODE_", w.GetCode().String()), Message: w.GetMessage()})
	}
	return out
}

func rowOut(cols []*telescopev1.LogColumn, raw *telescopev1.LogRow) logRow {
	values := make(map[string]any, len(cols))
	for i, v := range raw.GetValues() {
		if i < len(cols) {
			values[cols[i].GetName()] = jsonValue(query.ValueOf(v))
		}
	}
	return logRow{LogTime: raw.GetLogTime().AsTime().UTC().Format(time.RFC3339Nano), Values: values}
}

func jsonValue(v any) any {
	switch x := v.(type) {
	case uint64:
		return json.Number(strconv.FormatUint(x, 10))
	case int64:
		return json.Number(strconv.FormatInt(x, 10))
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case []any:
		for i, item := range x {
			x[i] = jsonValue(item)
		}
		return x
	case map[string]any:
		for k, item := range x {
			x[k] = jsonValue(item)
		}
		return x
	}
	return v
}

func valueText(v any, loc *time.Location) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case []byte:
		return fmt.Sprintf("%x", x)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}

func displayLogTime(raw string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return raw
	}
	return t.In(loc).Format(displayTime)
}

type lineWriter struct {
	out      io.Writer
	loc      *time.Location
	severity string
	color    bool
}

func (w *lineWriter) row(cols []logColumn, r logRow) {
	parts := []string{displayLogTime(r.LogTime, w.loc)}
	for _, c := range cols {
		v := r.Values[c.Name]
		if c.Type == "time" {
			if s, ok := v.(string); ok && s == r.LogTime {
				continue
			}
		}
		text := output.Sanitize(valueText(v, w.loc), false)
		if c.Type == "time" {
			if s, ok := v.(string); ok {
				text = displayLogTime(s, w.loc)
			}
		}
		if w.color && c.Name == w.severity {
			text = severityColor(text)
		}
		parts = append(parts, text)
	}
	fmt.Fprintln(w.out, strings.Join(parts, " "))
}

func severityColor(text string) string {
	code := ""
	switch strings.ToLower(text) {
	case "fatal", "critical", "crit", "panic", "emergency", "emerg", "alert", "error", "err":
		code = "31"
	case "warning", "warn":
		code = "33"
	case "info", "information", "notice":
		code = "32"
	case "debug", "trace":
		code = "2"
	}
	if code == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func writeLogTable(out io.Writer, cols []logColumn, rows []logRow, loc *time.Location) {
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	head := []string{"TIME"}
	for _, c := range cols {
		head = append(head, strings.ToUpper(output.Sanitize(c.Name, false)))
	}
	fmt.Fprintln(tw, strings.Join(head, "\t"))
	for _, r := range rows {
		cells := []string{displayLogTime(r.LogTime, loc)}
		for _, c := range cols {
			text := valueText(r.Values[c.Name], loc)
			if s, ok := r.Values[c.Name].(string); ok && c.Type == "time" {
				text = displayLogTime(s, loc)
			}
			cells = append(cells, strings.ReplaceAll(output.Sanitize(text, false), "\t", " "))
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	tw.Flush()
}

type csvWriter struct {
	w           *csv.Writer
	cols        []logColumn
	spreadsheet bool
}

func (c *csvWriter) write(cells []string) error {
	if c.spreadsheet {
		for i, v := range cells {
			cells[i] = spreadsheetCell(v)
		}
	}
	return c.w.Write(cells)
}

func spreadsheetCell(v string) string {
	if v == "" {
		return v
	}
	if strings.ContainsRune("\t\r\n", rune(v[0])) {
		return "'" + v
	}
	rest := strings.TrimLeftFunc(v, unicode.IsSpace)
	if r, _ := utf8.DecodeRuneInString(rest); rest != "" && strings.ContainsRune("=+-@\uFF1D\uFF0B\uFF0D\uFF20", r) {
		return "'" + v
	}
	return v
}

func (c *csvWriter) header(cols []logColumn) error {
	c.cols = cols
	head := []string{"log_time"}
	for _, col := range cols {
		head = append(head, col.Name)
	}
	return c.write(head)
}

func (c *csvWriter) row(r logRow) error {
	cells := []string{r.LogTime}
	for _, col := range c.cols {
		cells = append(cells, valueText(r.Values[col.Name], time.UTC))
	}
	return c.write(cells)
}
