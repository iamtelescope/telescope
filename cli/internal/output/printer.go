package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"gopkg.in/yaml.v3"
)

const (
	FormatTable  = "table"
	FormatWide   = "wide"
	FormatName   = "name"
	FormatJSON   = "json"
	FormatYAML   = "yaml"
	FormatNDJSON = "ndjson"
)

var Formats = []string{FormatTable, FormatWide, FormatName, FormatJSON, FormatYAML, FormatNDJSON}

type Column struct {
	Header string
	Path   string
	Wide   bool
	Enum   string
}

type View struct {
	Columns []Column
	Name    string
}

type List struct {
	Items         []any  `json:"items"`
	NextPageToken string `json:"next_page_token,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
}

type Result struct {
	Data    any
	View    *View
	Next    [][]string
	Raw     bool
	Printed bool
}

type Envelope struct {
	Data  any        `json:"data,omitempty"`
	Error *Error     `json:"error,omitempty"`
	Next  [][]string `json:"next"`
}

type Error struct {
	Code        string            `json:"code"`
	Message     string            `json:"message"`
	Fields      map[string]string `json:"fields,omitempty"`
	Diagnostics any               `json:"diagnostics,omitempty"`
	Quota       any               `json:"quota,omitempty"`
	RetryAfter  string            `json:"retry_after,omitempty"`
	Retryable   bool              `json:"retryable"`
	Hint        string            `json:"hint,omitempty"`
}

type Options struct {
	Format string
	JQ     string
	Fields []string
	TTY    bool
}

type Printer struct {
	Out  io.Writer
	Err  io.Writer
	Opts Options
}

func (p *Printer) Result(r Result) error {
	if r.Printed {
		return nil
	}
	data, err := Generic(r.Data)
	if err != nil {
		return err
	}
	if r.Raw {
		return p.writeYAML(data)
	}
	if len(p.Opts.Fields) > 0 {
		data = pickFields(data, p.Opts.Fields)
	}
	next := r.Next
	if next == nil {
		next = [][]string{}
	}
	env := map[string]any{"data": data, "next": nextGeneric(next)}
	if p.Opts.JQ != "" {
		return p.jq(env)
	}
	switch p.Opts.Format {
	case FormatJSON:
		return p.writeJSON(env, true)
	case FormatYAML:
		return p.writeYAML(env)
	case FormatNDJSON:
		return p.writeNDJSON(data)
	case FormatName:
		return p.writeNames(data, r.View)
	default:
		if err := p.writeTable(data, r.View, p.Opts.Format == FormatWide); err != nil {
			return err
		}
		p.writeNext(next)
		return nil
	}
}

func (p *Printer) Error(e *Error, next [][]string) error {
	if next == nil {
		next = [][]string{}
	}
	env := Envelope{Error: e, Next: next}
	if p.Opts.JQ != "" || p.Opts.Format == FormatJSON || p.Opts.Format == FormatYAML || p.Opts.Format == FormatNDJSON {
		generic, err := Generic(env)
		if err != nil {
			return err
		}
		if p.Opts.Format == FormatYAML && p.Opts.JQ == "" {
			return p.writeYAML(generic)
		}
		if p.Opts.Format == FormatNDJSON && p.Opts.JQ == "" {
			return (&Printer{Out: p.Err}).writeJSON(generic, false)
		}
		return p.writeJSON(generic, p.Opts.Format != FormatNDJSON)
	}
	fmt.Fprintf(p.Err, "Error: %s\n", Sanitize(e.Message, false))
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(p.Err, "  %s: %s\n", Sanitize(k, false), Sanitize(e.Fields[k], false))
	}
	if e.Hint != "" {
		fmt.Fprintf(p.Err, "Hint: %s\n", Sanitize(e.Hint, false))
	}
	for _, n := range next {
		fmt.Fprintf(p.Err, "Try: %s\n", Sanitize(Command(n), false))
	}
	return nil
}

func nextGeneric(next [][]string) []any {
	out := make([]any, len(next))
	for i, n := range next {
		items := make([]any, len(n))
		for j, s := range n {
			items[j] = s
		}
		out[i] = items
	}
	return out
}

func (p *Printer) writeJSON(v any, indent bool) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := p.Out.Write(escapeJSON(buf.Bytes()))
	return err
}

func WriteJSONLine(w io.Writer, v any) error {
	data, err := Generic(v)
	if err != nil {
		return err
	}
	return (&Printer{Out: w}).writeJSON(data, false)
}

func escapeJSON(raw []byte) []byte {
	s := string(raw)
	if !strings.ContainsFunc(s, func(r rune) bool {
		return r == 0x7f || r >= 0x80 && r <= 0x9f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
	}) {
		return raw
	}
	var b strings.Builder
	for _, r := range s {
		if r == 0x7f || r >= 0x80 && r <= 0x9f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			fmt.Fprintf(&b, `\u%04x`, r)
			continue
		}
		b.WriteRune(r)
	}
	return []byte(b.String())
}

func (p *Printer) writeYAML(v any) error {
	raw, err := yaml.Marshal(v)
	if err != nil {
		return err
	}
	_, err = io.WriteString(p.Out, Sanitize(string(raw), true))
	return err
}

func (p *Printer) writeNDJSON(data any) error {
	if items, ok := listItems(data); ok {
		for _, item := range items {
			if err := p.writeJSON(item, false); err != nil {
				return err
			}
		}
		return nil
	}
	return p.writeJSON(data, false)
}

func listItems(data any) ([]any, bool) {
	m, ok := data.(map[string]any)
	if !ok {
		return nil, false
	}
	items, ok := m["items"].([]any)
	return items, ok
}

func (p *Printer) writeNames(data any, view *View) error {
	path := ""
	if view != nil {
		path = view.Name
	}
	items, ok := listItems(data)
	if !ok {
		items = []any{data}
	}
	for _, item := range items {
		fmt.Fprintln(p.Out, Sanitize(Text(Lookup(item, path)), false))
	}
	return nil
}

func (p *Printer) writeTable(data any, view *View, wide bool) error {
	if view == nil || len(view.Columns) == 0 {
		if data == nil {
			return nil
		}
		return p.writeYAML(data)
	}
	var cols []Column
	for _, c := range view.Columns {
		if !c.Wide || wide {
			cols = append(cols, c)
		}
	}
	tw := tabwriter.NewWriter(p.Out, 0, 0, 3, ' ', 0)
	items, isList := listItems(data)
	if !isList {
		for _, c := range cols {
			fmt.Fprintf(tw, "%s:\t%s\n", c.Header, Sanitize(c.text(data), false))
		}
		return tw.Flush()
	}
	headers := make([]string, len(cols))
	for i, c := range cols {
		headers[i] = c.Header
	}
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, item := range items {
		cells := make([]string, len(cols))
		for i, c := range cols {
			cells[i] = Sanitize(c.text(item), false)
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if m, ok := data.(map[string]any); ok && m["truncated"] == true {
		fmt.Fprintln(p.Err, "The list is cut; narrow it or ask for the next page.")
	}
	return nil
}

func (p *Printer) writeNext(next [][]string) {
	for _, n := range next {
		fmt.Fprintf(p.Err, "Next: %s\n", Sanitize(Command(n), false))
	}
}

func pickFields(data any, fields []string) any {
	if m, ok := data.(map[string]any); ok {
		if items, ok := m["items"].([]any); ok {
			out := make([]any, len(items))
			for i, item := range items {
				out[i] = pick(item, fields)
			}
			copied := make(map[string]any, len(m))
			for k, v := range m {
				copied[k] = v
			}
			copied["items"] = out
			return copied
		}
	}
	return pick(data, fields)
}

func pick(v any, fields []string) any {
	out := map[string]any{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		val := Lookup(v, f)
		if val == nil {
			continue
		}
		parts := strings.Split(f, ".")
		cur := out
		for _, part := range parts[:len(parts)-1] {
			next, ok := cur[part].(map[string]any)
			if !ok {
				next = map[string]any{}
				cur[part] = next
			}
			cur = next
		}
		cur[parts[len(parts)-1]] = val
	}
	return out
}

func Command(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = shellQuote(a)
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:@,+%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (c Column) text(v any) string {
	t := Text(Lookup(v, c.Path))
	if c.Enum == "" {
		return t
	}
	if rest, ok := strings.CutPrefix(t, c.Enum); ok {
		return strings.ReplaceAll(strings.ToLower(rest), "_", "-")
	}
	return t
}
