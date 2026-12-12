package datasources

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"os"
	"syscall"
)

type UnreachableError struct {
	Reason string
	Err    error
}

func (e *UnreachableError) Error() string {
	return "The data source could not be reached: " + e.Reason + ". The server log has the details."
}

func (e *UnreachableError) Unwrap() error { return e.Err }

func HideAddress(err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	var opErr *net.OpError
	var dnsErr *net.DNSError
	var addrErr *net.AddrError
	var certErr *tls.CertificateVerificationError
	var unknownCA x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	isTLS := errors.As(err, &certErr) || errors.As(err, &unknownCA) || errors.As(err, &hostErr)
	isDNS := errors.As(err, &dnsErr)
	if !errors.As(err, &urlErr) && !errors.As(err, &opErr) && !errors.As(err, &addrErr) && !isDNS && !isTLS {
		return err
	}
	reason := "the connection failed"
	switch {
	case isTLS:
		reason = "the TLS certificate of the data source was not accepted"
	case isDNS:
		reason = "the host name was not found"
	case errors.Is(err, syscall.ECONNREFUSED):
		reason = "the connection was refused"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		reason = "the connection timed out"
	case errors.Is(err, context.Canceled):
		reason = "the request was canceled"
	default:
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			reason = "the connection timed out"
		}
	}
	return &UnreachableError{Reason: reason, Err: err}
}
