package clickhouse

import (
	"encoding/json"
	"testing"
)

// What a saved mTLS connection looks like once its secrets are merged back in
// -- the shape `connections.CanonicalData` produces plus the decrypted bag.
const storedMTLSConnection = `{
	"host":"ch.example.com","port":9440,"user":"telescope","password":"pw",
	"ssl":true,"verify":true,
	"ca_cert":"CA-PEM","client_cert":"CERT-PEM","client_cert_key":"KEY-PEM",
	"server_host_name":"sni.example.com"
}`

// The connection test and the query paths used to read different field names
// for the same thing: the test accepted client_cert/client_cert_key/
// server_host_name while fetch and schema looked for certfile/keyfile/
// server_hostname. A saved mTLS connection therefore tested green and then
// authenticated without its client certificate on every real query, which
// reads as a server-side problem and invites turning verification off.
//
// Both paths now decode the same names, so the effective TLS settings have to
// come out identical. Comparing what reaches buildTLSConfig, rather than the
// structs, is what makes this catch a future divergence in either direction.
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
		clientCert:     viaTest.ClientCert,
		clientCertKey:  viaTest.ClientCertKey,
		serverHostName: viaTest.ServerHostName,
	}
	fetchTLS := tlsInput{
		verify:         boolOrDefault(viaFetch.Verify, true),
		caCert:         viaFetch.CACert,
		clientCert:     viaFetch.ClientCert,
		clientCertKey:  viaFetch.ClientCertKey,
		serverHostName: viaFetch.ServerHostName,
	}

	if testTLS != fetchTLS {
		t.Fatalf("connection test and fetch disagree on TLS:\n test  %+v\n fetch %+v", testTLS, fetchTLS)
	}
}

func TestConnContract_FetchKeepsClientCertificate(t *testing.T) {
	in, err := decodeConnData(json.RawMessage(storedMTLSConnection))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ name, got, want string }{
		{"client_cert", in.ClientCert, "CERT-PEM"},
		{"client_cert_key", in.ClientCertKey, "KEY-PEM"},
		{"server_host_name", in.ServerHostName, "sni.example.com"},
		{"ca_cert", in.CACert, "CA-PEM"},
		{"password", in.Password, "pw"},
	} {
		if f.got != f.want {
			t.Errorf("query path lost %s: got %q, want %q", f.name, f.got, f.want)
		}
	}
}

// Half a client certificate is an operator error, and the message has to name
// the fields they actually set.
func TestBuildTLSConfig_HalfPairNamesTheRealFields(t *testing.T) {
	_, err := buildTLSConfig(tlsInput{verify: true, clientCert: "CERT-PEM"})
	if err == nil {
		t.Fatal("a client cert without its key must be rejected")
	}
	if got := err.Error(); got != "client_cert and client_cert_key must both be set together" {
		t.Fatalf("message names fields the operator never sets: %q", got)
	}
}
