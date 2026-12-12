package datasources

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pageFake struct {
	DataSource
	rows     []Row
	failures StreamFailures
	reads    []ReadInput
	cutAfter int
}

func (f *pageFake) FetchData(_ context.Context, _ SourceContext, _ json.RawMessage, in ReadInput) (ReadResult, FieldErrors, error) {
	f.reads = append(f.reads, in)
	out := []Row{}
	for _, r := range f.rows {
		if in.Range.Contains(r.Time) {
			out = append(out, r)
		}
	}
	if in.Limit > 0 && len(out) > in.Limit {
		out = out[:in.Limit]
	}
	cut := false
	if f.cutAfter > 0 && in.MaxBytes > 0 && len(out) > f.cutAfter {
		out = out[:f.cutAfter]
		cut = true
	}
	return ReadResult{
		Columns:  []Column{{Name: "id", Type: "String"}, {Name: "msg", Type: "String"}},
		Rows:     out,
		Failures: f.failures,
		Cut:      cut,
	}, nil, nil
}

func TestReadPage_AReadCutByTheBudgetLosesNoRows(t *testing.T) {
	groups := []int{1, 3, 1, 5, 2, 1, 4, 1, 1, 7, 2}
	all := rowsWithGroups(groups, "m")
	for cut := 7; cut <= 10; cut++ {
		for _, size := range []int{8, 20, 100} {
			t.Run(fmt.Sprintf("cut=%d/size=%d", cut, size), func(t *testing.T) {
				fake := &pageFake{rows: all, cutAfter: cut}
				pages, warnings := readAll(t, fake, size)
				assert.Empty(t, warnings)
				assert.Greater(t, len(pages), 1, "the budget makes more than one page")

				var got []string
				seenIn := map[time.Time]int{}
				for p, page := range pages {
					for _, r := range page {
						got = append(got, r.Values[0].(string))
						if prev, ok := seenIn[r.Time]; ok {
							assert.Equal(t, prev, p, "a timestamp is split between pages")
						}
						seenIn[r.Time] = p
					}
				}
				var want []string
				for _, r := range all {
					want = append(want, r.Values[0].(string))
				}
				assert.Equal(t, want, got)
			})
		}
	}
}

func TestReadPage_AGroupOverTheBudgetIsReported(t *testing.T) {
	fake := &pageFake{rows: rowsWithGroups([]int{1, 9, 1}, "m"), cutAfter: 4}
	pages, warnings := readAll(t, fake, 100)
	require.NotEmpty(t, warnings)
	assert.Equal(t, WarningTimeGroupTruncated, warnings[0].Code)
	total := 0
	for _, p := range pages {
		total += len(p)
	}
	assert.Equal(t, 1+4+1, total)
}

func TestReadPage_AsksForTheReadBudget(t *testing.T) {
	fake := &pageFake{rows: rowsWithGroups([]int{2, 2, 2}, "m")}
	_, _, err := ReadPage(context.Background(), fake, SourceContext{}, nil, ReadInput{Columns: "id", Range: fullWindow()}, 3)
	require.NoError(t, err)
	require.Len(t, fake.reads, 2)
	assert.Equal(t, MaxPageReadBytes, fake.reads[0].MaxBytes)
	assert.Equal(t, MaxPageReadBytes, fake.reads[1].MaxBytes)
}

func TestReadBudget(t *testing.T) {
	big := strings.Repeat("x", 100)

	none := NewReadBudget(0)
	for range 1000 {
		require.True(t, none.Take([]any{big}))
	}

	b := NewReadBudget(300)
	assert.True(t, b.Take([]any{big}))
	assert.True(t, b.Take([]any{big}))
	assert.False(t, b.Take([]any{big}), "the third row goes over 300 bytes")

	one := NewReadBudget(10)
	assert.True(t, one.Take([]any{big}), "the first row is always taken, or a read could not move on")
	assert.False(t, one.Take([]any{big}))
}

type wholeFake struct{ *pageFake }

func (wholeFake) ReadsWholeWindow() bool { return true }

var pageBase = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

func rowsWithGroups(groups []int, msg string) []Row {
	var rows []Row
	for g, n := range groups {
		t := pageBase.Add(-time.Duration(g) * time.Millisecond)
		for i := 0; i < n; i++ {
			rows = append(rows, Row{Time: t, Values: []any{fmt.Sprintf("%d-%d", g, i), msg}})
		}
	}
	return rows
}

func fullWindow() TimeRange {
	return TimeRange{From: pageBase.Add(-time.Hour), To: pageBase.Add(time.Second)}
}

func readAll(t *testing.T, ds DataSource, size int) ([][]ProjectedRow, []Warning) {
	t.Helper()
	in := ReadInput{Columns: "id", Range: fullWindow()}
	var pages [][]ProjectedRow
	var warnings []Warning
	for i := 0; i < 1000; i++ {
		page, fe, err := ReadPage(context.Background(), ds, SourceContext{}, nil, in, size)
		require.NoError(t, err)
		require.Nil(t, fe)
		pages = append(pages, page.Rows)
		warnings = append(warnings, page.Warnings...)
		if page.Next == nil {
			return pages, warnings
		}
		in.Range.To = page.Next.Before
	}
	t.Fatal("paging did not end")
	return nil, nil
}

func TestReadPage_NoLossNoDuplicatesNoSplitGroups(t *testing.T) {
	groups := []int{1, 3, 1, 5, 2, 1, 4, 1, 1, 7, 2}
	all := rowsWithGroups(groups, "m")
	for _, whole := range []bool{false, true} {
		for size := 1; size <= 9; size++ {
			t.Run(fmt.Sprintf("whole=%v/size=%d", whole, size), func(t *testing.T) {
				fake := &pageFake{rows: all}
				var ds DataSource = fake
				if whole {
					ds = wholeFake{fake}
				}
				pages, warnings := readAll(t, ds, size)
				assert.Empty(t, warnings)

				var got []string
				seenIn := map[time.Time]int{}
				for p, page := range pages {
					for _, r := range page {
						got = append(got, r.Values[0].(string))
						if prev, ok := seenIn[r.Time]; ok {
							assert.Equal(t, prev, p, "a timestamp is split between pages")
						}
						seenIn[r.Time] = p
					}
				}
				var want []string
				for _, r := range all {
					want = append(want, r.Values[0].(string))
				}
				assert.Equal(t, want, got)
			})
		}
	}
}

func TestReadPage_ReadsOnceForWholeWindowSources(t *testing.T) {
	all := rowsWithGroups([]int{2, 2, 2}, "m")

	sql := &pageFake{rows: all}
	_, _, err := ReadPage(context.Background(), sql, SourceContext{}, nil, ReadInput{Columns: "id", Range: fullWindow()}, 3)
	require.NoError(t, err)
	require.Len(t, sql.reads, 2, "a full SQL page reads the page, then the boundary group")
	assert.Equal(t, 3, sql.reads[0].Limit)
	t1 := pageBase.Add(-time.Millisecond)
	assert.Equal(t, TimeRange{From: t1, To: t1.Add(time.Nanosecond)}, sql.reads[1].Range)

	fake := &pageFake{rows: all}
	_, _, err = ReadPage(context.Background(), wholeFake{fake}, SourceContext{}, nil, ReadInput{Columns: "id", Range: fullWindow()}, 3)
	require.NoError(t, err)
	require.Len(t, fake.reads, 1)
	assert.Equal(t, 3+MaxPageSize, fake.reads[0].Limit)
}

func TestReadPage_ShortPageIsTheEnd(t *testing.T) {
	fake := &pageFake{rows: rowsWithGroups([]int{1, 1}, "m")}
	page, _, err := ReadPage(context.Background(), fake, SourceContext{}, nil, ReadInput{Columns: "id", Range: fullWindow()}, 5)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 2)
	assert.Nil(t, page.Next)
	assert.Len(t, fake.reads, 1)
}

func TestReadPage_GroupLargerThanAPage(t *testing.T) {
	all := rowsWithGroups([]int{MaxPageSize + 5, 2}, "m")
	for _, whole := range []bool{false, true} {
		t.Run(fmt.Sprintf("whole=%v", whole), func(t *testing.T) {
			fake := &pageFake{rows: all}
			var ds DataSource = fake
			if whole {
				ds = wholeFake{fake}
			}
			pages, warnings := readAll(t, ds, 100)
			require.Len(t, pages, 2)
			assert.Len(t, pages[0], MaxPageSize)
			assert.Len(t, pages[1], 2)
			require.Len(t, warnings, 1)
			assert.Equal(t, WarningTimeGroupTruncated, warnings[0].Code)
		})
	}
}

func TestReadPage_ByteCeilingCutsAtAGroup(t *testing.T) {
	mb := strings.Repeat("x", 1_000_000)
	fake := &pageFake{rows: rowsWithGroups([]int{1, 2, 2}, mb)}
	in := ReadInput{Columns: "msg", Range: fullWindow()}

	page, _, err := ReadPage(context.Background(), fake, SourceContext{}, nil, in, 10)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 3, "1 MB + a 2 MB group fit, the next 2 MB group does not")
	require.NotNil(t, page.Next)
	assert.Equal(t, pageBase.Add(-time.Millisecond), page.Next.Before)
	assert.Empty(t, page.Warnings)

	in.Range.To = page.Next.Before
	page, _, err = ReadPage(context.Background(), fake, SourceContext{}, nil, in, 10)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 2)
	assert.Nil(t, page.Next)
}

func TestReadPage_ByteCeilingInsideOneGroup(t *testing.T) {
	mb := strings.Repeat("x", 1_000_000)
	fake := &pageFake{rows: rowsWithGroups([]int{5, 1}, mb)}
	in := ReadInput{Columns: "msg", Range: fullWindow()}

	page, _, err := ReadPage(context.Background(), fake, SourceContext{}, nil, in, 10)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 3)
	require.NotNil(t, page.Next)
	assert.Equal(t, pageBase, page.Next.Before, "the rest of the oversized timestamp is skipped")
	require.Len(t, page.Warnings, 1)
	assert.Equal(t, WarningTimeGroupTruncated, page.Warnings[0].Code)
}

func TestReadPage_StreamsFailed(t *testing.T) {
	fake := &pageFake{
		rows:     rowsWithGroups([]int{1}, "m"),
		failures: StreamFailures{Attempted: 4, Failed: 1, FirstError: "pod-a: boom"},
	}
	page, _, err := ReadPage(context.Background(), wholeFake{fake}, SourceContext{}, nil, ReadInput{Columns: "id", Range: fullWindow()}, 10)
	require.NoError(t, err)
	require.Len(t, page.Warnings, 1)
	assert.Equal(t, WarningStreamsFailed, page.Warnings[0].Code)
	assert.Contains(t, page.Warnings[0].Message, "1 of 4 log streams")
}

func TestReadPage_ProjectsColumns(t *testing.T) {
	fake := &pageFake{rows: rowsWithGroups([]int{1}, "hello")}
	page, _, err := ReadPage(context.Background(), fake, SourceContext{}, nil, ReadInput{Columns: "msg|upper as m", Range: fullWindow()}, 10)
	require.NoError(t, err)
	require.Len(t, page.Columns, 1)
	assert.Equal(t, "m", page.Columns[0].Name)
	assert.Equal(t, []any{"HELLO"}, page.Rows[0].Values)

	_, fe, err := ReadPage(context.Background(), fake, SourceContext{}, nil, ReadInput{Columns: "nope", Range: fullWindow()}, 10)
	require.NoError(t, err)
	assert.Contains(t, fe["columns"], "nope")
}

func TestValueSizeCoversTypedContainers(t *testing.T) {
	assert.Greater(t, ValueSize(map[string]string{"key": strings.Repeat("v", 100)}), 100)
	assert.Greater(t, ValueSize([]string{strings.Repeat("v", 100)}), 100)
	assert.Greater(t, ValueSize(json.Number("12345678901234567890")), 20)
}

func TestReadPage_AFullPageAtTheWindowStartIsTheEnd(t *testing.T) {
	window := TimeRange{From: pageBase, To: pageBase.Add(time.Second)}
	fake := &pageFake{rows: []Row{{Time: pageBase, Values: []any{"a", "m"}}}}
	page, _, err := ReadPage(context.Background(), fake, SourceContext{}, nil, ReadInput{Columns: "id", Range: window}, 1)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 1)
	assert.Nil(t, page.Next, "nothing is left before the window's start, so there is no continuation to refuse later")

	whole := wholeFake{&pageFake{rows: []Row{{Time: pageBase, Values: []any{"a", "m"}}, {Time: pageBase, Values: []any{"b", "m"}}}}}
	page, _, err = ReadPage(context.Background(), whole, SourceContext{}, nil, ReadInput{Columns: "id", Range: window}, 1)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 2, "the group at the start stays whole")
	assert.Nil(t, page.Next)
}

func TestReadPage_ByteCeilingAtTheWindowStartIsTheEnd(t *testing.T) {
	mb := strings.Repeat("x", 1_000_000)
	fake := &pageFake{rows: rowsWithGroups([]int{4}, mb)}
	in := ReadInput{Columns: "msg", Range: TimeRange{From: pageBase, To: pageBase.Add(time.Second)}}

	page, _, err := ReadPage(context.Background(), fake, SourceContext{}, nil, in, 10)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 3, "the oversized group at the start is cut by bytes")
	require.Len(t, page.Warnings, 1)
	assert.Equal(t, WarningTimeGroupTruncated, page.Warnings[0].Code, "and says so")
	assert.Nil(t, page.Next, "nothing is left before the start, so no continuation to refuse later")
}

func TestValidUTF8Len_IsTheLengthAfterReplacement(t *testing.T) {
	for _, s := range []string{"", "plain", "ok\xffok", "\xff\xfe\xfd", "a\xffb\xffc", "é\xff", string([]byte{0xe2, 0x82})} {
		assert.Equal(t, len(strings.ToValidUTF8(s, "�")), ValidUTF8Len(s), "%q", s)
	}
}

func TestReadPage_InvalidUTF8CountsAsItIsSent(t *testing.T) {
	half := strings.Repeat("a\xff", 600_000)
	fake := &pageFake{rows: []Row{{Time: pageBase, Values: []any{"a", half}}, {Time: pageBase.Add(-time.Millisecond), Values: []any{"b", half}}}}
	page, _, err := ReadPage(context.Background(), fake, SourceContext{}, nil, ReadInput{Columns: "msg", Range: fullWindow()}, 10)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 1, "1.2 MB of bytes is 2.4 MB once each 0xff becomes U+FFFD: two fit the budget by their bytes, not as sent")
	require.NotNil(t, page.Next)
}

func TestReadPage_ColumnNamesComeOutOfThePageBudget(t *testing.T) {
	body := strings.Repeat("x", 1_745_976)
	rows := []Row{{Time: pageBase, Values: []any{"a", body}}, {Time: pageBase.Add(-time.Millisecond), Values: []any{"b", body}}}

	page, _, err := ReadPage(context.Background(), &pageFake{rows: rows}, SourceContext{}, nil, ReadInput{Columns: "msg", Range: fullWindow()}, 10)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 2, "both rows fit beside a short column name")

	alias := strings.Repeat("n", 15_000)
	page, _, err = ReadPage(context.Background(), &pageFake{rows: rows}, SourceContext{}, nil, ReadInput{Columns: "msg as " + alias, Range: fullWindow()}, 10)
	require.NoError(t, err)
	assert.Len(t, page.Rows, 1, "a long output name is sent with the page, so it takes room from the rows")
	require.NotNil(t, page.Next)
}

func TestReadPage_ColumnsExpressionIsCapped(t *testing.T) {
	fake := &pageFake{rows: []Row{{Time: pageBase, Values: []any{"a", "b"}}}}
	_, fe, err := ReadPage(context.Background(), fake, SourceContext{}, nil, ReadInput{Columns: "msg as " + strings.Repeat("n", MaxColumnsBytes), Range: fullWindow()}, 10)
	require.NoError(t, err)
	assert.Contains(t, fe["columns"], "at most 16384 bytes")
	assert.Empty(t, fake.reads, "refused before the data source is asked")
}
