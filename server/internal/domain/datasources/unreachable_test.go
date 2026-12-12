package datasources

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHideAddress(t *testing.T) {
	dial := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(172, 26, 0, 2), Port: 8123}, Err: syscall.ECONNREFUSED}
	viaURL := &url.Error{Op: "Post", URL: "http://reader:***@clickhouse.internal:8123/?database=logs", Err: dial}

	for name, tc := range map[string]struct {
		err    error
		reason string
	}{
		"http client":   {fmt.Errorf("clickhouse: %w", viaURL), "the connection was refused"},
		"plain dial":    {dial, "the connection was refused"},
		"dns":           {&net.DNSError{Err: "no such host", Name: "clickhouse.internal", IsNotFound: true}, "the host name was not found"},
		"deadline":      {&url.Error{Op: "Post", URL: "http://clickhouse.internal:8123", Err: context.DeadlineExceeded}, "the connection timed out"},
		"other network": {&net.OpError{Op: "dial", Net: "tcp", Err: syscall.EADDRNOTAVAIL}, "the connection failed"},
	} {
		t.Run(name, func(t *testing.T) {
			got := HideAddress(tc.err)
			var unreachable *UnreachableError
			require.ErrorAs(t, got, &unreachable)
			assert.Equal(t, tc.reason, unreachable.Reason)
			for _, secret := range []string{"172.26.0.2", "8123", "reader", "clickhouse.internal", "logs"} {
				assert.NotContains(t, got.Error(), secret)
			}
			assert.ErrorIs(t, got, tc.err, "the cause stays in the chain for the log and for errors.Is")
		})
	}

	answer := errors.New("code: 62, message: Syntax error: failed at position 12")
	assert.Same(t, answer, HideAddress(answer), "an answer of the database is not a network error and stays as it is")
	assert.NoError(t, HideAddress(nil))
}
