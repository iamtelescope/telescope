package datasources

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultFacetLimit = 100
	MaxFacetLimit     = 10000
	MaxManyFacetLimit = 1000
	MaxFacetSearch    = 256
	MaxFacetKeys      = 200
)

var nonFacetTypes = []string{"json", "map(", "map<", "array(", "array<", "struct<", "object("}

func Facetable(typ string, jsonString bool) bool {
	if jsonString {
		return false
	}
	t := strings.ToLower(strings.TrimSpace(typ))
	if FacetByKey(t) {
		t = t[len("map("):]
	}
	for _, n := range nonFacetTypes {
		if strings.Contains(t, n) {
			return false
		}
	}
	return true
}

var offByDefaultFacetTypes = []string{
	"date", "time", "float", "double", "decimal", "aggregatefunction", "simpleaggregatefunction",
	"bitmap", "hll", "percentile", "binary", "varbinary",
}

func FacetByDefault(typ string) bool {
	t := strings.ToLower(strings.TrimSpace(typ))
	for _, wrapper := range []string{"lowcardinality(", "nullable("} {
		t = strings.TrimPrefix(t, wrapper)
	}
	for _, n := range offByDefaultFacetTypes {
		if strings.HasPrefix(t, n) {
			return false
		}
	}
	return Facetable(typ, false)
}

func FacetByKey(typ string) bool {
	t := strings.ToLower(strings.TrimSpace(typ))
	return strings.HasPrefix(t, "map(") || strings.HasPrefix(t, "map<")
}

type Facets struct {
	Total         int64
	Narrowed      bool
	NarrowedTotal int64
	Columns       []FacetColumn
	MoreKeys      []string
}

type FacetColumn struct {
	Name          string
	Key           *string
	Values        []FacetValue
	Other         int64
	NarrowedOther int64
	Truncated     bool
}

type FacetValue struct {
	Value    *string
	Count    int64
	Narrowed int64
}

func (in ReadInput) FacetValueLimit() int {
	if in.FacetLimit <= 0 {
		return DefaultFacetLimit
	}
	return min(in.FacetLimit, MaxFacetLimit)
}

func (in ReadInput) FacetKeyLimit() int {
	if in.FacetKeys <= 0 {
		return MaxFacetKeys
	}
	return min(in.FacetKeys, MaxFacetKeys)
}

type FacetRow struct {
	Index       int
	Key         *string
	Value       FacetValue
	KeyRows     int64
	KeyNarrowed int64
}

type facetKey struct {
	name           string
	values         []FacetValue
	rows, narrowed int64
}

type facetMatch struct {
	rows, narrowed int64
}

type FacetCollector struct {
	columns               []string
	values                [][]FacetValue
	matched               []facetMatch
	search                bool
	keys                  []map[string]*facetKey
	total, narrowed       int64
	valueLimit, keysLimit int
}

func NewFacetCollector(in ReadInput) *FacetCollector {
	c := &FacetCollector{
		columns:    in.FacetColumns,
		values:     make([][]FacetValue, len(in.FacetColumns)),
		keys:       make([]map[string]*facetKey, len(in.FacetColumns)),
		matched:    make([]facetMatch, len(in.FacetColumns)),
		search:     in.FacetSearch != "",
		valueLimit: in.FacetValueLimit(),
		keysLimit:  in.FacetKeyLimit(),
	}
	for i := range c.keys {
		c.keys[i] = map[string]*facetKey{}
	}
	return c
}

func (c *FacetCollector) Add(r FacetRow) {
	switch {
	case r.Index < 0:
		c.total, c.narrowed = r.Value.Count, r.Value.Narrowed
	case r.Index >= len(c.columns):
	case r.Key == nil:
		c.values[r.Index] = append(c.values[r.Index], r.Value)
		c.matched[r.Index] = facetMatch{rows: r.KeyRows, narrowed: r.KeyNarrowed}
	default:
		k := c.keys[r.Index][*r.Key]
		if k == nil {
			k = &facetKey{name: *r.Key, rows: r.KeyRows, narrowed: r.KeyNarrowed}
			c.keys[r.Index][*r.Key] = k
		}
		k.values = append(k.values, r.Value)
	}
}

func (c *FacetCollector) Facets(byKey func(column string) bool, narrowed bool) Facets {
	out := Facets{Total: c.total, Narrowed: narrowed, NarrowedTotal: c.narrowed, Columns: make([]FacetColumn, 0, len(c.columns))}
	for i, name := range c.columns {
		if !byKey(name) {
			rows := facetMatch{rows: c.total, narrowed: c.narrowed}
			if c.search {
				rows = c.matched[i]
			}
			out.Columns = append(out.Columns, FinishFacet(name, c.values[i], rows.rows, rows.narrowed, c.valueLimit))
			continue
		}
		keys := slices.SortedFunc(maps.Values(c.keys[i]), func(a, b *facetKey) int {
			return cmp.Or(cmp.Compare(b.rows, a.rows), strings.Compare(a.name, b.name))
		})
		if len(keys) > c.keysLimit {
			keys = keys[:c.keysLimit]
			out.MoreKeys = append(out.MoreKeys, name)
		}
		for _, k := range keys {
			col := FinishFacet(name, k.values, k.rows, k.narrowed, c.valueLimit)
			col.Key = &k.name
			out.Columns = append(out.Columns, col)
		}
	}
	return out
}

func SortFacetValues(values []FacetValue) {
	slices.SortStableFunc(values, func(a, b FacetValue) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		switch {
		case a.Value == nil && b.Value == nil:
			return 0
		case a.Value == nil:
			return 1
		case b.Value == nil:
			return -1
		}
		return strings.Compare(*a.Value, *b.Value)
	})
}

func FinishFacet(name string, values []FacetValue, total, narrowedTotal int64, limit int) FacetColumn {
	SortFacetValues(values)
	col := FacetColumn{Name: name, Values: values}
	if len(values) > limit {
		col.Values = values[:limit]
		col.Truncated = true
	}
	var shown, narrowed int64
	for _, v := range col.Values {
		shown += v.Count
		narrowed += v.Narrowed
	}
	col.Other = max(0, total-shown)
	col.NarrowedOther = max(0, narrowedTotal-narrowed)
	if col.Values == nil {
		col.Values = []FacetValue{}
	}
	return col
}

type FacetCounter struct {
	columns []string
	counts  []map[string]int64
	nulls   []int64
	total   int64
}

func NewFacetCounter(columns []string) *FacetCounter {
	c := &FacetCounter{columns: columns, counts: make([]map[string]int64, len(columns)), nulls: make([]int64, len(columns))}
	for i := range c.counts {
		c.counts[i] = map[string]int64{}
	}
	return c
}

func (c *FacetCounter) Add(row map[string]any) {
	c.total++
	for i, name := range c.columns {
		v, ok := FacetText(row[name])
		if !ok {
			c.nulls[i]++
			continue
		}
		c.counts[i][v]++
	}
}

func (c *FacetCounter) Facets(in ReadInput) Facets {
	limit := in.FacetValueLimit()
	if in.AllFacetValues && in.FacetLimit == 0 {
		limit = math.MaxInt
	}
	needle := strings.ToLower(in.FacetSearch)
	out := Facets{Total: c.total, Columns: make([]FacetColumn, 0, len(c.columns))}
	for i, name := range c.columns {
		values := make([]FacetValue, 0, len(c.counts[i])+1)
		total := c.total
		if needle != "" {
			total = 0
		}
		for v, n := range c.counts[i] {
			if needle != "" {
				if !strings.Contains(strings.ToLower(v), needle) {
					continue
				}
				total += n
			}
			values = append(values, FacetValue{Value: &v, Count: n})
		}
		if c.nulls[i] > 0 && needle == "" {
			values = append(values, FacetValue{Count: c.nulls[i]})
		}
		out.Columns = append(out.Columns, FinishFacet(name, values, total, 0, limit))
	}
	return out
}

func FacetText(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		return x, true
	case *string:
		if x == nil {
			return "", false
		}
		return *x, true
	case bool:
		return strconv.FormatBool(x), true
	case int:
		return strconv.Itoa(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano), true
	}
	return fmt.Sprint(v), true
}
