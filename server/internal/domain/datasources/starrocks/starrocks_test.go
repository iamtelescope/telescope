package starrocks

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

func TestRegistered(t *testing.T) {
	ds, err := datasources.Get("starrocks")
	require.NoError(t, err)
	require.NotNil(t, ds)
}

func TestBuildTLSConfig_VerifyFalse(t *testing.T) {
	cfg, err := buildTLSConfig(tlsInput{verify: false})
	require.NoError(t, err)
	assert.True(t, cfg.InsecureSkipVerify)
}

func TestBuildTLSConfig_VerifyTrue(t *testing.T) {
	cfg, err := buildTLSConfig(tlsInput{verify: true})
	require.NoError(t, err)
	assert.False(t, cfg.InsecureSkipVerify)
}

func TestBuildTLSConfig_NoServerName(t *testing.T) {
	cfg, err := buildTLSConfig(tlsInput{verify: true})
	require.NoError(t, err)
	assert.Empty(t, cfg.ServerName)
}

func TestBuildTLSConfig_ClientCertKeyPair(t *testing.T) {
	cert, key := genSelfSignedPEM(t)
	cfg, err := buildTLSConfig(tlsInput{verify: true, certFile: cert, keyFile: key})
	require.NoError(t, err)
	assert.Len(t, cfg.Certificates, 1)
}

func TestBuildTLSConfig_HalfPair(t *testing.T) {
	cert, _ := genSelfSignedPEM(t)
	_, err := buildTLSConfig(tlsInput{verify: true, certFile: cert})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "both be set together")
}

func TestBuildTLSConfig_BadCACert(t *testing.T) {
	_, err := buildTLSConfig(tlsInput{verify: true, caCert: "not a pem"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ca_cert")
}

func TestTestConnection_Validation(t *testing.T) {
	ds := New()
	_, fieldErrs, err := ds.TestConnection(context.Background(),
		json.RawMessage(`{"port":9030,"user":"u","ssl":false,"verify":true}`))
	require.NoError(t, err)
	require.NotNil(t, fieldErrs)
	assert.NotEmpty(t, fieldErrs["host"])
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
				json.RawMessage(`{"host":"x","port":9030,"user":"u","ssl":false,"verify":true}`),
				json.RawMessage(tc.body))
			require.NoError(t, err)
			require.NotNil(t, fieldErrs)
			assert.NotEmpty(t, fieldErrs[tc.expectKey])
		})
	}
}

func TestGetSchema_UnreachableHost(t *testing.T) {
	_, fieldErrs, err := New().GetSchema(context.Background(),
		json.RawMessage(`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`),
		json.RawMessage(`{"database":"d","table":"t"}`))
	require.Error(t, err)
	assert.Nil(t, fieldErrs)
}

func TestGetSchema_BadConnData(t *testing.T) {
	_, _, err := New().GetSchema(context.Background(),
		json.RawMessage(`{not json}`), json.RawMessage(`{"database":"d","table":"t"}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid connection data")
}

func TestTelescopeColumn_DatetimeDisablesAutocomplete(t *testing.T) {
	col := telescopeColumn("ts", "datetime")
	assert.False(t, col.Autocomplete)
	assert.False(t, col.GroupBy)
	assert.False(t, col.Facet)
	assert.True(t, col.Suggest)
}

func TestTelescopeColumn_StringDefaults(t *testing.T) {
	col := telescopeColumn("body", "varchar(65533)")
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
		"`; DROP TABLE": "``; DROP TABLE",
	}
	for input, want := range cases {
		assert.Equal(t, want, quoteIdent(input), "input=%q", input)
	}
}

func TestNoContextColumns(t *testing.T) {
	out, err := New().GetAllContextColumnsData(context.Background(), datasources.SourceContext{}, nil)
	require.NoError(t, err)
	assert.Empty(t, out)

	_, _, err = New().GetContextColumnData(context.Background(), datasources.SourceContext{}, nil, nil)
	require.Error(t, err)
}

func TestNoCombinedFetch(t *testing.T) {
	_, _, err := New().FetchDataAndGraph(context.Background(), datasources.SourceContext{}, nil, datasources.ReadInput{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "combined")
}

func TestNoJSONKeys(t *testing.T) {
	res, fieldErrs, err := New().DiscoverJSONKeys(context.Background(), datasources.SourceContext{}, nil, nil)
	require.NoError(t, err)
	require.Nil(t, fieldErrs)
	assert.NotNil(t, res.Keys)
	assert.Empty(t, res.Keys)
}

func TestBuildTimeClause_WithDate(t *testing.T) {
	got := buildTimeClause("ts", "DATETIME", "dt", datasources.TimeRange{From: time.UnixMilli(1000), To: time.UnixMilli(2000)})
	assert.Contains(t, got, "`dt` BETWEEN date(CAST('1970-01-01 00:00:01.000000' AS DATETIME)) and date(CAST('1970-01-01 00:00:02.000000' AS DATETIME)) AND")
	assert.Contains(t, got, "`ts` >= CAST('1970-01-01 00:00:01.000000' AS DATETIME) AND `ts` < CAST('1970-01-01 00:00:02.000000' AS DATETIME)")
}

func TestBuildTimeClause_NoDate(t *testing.T) {
	got := buildTimeClause("ts", "DATETIME", "", datasources.TimeRange{From: time.UnixMilli(1000), To: time.UnixMilli(2000)})
	assert.False(t, strings.Contains(got, "date("),
		"no date column → no date pre-filter, got %q", got)
	assert.True(t, strings.HasPrefix(got, "`ts` >="))
}

func TestBuildTimeClause_RoundsNanosecondsUpToMicroseconds(t *testing.T) {
	got := buildTimeClause("ts", "DATETIME", "", datasources.TimeRange{From: time.Unix(1, 1), To: time.Unix(2, 1000)})
	assert.Equal(t, "`ts` >= CAST('1970-01-01 00:00:01.000001' AS DATETIME) AND `ts` < CAST('1970-01-01 00:00:02.000001' AS DATETIME)", got)
}

func TestBuildTimeClause_AnIntegerColumnHoldsSeconds(t *testing.T) {
	for _, typ := range []string{"BIGINT", "bigint(20)", "Int64", "UInt64"} {
		got := buildTimeClause("ts", typ, "", datasources.TimeRange{From: time.Unix(10, 0), To: time.Unix(20, 0)})
		assert.Equal(t, "`ts` >= 10 AND `ts` < 20", got, typ)
	}

	got := buildTimeClause("ts", "BIGINT", "", datasources.TimeRange{From: time.Unix(10, 1), To: time.Unix(20, 500)})
	assert.Equal(t, "`ts` >= 11 AND `ts` < 21", got, "a bound inside a second moves to the next second: the window is [from, to)")

	got = buildTimeClause("ts", "BIGINT", "dt", datasources.TimeRange{From: time.Unix(10, 0), To: time.Unix(20, 0)})
	assert.Equal(t, "`dt` BETWEEN date(CAST('1970-01-01 00:00:10.000000' AS DATETIME)) and date(CAST('1970-01-01 00:00:20.000000' AS DATETIME)) AND `ts` >= 10 AND `ts` < 20", got)
}

func TestFromDBTable_WithAndWithoutCatalog(t *testing.T) {
	assert.Equal(t, "`cat`.`db`.`tbl`", fromDBTable("cat", "db", "tbl"))
	assert.Equal(t, "`db`.`tbl`", fromDBTable("", "db", "tbl"))

	assert.Equal(t, "`db`.`a``b`", fromDBTable("", "db", "a`b"))
}

func TestQueryHints(t *testing.T) {
	ctx := context.Background()
	assert.Equal(t, "", queryHints(ctx, json.RawMessage(`{}`)))
	assert.Equal(t, "", queryHints(ctx, json.RawMessage(`null`)))
	assert.Equal(t, "/*+ SET_VAR(pipeline_dop=4) */ ",
		queryHints(ctx, json.RawMessage(`{"settings":"pipeline_dop=4"}`)))

	limited, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	assert.Equal(t, "/*+ SET_VAR(query_timeout=30) */ ", queryHints(limited, json.RawMessage(`{}`)))
	assert.Equal(t, "/*+ SET_VAR(query_timeout=30, pipeline_dop=4) */ ",
		queryHints(limited, json.RawMessage(`{"settings":"pipeline_dop=4"}`)))
}

func TestConvertToBaseSR(t *testing.T) {
	assert.Equal(t, "datetime", convertToBaseSR("DATETIME"))
	assert.Equal(t, "bigint", convertToBaseSR("bigint(20)"))
	assert.Equal(t, "", convertToBaseSR("varchar(255)"))
}

func TestTimeMillisExpr(t *testing.T) {
	assert.Equal(t, "timestampdiff(MILLISECOND, '1970-01-01 00:00:00', `ts`)", timeMillisExpr("ts", "datetime"))
	assert.Equal(t, "(`ts` * 1000)", timeMillisExpr("ts", "bigint"))
	assert.Equal(t, "timestampdiff(MILLISECOND, '1970-01-01 00:00:00', `ts`)", timeMillisExpr("ts", "varchar"))
}

func TestParseGroupBy(t *testing.T) {
	cols := flyqlColumnMap(map[string]sourceColumn{
		"status":  {Name: "status", Type: "int"},
		"labels":  {Name: "labels", Type: "map<string,string>"},
		"tags":    {Name: "tags", Type: "array<string>"},
		"payload": {Name: "payload", Type: "json"},
		"raw":     {Name: "raw", Type: "varchar(65533)", JSONString: true},
	})
	for _, c := range []struct{ text, want string }{
		{"status", "`status`"},
		{"labels.env", "`labels`['env']"},
		{`labels."my key"`, "`labels`['my key']"},
		{`labels.'a.b'`, "`labels`['a.b']"},
		{`labels.a\'b`, "`labels`['a\\'b']"},
		{"tags.0", "`tags`[1]"},
		{"payload.user.id", `cast(` + "`payload`" + `->'"user"'->'"id"' as string)`},
		{"raw.level", `cast(parse_json(` + "`raw`" + `)->'"level"' as string)`},
	} {
		got, fe := parseGroupBy(c.text, cols)
		assert.Nil(t, fe, c.text)
		assert.Equal(t, c.want, got, c.text)
	}
	for _, text := range []string{"tags.-1", "tags.+1", "status.sub", "nope", "status|upper", "status, tags", `payload.'a"b'`} {
		got, fe := parseGroupBy(text, cols)
		assert.Empty(t, got, text)
		assert.Contains(t, fe, "group_by", text)
	}
}

func TestDecodeConnData_CertFieldMapping(t *testing.T) {
	raw := json.RawMessage(`{
		"host":"sr","port":9030,"user":"u","password":"p",
		"ssl":true,"verify":true,
		"ca_cert":"CA","client_cert":"CERT","client_cert_key":"KEY"
	}`)
	in, err := decodeConnData(raw)
	require.NoError(t, err)
	assert.Equal(t, "sr", in.Host)
	assert.Equal(t, 9030, in.Port)
	assert.Equal(t, "CA", in.CACert)
	assert.Equal(t, "CERT", in.CertFile, "client_cert must map to the cert slot")
	assert.Equal(t, "KEY", in.KeyFile, "client_cert_key must map to the key slot")
	require.NotNil(t, in.SSL)
	assert.True(t, *in.SSL)
}

func TestDecodeConnData_Empty(t *testing.T) {
	_, err := decodeConnData(nil)
	require.Error(t, err)
	_, err = decodeConnData(json.RawMessage(`null`))
	require.Error(t, err)
}

func TestEscapeParam(t *testing.T) {
	assert.Equal(t, `'abc'`, escapeParam("abc"))
	assert.Equal(t, `'a\'b'`, escapeParam("a'b"))
	assert.Equal(t, `'a\\b'`, escapeParam(`a\b`))
}

func TestQueryErr_TimeoutIsADeadline(t *testing.T) {
	err := queryErr(errors.New(`Error 1064 (HY000): Query reached its timeout of 30 seconds, please increase the 'query_timeout' session variable and re-run`))
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, queryErr(errors.New("Error 1064 (HY000): Unknown column 'x'")), context.DeadlineExceeded)
}

func TestLocal_ScopeDoesNotReachStarRocks(t *testing.T) {
	assert.True(t, datasources.IsLocal(New(), datasources.OperationScope))
	assert.False(t, datasources.IsLocal(New(), datasources.OperationLogs))
}
