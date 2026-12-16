package clickhouse

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func genSelfSignedPEM(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	cert := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	return cert, keyPEM
}

func TestBuildTLSConfig_VerifyFalse(t *testing.T) {
	cfg, err := buildTLSConfig(tlsInput{verify: false})
	require.NoError(t, err)
	assert.True(t, cfg.InsecureSkipVerify,
		"verify=false must produce InsecureSkipVerify=true")
}

func TestBuildTLSConfig_VerifyTrue(t *testing.T) {
	cfg, err := buildTLSConfig(tlsInput{verify: true})
	require.NoError(t, err)
	assert.False(t, cfg.InsecureSkipVerify,
		"verify=true must produce InsecureSkipVerify=false")
}

func TestBuildTLSConfig_ServerHostnameOverride(t *testing.T) {
	cfg, err := buildTLSConfig(tlsInput{verify: true, serverHostName: "ch.internal"})
	require.NoError(t, err)
	assert.Equal(t, "ch.internal", cfg.ServerName,
		"server_hostname must override ServerName")
}

func TestBuildTLSConfig_GoodCACert(t *testing.T) {
	cert, _ := genSelfSignedPEM(t)
	cfg, err := buildTLSConfig(tlsInput{verify: true, caCert: cert})
	require.NoError(t, err)
	require.NotNil(t, cfg.RootCAs,
		"ca_cert must populate RootCAs")
}

func TestBuildTLSConfig_BadCACert(t *testing.T) {
	_, err := buildTLSConfig(tlsInput{verify: true, caCert: "not a pem block at all"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ca_cert",
		"unparseable CA PEM must surface a recognisable error")
}

func TestBuildTLSConfig_ClientCertKeyPair(t *testing.T) {
	cert, key := genSelfSignedPEM(t)
	cfg, err := buildTLSConfig(tlsInput{verify: true, clientCert: cert, clientCertKey: key})
	require.NoError(t, err)
	require.Len(t, cfg.Certificates, 1,
		"client cert + key must populate Certificates")
}

func TestBuildTLSConfig_HalfPair(t *testing.T) {
	cert, _ := genSelfSignedPEM(t)
	for _, tc := range []struct {
		name string
		in   tlsInput
	}{
		{"cert only", tlsInput{verify: true, clientCert: cert}},
		{"key only", tlsInput{verify: true, clientCertKey: cert}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildTLSConfig(tc.in)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "both be set together",
				"half-pair must explain the symmetric-fields rule")
		})
	}
}

func TestBuildTLSConfig_BadClientCert(t *testing.T) {
	_, err := buildTLSConfig(tlsInput{verify: true, clientCert: "bad", clientCertKey: "bad"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "client cert/key")
}

func TestTelescopeColumn_DatetimeDisablesAutocomplete(t *testing.T) {
	col := telescopeColumn("ts", "DateTime64(3)")
	assert.False(t, col.Autocomplete)
	assert.False(t, col.GroupBy)
	assert.False(t, col.Facet)
	assert.True(t, col.Suggest)
}

func TestTelescopeColumn_EnumValues(t *testing.T) {
	col := telescopeColumn("level", "Enum8('debug' = 1, 'info' = 2, 'error' = 3)")
	parts := strings.Split(col.Values, ",")
	assert.ElementsMatch(t, []string{"debug", "info", "error"}, parts)
}

func TestTelescopeColumn_StringDefaults(t *testing.T) {
	col := telescopeColumn("body", "String")
	assert.True(t, col.Autocomplete)
	assert.True(t, col.GroupBy)
	assert.True(t, col.Facet)
	assert.Empty(t, col.Values)
}

func TestQuoteIdent_EscapesBackticks(t *testing.T) {
	cases := map[string]string{
		"":              "",
		"plain":         "plain",
		"foo`bar":       "foo``bar",
		"`leading":      "``leading",
		"trailing`":     "trailing``",
		"`; DROP TABLE": "``; DROP TABLE",
		"with``doubles": "with````doubles",
	}
	for input, want := range cases {
		assert.Equal(t, want, quoteIdent(input), "input=%q", input)
	}
}

func TestGetSchema_Validation(t *testing.T) {
	ds := New()
	cases := []struct {
		name      string
		body      string
		expectKey string
	}{
		{"missing database", `{"table":"events"}`, "database"},
		{"missing table", `{"database":"logs"}`, "table"},
		{"blank database", `{"database":"","table":"events"}`, "database"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, fieldErrs, err := ds.GetSchema(context.Background(),
				json.RawMessage(`{"host":"x","port":8443,"user":"u","ssl":false,"verify":true}`),
				json.RawMessage(tc.body))
			require.NoError(t, err)
			require.NotNil(t, fieldErrs)
			assert.NotEmpty(t, fieldErrs[tc.expectKey],
				"expected per-field error on %q, got map=%v", tc.expectKey, fieldErrs)
		})
	}
}

func TestGetSchema_UnreachableHost(t *testing.T) {
	_, fieldErrs, err := New().GetSchema(context.Background(),
		json.RawMessage(`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`),
		json.RawMessage(`{"database":"d","table":"t"}`))
	require.Error(t, err, "unreachable host must surface as error, not result")
	assert.Nil(t, fieldErrs)
}

func TestGetSchema_EmptyBody(t *testing.T) {
	_, _, err := New().GetSchema(context.Background(), nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty")
}

func TestGetSchema_BadJSON(t *testing.T) {
	_, _, err := New().GetSchema(context.Background(),
		json.RawMessage(`{}`), json.RawMessage(`{not json}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid request body")
}

func TestGetSchema_BadConnData(t *testing.T) {
	_, _, err := New().GetSchema(context.Background(),
		json.RawMessage(`{not json}`), json.RawMessage(`{"database":"d","table":"t"}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid connection data")
}

func TestParseGroupBy(t *testing.T) {
	cols := flyqlColumnMap(map[string]sourceColumn{
		"level":   {Name: "level", Type: "String"},
		"labels":  {Name: "labels", Type: "Map(String, String)"},
		"tags":    {Name: "tags", Type: "Array(String)"},
		"payload": {Name: "payload", Type: "String", JSONString: true},
		"attrs":   {Name: "attrs", Type: "JSON"},
	})
	for _, c := range []struct{ text, want string }{
		{"level", "toString(level)"},
		{"labels.env", "toString(labels['env'])"},
		{`labels."my key"`, "toString(labels['my key'])"},
		{`labels.'a.b'`, "toString(labels['a.b'])"},
		{`labels.a\'b`, `toString(labels['a\'b'])`},
		{"tags.0", "toString(tags[1])"},
		{"payload.user.id", "toString(JSONExtractString(payload, 'user', 'id'))"},
		{`payload.a\'b`, `toString(JSONExtractString(payload, 'a\'b'))`},
		{"attrs.user.id", "toString(attrs.`user`.`id`)"},
	} {
		got, fe := parseGroupBy(c.text, cols)
		assert.Nil(t, fe, c.text)
		assert.Equal(t, c.want, got, c.text)
	}
	for _, text := range []string{"tags.-1", "tags.+1", "tags.1e0", "level.sub", "nope", "level|upper", "level, tags"} {
		got, fe := parseGroupBy(text, cols)
		assert.Empty(t, got, text)
		assert.Contains(t, fe, "group_by", text)
	}
}

func TestQuoteIdent_EscapesBackslash(t *testing.T) {
	assert.Equal(t, "a\\\\``b", quoteIdent("a\\`b"))
}

func TestTimeMillisExpr(t *testing.T) {
	assert.Equal(t, "toUnixTimestamp64Milli(toTimeZone(`ts`, 'UTC'))", timeMillisExpr("ts", "DateTime64(9)"))
	assert.Equal(t, "toInt64(toUnixTimestamp(toTimeZone(`ts`, 'UTC'))) * 1000", timeMillisExpr("ts", "DateTime"))
	assert.Equal(t, "toInt64(toUnixTimestamp(toTimeZone(toDateTime(`ts`), 'UTC'))) * 1000", timeMillisExpr("ts", "UInt64"))
}

func TestQueryErr_TimeoutIsADeadline(t *testing.T) {
	for _, text := range []string{
		`[HTTP 500] response body: "Code: 159. DB::Exception: Timeout exceeded: elapsed 1.001 seconds, maximum: 1. (TIMEOUT_EXCEEDED)"`,
		`ClickHouse exception: Code: 159. DB::Exception: Timeout exceeded: elapsed 1.0 seconds, maximum: 1`,
	} {
		err := queryErr(errors.New(text))
		assert.ErrorIs(t, err, context.DeadlineExceeded, text)
		assert.Equal(t, text, err.Error(), "the message is kept")
	}
	assert.ErrorIs(t, queryErr(&clickhouse.Exception{Code: 159}), context.DeadlineExceeded)

	other := errors.New(`Code: 241. DB::Exception: Memory limit (total) exceeded (MEMORY_LIMIT_EXCEEDED)`)
	assert.NotErrorIs(t, queryErr(other), context.DeadlineExceeded)
	assert.NotErrorIs(t, queryErr(errors.New("Code: 1590. made up")), context.DeadlineExceeded)
	assert.Nil(t, queryErr(nil))
}

func TestLocal_ScopeDoesNotReachClickHouse(t *testing.T) {
	assert.True(t, datasources.IsLocal(New(), datasources.OperationScope), "the explorer asks for scope on every open; it must not spend a limit")
	for _, op := range []datasources.Operation{datasources.OperationLogs, datasources.OperationHistogram, datasources.OperationAutocomplete, datasources.OperationJSONKeys} {
		assert.False(t, datasources.IsLocal(New(), op), op)
	}
}
