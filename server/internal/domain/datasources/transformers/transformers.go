package transformers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	flycols "github.com/iamtelescope/flyql/golang/v2/columns"
	"github.com/iamtelescope/flyql/golang/v2/flyqltype"
	flytrans "github.com/iamtelescope/flyql/golang/v2/transformers"
)

var registry = map[string]flytrans.Transformer{}

func init() {
	for _, t := range []flytrans.Transformer{
		chars{}, lines{}, firstline{}, lastline{}, oneline{},
		lower{}, upper{}, length{}, slice{}, split{}, join{},
		jsonT{}, str{}, typeT{}, fmtT{name: "fmt"}, fmtT{name: "format"},
		flytrans.Int{}, flytrans.ToInt{}, flytrans.Float{}, flytrans.ToFloat{},
	} {
		registry[t.Name()] = t
	}
}

func Get(name string) flytrans.Transformer {
	return registry[name]
}

func ApplyChain(chain []flycols.Transformer, value any) any {
	if value == nil {
		return nil
	}
	current := value
	for _, step := range chain {
		t := registry[step.Name]
		if t == nil {
			return value
		}
		current = t.Apply(current, step.Arguments)
	}
	return current
}

func Names() []string {
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

type base struct{}

func (base) Description() string                              { return "" }
func (base) InputType() flyqltype.Type                        { return flyqltype.String }
func (base) OutputType() flyqltype.Type                       { return flyqltype.String }
func (base) ArgSchema() []flytrans.ArgSpec                    { return []flytrans.ArgSpec{} }
func (base) SQL(dialect, columnRef string, args []any) string { return "" }

var rangeArgs = []flytrans.ArgSpec{
	{Type: flyqltype.Int, Required: true},
	{Type: flyqltype.Int, Required: false},
}

var optionalStringArg = []flytrans.ArgSpec{{Type: flyqltype.String, Required: false}}

type chars struct{ base }

func (chars) Name() string                  { return "chars" }
func (chars) ArgSchema() []flytrans.ArgSpec { return rangeArgs }
func (chars) Apply(value any, args []any) any {
	if value == nil || len(args) == 0 {
		return value
	}
	runes := []rune(toString(value))
	from, to, ok := sliceBounds(len(runes), args, true)
	if !ok {
		return value
	}
	return string(runes[from:to])
}

type lines struct{ base }

func (lines) Name() string                  { return "lines" }
func (lines) ArgSchema() []flytrans.ArgSpec { return rangeArgs }
func (lines) Apply(value any, args []any) any {
	if value == nil || len(args) == 0 {
		return value
	}
	parts := splitLines(toString(value))
	from, to, ok := sliceBounds(len(parts), args, true)
	if !ok {
		return value
	}
	return strings.Join(parts[from:to], "\n")
}

type firstline struct{ base }

func (firstline) Name() string { return "firstline" }
func (firstline) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	return splitLines(toString(value))[0]
}

type lastline struct{ base }

func (lastline) Name() string { return "lastline" }
func (lastline) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	parts := splitLines(toString(value))
	return parts[len(parts)-1]
}

var lineBreak = regexp.MustCompile(`\r\n|\r|\n`)

type oneline struct{ base }

func (oneline) Name() string { return "oneline" }
func (oneline) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	return lineBreak.ReplaceAllString(toString(value), "")
}

type lower struct{ base }

func (lower) Name() string { return "lower" }
func (lower) SQL(dialect, columnRef string, args []any) string {
	if dialect == "starrocks" {
		return "LOWER(" + columnRef + ")"
	}
	return "lower(" + columnRef + ")"
}
func (lower) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	return strings.ToLower(toString(value))
}

type upper struct{ base }

func (upper) Name() string { return "upper" }
func (upper) SQL(dialect, columnRef string, args []any) string {
	if dialect == "starrocks" {
		return "UPPER(" + columnRef + ")"
	}
	return "upper(" + columnRef + ")"
}
func (upper) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	return strings.ToUpper(toString(value))
}

type length struct{ base }

func (length) Name() string               { return "len" }
func (length) OutputType() flyqltype.Type { return flyqltype.Int }
func (length) SQL(dialect, columnRef string, args []any) string {
	if dialect == "clickhouse" {
		return "length(" + columnRef + ")"
	}
	return "LENGTH(" + columnRef + ")"
}
func (length) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	return len(toString(value))
}

type slice struct{ base }

func (slice) Name() string                  { return "slice" }
func (slice) ArgSchema() []flytrans.ArgSpec { return rangeArgs }
func (slice) Apply(value any, args []any) any {
	switch v := value.(type) {
	case string:
		runes := []rune(v)
		from, to, ok := sliceBounds(len(runes), args, false)
		if !ok {
			return value
		}
		return string(runes[from:to])
	case []any:
		from, to, ok := sliceBounds(len(v), args, false)
		if !ok {
			return value
		}
		return v[from:to]
	}
	return value
}

type split struct{ base }

func (split) Name() string                  { return "split" }
func (split) OutputType() flyqltype.Type    { return flyqltype.Array }
func (split) ArgSchema() []flytrans.ArgSpec { return optionalStringArg }
func (split) SQL(dialect, columnRef string, args []any) string {
	delimiter := ","
	if len(args) > 0 && args[0] != nil && toString(args[0]) != "" {
		delimiter = toString(args[0])
	}
	escaped := "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(delimiter) + "'"
	switch dialect {
	case "clickhouse":
		if len(delimiter) == 1 {
			return "splitByChar(" + escaped + ", " + columnRef + ")"
		}
		return "splitByString(" + escaped + ", " + columnRef + ")"
	case "starrocks":
		return "SPLIT(" + columnRef + ", " + escaped + ")"
	}
	return "STRING_TO_ARRAY(" + columnRef + ", " + escaped + ")"
}
func (split) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	delimiter := ","
	if len(args) > 0 && args[0] != nil {
		delimiter = toString(args[0])
	}
	parts := strings.Split(toString(value), delimiter)
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = p
	}
	return out
}

type join struct{ base }

func (join) Name() string                  { return "join" }
func (join) InputType() flyqltype.Type     { return flyqltype.Array }
func (join) ArgSchema() []flytrans.ArgSpec { return optionalStringArg }
func (join) Apply(value any, args []any) any {
	items, ok := value.([]any)
	if !ok {
		return value
	}
	joiner := ","
	if len(args) > 0 && args[0] != nil {
		joiner = toString(args[0])
	}
	parts := make([]string, len(items))
	for i, item := range items {
		if item != nil {
			parts[i] = toString(item)
		}
	}
	return strings.Join(parts, joiner)
}

type jsonT struct{ base }

func (jsonT) Name() string               { return "json" }
func (jsonT) InputType() flyqltype.Type  { return flyqltype.Any }
func (jsonT) OutputType() flyqltype.Type { return flyqltype.Unknown }
func (jsonT) Apply(value any, args []any) any {
	text, ok := textOf(value)
	if !ok {
		return value
	}
	parsed, err := decodeJSON(text)
	if err != nil {
		return value
	}
	return parsed
}

type str struct{ base }

func (str) Name() string              { return "str" }
func (str) InputType() flyqltype.Type { return flyqltype.Any }
func (str) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	return toString(value)
}

type typeT struct{ base }

func (typeT) Name() string              { return "type" }
func (typeT) InputType() flyqltype.Type { return flyqltype.Any }
func (typeT) Apply(value any, args []any) any {
	switch value.(type) {
	case nil:
		return "null"
	case []any:
		return "array"
	case string, []byte, time.Time:
		return "string"
	case bool:
		return "boolean"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return "number"
	}
	return "object"
}

var sqlKeywords = map[string]bool{
	"select": true, "insert": true, "update": true, "create": true, "grant": true, "revoke": true,
	"alter": true, "drop": true, "begin": true, "commit": true, "rollback": true, "with": true,
	"explain": true, "show": true, "set": true, "start": true,
}

type fmtT struct {
	base
	name string
}

func (f fmtT) Name() string                { return f.name }
func (fmtT) ArgSchema() []flytrans.ArgSpec { return optionalStringArg }
func (fmtT) Apply(value any, args []any) any {
	if value == nil {
		return value
	}
	lang := ""
	if len(args) > 0 && args[0] != nil {
		lang = toString(args[0])
	}
	if lang == "" {
		lang = detectLang(value)
	}
	if lang != "json" {
		return value
	}
	parsed := value
	if text, ok := textOf(value); ok {
		var err error
		if parsed, err = decodeJSON(text); err != nil {
			return value
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(parsed); err != nil {
		return value
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func detectLang(value any) string {
	text, ok := textOf(value)
	if !ok {
		if isComposite(value) {
			return "json"
		}
		return ""
	}
	trimmed := strings.TrimLeft(text, " \t\n\r")
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return "json"
	}
	word := trimmed
	if i := strings.IndexAny(word, " \t\n\r"); i >= 0 {
		word = word[:i]
	}
	if sqlKeywords[strings.ToLower(word)] {
		return "sql"
	}
	return ""
}

func isComposite(value any) bool {
	switch value.(type) {
	case []any, map[string]any:
		return true
	}
	return false
}

func textOf(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case []byte:
		return string(v), true
	}
	return "", false
}

func decodeJSON(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing data after JSON value")
	}
	return out, nil
}

func toString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case []byte:
		return string(v)
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case time.Time:
		return v.Format(time.RFC3339Nano)
	case fmt.Stringer:
		return v.String()
	}
	if isComposite(value) {
		b, err := json.Marshal(value)
		if err == nil {
			return string(b)
		}
	}
	return fmt.Sprint(value)
}

var newline = regexp.MustCompile(`\r?\n`)

func splitLines(s string) []string {
	return newline.Split(s, -1)
}

func toInt(arg any) (int, bool) {
	switch v := arg.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return int(math.Trunc(v)), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, false
		}
		return toInt(f)
	}
	return 0, false
}

func sliceBounds(n int, args []any, firstIsLength bool) (int, int, bool) {
	if len(args) == 0 {
		return 0, 0, false
	}
	a, ok := toInt(args[0])
	if !ok {
		return 0, 0, false
	}
	if len(args) >= 2 {
		b, ok := toInt(args[1])
		if !ok {
			return 0, 0, false
		}
		from, to := clampIndex(a, n), clampIndex(b, n)
		if to < from {
			to = from
		}
		return from, to, true
	}
	if firstIsLength {
		to := clampIndex(a, n)
		return 0, to, true
	}
	return clampIndex(a, n), n, true
}

func clampIndex(i, n int) int {
	if i < 0 {
		i += n
		if i < 0 {
			return 0
		}
	}
	if i > n {
		return n
	}
	return i
}

func Registry() *flytrans.TransformerRegistry {
	r := flytrans.NewRegistry()
	for _, name := range Names() {
		_ = r.Register(registry[name])
	}
	return r
}
