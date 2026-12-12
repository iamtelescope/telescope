package docker

import (
	"encoding/binary"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestParseLogLine_Happy(t *testing.T) {
	line := "2026-05-17T12:00:00.123456789Z hello world"
	p := parseLogLine(line)
	require.True(t, p.OK)
	assert.Equal(t, "hello world", p.Message)
	assert.Equal(t, 2026, p.Time.Year())
}

func TestParseLogLine_BadTimestamp(t *testing.T) {
	p := parseLogLine("notatimestamp hello world")
	assert.False(t, p.OK, "non-RFC3339 prefix must be skipped")
}

func TestParseLogLine_EmptyLine(t *testing.T) {
	p := parseLogLine("")
	assert.False(t, p.OK)
}

func TestParseLogLine_ANSIStripped(t *testing.T) {
	line := "2026-05-17T12:00:00Z \x1B[31mhello\x1B[0m world"
	p := parseLogLine(line)
	require.True(t, p.OK)
	assert.Equal(t, "hello world", p.Message,
		"ANSI escape sequences must be stripped from message")
}

func TestIterLogLines_RawText(t *testing.T) {
	raw := []byte("line1\nline2\n\nline3\n")
	got := iterLogLines(raw)
	assert.Equal(t, []string{"line1", "line2", "line3"}, got)
}

func TestIterLogLines_MultiplexedHeader(t *testing.T) {
	payload := []byte("framed-line\n")
	frame := make([]byte, 8+len(payload))
	frame[0] = 1
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
	copy(frame[8:], payload)

	got := iterLogLines(frame)
	assert.Equal(t, []string{"framed-line"}, got,
		"8-byte mux header must be stripped from each frame")
}

func TestIterLogFrames_StreamAttribution(t *testing.T) {
	p1 := []byte("out-line\n")
	f1 := make([]byte, 8+len(p1))
	f1[0] = 1
	binary.BigEndian.PutUint32(f1[4:8], uint32(len(p1)))
	copy(f1[8:], p1)

	p2 := []byte("err-line\n")
	f2 := make([]byte, 8+len(p2))
	f2[0] = 2
	binary.BigEndian.PutUint32(f2[4:8], uint32(len(p2)))
	copy(f2[8:], p2)

	frames := iterLogFrames(append(f1, f2...))
	require.Len(t, frames, 2)
	assert.Equal(t, "stdout", frames[0].stream)
	assert.Equal(t, "out-line", frames[0].line)
	assert.Equal(t, "stderr", frames[1].stream)
	assert.Equal(t, "err-line", frames[1].line)
}

func TestStatusSort(t *testing.T) {
	in := []containerEntry{
		{Name: "z-exited", Status: "exited"},
		{Name: "a-running", Status: "running"},
		{Name: "b-paused", Status: "paused"},
		{Name: "c-unknown", Status: "frobnicating"},
	}
	sort.SliceStable(in, func(i, j int) bool {
		return containerSortKey(in[i].Status) > containerSortKey(in[j].Status)
	})
	got := []string{in[0].Name, in[1].Name, in[2].Name, in[3].Name}

	assert.Equal(t, []string{"c-unknown", "z-exited", "b-paused", "a-running"}, got)
}

func TestSchemaShape(t *testing.T) {
	assert.Len(t, dockerSchema, 9, "schema must have 9 fixed columns")
	wantNames := []string{
		"time", "severity", "container_id", "container_name",
		"container_short_id", "body", "status", "stream", "labels",
	}
	gotNames := make([]string, 0, len(dockerSchema))
	for _, c := range dockerSchema {
		gotNames = append(gotNames, c.Name)
	}
	assert.ElementsMatch(t, wantNames, gotNames)

	for _, c := range dockerSchema {
		if c.Name == "time" {
			assert.False(t, c.Autocomplete)
			assert.False(t, c.GroupBy)
		}
	}
}

func TestPrimaryName_StripsSlash(t *testing.T) {
	assert.Equal(t, "alpine", primaryName([]string{"/alpine"}))
	assert.Equal(t, "alpine", primaryName([]string{"alpine"}))
	assert.Equal(t, "", primaryName(nil))
}

func TestMatchesNameFilter(t *testing.T) {
	assert.True(t, matchesNameFilter([]string{"/a"}, nil))

	assert.True(t, matchesNameFilter([]string{"/foo"}, []string{"foo"}))

	assert.False(t, matchesNameFilter([]string{"/foo"}, []string{"bar"}))
}

func TestFlyQLEvaluation_OnInMemoryRow(t *testing.T) {
	row := dockerRow{
		data: map[string]any{
			"container_name": "web",
			"body":           "hello",
			"severity":       "ERROR",
		},
	}
	cases := []struct {
		name  string
		query string
		want  bool
	}{
		{"name match", `container_name=web`, true},
		{"name nonmatch", `container_name=db`, false},
		{"severity match", `severity=ERROR`, true},
		{"body match", `body~hello`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := flyql.Parse(tc.query)
			require.NoError(t, err)
			eval := flymatcher.NewEvaluator()
			got, err := eval.Evaluate(res.Root, flymatcher.NewRecord(row.data))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got, "query=%q", tc.query)
		})
	}
}

func TestParseColumns_Segmented(t *testing.T) {
	cols, fieldErrs, err := parseColumns("container_name, body.msg")
	require.NoError(t, err)
	require.Nil(t, fieldErrs)
	require.Len(t, cols, 2)

	assert.Equal(t, "container_name", cols[0].RootName)
	assert.False(t, cols[0].IsSegmented)

	assert.Equal(t, "body.msg", cols[1].Name)
	assert.Equal(t, "body", cols[1].RootName)
	assert.True(t, cols[1].IsSegmented)
	assert.Equal(t, []string{"body", "msg"}, cols[1].Segments)
	assert.Equal(t, "json", cols[1].Type)
}

func TestParseColumns_Empty(t *testing.T) {
	cols, fieldErrs, err := parseColumns("  ")
	require.NoError(t, err)
	require.Nil(t, fieldErrs)
	assert.NotNil(t, cols)
	assert.Empty(t, cols)
}

func TestParseColumns_SyntaxErrorIsAFieldError(t *testing.T) {
	_, fieldErrs, err := parseColumns("body|")
	require.NoError(t, err)
	require.NotNil(t, fieldErrs)
	assert.Contains(t, fieldErrs, "columns")
}

func TestRowBody_JSONLineBecomesAnObject(t *testing.T) {
	line := `{"level":"INFO","msg":"http request"}`
	body := datasources.ParseJSONStringValue(line)

	obj, ok := body.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "http request", obj["msg"])

	assert.Equal(t, "plain line", datasources.ParseJSONStringValue("plain line"))
}

func TestParseColumns_UnknownRootIsAFieldError(t *testing.T) {
	_, fieldErrs, err := parseColumns("container_name, nosuchcolumn")
	require.NoError(t, err)
	require.NotNil(t, fieldErrs, "an undeclared column used to be accepted and render as a silently empty column")
	assert.Contains(t, fieldErrs["columns"], "nosuchcolumn")
}

func TestParseColumns_UnknownRootOfSegmentedPathIsAFieldError(t *testing.T) {
	_, fieldErrs, err := parseColumns("nosuchcolumn.field")
	require.NoError(t, err)
	require.NotNil(t, fieldErrs)
	assert.Contains(t, fieldErrs["columns"], "nosuchcolumn")
}

func TestParseColumns_UnknownChildOfKnownRootIsAccepted(t *testing.T) {
	cols, fieldErrs, err := parseColumns("body.whatever.nested, labels.app")
	require.NoError(t, err)
	require.Nil(t, fieldErrs)
	require.Len(t, cols, 2)
}

// A container whose log could not be read used to be skipped in silence, so a
// query where every read failed came back successful and empty -- the same
// answer as a window with nothing in it.
func TestStreamFailures_TellsPartialApartFromTotal(t *testing.T) {
	var none streamFailures
	none.attempted = 3
	assert.False(t, none.allFailed())
	assert.Empty(t, none.message(), "a clean read must say nothing")

	partial := streamFailures{attempted: 3}
	partial.record("api", errors.New("connection reset"))
	assert.False(t, partial.allFailed(),
		"one bad stream out of three is a partial result, not a failed query")
	assert.Contains(t, partial.message(), "1 of 3")
	assert.Contains(t, partial.message(), "incomplete")
	assert.Contains(t, partial.message(), "connection reset",
		"the message has to carry something the user can act on")

	total := streamFailures{attempted: 2}
	total.record("api", errors.New("connection reset"))
	total.record("worker", errors.New("connection reset"))
	assert.True(t, total.allFailed(),
		"every stream failing is a failed query, not an empty one")

	var nothingMatched streamFailures
	assert.False(t, nothingMatched.allFailed(),
		"no containers matched is not the same as every read failing")
}

func TestSortAndLimit_RowsOfOneMillisecondAreNewestFirstToo(t *testing.T) {
	base := time.Date(2026, 12, 8, 14, 50, 14, 0, time.UTC)
	at := func(nanos int) dockerRow { return dockerRow{t: base.Add(time.Duration(nanos))} }
	rows := sortAndLimit([]dockerRow{at(56073025), at(56091995), at(51117173), at(56377648), at(56097375)}, 0)
	for i := 1; i < len(rows); i++ {
		assert.True(t, rows[i-1].t.After(rows[i].t), "row %d is not newer than row %d", i-1, i)
	}
	assert.Equal(t, base.Add(56377648), sortAndLimit(rows, 1)[0].t, "the limit keeps the newest row")
}

func TestContainerNameFilter_TakesAListAndNamesInOneString(t *testing.T) {
	assert.Equal(t, []string{"web", "api"}, containerNameFilter(map[string]any{"container": []any{"web", "api"}}))
	assert.Equal(t, []string{"web", "api"}, containerNameFilter(map[string]any{"container": "web, api"}))
	assert.Nil(t, containerNameFilter(map[string]any{"container": ""}))
	assert.Nil(t, containerNameFilter(nil))
}
