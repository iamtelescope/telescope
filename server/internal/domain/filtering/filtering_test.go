package filtering

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/listing"
)

var sources = NewSet(
	Field{Name: "name", Column: "s.name", Type: "text"},
	Field{Name: "kind", Column: "s.kind", Type: "text", Values: map[string]string{
		"SOURCE_KIND_CLICKHOUSE": "clickhouse",
		"SOURCE_KIND_DOCKER":     "docker",
	}},
	Field{Name: "port", Column: "c.port", Type: "bigint"},
	Field{Name: "create_time", Column: "s.created_at", Type: "timestamptz"},
	Field{Name: "secret", Column: "s.secret", Type: "text"},
	Field{Name: "data", Column: "s.data", Type: "jsonb"},
	Field{Name: "note", Column: "s.note", Type: "text", Nullable: true},
)

func invalid(t *testing.T, err error, field, contains string) {
	t.Helper()
	var inv *listing.InvalidError
	require.True(t, errors.As(err, &inv), "want a listing.InvalidError, got %v", err)
	assert.Equal(t, field, inv.Field)
	assert.Contains(t, inv.Message, contains)
}

func TestWhere_UsesTheColumnsNotTheNames(t *testing.T) {
	where, err := sources.Where(`name = "prod" and port > 9000`)
	require.NoError(t, err)
	assert.Contains(t, where, "s.name")
	assert.Contains(t, where, "c.port")
	assert.NotContains(t, where, `"name"`)

	where, err = sources.Where(`data.table = "logs"`)
	require.NoError(t, err)
	assert.Contains(t, where, "s.data")

	where, err = sources.Where(`note = ""`)
	require.NoError(t, err)
	assert.Contains(t, where, "coalesce(s.note, '')", "proto3 shows a NULL as empty, so empty finds it")

	where, err = sources.Where("   ")
	require.NoError(t, err)
	assert.Empty(t, where)
}

func TestWhere_TranslatesEnumValues(t *testing.T) {
	where, err := sources.Where(`kind = "SOURCE_KIND_CLICKHOUSE"`)
	require.NoError(t, err)
	assert.Contains(t, where, "'clickhouse'")
	assert.NotContains(t, where, "SOURCE_KIND")

	where, err = sources.Where(`kind in ["SOURCE_KIND_CLICKHOUSE", "SOURCE_KIND_DOCKER"] or kind != "SOURCE_KIND_DOCKER"`)
	require.NoError(t, err)
	assert.Contains(t, where, "'clickhouse'")
	assert.Contains(t, where, "'docker'")
	assert.NotContains(t, where, "SOURCE_KIND")

	_, err = sources.Where(`kind = "clickhouse"`)
	invalid(t, err, "filter", `kind: unknown value "clickhouse"; allowed: SOURCE_KIND_CLICKHOUSE, SOURCE_KIND_DOCKER`)
	_, err = sources.Where(`kind ~ "CLICK"`)
	invalid(t, err, "filter", "only =, !=, in and not in")
}

func TestWhere_RefusesWhatItDoesNotKnow(t *testing.T) {
	_, err := sources.Where(`owner = "alice"`)
	invalid(t, err, "filter", `unknown field "owner"; known: name, kind, port, create_time, secret, data, note`)

	_, err = sources.Where(`secret = "x"`, "secret")
	invalid(t, err, "filter", `unknown field "secret"`)
	var inv *listing.InvalidError
	errors.As(err, &inv)
	assert.NotContains(t, inv.Message, "secret;", "a hidden field is not listed either")
	assert.NotContains(t, inv.Message, ", secret")

	_, err = sources.Where(`name = "a" or not (port > 1 and secret ~ "x")`, "secret")
	invalid(t, err, "filter", `unknown field "secret"`)

	_, err = sources.Where(`name = `)
	invalid(t, err, "filter", "parse error at")

	_, err = sources.Where(strings.Repeat("a", MaxLength+1))
	invalid(t, err, "filter", "longer than 2048")
}

func TestOrderBy(t *testing.T) {
	order, ok, err := sources.OrderBy("create_time desc")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, Order{Column: "s.created_at", Desc: true}, order)

	order, ok, err = sources.OrderBy(" kind ")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, Order{Column: "s.kind"}, order)

	_, ok, err = sources.OrderBy("")
	require.NoError(t, err)
	assert.False(t, ok)

	_, _, err = sources.OrderBy("data")
	invalid(t, err, "order_by", "cannot order by data")
	_, _, err = sources.OrderBy("secret", "secret")
	invalid(t, err, "order_by", `unknown field "secret"`)
	_, _, err = sources.OrderBy("name, kind")
	invalid(t, err, "order_by", "only one field")
	_, _, err = sources.OrderBy("name up")
	invalid(t, err, "order_by", "optionally followed")
}

func TestNewSet_RefusesABadDefinition(t *testing.T) {
	assert.Panics(t, func() { NewSet(Field{Name: "a", Type: "text"}, Field{Name: "a", Type: "text"}) })
	assert.Panics(t, func() { NewSet(Field{Name: "a", Type: "geometry"}) })
	assert.Panics(t, func() { NewSet(Field{Name: "a", Type: "bigint", Values: map[string]string{"A": "a"}}) })
}

var bindings = NewSet(
	Field{Name: "role", Column: "b.role", Type: "text"},
	Field{Name: "subject.kind", Column: "coalesce(u.kind, 'group')", Type: "text", Values: Enum("SUBJECT_KIND_", "user", "group")},
	Field{Name: "subject.name", Column: "coalesce(u.username, g.slug)", Type: "text"},
	Field{Name: "resource.name", Column: "r.slug", Type: "text"},
)

func TestWhere_NestedFields(t *testing.T) {
	where, err := bindings.Where(`subject.kind = "SUBJECT_KIND_GROUP" and subject.name ~ "^ops" and role = "owner"`)
	require.NoError(t, err)
	assert.Contains(t, where, "coalesce(u.kind, 'group') = 'group'")
	assert.Contains(t, where, "coalesce(u.username, g.slug) ~ '^ops'")
	assert.Contains(t, where, "b.role = 'owner'")

	where, err = bindings.Where(`subject.kind in ["SUBJECT_KIND_USER"] and resource.name|lower = "nginx"`)
	require.NoError(t, err)
	assert.Contains(t, where, "'user'")
	assert.Contains(t, where, "LOWER(r.slug)")

	_, err = bindings.Where(`subject.kind = "user"`)
	invalid(t, err, "filter", "allowed: SUBJECT_KIND_GROUP, SUBJECT_KIND_USER")
	_, err = bindings.Where(`subject.foo = "x"`)
	invalid(t, err, "filter", `unknown field "subject.foo"; known: role, subject.kind, subject.name, resource.name`)
	_, err = bindings.Where(`subject = "x"`)
	invalid(t, err, "filter", `unknown field "subject"`)
	_, err = bindings.Where(`subject.name = "x"`, "subject.name")
	invalid(t, err, "filter", `unknown field "subject.name"`)

	order, ok, err := bindings.OrderBy("subject.name desc")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, Order{Column: "coalesce(u.username, g.slug)", Desc: true}, order)

	assert.Panics(t, func() { NewSet(Field{Name: "a", Type: "jsonb"}, Field{Name: "a.b", Type: "text"}) })
}

var roles = NewSet(
	Field{Name: "kind", Type: "text", Values: Same("RESOURCE_KIND_SOURCE", "RESOURCE_KIND_CONNECTION")},
	Field{Name: "name", Type: "text"},
	Field{Name: "permissions", Type: "text[]"},
)

func TestKeep_FiltersAndSortsInMemory(t *testing.T) {
	records := []map[string]any{
		{"kind": "RESOURCE_KIND_SOURCE", "name": "viewer", "permissions": []any{"read"}},
		{"kind": "RESOURCE_KIND_CONNECTION", "name": "owner", "permissions": []any{"read", "edit"}},
		{"kind": "RESOURCE_KIND_SOURCE", "name": "editor", "permissions": []any{"read", "edit"}},
	}
	keep, err := roles.Keep(`kind = "RESOURCE_KIND_SOURCE"`, "", records)
	require.NoError(t, err)
	assert.Equal(t, []int{0, 2}, keep)

	keep, err = roles.Keep(`permissions has "edit"`, "name", records)
	require.NoError(t, err)
	assert.Equal(t, []int{2, 1}, keep)

	keep, err = roles.Keep("", "name desc", records)
	require.NoError(t, err)
	assert.Equal(t, []int{0, 1, 2}, keep)

	_, err = roles.Keep(`kind = "source"`, "", records)
	invalid(t, err, "filter", "allowed: RESOURCE_KIND_CONNECTION, RESOURCE_KIND_SOURCE")
	_, err = roles.Keep(`description = "x"`, "", records)
	invalid(t, err, "filter", `unknown field "description"`)
	_, _, err = roles.OrderBy("permissions")
	invalid(t, err, "order_by", "cannot order by permissions")
}
