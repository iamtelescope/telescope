package sources

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func starrocksInput(timeColType, timeCol, dateCol string) Input {
	sev := ""
	return Input{
		Kind:           "starrocks",
		Slug:           "s1",
		Name:           "S",
		TimeColumn:     timeCol,
		DateColumn:     dateCol,
		SeverityColumn: &sev,
		Columns: []Column{
			{Name: "ts", Type: timeColType},
			{Name: "d", Type: "date"},
			{Name: "body", Type: "string"},
			{Name: "tricky", Type: "notdatetime"},
		},
		Connection:           "sr",
		Data:                 &StarrocksData{Catalog: "c", Database: "d", Table: "t"},
		DefaultChosenColumns: []string{"body"},
	}
}

func TestValidateCreate_Starrocks_TimeColumnType(t *testing.T) {
	_, errs := ValidateCreate("starrocks", starrocksInput("varchar", "ts", ""))
	assert.Equal(t, "Column should have a valid time-related type", errs["time_column"],
		"a non-time StarRocks column type must be rejected")

	for _, ok := range []string{"datetime", "bigint", "timestamp", "int64", "uint64"} {
		_, errs := ValidateCreate("starrocks", starrocksInput(ok, "ts", ""))
		assert.NotContains(t, errs, "time_column", "StarRocks %s must be a valid time type", ok)
	}

	_, errs = ValidateCreate("starrocks", starrocksInput("notdatetime", "ts", ""))
	assert.Equal(t, "Column should have a valid time-related type", errs["time_column"],
		"substring match must not accept a bogus type")
}

func TestValidateCreate_Starrocks_DateColumnType(t *testing.T) {
	_, errs := ValidateCreate("starrocks", starrocksInput("datetime", "ts", "body"))
	assert.Equal(t, "Column should have a valid date-related type", errs["date_column"],
		"a non-date StarRocks date_column must be rejected under date_column")
	assert.NotContains(t, errs, "time_column", "a date_column type error must not leak onto time_column")

	_, errs = ValidateCreate("starrocks", starrocksInput("datetime", "ts", "d"))
	assert.NotContains(t, errs, "date_column", "a DATE-typed date_column must be accepted")

	_, errs = ValidateCreate("starrocks", starrocksInput("datetime", "ts", "tricky"))
	assert.Equal(t, "Column should have a valid date-related type", errs["date_column"],
		"substring match must not accept a bogus date type")
}

func TestValidateCreate_Starrocks_DateColumnMustExist(t *testing.T) {
	_, errs := ValidateCreate("starrocks", starrocksInput("datetime", "ts", "nope"))
	assert.Equal(t, "column nope was not found in columns list", errs["date_column"],
		"a date_column that does not exist in columns must be rejected")
}

func TestValidateCreate_ColumnsRequiredAndUnique(t *testing.T) {
	in := starrocksInput("datetime", "ts", "")
	in.Columns = nil
	_, errs := ValidateCreate("starrocks", in)
	assert.Equal(t, "columns is required", errs["columns"])

	in.Columns = []Column{}
	_, errs = ValidateCreate("starrocks", in)
	assert.Equal(t, "columns must define at least one column", errs["columns"])

	in.Columns = []Column{{Name: "ts", Type: "datetime"}, {Name: "ts", Type: "string"}}
	_, errs = ValidateCreate("starrocks", in)
	assert.Equal(t, `column "ts" is defined more than once`, errs["columns"],
		"a list can repeat a name that an object never could, and storage would keep only one")

	in.Columns = []Column{{Name: "ts"}}
	_, errs = ValidateCreate("starrocks", in)
	assert.Equal(t, `column "ts": type is required`, errs["columns"])
}

func TestValidateCreate_ConnectionRequired(t *testing.T) {
	in := starrocksInput("datetime", "ts", "")
	in.Connection = ""
	_, errs := ValidateCreate("starrocks", in)
	assert.Equal(t, "connection is required", errs["connection"])
}

func TestValidateCreate_DefaultChosenColumns(t *testing.T) {
	in := starrocksInput("datetime", "ts", "")
	in.DefaultChosenColumns = nil
	_, errs := ValidateCreate("starrocks", in)
	assert.Equal(t, "default_chosen_columns is required", errs["default_chosen_columns"])

	in.DefaultChosenColumns = []string{" ", ""}
	_, errs = ValidateCreate("starrocks", in)
	assert.Equal(t, "This field may not be blank", errs["default_chosen_columns"])

	in.DefaultChosenColumns = []string{" body ", "nope"}
	_, errs = ValidateCreate("starrocks", in)
	assert.Equal(t, "column nope was not found in columns list", errs["default_chosen_columns"],
		"names are trimmed before they are looked up")
}

func TestValidateCreate_Data(t *testing.T) {
	in := starrocksInput("datetime", "ts", "")
	in.Data = nil
	_, errs := ValidateCreate("starrocks", in)
	assert.Equal(t, "data is required", errs["data"])

	in.Data = &StarrocksData{Database: "d", Table: "t"}
	_, errs = ValidateCreate("starrocks", in)
	assert.Equal(t, "data.catalog is required", errs["data"])

	in.Data = &ClickhouseData{Database: "d", Table: "t"}
	_, errs = ValidateCreate("starrocks", in)
	assert.Equal(t, "data is a clickhouse configuration, not starrocks", errs["data"])

	assert.Empty(t, validateData("docker", nil), "a docker source needs no data")
	assert.Equal(t, "data.max_streams must be a positive number", validateData("kubernetes", &KubernetesData{MaxStreams: -1}))
	assert.Equal(t, "data.max_streams must not exceed 100000", validateData("kubernetes", &KubernetesData{MaxStreams: 100001}))
}

func TestValidateSeverityRules(t *testing.T) {
	assert.Empty(t, validateSeverityRules("docker", nil))
	assert.Contains(t, validateSeverityRules("clickhouse", &SeverityRules{}), "only supported for docker and kubernetes")

	cases := map[string]SeverityExtractRule{
		"Rule 0: type must be 'json' or 'regex'":       {Type: "xml"},
		"Rule 0: Regex rule must have 'pattern' field": {Type: "regex"},
		"Rule 0: JSON rule must have 'path' field":     {Type: "json"},
		"Rule 0: JSON 'path' must not be empty":        {Type: "json", Path: []string{}},
	}
	for want, rule := range cases {
		assert.Equal(t, want, validateSeverityRules("docker", &SeverityRules{Extract: []SeverityExtractRule{rule}}))
	}
	assert.Contains(t, validateSeverityRules("docker", &SeverityRules{Extract: []SeverityExtractRule{{Type: "regex", Pattern: "("}}}),
		"Invalid regex pattern")
	assert.Empty(t, validateSeverityRules("kubernetes", &SeverityRules{
		Extract: []SeverityExtractRule{{Type: "json", Path: []string{"level"}}, {Type: "regex", Pattern: `level=(\w+)`, Group: 1}},
		Remap:   []SeverityRemapRule{{Pattern: "warning", Value: "WARN"}},
	}))
}

func TestNormalizeSeverityRules_ListsAreNeverNull(t *testing.T) {
	r := normalizeSeverityRules(&SeverityRules{Extract: []SeverityExtractRule{{Type: "json", Path: []string{"l"}}}})
	assert.NotNil(t, r.Remap, "readers count on both lists being present")
	assert.Nil(t, normalizeSeverityRules(nil))
}

func TestValidateData_TimeoutComesFromLimits(t *testing.T) {
	assert.Equal(t, "", validateData("clickhouse", &ClickhouseData{Database: "d", Table: "t", Settings: "max_threads=4"}))
	assert.Equal(t, "", validateData("clickhouse", &ClickhouseData{Database: "d", Table: "t", Settings: "max_execution_time_leaf=4"}))
	assert.Contains(t, validateData("clickhouse", &ClickhouseData{Database: "d", Table: "t", Settings: "max_threads=4, MAX_EXECUTION_TIME = 10"}), "max_execution_time")
	assert.Equal(t, "", validateData("starrocks", &StarrocksData{Catalog: "c", Database: "d", Table: "t", Settings: "pipeline_dop=4"}))
	assert.Contains(t, validateData("starrocks", &StarrocksData{Catalog: "c", Database: "d", Table: "t", Settings: "query_timeout=30"}), "query_timeout")
	assert.Contains(t, validateData("starrocks", &StarrocksData{Catalog: "c", Database: "d", Table: "t", GraphWindowSeconds: 59}), "graph_window_seconds")
	assert.Contains(t, validateData("starrocks", &StarrocksData{Catalog: "c", Database: "d", Table: "t", GraphParallelQueries: 17}), "graph_parallel_queries")
}

func TestValidateCreate_ColumnDescription(t *testing.T) {
	in := starrocksInput("datetime", "ts", "")
	in.Columns[2].Description = "  The log line\nas written  "
	out, errs := ValidateCreate("starrocks", in)
	require.Empty(t, errs)
	for _, c := range out.Columns {
		if c.Name == "body" {
			assert.Equal(t, "The log line\nas written", c.Description, "trimmed, the new line kept")
		}
	}
	assert.Equal(t, "  The log line\nas written  ", in.Columns[2].Description, "the caller's columns are not changed")

	in.Columns[2].Description = strings.Repeat("я", MaxColumnDescription)
	_, errs = ValidateCreate("starrocks", in)
	assert.Empty(t, errs, "the limit counts characters, not bytes")

	in.Columns[2].Description += "!"
	_, errs = ValidateCreate("starrocks", in)
	assert.Equal(t, `column "body": description is longer than 1024 characters`, errs["columns"])
}

func TestValidateData_GraphWindow(t *testing.T) {
	for seconds, ok := range map[int]bool{0: true, 60: true, 3600: true, 59: false, -1: false, 366*24*3600 + 1: false} {
		msg := validateData("clickhouse", &ClickhouseData{Database: "d", Table: "t", GraphWindowSeconds: seconds})
		assert.Equal(t, ok, msg == "", "%d seconds: %s", seconds, msg)
	}
}

func TestValidateData_GraphParallelQueries(t *testing.T) {
	for n, ok := range map[int]bool{0: true, 1: true, 16: true, 17: false, -1: false} {
		msg := validateData("clickhouse", &ClickhouseData{Database: "d", Table: "t", GraphParallelQueries: n})
		assert.Equal(t, ok, msg == "", "%d queries: %s", n, msg)
	}
}
