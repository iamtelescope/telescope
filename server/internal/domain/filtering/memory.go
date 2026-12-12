package filtering

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	"github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/listing"
)

func Same(values ...string) map[string]string {
	out := make(map[string]string, len(values))
	for _, v := range values {
		out[v] = v
	}
	return out
}

func (s *Set) Keep(filter, orderBy string, records []map[string]any, hidden ...string) ([]int, error) {
	keep := make([]int, 0, len(records))
	var root *flyql.Node
	if strings.TrimSpace(filter) != "" {
		if utf8.RuneCountInString(filter) > MaxLength {
			return nil, listing.Invalid("filter", "longer than %d characters", MaxLength)
		}
		res, err := flyql.Parse(filter)
		if err != nil {
			return nil, listing.Invalid("filter", "%s", err.Error())
		}
		if err := s.resolve(res.Root, hidden); err != nil {
			return nil, err
		}
		root = res.Root
	}
	eval := matcher.NewEvaluator()
	for i, r := range records {
		if root != nil {
			ok, err := eval.Evaluate(root, matcher.NewRecord(r))
			if err != nil {
				return nil, listing.Invalid("filter", "%s", err.Error())
			}
			if !ok {
				continue
			}
		}
		keep = append(keep, i)
	}
	order, ok, err := s.OrderBy(orderBy, hidden...)
	if err != nil || !ok {
		return keep, err
	}
	slices.SortStableFunc(keep, func(a, b int) int {
		c := compareValues(valueAt(records[a], order.Column), valueAt(records[b], order.Column))
		if order.Desc {
			return -c
		}
		return c
	})
	return keep, nil
}

func valueAt(record map[string]any, path string) any {
	var cur any = record
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

func compareValues(a, b any) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	switch x := a.(type) {
	case string:
		if y, ok := b.(string); ok {
			return cmp.Compare(x, y)
		}
	case int64:
		if y, ok := b.(int64); ok {
			return cmp.Compare(x, y)
		}
	case float64:
		if y, ok := b.(float64); ok {
			return cmp.Compare(x, y)
		}
	case bool:
		if y, ok := b.(bool); ok {
			switch {
			case x == y:
				return 0
			case !x:
				return -1
			}
			return 1
		}
	case time.Time:
		if y, ok := b.(time.Time); ok {
			return x.Compare(y)
		}
	}
	return 0
}
