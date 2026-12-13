package clickhouse

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
)

type tlsInput struct {
	verify         bool
	caCert         string
	clientCert     string
	clientCertKey  string
	serverHostName string
}

func buildTLSConfig(in tlsInput) (*tls.Config, error) {
	cfg := &tls.Config{InsecureSkipVerify: !in.verify} //nolint:gosec // user-controlled per the `verify` field
	if in.serverHostName != "" {
		cfg.ServerName = in.serverHostName
	}
	if in.caCert != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(in.caCert)) {
			return nil, errors.New("failed to parse ca_cert")
		}
		cfg.RootCAs = pool
	}

	if (in.clientCert != "") != (in.clientCertKey != "") {
		return nil, errors.New("client_cert and client_cert_key must both be set together")
	}
	if in.clientCert != "" && in.clientCertKey != "" {
		pair, err := tls.X509KeyPair([]byte(in.clientCert), []byte(in.clientCertKey))
		if err != nil {
			return nil, fmt.Errorf("failed to parse client cert/key: %w", err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg, nil
}
