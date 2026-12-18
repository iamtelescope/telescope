package datasources

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"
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
	Queries       []SentQuery
	Windows       []ReadWindow
	From          time.Time
	Stopped       string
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
	needle := in.FacetSearch
	found := FacetSearchMatcher(in)
	out := Facets{Total: c.total, Columns: make([]FacetColumn, 0, len(c.columns))}
	for i, name := range c.columns {
		values := make([]FacetValue, 0, len(c.counts[i])+1)
		total := c.total
		if needle != "" {
			total = 0
		}
		for v, n := range c.counts[i] {
			if needle != "" {
				if !found(v) {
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

const FacetValueColumn = "tlsc_v"

func FacetSearchLike(pattern string) (*flyql.Expression, error) {
	key, err := flyql.ParseKey(FacetValueColumn, 0)
	if err != nil {
		return nil, err
	}
	return flyql.NewExpression(key, flyql.OpILike, pattern, true)
}

func FacetSearchMatcher(in ReadInput) func(string) bool {
	if !in.FacetSearchLike {
		needle := strings.ToLower(in.FacetSearch)
		return func(v string) bool { return strings.Contains(strings.ToLower(v), needle) }
	}
	expr, err := FacetSearchLike(in.FacetSearch)
	if err != nil {
		return func(string) bool { return false }
	}
	node, ev := flyql.NewExpressionNode(expr), flymatcher.NewEvaluator()
	return func(v string) bool {
		ok, err := ev.Evaluate(node, flymatcher.NewRecord(map[string]any{FacetValueColumn: v}))
		return err == nil && ok
	}
}

const FacetsBudget = 10 * time.Second

func NextFacetWindow(whole TimeRange, anchor time.Time, prev *TimeRange) TimeRange {
	end, size := whole.To, firstWindow
	switch {
	case prev != nil:
		end = prev.From
		size = max(prev.Duration(), firstWindow)
		if size <= math.MaxInt64/windowGrowth {
			size *= windowGrowth
		}
	case !anchor.IsZero() && anchor.Before(whole.To):
		size = whole.To.Sub(anchor)
	}
	if end.Sub(whole.From) <= size {
		return TimeRange{From: whole.From, To: end}
	}
	return TimeRange{From: end.Add(-size), To: end}
}

type facetID struct {
	name   string
	key    string
	hasKey bool
}

func idOfFacet(c FacetColumn) facetID {
	if c.Key == nil {
		return facetID{name: c.Name}
	}
	return facetID{name: c.Name, key: *c.Key, hasKey: true}
}

func MergeFacets(a, b Facets) Facets {
	out := Facets{
		Total:         a.Total + b.Total,
		Narrowed:      a.Narrowed || b.Narrowed,
		NarrowedTotal: a.NarrowedTotal + b.NarrowedTotal,
		Columns:       make([]FacetColumn, 0, len(a.Columns)),
		MoreKeys:      slices.Clone(a.MoreKeys),
	}
	index := map[facetID]int{}
	for _, c := range a.Columns {
		index[idOfFacet(c)] = len(out.Columns)
		out.Columns = append(out.Columns, c)
	}
	for _, c := range b.Columns {
		i, known := index[idOfFacet(c)]
		if !known {
			index[idOfFacet(c)] = len(out.Columns)
			out.Columns = append(out.Columns, c)
			continue
		}
		out.Columns[i] = mergeFacetColumn(out.Columns[i], c)
	}
	for _, name := range b.MoreKeys {
		if !slices.Contains(out.MoreKeys, name) {
			out.MoreKeys = append(out.MoreKeys, name)
		}
	}
	return out
}

func mergeFacetColumn(a, b FacetColumn) FacetColumn {
	values := make([]FacetValue, 0, len(a.Values)+len(b.Values))
	index := map[string]int{}
	null := -1
	for _, v := range slices.Concat(a.Values, b.Values) {
		at, known := null, null >= 0
		if v.Value != nil {
			at, known = index[*v.Value]
		}
		if known {
			values[at].Count += v.Count
			values[at].Narrowed += v.Narrowed
			continue
		}
		if v.Value == nil {
			null = len(values)
		} else {
			index[*v.Value] = len(values)
		}
		values = append(values, v)
	}
	SortFacetValues(values)
	return FacetColumn{
		Name:          a.Name,
		Key:           a.Key,
		Values:        values,
		Other:         a.Other + b.Other,
		NarrowedOther: a.NarrowedOther + b.NarrowedOther,
		Truncated:     a.Truncated || b.Truncated,
	}
}

func rowFacetText(v any) (text string, null, ok bool) {
	if v == nil {
		return "", true, true
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return "", true, true
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.String:
		return rv.String(), false, true
	case reflect.Bool:
		return strconv.FormatBool(rv.Bool()), false, true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10), false, true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(rv.Uint(), 10), false, true
	}
	return "", false, false
}

type rowFacet struct {
	counts map[string]int64
	nulls  int64
	rows   int64
}

func (f *rowFacet) add(v any) bool {
	text, null, ok := rowFacetText(v)
	if !ok {
		return false
	}
	f.rows++
	if null {
		f.nulls++
	} else {
		f.counts[text]++
	}
	return true
}

func (f *rowFacet) column(name string, limit int) FacetColumn {
	values := make([]FacetValue, 0, len(f.counts)+1)
	for v, n := range f.counts {
		values = append(values, FacetValue{Value: &v, Count: n})
	}
	if f.nulls > 0 {
		values = append(values, FacetValue{Count: f.nulls})
	}
	return FinishFacet(name, values, f.rows, 0, limit)
}

func RowFacets(res ReadResult, columns []string, byKey map[string]bool, in ReadInput) Facets {
	out := Facets{Total: int64(len(res.Rows)), Columns: []FacetColumn{}}
	for _, name := range columns {
		idx := res.ColumnIndex(name)
		if idx < 0 {
			continue
		}
		if byKey[name] {
			cols, more, ok := rowKeyFacets(res.Rows, idx, name, in)
			if ok {
				out.Columns = append(out.Columns, cols...)
				if more {
					out.MoreKeys = append(out.MoreKeys, name)
				}
			}
			continue
		}
		facet := rowFacet{counts: map[string]int64{}}
		ok := true
		for _, row := range res.Rows {
			if idx >= len(row.Values) || !facet.add(row.Values[idx]) {
				ok = false
				break
			}
		}
		if ok {
			out.Columns = append(out.Columns, facet.column(name, in.FacetValueLimit()))
		}
	}
	return out
}

func rowKeyFacets(rows []Row, idx int, name string, in ReadInput) ([]FacetColumn, bool, bool) {
	keys := map[string]*rowFacet{}
	for _, row := range rows {
		if idx >= len(row.Values) {
			return nil, false, false
		}
		if row.Values[idx] == nil {
			continue
		}
		rv := reflect.ValueOf(row.Values[idx])
		if rv.Kind() != reflect.Map {
			return nil, false, false
		}
		for it := rv.MapRange(); it.Next(); {
			key, null, ok := rowFacetText(it.Key().Interface())
			if !ok || null {
				return nil, false, false
			}
			facet := keys[key]
			if facet == nil {
				facet = &rowFacet{counts: map[string]int64{}}
				keys[key] = facet
			}
			if !facet.add(it.Value().Interface()) {
				return nil, false, false
			}
		}
	}
	names := slices.SortedFunc(maps.Keys(keys), func(a, b string) int {
		return cmp.Or(cmp.Compare(keys[b].rows, keys[a].rows), strings.Compare(a, b))
	})
	more := len(names) > in.FacetKeyLimit()
	if more {
		names = names[:in.FacetKeyLimit()]
	}
	out := make([]FacetColumn, 0, len(names))
	for _, key := range names {
		col := keys[key].column(name, in.FacetValueLimit())
		col.Key = &key
		out = append(out, col)
	}
	return out, more, true
}
