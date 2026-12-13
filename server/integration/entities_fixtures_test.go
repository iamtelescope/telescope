package integration

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
)

func uniqueToken(t *testing.T, label string) string {
	t.Helper()
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("uniqueToken: %v", err)
	}
	_ = label
	return common.APITokenPrefix + hex.EncodeToString(b[:])
}

type connectionListEntry struct {
	ID          int64    `json:"id"`
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

type connectionDetail struct {
	ID          int64           `json:"id"`
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Data        json.RawMessage `json:"data"`
	Permissions []string        `json:"permissions"`
}

const validClickhouseData = `{
	"host": "ch.example.com",
	"port": 8443,
	"user": "default",
	"ssl": true,
	"verify": true
}`

type sourceListEntry struct {
	ID                   int64           `json:"id"`
	Kind                 string          `json:"kind"`
	Slug                 string          `json:"slug"`
	Name                 string          `json:"name"`
	Description          string          `json:"description"`
	TimeColumn           string          `json:"time_column"`
	DateColumn           string          `json:"date_column"`
	UniqColumn           string          `json:"uniq_column"`
	SeverityColumn       string          `json:"severity_column"`
	SeverityRules        json.RawMessage `json:"severity_rules"`
	Columns              json.RawMessage `json:"columns"`
	DefaultChosenColumns json.RawMessage `json:"default_chosen_columns"`
	SupportRawQuery      bool            `json:"support_raw_query"`
	ExecuteQueryOnOpen   bool            `json:"execute_query_on_open"`
	Connection           *struct {
		Slug string `json:"slug"`
	} `json:"connection"`
	Data        json.RawMessage `json:"data"`
	QueryMode   string          `json:"query_mode"`
	Permissions []string        `json:"permissions"`
}

const validClickhouseSourceData = `{"database":"logs","table":"events"}`
const validClickhouseColumns = `{
	"ts": {"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
	"body": {"display_name":"Body","type":"String","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
	"severity": {"display_name":"Severity","type":"String","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}
}`

func connectionsCount(t *testing.T, s any, connectionID int64) int {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("connectionsCount: unsupported store type %T", s)
	}
	var n int
	err := ss.Pool().QueryRow(context.Background(),
		`SELECT count(*)::int FROM connections WHERE id = $1`, connectionID).Scan(&n)
	require.NoError(t, err)
	return n
}

func hasSourceRoleBinding(t *testing.T, s any, slug string, userID int64, role string) bool {
	t.Helper()
	srcID, ok := getSourceIDBySlug(t, s, slug)
	if !ok {
		return false
	}
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("hasSourceRoleBinding: unsupported store type %T", s)
	}
	var n int
	err := ss.Pool().QueryRow(context.Background(), `
		SELECT count(*)::int FROM source_role_bindings
		WHERE source_id = $1 AND user_id = $2 AND role = $3
	`, srcID, userID, role).Scan(&n)
	require.NoError(t, err)
	return n > 0
}

func getSourceIDBySlug(t *testing.T, s any, slug string) (int64, bool) {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("getSourceIDBySlug: unsupported store type %T", s)
		return 0, false
	}
	var id int64
	err := ss.Pool().QueryRow(context.Background(),
		`SELECT id FROM sources WHERE slug = $1`, slug).Scan(&id)
	if err != nil {
		return 0, false
	}
	return id, true
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
