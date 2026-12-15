package datasources

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultFacetLimit = 100
	MaxFacetLimit     = 1000
)

var nonFacetTypes = []string{"json", "map(", "map<", "array(", "array<", "struct<", "object("}

func Facetable(typ string, jsonString bool) bool {
	if jsonString {
		return false
	}
	t := strings.ToLower(typ)
	for _, n := range nonFacetTypes {
		if strings.Contains(t, n) {
			return false
		}
	}
	return true
}

type Facets struct {
	Total   int64
	Columns []FacetColumn
}

type FacetColumn struct {
	Name      string
	Values    []FacetValue
	Other     int64
	Truncated bool
}

type FacetValue struct {
	Value *string
	Count int64
}

func (in ReadInput) FacetValueLimit() int {
	if in.FacetLimit <= 0 {
		return DefaultFacetLimit
	}
	return min(in.FacetLimit, MaxFacetLimit)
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

func FinishFacet(name string, values []FacetValue, total int64, limit int) FacetColumn {
	SortFacetValues(values)
	col := FacetColumn{Name: name, Values: values}
	if len(values) > limit {
		col.Values = values[:limit]
		col.Truncated = true
	}
	var shown int64
	for _, v := range col.Values {
		shown += v.Count
	}
	col.Other = max(0, total-shown)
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

func (c *FacetCounter) Facets(limit int) Facets {
	out := Facets{Total: c.total, Columns: make([]FacetColumn, 0, len(c.columns))}
	for i, name := range c.columns {
		values := make([]FacetValue, 0, len(c.counts[i])+1)
		for v, n := range c.counts[i] {
			values = append(values, FacetValue{Value: &v, Count: n})
		}
		if c.nulls[i] > 0 {
			values = append(values, FacetValue{Count: c.nulls[i]})
		}
		out.Columns = append(out.Columns, FinishFacet(name, values, c.total, limit))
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
