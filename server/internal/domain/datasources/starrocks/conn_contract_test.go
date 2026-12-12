package starrocks

import (
	"encoding/json"
	"testing"
)

// A saved mTLS connection with an SNI hostname, as the store hands it back
// once its secrets are merged in.
const storedMTLSConnection = `{
	"host":"sr.example.com","port":9030,"user":"telescope","password":"pw",
	"ssl":true,"verify":true,
	"ca_cert":"CA-PEM","client_cert":"CERT-PEM","client_cert_key":"KEY-PEM",
	"server_host_name":"sni.example.com"
}`

// server_host_name was accepted by the connection form, validated, stored and
// shown back -- and then read by nobody. The connection test decoded it into a
// field it never passed on, the query path did not decode it at all, and
// StarRocks' TLS builder had nowhere to put it. Setting an SNI hostname that
// differs from the host therefore did nothing at all, on either path, which
// looks like the server presenting the wrong certificate.
func TestConnContract_TestAndFetchAgreeOnTLS(t *testing.T) {
	raw := json.RawMessage(storedMTLSConnection)

	var viaTest connTestInput
	if err := json.Unmarshal(raw, &viaTest); err != nil {
		t.Fatal(err)
	}
	viaFetch, err := decodeConnData(raw)
	if err != nil {
		t.Fatal(err)
	}

	testTLS := tlsInput{
		verify:         boolOrDefault(viaTest.Verify, true),
		caCert:         viaTest.CACert,
		certFile:       viaTest.ClientCert,
		keyFile:        viaTest.ClientCertKey,
		serverHostName: viaTest.ServerHostName,
	}
	fetchTLS := tlsInput{
		verify:         boolOrDefault(viaFetch.Verify, true),
		caCert:         viaFetch.CACert,
		certFile:       viaFetch.CertFile,
		keyFile:        viaFetch.KeyFile,
		serverHostName: viaFetch.ServerHostName,
	}

	if testTLS != fetchTLS {
		t.Fatalf("connection test and fetch disagree on TLS:\n test  %+v\n fetch %+v", testTLS, fetchTLS)
	}
}

func TestConnContract_FetchKeepsTheSNIHostname(t *testing.T) {
	in, err := decodeConnData(json.RawMessage(storedMTLSConnection))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ name, got, want string }{
		{"server_host_name", in.ServerHostName, "sni.example.com"},
		{"client_cert", in.CertFile, "CERT-PEM"},
		{"client_cert_key", in.KeyFile, "KEY-PEM"},
		{"ca_cert", in.CACert, "CA-PEM"},
	} {
		if f.got != f.want {
			t.Errorf("query path lost %s: got %q, want %q", f.name, f.got, f.want)
		}
	}
}

// The hostname only matters if it reaches the handshake.
func TestBuildTLSConfig_UsesTheSNIHostname(t *testing.T) {
	cfg, err := buildTLSConfig(tlsInput{verify: true, serverHostName: "sni.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ServerName != "sni.example.com" {
		t.Fatalf("ServerName = %q, want the configured SNI hostname", cfg.ServerName)
	}
}
