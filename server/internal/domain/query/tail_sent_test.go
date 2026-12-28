package query

import (
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func lineAt(at time.Time, line any) datasources.Row {
	return datasources.Row{Time: at, Values: []any{line}}
}

func lines(rows []datasources.Row) []any {
	out := []any{}
	for _, r := range rows {
		out = append(out, r.Values[0])
	}
	return out
}

func TestSentRowsGivesALateRowOnce(t *testing.T) {
	s := newSentRows(10*time.Second, datasources.StreamCursor{Time: tailBase})
	a, b := lineAt(tailBase.Add(20*time.Second), "a"), lineAt(tailBase.Add(25*time.Second), "b")
	assert.Equal(t, []any{"a", "b"}, lines(s.fresh([]datasources.Row{a, b})))
	s.trim(b.Time)
	assert.Equal(t, tailBase.Add(15*time.Second), s.floor)

	late := lineAt(tailBase.Add(24*time.Second), "late")
	tooLate := lineAt(tailBase.Add(14*time.Second), "too late")
	assert.Equal(t, []any{"late"}, lines(s.fresh([]datasources.Row{tooLate, a, late, b})))
	s.trim(b.Time)
	assert.Empty(t, s.fresh([]datasources.Row{a, late, b}))
}

func TestSentRowsCountsEqualRows(t *testing.T) {
	s := newSentRows(10*time.Second, datasources.StreamCursor{Time: tailBase})
	same := lineAt(tailBase, "same")
	assert.Len(t, s.fresh([]datasources.Row{same, same}), 2)
	s.trim(tailBase)
	assert.Len(t, s.fresh([]datasources.Row{same, same, same}), 1)
}

func TestSentRowsNeverLooksBeforeTheStart(t *testing.T) {
	s := newSentRows(10*time.Second, datasources.StreamCursor{Time: tailBase})
	s.fresh([]datasources.Row{lineAt(tailBase.Add(time.Second), "a")})
	s.trim(tailBase.Add(time.Second))
	assert.Equal(t, tailBase, s.floor)
}

func TestSentRowsAfterAResume(t *testing.T) {
	s := newSentRows(10*time.Second, datasources.StreamCursor{Time: tailBase, Seen: 2})
	assert.Equal(t, 2, s.since(tailBase))
	rows := []datasources.Row{lineAt(tailBase, "a"), lineAt(tailBase, "b"), lineAt(tailBase, "c")}
	assert.Equal(t, []any{"c"}, lines(s.fresh(rows)))
	s.trim(tailBase)
	assert.Empty(t, s.fresh([]datasources.Row{rows[2], rows[0], rows[1]}), "the order of rows of one time may change")
}

func TestSentRowsLimits(t *testing.T) {
	many := func(n int, step time.Duration, line any) []datasources.Row {
		rows := make([]datasources.Row, n)
		for i := range rows {
			rows[i] = lineAt(tailBase.Add(time.Duration(i)*step), line)
		}
		return rows
	}
	t.Run("rows", func(t *testing.T) {
		s := newSentRows(10*time.Second, datasources.StreamCursor{Time: tailBase})
		rows := many(3000, time.Millisecond, "x")
		s.fresh(rows)
		newest := rows[len(rows)-1].Time
		s.trim(newest)
		assert.Equal(t, tailLookbackRows, s.since(s.floor))
		assert.Len(t, s.rows, tailLookbackRows)
		assert.Empty(t, s.fresh(rows), "rows under the floor are not sent again")
	})
	t.Run("bytes", func(t *testing.T) {
		s := newSentRows(10*time.Second, datasources.StreamCursor{Time: tailBase})
		rows := many(100, time.Millisecond, string(make([]byte, 1<<20)))
		s.fresh(rows)
		s.trim(rows[len(rows)-1].Time)
		assert.Less(t, len(s.rows), 5)
		assert.Empty(t, s.fresh(rows))
	})
	t.Run("rows of one time are all kept", func(t *testing.T) {
		s := newSentRows(10*time.Second, datasources.StreamCursor{Time: tailBase})
		rows := many(3000, 0, "x")
		s.fresh(rows)
		s.trim(tailBase)
		assert.Equal(t, tailBase, s.floor)
		assert.Empty(t, s.fresh(rows))
	})
	t.Run("off", func(t *testing.T) {
		s := newSentRows(0, datasources.StreamCursor{Time: tailBase})
		s.fresh(many(10, time.Second, "x"))
		s.trim(tailBase.Add(9 * time.Second))
		assert.Equal(t, tailBase.Add(9*time.Second), s.floor)
		assert.Len(t, s.rows, 1)
	})
}

func TestRowHashFollowsTheValue(t *testing.T) {
	s := newSentRows(0, datasources.StreamCursor{})
	text := func() *string { v := "a"; return &v }
	same := [][2]any{
		{text(), text()},
		{[]*string{text(), nil}, []*string{text(), nil}},
		{map[string]any{"a": 1, "b": []any{"x"}}, map[string]any{"b": []any{"x"}, "a": 1}},
		{big.NewInt(7), big.NewInt(7)},
		{(*string)(nil), nil},
	}
	for _, p := range same {
		assert.Equal(t, s.hash(lineAt(tailBase, p[0])), s.hash(lineAt(tailBase, p[1])), "%v", p[0])
	}
	differ := [][2]any{
		{"a", "b"}, {"1", 1}, {[]string{"ab", "c"}, []string{"a", "bc"}},
		{map[string]string{"a": "b"}, map[string]string{"a": "c"}}, {nil, ""},
	}
	for _, p := range differ {
		assert.NotEqual(t, s.hash(lineAt(tailBase, p[0])), s.hash(lineAt(tailBase, p[1])), "%v", p[0])
	}
	assert.NotEqual(t, s.hash(lineAt(tailBase, "a")), s.hash(lineAt(tailBase.Add(1), "a")))
}
