package datasources

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Column struct {
	Name       string
	Type       string
	JSONString bool
}

type Row struct {
	Time   time.Time
	Values []any
}

type StreamFailures struct {
	Attempted  int
	Failed     int
	FirstError string
}

func (s StreamFailures) Message() string {
	if s.Failed == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d log streams could not be read, so these results are incomplete. First error: %s",
		s.Failed, s.Attempted, s.FirstError)
}

type ReadResult struct {
	Columns        []Column
	Rows           []Row
	QueryColumns   []ParsedColumn
	SeverityColumn string
	Failures       StreamFailures
	Matched        int
	Cut            bool
	StoppedAt      time.Time
	Windows        []ReadWindow
	Facets         *Facets
	Next           *Position
	Warnings       []Warning
}

type ReadWindow struct {
	Range   TimeRange
	Took    time.Duration
	Rows    int
	Failed  bool
	Queries []SentQuery
}

func (r ReadResult) ColumnIndex(name string) int {
	for i, c := range r.Columns {
		if c.Name == name {
			return i
		}
	}
	return -1
}

type DataAndGraph struct {
	Read   ReadResult
	Graph  Histogram
	Facets *Facets
}

func ColumnsFromSchema(schema []SchemaColumn) []Column {
	out := make([]Column, len(schema))
	for i, sc := range schema {
		out[i] = Column{Name: sc.Name, Type: sc.Type, JSONString: sc.JSONString}
	}
	return out
}

func TimeOf(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x.UTC()
	case *time.Time:
		if x != nil {
			return x.UTC()
		}
	case int64:
		return time.Unix(x, 0).UTC()
	case uint64:
		return time.Unix(int64(x), 0).UTC()
	case int:
		return time.Unix(int64(x), 0).UTC()
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t.UTC()
			}
		}
	}
	return time.Time{}
}

func ParseJSONExact(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 {
		return v
	}
	first, last := trimmed[0], trimmed[len(trimmed)-1]
	if !(first == '{' && last == '}') && !(first == '[' && last == ']') {
		return v
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil || dec.More() {
		return v
	}
	return parsed
}
