package clickhouse

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

// A source column name reaches the generated SQL as an identifier, and a
// backtick in one would otherwise close the quoting and let the rest of the
// name be read as SQL. Every site that interpolates a name has to double the
// backticks, the way the starrocks adapter already does.
//
// Doubling is a no-op for every name without a backtick, so these are not
// asserting a behaviour change for ordinary sources -- only that a hostile
// name stays one identifier.
const evilColumn = "ts`, (SELECT 1) AS pwned, `ts"

// The injected text appearing in the SQL is not the failure -- inside a
// quoted identifier it is inert. What matters is that no backtick escapes the
// quoting, so the check strips the doubled ones and counts what is left:
// exactly two delimiters per identifier, and never an odd number.
func assertIdentifiersClosed(t *testing.T, where, sql string, identifiers int) {
	t.Helper()
	bare := strings.ReplaceAll(sql, "``", "")
	got := strings.Count(bare, "`")
	if got != identifiers*2 {
		t.Fatalf("%s: %d unescaped backticks, want %d (an identifier is not closed, "+
			"so the rest of the name is being read as SQL): %q",
			where, got, identifiers*2, sql)
	}
}

func TestTimeColumnExpr_EscapesBackticks(t *testing.T) {
	for _, typ := range []string{"DateTime", "DateTime64(3)", "UInt64", "String"} {
		got := timeColumnExpr(evilColumn, typ)
		assertIdentifiersClosed(t, "timeColumnExpr("+typ+")", got, 1)
		if !strings.Contains(got, "ts``,") {
			t.Fatalf("timeColumnExpr(%s): backtick not doubled: %q", typ, got)
		}
	}
}

func TestBuildTimeClause_EscapesBothColumns(t *testing.T) {
	got := buildTimeClause(evilColumn, evilColumn, datasources.TimeRange{From: time.Unix(0, 1), To: time.Unix(0, 2)})
	assertIdentifiersClosed(t, "buildTimeClause", got, 3)

	// The date column used to be interpolated bare -- not even wrapped in
	// backticks -- so it needs the quoting as much as the escaping.
	if strings.Count(got, "``") < 2 {
		t.Fatalf("buildTimeClause: expected both columns escaped, got %q", got)
	}
	if strings.HasPrefix(got, evilColumn) {
		t.Fatalf("buildTimeClause: date column is not quoted: %q", got)
	}
}

func TestBuildTimeClause_LeavesOrdinaryNamesAlone(t *testing.T) {
	got := buildTimeClause("Timestamp", "EventDate", datasources.TimeRange{
		From: time.Date(2026, 11, 25, 10, 0, 0, 123456789, time.UTC),
		To:   time.Date(2026, 11, 25, 11, 0, 0, 1, time.UTC),
	})
	want := "`EventDate` BETWEEN toDate(fromUnixTimestamp64Nano(1795600800123456789)) and " +
		"toDate(fromUnixTimestamp64Nano(1795604400000000001)) AND " +
		"`Timestamp` >= fromUnixTimestamp64Nano(1795600800123456789) AND " +
		"`Timestamp` < fromUnixTimestamp64Nano(1795604400000000001)"
	if got != want {
		t.Fatalf("buildTimeClause changed for an ordinary source:\n got %q\nwant %q", got, want)
	}
}

func TestFromDBTable_EscapesBackticks(t *testing.T) {
	got := fromDBTable("db`x", "t`y")
	if got != "`db``x`.`t``y`" {
		t.Fatalf("fromDBTable: %q", got)
	}
}

func TestQuoteIdent_IsIdentityForOrdinaryNames(t *testing.T) {
	for _, name := range []string{
		"Timestamp", "service.name", "Resource_Attributes", "a-b", "Body",
	} {
		if got := quoteIdent(name); got != name {
			t.Fatalf("quoteIdent(%q) = %q, want it unchanged", name, got)
		}
	}
}

func TestNewestFirst_DateColumnGoesBeforeTime(t *testing.T) {
	for _, tc := range []struct{ time, date, want string }{
		{"Timestamp", "EventDate", "`EventDate` DESC, `Timestamp` DESC"},
		{"Timestamp", "", "`Timestamp` DESC"},
		{"EventDate", "EventDate", "`EventDate` DESC"},
	} {
		if got := newestFirst(tc.time, tc.date); got != tc.want {
			t.Fatalf("newestFirst(%q, %q) = %q, want %q", tc.time, tc.date, got, tc.want)
		}
	}
	assertIdentifiersClosed(t, "newestFirst", newestFirst(evilColumn, evilColumn+"x"), 2)
}

func TestRowOrder_TheSourceCanSetItsOwn(t *testing.T) {
	src := datasources.SourceContext{TimeColumn: "ts", DateColumn: "day", Data: json.RawMessage(`{"database":"d","table":"t"}`)}
	if got := rowOrder(src); got != "`day` DESC, `ts` DESC" {
		t.Fatalf("without a setting: %q", got)
	}
	src.Data = json.RawMessage(`{"database":"d","table":"t","order_by":"toStartOfHour(ts) DESC, ts DESC"}`)
	if got := rowOrder(src); got != "toStartOfHour(ts) DESC, ts DESC" {
		t.Fatalf("with a setting: %q", got)
	}
}
