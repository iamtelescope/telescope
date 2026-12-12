// Package fixtures carries the golden log dump the suite loads into ClickHouse.
//
// Embedded rather than read from disk: tasks are plain binaries that axon runs
// from wherever it happens to be, and a relative path would make the suite
// depend on that. The whole thing is about a megabyte.
//
// gzip rather than zstd, which is what it was dumped as: `compress/gzip` is in
// the standard library, and ClickHouse's HTTP interface decompresses it
// server-side, so the rows never have to be expanded in Go at all. A fixture is
// not worth a dependency.
package fixtures

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// OtelLogsGzip is six hours of synthetic OTel logs, one JSON object per line,
// ordered by Timestamp.
//
// JSONEachRow rather than Native: Native is positional and tied to the server
// version that wrote it, while this has to keep loading across ClickHouse
// upgrades. JSON matches columns by name, so a reordered column still loads and
// a new one takes its DEFAULT.
//
//go:embed otel_logs.jsonl.gz
var OtelLogsGzip []byte

// OtelLogsSchema is the CREATE TABLE the dump was taken under, with its TTL
// removed by hand -- the dump's timestamps are fixed and already in the past, so
// a retention clause would let the first merge empty the table. Retaking the
// schema brings the TTL back; drop it again.
//
//go:embed otel_logs.schema.sql
var OtelLogsSchema string

//go:embed otel_logs.window.json
var otelLogsWindowJSON []byte

// Window is the span the dump covers, taken from the dump itself rather than
// from a second query -- the two drift the moment it is retaken.
type Window struct {
	From   string `json:"from"`
	To     string `json:"to"`
	FromMs int64  `json:"from_ms"`
	ToMs   int64  `json:"to_ms"`
	Rows   int    `json:"rows"`
}

func OtelLogsWindow() (Window, error) {
	var w Window
	if err := json.Unmarshal(otelLogsWindowJSON, &w); err != nil {
		return Window{}, fmt.Errorf("parse otel_logs.window.json: %w", err)
	}
	return w, nil
}

// The realm the keycloak_container task imports: one confidential client for
// Telescope, the groups telescope-users and telescope-admins in the claim
// `groups`, and two users. kc-alice is in both groups, kc-bob is in none.
//
// The client's redirect URI names the Telescope container of the suite, and
// telescope_container writes the same client id and secret into the server
// config.
//
//go:embed keycloak-realm.json
var KeycloakRealm []byte
